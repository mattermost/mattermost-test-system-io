package kpi

import (
	"context"
	"errors"
	"fmt"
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

func TestKPICache_InvalidateCacheClearsAndBlocksStaleInflight(t *testing.T) {
	s := &Store{CacheTTL: time.Minute}

	leaderStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	var seq atomic.Int32

	type result struct {
		val int
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		v, err := cachedQuery(t.Context(), s, "inv-key", func(context.Context) (int, error) {
			n := int(seq.Add(1))
			if n == 1 {
				close(leaderStarted)
				<-releaseOld
			}
			return n * 100, nil
		})
		resCh <- result{val: v, err: err}
	}()

	select {
	case <-leaderStarted:
	case <-time.After(2 * time.Second):
		close(releaseOld)
		t.Fatal("timed out waiting for initial flight")
	}

	// Invalidate while the first flight is in progress.
	s.InvalidateCache()
	close(releaseOld)

	r1 := <-resCh
	if r1.err != nil {
		t.Fatalf("r1 err = %v", r1.err)
	}
	// Subsequent lookup must hit cached fresh value 200 (not stale 100).
	v2, err := cachedQuery(t.Context(), s, "inv-key", func(context.Context) (int, error) {
		return int(seq.Add(1)) * 100, nil
	})
	if err != nil || v2 != 200 {
		t.Fatalf("post-invalidation lookup = (%d, %v), want (200, nil)", v2, err)
	}

	// A second invalidation clears completed entries too.
	s.InvalidateCache()
	v3, err := cachedQuery(t.Context(), s, "inv-key", func(context.Context) (int, error) {
		return int(seq.Add(1)) * 100, nil
	})
	if err != nil || v3 != 300 {
		t.Fatalf("after second invalidation = (%d, %v), want (300, nil)", v3, err)
	}
}

func TestKPIBulkhead_ReentrantContextGuard(t *testing.T) {
	for _, cacheDisabled := range []bool{false, true} {
		name := "cached"
		if cacheDisabled {
			name = "uncached"
		}
		t.Run(name, func(t *testing.T) {
			ttl := time.Minute
			if cacheDisabled {
				ttl = 0
			}
			s := &Store{
				CacheTTL:             ttl,
				MaxConcurrentQueries: 1,
			}

			// Simulate outer cachedQueryConditional holding the sole bulkhead slot while nested
			// RunPanel calls cachedQuery (via re-entrant ctx guard).
			res, err := cachedQueryConditional(t.Context(), s, "outer-key", func(outerCtx context.Context) (int, bool, error) {
				p1 := RunPanel(outerCtx, 250*time.Millisecond, func(pCtx context.Context) (int, error) {
					return cachedQuery(pCtx, s, "inner-targets-key", func(context.Context) (int, error) {
						return 42, nil
					})
				})
				if p1.Error != nil || p1.Data == nil {
					return 0, false, fmt.Errorf("nested cachedQuery failed: %+v", p1.Error)
				}
				return *p1.Data, true, nil
			})
			if err != nil {
				t.Fatalf("outer cachedQueryConditional err = %v", err)
			}
			if res != 42 {
				t.Fatalf("outer res = %d, want 42", res)
			}
		})
	}
}

func TestKPIBulkhead_AbandonedNestedFlightKeepsSlotUntilDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{CacheTTL: time.Minute, MaxConcurrentQueries: 1}
		gate := make(chan struct{})
		if _, err := cachedQueryConditional(t.Context(), s, "outer", func(ctx context.Context) (int, bool, error) {
			p := RunPanel(ctx, 250*time.Millisecond, func(pCtx context.Context) (int, error) {
				return cachedQuery(pCtx, s, "inner", func(context.Context) (int, error) {
					<-gate
					return 42, nil
				})
			})
			if p.Error == nil || !p.Error.TimedOut {
				t.Errorf("nested panel = %+v, want a timeout", p)
			}
			return 0, false, nil
		}); err != nil {
			t.Errorf("outer query err = %v", err)
		}

		admit := func() error {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err := s.withBulkhead(ctx, func(context.Context) (any, error) { return nil, nil })
			return err
		}
		if err := admit(); !errors.Is(err, ErrOverloaded) {
			t.Errorf("request while the nested flight runs: err = %v, want ErrOverloaded", err)
		}
		close(gate)
		synctest.Wait()
		if err := admit(); err != nil {
			t.Errorf("request after the nested flight finished: err = %v, want nil", err)
		}
	})
}

func TestKPIBulkhead_ReleasedSlotIsNotInherited(t *testing.T) {
	s := &Store{MaxConcurrentQueries: 1}
	var staleCtx context.Context
	if _, err := s.withBulkhead(t.Context(), func(ctx context.Context) (any, error) {
		staleCtx = ctx
		return nil, nil
	}); err != nil {
		t.Fatalf("first withBulkhead err = %v", err)
	}

	release := occupyBulkheadSlot(t, s)
	shortCtx, cancel := context.WithTimeout(staleCtx, 25*time.Millisecond)
	defer cancel()
	_, err := s.withBulkhead(shortCtx, func(context.Context) (any, error) { return nil, nil })
	release()
	if !errors.Is(err, ErrOverloaded) {
		t.Fatalf("stale slot holder err = %v, want ErrOverloaded", err)
	}
	if _, err := s.withBulkhead(staleCtx, func(context.Context) (any, error) { return nil, nil }); err != nil {
		t.Fatalf("stale slot holder on a free bulkhead err = %v", err)
	}
	if got := len(s.getSem()); got != 0 {
		t.Fatalf("held slots = %d, want 0", got)
	}
}
