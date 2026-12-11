package kpi

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestKPICache_SingleflightSharesOneCompute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newKPICache(time.Minute, time.Second, 16)
		var calls atomic.Int32
		gate := make(chan struct{})
		const workers = 20
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				val, err := c.get(t.Context(), "k", func(context.Context) (any, bool, error) {
					calls.Add(1)
					<-gate
					return 42, false, nil
				})
				if err != nil || val != 42 {
					t.Errorf("get = %v, %v; want 42, nil", val, err)
				}
			})
		}
		synctest.Wait()
		close(gate)
		wg.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("compute calls = %d, want 1", got)
		}
	})
}

func TestKPICache_TTLAndErrorNonCaching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newKPICache(time.Second, time.Second, 16)
		var calls atomic.Int32
		fail := true
		compute := func(context.Context) (any, bool, error) {
			calls.Add(1)
			if fail {
				return nil, true, errors.New("boom")
			}
			return "v", true, nil
		}
		if _, err := c.get(t.Context(), "k", compute); err == nil {
			t.Fatal("want compute error")
		}
		fail = false
		for range 2 {
			if v, err := c.get(t.Context(), "k", compute); err != nil || v != "v" {
				t.Fatalf("get = %v, %v", v, err)
			}
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("calls after error + 2 gets = %d, want 2 (errors not cached, value cached)", got)
		}
		time.Sleep(time.Second)
		if _, err := c.get(t.Context(), "k", compute); err != nil {
			t.Fatal(err)
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("calls after TTL expiry = %d, want 3", got)
		}
	})
}

func TestKPICache_BoundedEntries(t *testing.T) {
	c := newKPICache(time.Minute, time.Second, 2)
	for _, k := range []string{"a", "b", "c"} {
		if _, err := c.get(t.Context(), k, func(context.Context) (any, bool, error) { return k, true, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(c.entries); n != 2 {
		t.Fatalf("entries = %d, want 2", n)
	}
}

func TestKPICache_InvalidateDuringFlight(t *testing.T) {
	const fresh = "fresh"
	synctest.Test(t, func(t *testing.T) {
		s := &Store{CacheTTL: time.Minute}
		c := s.getCache()
		var calls atomic.Int32
		gate := make(chan struct{})
		compute := func(context.Context) (any, bool, error) {
			if calls.Add(1) == 1 {
				<-gate
				return "stale", true, nil
			}
			return fresh, true, nil
		}
		var stale any
		var wg sync.WaitGroup
		wg.Go(func() { stale, _ = c.get(t.Context(), "k", compute) })
		synctest.Wait()
		s.InvalidateCache()
		if v, err := c.get(t.Context(), "k", compute); err != nil || v != fresh {
			t.Fatalf("post-invalidate get joined stale flight: %v, %v", v, err)
		}
		close(gate)
		wg.Wait()
		if stale != "stale" {
			t.Fatalf("in-flight caller got %v, want stale", stale)
		}
		if v, _ := c.get(t.Context(), "k", compute); v != fresh {
			t.Fatalf("stale flight repopulated the cache: %v", v)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("compute calls = %d, want 2", got)
		}
	})
}

func TestKPICache_LeaderCancelDoesNotFailFollowers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newKPICache(time.Minute, time.Second, 16)
		gate := make(chan struct{})
		compute := func(ctx context.Context) (any, bool, error) {
			<-gate
			return "v", true, ctx.Err()
		}
		leaderCtx, cancel := context.WithCancel(t.Context())
		var leaderErr error
		var followerVal any
		var followerErr error
		var wg sync.WaitGroup
		wg.Go(func() { _, leaderErr = c.get(leaderCtx, "k", compute) })
		synctest.Wait()
		wg.Go(func() { followerVal, followerErr = c.get(t.Context(), "k", compute) })
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(gate)
		wg.Wait()
		if !errors.Is(leaderErr, context.Canceled) {
			t.Fatalf("leader err = %v, want Canceled", leaderErr)
		}
		if followerErr != nil || followerVal != "v" {
			t.Fatalf("follower = %v, %v; want v, nil", followerVal, followerErr)
		}
	})
}

func TestKPICache_FlightBoundedByTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newKPICache(time.Minute, 50*time.Millisecond, 16)
		_, err := c.get(t.Context(), "k", func(ctx context.Context) (any, bool, error) {
			<-ctx.Done()
			return nil, false, ctx.Err()
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
	})
}

func TestKPICache_ComputePanicBecomesError(t *testing.T) {
	c := newKPICache(time.Minute, time.Second, 16)
	_, err := c.get(t.Context(), "k", func(context.Context) (any, bool, error) { panic("bad") })
	if err == nil {
		t.Fatal("want panic converted to error")
	}
}

func occupyBulkheadSlot(t *testing.T, s *Store) (release func()) {
	t.Helper()
	busy := make(chan struct{})
	unblock := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.withBulkhead(t.Context(), func(context.Context) (any, error) {
			close(busy)
			<-unblock
			return nil, nil
		})
	}()
	<-busy
	return func() {
		close(unblock)
		<-done
	}
}

func TestKPIBulkhead_CapsConcurrencyAndRejectsTimeout(t *testing.T) {
	s := &Store{MaxConcurrentQueries: 2}
	r1 := occupyBulkheadSlot(t, s)
	r2 := occupyBulkheadSlot(t, s)
	shortCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, err := s.withBulkhead(shortCtx, func(context.Context) (any, error) {
		t.Error("third caller entered full bulkhead")
		return nil, nil
	})
	if !errors.Is(err, ErrOverloaded) {
		t.Fatalf("blocked caller err = %v, want ErrOverloaded", err)
	}
	r1()
	r2()
	if _, err := s.withBulkhead(t.Context(), func(context.Context) (any, error) { return nil, nil }); err != nil {
		t.Fatalf("freed bulkhead err = %v", err)
	}
}

func TestKPIBulkhead_ReentrantCallDoesNotDeadlock(t *testing.T) {
	s := &Store{MaxConcurrentQueries: 1}
	_, err := s.withBulkhead(t.Context(), func(ctx context.Context) (any, error) {
		return s.withBulkhead(ctx, func(context.Context) (any, error) { return nil, nil })
	})
	if err != nil {
		t.Fatalf("nested withBulkhead err = %v", err)
	}
}

func TestKPIBulkhead_AppliesToTriageSummaryByGroup(t *testing.T) {
	s := &Store{
		Pool:                 new(pgxpool.Pool),
		MaxConcurrentQueries: 1,
	}

	release := occupyBulkheadSlot(t, s)
	defer release()

	shortCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, err := s.QueryTriageSummaryByGroup(shortCtx, uuid.New())
	if !errors.Is(err, ErrOverloaded) {
		t.Fatalf("QueryTriageSummaryByGroup err = %v, want ErrOverloaded", err)
	}
}

func TestKPIBulkhead_RejectsAlreadyCanceledContext(t *testing.T) {
	s := &Store{MaxConcurrentQueries: 1}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	var entered atomic.Int32
	_, err := s.withBulkhead(ctx, func(context.Context) (any, error) {
		entered.Add(1)
		return nil, nil
	})
	if !errors.Is(err, ErrOverloaded) || !errors.Is(err, context.Canceled) {
		t.Fatalf("withBulkhead canceled err = %v, want ErrOverloaded+Canceled", err)
	}
	if entered.Load() != 0 {
		t.Fatalf("canceled context entered bulkhead callback %d times", entered.Load())
	}
}
