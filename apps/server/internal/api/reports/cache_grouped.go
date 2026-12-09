package reports

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// groupedCache memoizes computed /reports/grouped response bodies per
// (limit, offset) pagination window for a short TTL. Two design points:
//
//  1. Single-flight per key: when the cache is cold (or expired) and N
//     concurrent goroutines arrive for the same key, exactly one runs
//     the expensive computation while the rest block on its result.
//     Avoids the thundering-herd a polling dashboard would otherwise
//     produce against the DB on a popular page.
//
//  2. Bounded freshness: a 5-second TTL is short enough that staleness
//     is bounded by one polling tick (the dashboard polls every 5s
//     while in-progress runs exist), and long enough that hundreds of
//     concurrent tabs collapse onto one DB hit per TTL window.
//
// Per-pod, in-memory. Pod restarts cold-start; a single missed cache hit
// is fine. Cross-pod consistency is not required — the cache merely
// shapes load, not authoritative state.
const (
	groupedCacheMaxEntries      = 512
	defaultGroupedFlightTimeout = 15 * time.Second
)

type groupedCache struct {
	ttl          time.Duration
	queryTimeout time.Duration
	maxEntries   int

	mu      sync.Mutex
	entries map[string]*groupedCacheEntry // key = "limit:offset:..."
}

type groupedCacheEntry struct {
	// done is closed when the in-flight computation completes. Readers
	// arriving while compute is in-flight wait on done; writers
	// (post-compute) check expiresAt to decide whether to recompute.
	done      chan struct{}
	active    int
	completed bool
	cancel    context.CancelFunc
	expiresAt time.Time
	timer     *time.Timer

	body []byte // marshaled JSON response body
	err  error
}

func newGroupedCache(ttl time.Duration) *groupedCache {
	return &groupedCache{
		ttl:          ttl,
		queryTimeout: defaultGroupedFlightTimeout,
		maxEntries:   groupedCacheMaxEntries,
		entries:      map[string]*groupedCacheEntry{},
	}
}

func (c *groupedCache) limit() int {
	if c.maxEntries > 0 {
		return c.maxEntries
	}
	return groupedCacheMaxEntries
}

func (c *groupedCache) timeout() time.Duration {
	if c.queryTimeout > 0 {
		return c.queryTimeout
	}
	return defaultGroupedFlightTimeout
}

// get returns the cached body for (limit, offset, filters), or computes one via
// compute() if no fresh entry exists. Concurrent callers for the same
// key share one compute(); the others block on its result.
//
// In-flight compute() runs under context.WithoutCancel(ctx) bounded by c.timeout(),
// and is canceled only when every active caller's ctx completes/cancels.
func (c *groupedCache) get(
	ctx context.Context,
	limit, offset int,
	repository, branchFilter string,
	runFilters RunFilterParams,
	compute func(context.Context) ([]byte, error),
) ([]byte, error) {
	// Quote strings so ":" in values cannot collide.
	key := fmt.Sprintf("%d:%d:%q:%q:%q:%q:%q:%q:%q:%q:%t",
		limit, offset, repository, branchFilter, runFilters.Event, runFilters.Status, runFilters.Cause, runFilters.Lane, runFilters.Platform, runFilters.Window, runFilters.Settled)

	const maxGroupedCacheRetries = 3
	retries := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		c.mu.Lock()
		if e, ok := c.entries[key]; ok {
			if e.completed {
				if e.err == nil && time.Now().Before(e.expiresAt) {
					body := e.body
					c.mu.Unlock()
					return body, nil
				}
				c.deleteEntryLocked(key, e)
			} else {
				e.active++
				c.mu.Unlock()
				body, retry, err := c.waitEntry(ctx, key, e, retries < maxGroupedCacheRetries)
				if retry {
					retries++
					continue
				}
				return body, err
			}
		}

		// Cache miss: bound entry map size before inserting so high-cardinality filters
		// cannot grow memory without limit.
		if len(c.entries) >= c.limit() {
			c.evictLocked(time.Now())
			if len(c.entries) >= c.limit() {
				// All slots are occupied by in-flight computations; bypass cache insertion.
				c.mu.Unlock()
				directCtx, directCancel := context.WithTimeout(ctx, c.timeout())
				body, err := compute(directCtx)
				directCancel()
				return body, err
			}
		}

		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout())
		e := &groupedCacheEntry{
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
					e.err = fmt.Errorf("grouped cache compute panic: %v", r)
					if cur, ok := c.entries[key]; ok && cur == e {
						c.deleteEntryLocked(key, e)
					}
					close(e.done)
					c.mu.Unlock()
				}
			}()

			body, err := compute(flightCtx)

			c.mu.Lock()
			e.completed = true
			e.body = body
			e.err = err
			e.expiresAt = time.Now().Add(c.ttl)
			if err != nil {
				// On error, drop the entry so the next caller retries instead of
				// caching the failure for 5s.
				if cur, ok := c.entries[key]; ok && cur == e {
					c.deleteEntryLocked(key, e)
				}
			} else if cur, ok := c.entries[key]; ok && cur == e {
				// Schedule eviction so the map doesn't grow unbounded across many
				// filter keys over time.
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

		body, retry, err := c.waitEntry(ctx, key, e, retries < maxGroupedCacheRetries)
		if retry {
			retries++
			continue
		}
		return body, err
	}
}

func (c *groupedCache) waitEntry(ctx context.Context, key string, e *groupedCacheEntry, allowRetry bool) ([]byte, bool, error) {
	select {
	case <-e.done:
		if e.err != nil {
			if errors.Is(e.err, context.Canceled) && ctx.Err() == nil && allowRetry {
				return nil, true, nil
			}
			return nil, false, e.err
		}
		if c.ttl > 0 && !time.Now().Before(e.expiresAt) {
			c.mu.Lock()
			if cur, ok := c.entries[key]; ok && cur == e {
				c.deleteEntryLocked(key, e)
			}
			c.mu.Unlock()
			if allowRetry {
				return nil, true, nil
			}
			return e.body, false, nil
		}
		return e.body, false, nil
	case <-ctx.Done():
		c.mu.Lock()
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

func (c *groupedCache) deleteEntryLocked(key string, e *groupedCacheEntry) {
	if e != nil && e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	delete(c.entries, key)
}

func (c *groupedCache) evictLocked(now time.Time) {
	var oldestKey string
	var oldestEntry *groupedCacheEntry
	var oldestExp time.Time
	for k, cur := range c.entries {
		select {
		case <-cur.done:
			if !now.Before(cur.expiresAt) || cur.err != nil {
				c.deleteEntryLocked(k, cur)
				continue
			}
			if oldestEntry == nil || cur.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestEntry = cur
				oldestExp = cur.expiresAt
			}
		default:
		}
	}
	if len(c.entries) >= c.limit() && oldestEntry != nil {
		c.deleteEntryLocked(oldestKey, oldestEntry)
	}
}
