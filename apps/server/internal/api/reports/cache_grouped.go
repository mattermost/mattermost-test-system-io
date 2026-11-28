package reports

import (
	"context"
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
const groupedCacheMaxEntries = 512

type groupedCache struct {
	ttl        time.Duration
	maxEntries int

	mu      sync.Mutex
	entries map[string]*groupedCacheEntry // key = "limit:offset"
}

type groupedCacheEntry struct {
	// done is closed when the in-flight computation completes. Readers
	// arriving while compute is in-flight wait on done; writers
	// (post-compute) check expiresAt to decide whether to recompute.
	done      chan struct{}
	expiresAt time.Time
	timer     *time.Timer

	body []byte // marshaled JSON response body
	err  error
}

func newGroupedCache(ttl time.Duration) *groupedCache {
	return &groupedCache{
		ttl:        ttl,
		maxEntries: groupedCacheMaxEntries,
		entries:    map[string]*groupedCacheEntry{},
	}
}

func (c *groupedCache) limit() int {
	if c.maxEntries > 0 {
		return c.maxEntries
	}
	return groupedCacheMaxEntries
}

// get returns the cached body for (limit, offset), or computes one via
// compute() if no fresh entry exists. Concurrent callers for the same
// key share one compute(); the others block on its result.
func (c *groupedCache) get(
	ctx context.Context,
	limit, offset int,
	repository, branchFilter string,
	compute func(context.Context) ([]byte, error),
) ([]byte, error) {
	// Quote strings so ":" in values cannot collide.
	key := fmt.Sprintf("%d:%d:%q:%q", limit, offset, repository, branchFilter)

	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		// In-flight or fresh: wait on done, then return.
		c.mu.Unlock()
		select {
		case <-e.done:
			// Compare against time.Now() after the wait, not the
			// pre-wait clock — the wait can be arbitrarily long.
			if time.Now().Before(e.expiresAt) || e.err != nil {
				return e.body, e.err
			}
			// Expired. Evict this stale entry before retrying so the
			// recursive call sees a clean miss and starts a new
			// compute; otherwise it would race the time.AfterFunc
			// eviction and could loop on the same expired entry.
			c.mu.Lock()
			if cur, ok := c.entries[key]; ok && cur == e {
				c.deleteEntryLocked(key, e)
			}
			c.mu.Unlock()
			return c.get(ctx, limit, offset, repository, branchFilter, compute)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// Cache miss: bound entry map size before inserting so high-cardinality filters
	// cannot grow memory without limit.
	if len(c.entries) >= c.limit() {
		c.evictLocked(time.Now())
		if len(c.entries) >= c.limit() {
			// All slots are occupied by in-flight computations; bypass cache insertion.
			c.mu.Unlock()
			return compute(ctx)
		}
	}
	e := &groupedCacheEntry{done: make(chan struct{})}
	c.entries[key] = e
	c.mu.Unlock()

	body, err := compute(ctx)
	e.body = body
	e.err = err
	e.expiresAt = time.Now().Add(c.ttl)
	close(e.done)

	// On error, drop the entry so the next caller retries instead of
	// caching the failure for 5s.
	c.mu.Lock()
	if err != nil {
		if c.entries[key] == e {
			c.deleteEntryLocked(key, e)
		}
		c.mu.Unlock()
		return nil, err
	}

	// Schedule eviction so the map doesn't grow unbounded across many
	// (limit, offset) keys over time.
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

	return body, nil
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
