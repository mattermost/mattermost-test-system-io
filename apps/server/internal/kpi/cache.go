package kpi

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultKPICacheMaxEntries = 512
	defaultKPIFlightTimeout   = 10 * time.Second
	maxInvalidationRetries    = 2
)

// CacheInvalidator invalidates cached KPI read responses after rollup mutations.
type CacheInvalidator interface {
	InvalidateCache()
}

type kpiCache struct {
	ttl          time.Duration
	queryTimeout time.Duration
	maxEntries   int
	maxRetries   int
	// name prefixes compute-panic errors ("<name> cache compute panic: ...").
	name string
	// recheckTTL makes a woken caller retry when its finished entry has already expired.
	recheckTTL bool
	store      *Store

	mu      sync.Mutex
	gen     uint64
	entries map[string]*kpiCacheEntry
}

type kpiCacheEntry struct {
	done        chan struct{}
	waiters     atomic.Int32
	active      int
	completed   bool
	shouldCache bool
	gen         uint64
	cancel      context.CancelFunc
	expiresAt   time.Time
	timer       *time.Timer
	val         any
	err         error
}

func newKPICache(ttl, queryTimeout time.Duration, maxEntries int) *kpiCache {
	if maxEntries <= 0 {
		maxEntries = defaultKPICacheMaxEntries
	}
	if queryTimeout <= 0 {
		queryTimeout = defaultKPIFlightTimeout
	}
	return &kpiCache{
		ttl:          ttl,
		queryTimeout: queryTimeout,
		maxEntries:   maxEntries,
		maxRetries:   maxInvalidationRetries,
		name:         "kpi",
		entries:      make(map[string]*kpiCacheEntry),
	}
}

// FlightCache exposes the KPI singleflight cache (TTL, error non-caching, bounded
// eviction and retries, flight canceled only when every caller leaves) to other
// packages. It never uses the KPI bulkhead or InvalidateCache.
type FlightCache struct{ c *kpiCache }

// NewFlightCache returns a FlightCache whose compute panics are labeled with name and
// whose callers retry up to maxRetries times on a canceled flight or an entry that
// expired before they woke.
func NewFlightCache(name string, ttl, queryTimeout time.Duration, maxEntries, maxRetries int) *FlightCache {
	c := newKPICache(ttl, queryTimeout, maxEntries)
	c.name, c.maxRetries, c.recheckTTL = name, maxRetries, true
	return &FlightCache{c: c}
}

// Get returns the fresh cached value for key or runs compute once for all concurrent callers.
func (f *FlightCache) Get(ctx context.Context, key string, compute func(context.Context) (any, error)) (any, error) {
	return f.c.getConditional(ctx, key, func(ctx context.Context) (any, bool, error) {
		val, err := compute(ctx)
		return val, true, err
	})
}

func (c *kpiCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	for k, e := range c.entries {
		c.deleteEntryLocked(k, e)
	}
}

