package reports

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupedCache_BoundsEntriesWhenAllInFlight(t *testing.T) {
	c := &groupedCache{
		ttl:        5 * time.Second,
		maxEntries: 2,
		entries:    map[string]*groupedCacheEntry{},
	}

	release := make(chan struct{})
	var entered atomic.Int32
	var wg sync.WaitGroup
	const workers = 5
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			got, err := c.get(t.Context(), 50, idx*50, "", "", func(context.Context) ([]byte, error) {
				entered.Add(1)
				<-release
				return []byte(fmt.Sprintf(`{"page":%d}`, idx)), nil
			})
			if err != nil {
				t.Errorf("worker %d err: %v", idx, err)
			}
			if len(got) == 0 {
				t.Errorf("worker %d returned empty body", idx)
			}
		}(i)
	}

	deadline := time.Now().Add(time.Second)
	for entered.Load() < workers && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	close(release)
	wg.Wait()

	if n > 2 {
		t.Fatalf("entries during full in-flight saturation = %d, want <= 2", n)
	}
}
