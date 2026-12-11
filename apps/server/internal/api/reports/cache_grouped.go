package reports

import (
	"context"
	"fmt"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

// groupedCache memoizes computed /reports/grouped response bodies per
// (limit, offset, filters) for a short TTL on top of kpi.FlightCache:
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
	maxGroupedCacheRetries      = 3
)

type groupedCache struct {
	flight *kpi.FlightCache
}

func newGroupedCache(ttl time.Duration) *groupedCache {
	return &groupedCache{flight: kpi.NewFlightCache("grouped", ttl, defaultGroupedFlightTimeout, groupedCacheMaxEntries, maxGroupedCacheRetries)}
}

// get returns the cached body for (limit, offset, filters), or computes one via
// compute() if no fresh entry exists. Concurrent callers for the same
// key share one compute(); the others block on its result.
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
	val, err := c.flight.Get(ctx, key, func(ctx context.Context) (any, error) {
		return compute(ctx)
	})
	body, _ := val.([]byte)
	return body, err
}