func (c *kpiCache) getConditional(
	ctx context.Context,
	key string,
	compute func(context.Context) (any, bool, error),
) (any, error) {
	invalidationRetries := 0
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		c.mu.Lock()
		if e, ok := c.entries[key]; ok {
			if e.completed {
				if e.err == nil && e.shouldCache && e.gen == c.gen && time.Now().Before(e.expiresAt) {
					val := e.val
					c.mu.Unlock()
					return val, nil
				}
				c.deleteEntryLocked(key, e)
			} else {
				e.active++
				e.waiters.Add(1)
				c.mu.Unlock()
				val, retry, err := c.waitEntry(ctx, key, e, true, invalidationRetries < c.maxRetries)
				if retry {
					invalidationRetries++
					continue
				}
				return val, err
			}
		}

		if len(c.entries) >= c.maxEntries {
			c.evictLocked(time.Now())
			if len(c.entries) >= c.maxEntries {
				// All slots are occupied by in-flight queries; compute directly without exceeding maxEntries.
				c.mu.Unlock()
				directCtx, directCancel := context.WithTimeout(ctx, c.queryTimeout)
				defer directCancel()
				val, _, err := compute(directCtx)
				return val, err
			}
		}

		// Bound shared singleflight SQL work to queryTimeout independently of cache TTL,
		// canceling the flight automatically only when all active callers leave.
		var slot *bulkheadSlot
		if c.store != nil {
			slot, _ = ctx.Value(bulkheadSlotKey{store: c.store}).(*bulkheadSlot)
		}
		if slot != nil {
			slot.acquire()
		}
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.queryTimeout)
		e := &kpiCacheEntry{
			done:   make(chan struct{}),
			active: 1,
			gen:    c.gen,
			cancel: cancel,
		}
		c.entries[key] = e
		c.mu.Unlock()

		go func() {
			if slot != nil {
				defer slot.release()
			}
			defer cancel()
			defer func() {
				if r := recover(); r != nil {
					c.mu.Lock()
					e.completed = true
					e.err = fmt.Errorf("%s cache compute panic: %v", c.name, r)
					if c.entries[key] == e {
						c.deleteEntryLocked(key, e)
					}
					close(e.done)
					c.mu.Unlock()
				}
			}()

			val, shouldCache, err := compute(flightCtx)

			c.mu.Lock()
			e.completed = true
			e.val = val
			e.err = err
			e.shouldCache = err == nil && shouldCache
			e.expiresAt = time.Now().Add(c.ttl)
			if err != nil || !shouldCache || e.gen != c.gen {
				if c.entries[key] == e {
					c.deleteEntryLocked(key, e)
				}
			} else if c.entries[key] == e {
				e.timer = time.AfterFunc(c.ttl, func() {
					c.mu.Lock()
					if cur, ok := c.entries[key]; ok && cur == e {
						c.deleteEntryLocked(key, e)
					}
					c.mu.Unlock()
				})
			}
			close(e.done)
			c.mu.Unlock()
		}()

		val, retry, err := c.waitEntry(ctx, key, e, false, invalidationRetries < c.maxRetries)
		if retry {
			invalidationRetries++
			continue
		}
		return val, err
	}
}

func (c *kpiCache) waitEntry(
	ctx context.Context,
	key string,
	e *kpiCacheEntry,
	isFollower bool,
	allowInvalidationRetry bool,
) (any, bool, error) {
	select {
	case <-e.done:
		if isFollower {
			e.waiters.Add(-1)
		}
		c.mu.Lock()
		curGen := c.gen
		if e.gen != curGen {
			// Cache was invalidated while this flight was running; retry up to the bounded limit.
			if cur, ok := c.entries[key]; ok && cur == e {
				c.deleteEntryLocked(key, e)
			}
			if allowInvalidationRetry {
				c.mu.Unlock()
				return nil, true, nil
			}
			err := e.err
			val := e.val
			c.mu.Unlock()
			if err != nil {
				return nil, false, err
			}
			return val, false, nil
		}
		if e.err != nil {
			if errors.Is(e.err, context.Canceled) && ctx.Err() == nil && allowInvalidationRetry {
				if cur, ok := c.entries[key]; ok && cur == e {
					c.deleteEntryLocked(key, e)
				}
				c.mu.Unlock()
				return nil, true, nil
			}
			err := e.err
			c.mu.Unlock()
			return nil, false, err
		}
		val := e.val
		if c.recheckTTL && c.ttl > 0 && !time.Now().Before(e.expiresAt) {
			if cur, ok := c.entries[key]; ok && cur == e {
				c.deleteEntryLocked(key, e)
			}
			if allowInvalidationRetry {
				c.mu.Unlock()
				return nil, true, nil
			}
		}
		c.mu.Unlock()
		return val, false, nil
	case <-ctx.Done():
		c.mu.Lock()
		if isFollower {
			e.waiters.Add(-1)
		}
		e.active--
		if !e.completed && e.active == 0 {
			if e.cancel != nil {
				e.cancel()
			}
			if cur, ok := c.entries[key]; ok && cur == e {
				c.deleteEntryLocked(key, e)
			}
		}
		c.mu.Unlock()
		return nil, false, ctx.Err()
	}
}

func (c *kpiCache) deleteKey(key string) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		c.deleteEntryLocked(key, e)
	}
	c.mu.Unlock()
}

func (c *kpiCache) deleteEntryLocked(key string, e *kpiCacheEntry) {
	if e != nil && e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	delete(c.entries, key)
}

