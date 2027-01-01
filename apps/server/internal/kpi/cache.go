package kpi

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	kpiCacheMaxEntries = 512
	kpiFlightTimeout   = 10 * time.Second
)

// CacheInvalidator invalidates cached KPI read responses after rollup mutations.
type CacheInvalidator interface {
	InvalidateCache()
}

type kpiCacheEntry struct {
	val any
	exp time.Time
}

type kpiCache struct {
	ttl        time.Duration
	timeout    time.Duration
	maxEntries int
	flights    singleflight.Group

	mu      sync.Mutex
	gen     uint64
	entries map[string]kpiCacheEntry
}

func newKPICache(ttl, timeout time.Duration, maxEntries int) *kpiCache {
	return &kpiCache{ttl: ttl, timeout: timeout, maxEntries: maxEntries, entries: map[string]kpiCacheEntry{}}
}

func (c *kpiCache) get(ctx context.Context, key string, compute func(context.Context) (any, bool, error)) (any, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Now().Before(e.exp) {
		c.mu.Unlock()
		return e.val, nil
	}
	gen := c.gen
	c.mu.Unlock()

	ch := c.flights.DoChan(strconv.FormatUint(gen, 10)+":"+key, func() (val any, err error) {
		defer func() {
			if r := recover(); r != nil {
				val, err = nil, fmt.Errorf("kpi cache compute panic: %v", r)
			}
		}()
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
		defer cancel()
		val, keep, err := compute(flightCtx)
		if err == nil && keep {
			c.put(gen, key, val)
		}
		return val, err
	})
	select {
	case r := <-ch:
		return r.Val, r.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *kpiCache) put(gen uint64, key string, val any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	now := time.Now()
	if len(c.entries) >= c.maxEntries {
		for k, e := range c.entries {
			if !now.Before(e.exp) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= c.maxEntries {
			return
		}
	}
	c.entries[key] = kpiCacheEntry{val: val, exp: now.Add(c.ttl)}
}

func (c *kpiCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.entries)
}

// FlightCache exposes the KPI singleflight + TTL cache to other packages.
// It never uses the KPI bulkhead or InvalidateCache.
type FlightCache struct{ c *kpiCache }

// NewFlightCache returns a FlightCache holding at most maxEntries values for ttl,
// with each shared compute bounded by timeout.
func NewFlightCache(ttl, timeout time.Duration, maxEntries int) *FlightCache {
	return &FlightCache{c: newKPICache(ttl, timeout, maxEntries)}
}

// Get returns the fresh cached value for key or runs compute once for all concurrent callers.
// Errors are never cached.
func (f *FlightCache) Get(ctx context.Context, key string, compute func(context.Context) (any, error)) (any, error) {
	return f.c.get(ctx, key, func(ctx context.Context) (any, bool, error) {
		val, err := compute(ctx)
		return val, true, err
	})
}

// InvalidateCache drops every cached KPI value; flights already running when it is
// called do not repopulate the cache. Safe on a nil Store or a disabled cache.
func (s *Store) InvalidateCache() {
	if c := s.getCache(); c != nil {
		c.invalidate()
	}
}

func (s *Store) getCache() *kpiCache {
	if s == nil || s.CacheTTL <= 0 {
		return nil
	}
	s.cacheOnce.Do(func() {
		s.cache = newKPICache(s.CacheTTL, kpiFlightTimeout, kpiCacheMaxEntries)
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

type bulkheadHeldKey struct{ store *Store }

type bulkheadSlot struct {
	sem  chan struct{}
	refs atomic.Int32
}

func (h *bulkheadSlot) retain() bool {
	for {
		n := h.refs.Load()
		if n == 0 {
			return false
		}
		if h.refs.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (h *bulkheadSlot) release() {
	if h.refs.Add(-1) == 0 {
		<-h.sem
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
	if held, ok := ctx.Value(bulkheadHeldKey{store: s}).(*bulkheadSlot); ok && held.retain() {
		defer held.release()
		return fn(ctx)
	}
	select {
	case sem <- struct{}{}:
		slot := &bulkheadSlot{sem: sem}
		slot.refs.Store(1)
		defer slot.release()
		return fn(context.WithValue(ctx, bulkheadHeldKey{store: s}, slot))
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
	run := func(ctx context.Context) (any, bool, error) {
		var keep bool
		val, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
			v, k, err := compute(ctx)
			keep = k
			return v, err
		})
		return val, keep, err
	}
	var raw any
	var err error
	if c := s.getCache(); c != nil {
		raw, err = c.get(ctx, key, run)
	} else {
		raw, _, err = run(ctx)
	}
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
