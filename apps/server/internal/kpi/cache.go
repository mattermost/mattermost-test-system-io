package kpi

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const defaultKPICacheMaxEntries = 512

type kpiCache struct {
	ttl        time.Duration
	maxEntries int

	mu      sync.Mutex
	entries map[string]*kpiCacheEntry
}

type kpiCacheEntry struct {
	done      chan struct{}
	waiters   atomic.Int32
	expiresAt time.Time
	timer     *time.Timer
	val       any
	err       error
}

func newKPICache(ttl time.Duration, maxEntries int) *kpiCache {
	if maxEntries <= 0 {
		maxEntries = defaultKPICacheMaxEntries
	}
	return &kpiCache{
		ttl:        ttl,
		maxEntries: maxEntries,
		entries:    make(map[string]*kpiCacheEntry),
	}
}

func (c *kpiCache) get(
	ctx context.Context,
	key string,
	compute func(context.Context) (any, error),
) (any, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		e.waiters.Add(1)
		c.mu.Unlock()
		return c.waitEntry(ctx, key, e, compute, func() { e.waiters.Add(-1) })
	}

	if len(c.entries) >= c.maxEntries {
		c.evictLocked(time.Now())
		if len(c.entries) >= c.maxEntries {
			// All slots are occupied by in-flight queries; compute directly without exceeding maxEntries.
			c.mu.Unlock()
			return compute(ctx)
		}
	}
	e := &kpiCacheEntry{done: make(chan struct{})}
	c.entries[key] = e
	c.mu.Unlock()

	// Decouple shared singleflight compute from the first caller's cancellation
	// so aborting the first caller returns immediately without poisoning waiters.
	flightTimeout := max(c.ttl, 30*time.Second)
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > flightTimeout {
			flightTimeout = rem
		}
	}
	flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flightTimeout)

	go func() {
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				e.err = fmt.Errorf("kpi cache compute panic: %v", r)
				close(e.done)
				c.mu.Lock()
				if c.entries[key] == e {
					c.deleteEntryLocked(key, e)
				}
				c.mu.Unlock()
			}
		}()

		val, err := compute(flightCtx)
		e.val = val
		e.err = err
		e.expiresAt = time.Now().Add(c.ttl)
		close(e.done)

		c.mu.Lock()
		if err != nil {
			if c.entries[key] == e {
				c.deleteEntryLocked(key, e)
			}
			c.mu.Unlock()
			return
		}
		if c.entries[key] == e {
			e.timer = time.AfterFunc(c.ttl, func() {
				c.mu.Lock()
				if cur, ok := c.entries[key]; ok && cur == e {
					c.deleteEntryLocked(key, e)
				}
				c.mu.Unlock()
			})
		}
		c.mu.Unlock()
	}()

	return c.waitEntry(ctx, key, e, compute, nil)
}

func (c *kpiCache) waitEntry(
	ctx context.Context,
	key string,
	e *kpiCacheEntry,
	compute func(context.Context) (any, error),
	onExit func(),
) (any, error) {
	select {
	case <-e.done:
		if onExit != nil {
			onExit()
		}
		if e.err != nil {
			return nil, e.err
		}
		if time.Now().Before(e.expiresAt) {
			return e.val, nil
		}
		c.mu.Lock()
		if cur, ok := c.entries[key]; ok && cur == e {
			c.deleteEntryLocked(key, e)
		}
		c.mu.Unlock()
		return c.get(ctx, key, compute)
	case <-ctx.Done():
		if onExit != nil {
			onExit()
		}
		return nil, ctx.Err()
	}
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
		s.cache = newKPICache(s.CacheTTL, s.CacheMaxEntries)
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
	sem := s.getSem()
	if sem == nil {
		return fn(ctx)
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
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
	cache := s.getCache()
	if cache == nil {
		raw, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
			return compute(ctx)
		})
		if err != nil {
			var zero T
			return zero, err
		}
		return raw.(T), nil
	}

	raw, err := cache.get(ctx, key, func(ctx context.Context) (any, error) {
		return s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
			return compute(ctx)
		})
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