// evictLocked removes expired entries first, then the soonest-expiring completed entry.
func (c *kpiCache) evictLocked(now time.Time) {
	var oldestKey string
	var oldestEntry *kpiCacheEntry
	var oldestExp time.Time

	for k, e := range c.entries {
		select {
		case <-e.done:
			if !now.Before(e.expiresAt) || e.err != nil {
				c.deleteEntryLocked(k, e)
				continue
			}
			if oldestEntry == nil || e.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestEntry = e
				oldestExp = e.expiresAt
			}
		default:
		}
	}
	if len(c.entries) >= c.maxEntries && oldestEntry != nil {
		c.deleteEntryLocked(oldestKey, oldestEntry)
	}
}

// InvalidateCache clears all cached KPI entries and prevents in-flight stale
// queries from repopulating the cache. Safe to call on a nil Store or disabled cache.
func (s *Store) InvalidateCache() {
	c := s.getCache()
	if c == nil {
		return
	}
	c.invalidate()
}

func (s *Store) getCache() *kpiCache {
	if s == nil || s.CacheDisabled || s.CacheTTL <= 0 {
		return nil
	}
	s.cacheOnce.Do(func() {
		c := newKPICache(s.CacheTTL, s.QueryTimeout, s.CacheMaxEntries)
		c.store = s
		s.cache = c
	})
	return s.cache
}

func (s *Store) getSem() chan struct{} {
	if s == nil || s.MaxConcurrentQueries <= 0 {
		return nil
	}
	s.semOnce.Do(func() {
		s.sem = make(chan struct{}, s.MaxConcurrentQueries)
	})
	return s.sem
}

type bulkheadHeldKey struct {
	store *Store
}

type bulkheadSlotKey struct {
	store *Store
}

// bulkheadSlot refcounts a semaphore token across an outer request and any
// detached singleflight goroutine started under that slot so the token is
// never returned to sem while nested SQL is still running.
type bulkheadSlot struct {
	sem  chan struct{}
	refs atomic.Int32
}

func (b *bulkheadSlot) acquire() {
	b.refs.Add(1)
}

func (b *bulkheadSlot) release() {
	if b.refs.Add(-1) == 0 {
		<-b.sem
	}
}

func (s *Store) withBulkhead(ctx context.Context, fn func(context.Context) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOverloaded, err)
	}
	sem := s.getSem()
	if sem == nil {
		return fn(ctx)
	}
	if held, _ := ctx.Value(bulkheadHeldKey{store: s}).(bool); held {
		return fn(ctx)
	}
	select {
	case sem <- struct{}{}:
		slot := &bulkheadSlot{sem: sem}
		slot.refs.Store(1)
		defer slot.release()
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrOverloaded, err)
		}
		slotCtx := context.WithValue(ctx, bulkheadHeldKey{store: s}, true)
		slotCtx = context.WithValue(slotCtx, bulkheadSlotKey{store: s}, slot)
		return fn(slotCtx)
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrOverloaded, ctx.Err())
	}
}

func cachedQuery[T any](
	ctx context.Context,
	s *Store,
	key string,
	compute func(context.Context) (T, error),
) (T, error) {
	return cachedQueryConditional(ctx, s, key, func(ctx context.Context) (T, bool, error) {
		val, err := compute(ctx)
		return val, err == nil, err
	})
}

func cachedQueryConditional[T any](
	ctx context.Context,
	s *Store,
	key string,
	compute func(context.Context) (T, bool, error),
) (T, error) {
	cache := s.getCache()
	if cache == nil {
		raw, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
			val, _, err := compute(ctx)
			return val, err
		})
		if err != nil {
			var zero T
			return zero, err
		}
		return raw.(T), nil
	}

	raw, err := cache.getConditional(ctx, key, func(ctx context.Context) (any, bool, error) {
		var shouldCache bool
		val, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
			v, sc, e := compute(ctx)
			shouldCache = sc
			return v, e
		})
		return val, shouldCache, err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return raw.(T), nil
}

func filterCacheKey(prefix string, f FilterParams, extra string) string {
	return fmt.Sprintf(
		"%s:%s:%s:%q:%q:%q:%q:%q:%s:%s:%d:%d:%s",
		prefix,
		f.CurFromDate.Format("2006-01-02"),
		f.CurToDate.Format("2006-01-02"),
		f.App, f.Repo, f.Stage, f.Lane, f.Platform,
		f.Window, f.Sort, f.Page, f.Limit, extra,
	)
}
