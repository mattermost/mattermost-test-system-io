package kpi

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultKPICacheMaxEntries = 512
	defaultKPIFlightTimeout   = 10 * time.Second
)

type kpiCache struct {
	ttl          time.Duration
	queryTimeout time.Duration
	maxEntries   int

	mu      sync.Mutex
	entries map[string]*kpiCacheEntry
}

type kpiCacheEntry struct {
	done        chan struct{}
	waiters     atomic.Int32
	active      int
	completed   bool
	shouldCache bool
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
		entries:      make(map[string]*kpiCacheEntry),
	}
}

func (c *kpiCache) getConditional(
	ctx context.Context,
	key string,
	compute func(context.Context) (any, bool, error),
) (any, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		if e.completed {
			if e.err == nil && e.shouldCache && time.Now().Before(e.expiresAt) {
				val := e.val
				c.mu.Unlock()
				return val, nil
			}
			c.deleteEntryLocked(key, e)
		} else {
			e.active++
			e.waiters.Add(1)
			c.mu.Unlock()
			return c.waitEntry(ctx, key, e, compute, true)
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
	flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.queryTimeout)
	e := &kpiCacheEntry{
		done:   make(chan struct{}),
		active: 1,
		cancel: cancel,
	}
	c.entries[key] = e
	c.mu.Unlock()

	go func() {
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				c.mu.Lock()
				e.completed = true
				e.err = fmt.Errorf("kpi cache compute panic: %v", r)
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
		e.shouldCache = shouldCache && err == nil
		e.val = val
		e.err = err
		e.expiresAt = time.Now().Add(c.ttl)
		if err != nil || !e.shouldCache {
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

	return c.waitEntry(ctx, key, e, compute, false)
}

func (c *kpiCache) waitEntry(
	ctx context.Context,
	key string,
	e *kpiCacheEntry,
	compute func(context.Context) (any, bool, error),
	isFollower bool,
) (any, error) {
	select {
	case <-e.done:
		if isFollower {
			e.waiters.Add(-1)
		}
		if e.err != nil {
			return nil, e.err
		}
		if e.shouldCache && time.Now().Before(e.expiresAt) {
			return e.val, nil
		}
		if !e.shouldCache {
			return e.val, nil
		}
		c.mu.Lock()
		if cur, ok := c.entries[key]; ok && cur == e {
			c.deleteEntryLocked(key, e)
		}
		c.mu.Unlock()
		return c.getConditional(ctx, key, compute)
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
		return nil, ctx.Err()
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

func (s *Store) getCache() *kpiCache {
	if s == nil || s.CacheTTL <= 0 {
		return nil
	}
	s.cacheOnce.Do(func() {
		s.cache = newKPICache(s.CacheTTL, s.QueryTimeout, s.CacheMaxEntries)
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

func (s *Store) withBulkhead(ctx context.Context, fn func(context.Context) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOverloaded, err)
	}
	sem := s.getSem()
	if sem == nil {
		return fn(ctx)
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrOverloaded, err)
		}
		return fn(ctx)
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
		v, err := compute(ctx)
		return v, err == nil, err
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
			v, _, err := compute(ctx)
			return v, err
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
