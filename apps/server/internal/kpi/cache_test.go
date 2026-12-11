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

func TestKPICache_InvalidateCacheClearsAndBlocksStaleInflight(t *testing.T) {
	s := &Store{CacheTTL: time.Minute, CacheMaxEntries: 8}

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
	// Caller that saw invalidation retries iteratively and gets fresh value 200.
	if r1.val != 200 {
		t.Fatalf("caller after mid-flight invalidation got %d, want 200", r1.val)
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

func TestKPICache_ShortTTLNoStackOverflow(t *testing.T) {
	// Even with a 1ns TTL where expiresAt is already past when waitEntry wakes up,
	// concurrent callers complete once without recursive recomputation or stack overflow.
	s := &Store{CacheTTL: time.Nanosecond, CacheMaxEntries: 8}
	var calls atomic.Int32
	v, err := cachedQuery(t.Context(), s, "tiny-ttl", func(context.Context) (int, error) {
		calls.Add(1)
		time.Sleep(2 * time.Millisecond)
		return 55, nil
	})
	if err != nil || v != 55 {
		t.Fatalf("tiny-ttl = (%d, %v), want (55, nil)", v, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1 (no waiter TTL retry loop)", calls.Load())
	}
}

func TestKPIBulkhead_ReentrantContextGuard(t *testing.T) {
	for _, cacheDisabled := range []bool{false, true} {
		name := "cached"
		if cacheDisabled {
			name = "uncached"
		}
		t.Run(name, func(t *testing.T) {
			s := &Store{
				CacheTTL:             time.Minute,
				CacheDisabled:        cacheDisabled,
				CacheMaxEntries:      8,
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

	// Independent top-level requests with distinct contexts must still respect MaxConcurrentQueries=1.
	for _, cacheDisabled := range []bool{false, true} {
		s := &Store{CacheTTL: time.Minute, CacheDisabled: cacheDisabled, CacheMaxEntries: 8, MaxConcurrentQueries: 1}
		entered := make(chan struct{})
		release := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = cachedQuery(t.Context(), s, "top-1", func(context.Context) (int, error) {
				close(entered)
				<-release
				return 1, nil
			})
		}()
		<-entered

		var top2Entered atomic.Bool
		shortCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		_, err := cachedQuery(shortCtx, s, "top-2", func(context.Context) (int, error) {
			top2Entered.Store(true)
			return 0, nil
		})
		cancel()
		close(release)
		<-done

		if top2Entered.Load() {
			t.Fatalf("cacheDisabled=%v: independent top-level query bypassed MaxConcurrentQueries=1 bulkhead", cacheDisabled)
		}
		if cacheDisabled {
			if !errors.Is(err, ErrOverloaded) {
				t.Fatalf("cacheDisabled=true: independent top-level err = %v, want ErrOverloaded", err)
			}
		} else if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrOverloaded) {
			t.Fatalf("cacheDisabled=false: independent top-level err = %v, want DeadlineExceeded or ErrOverloaded", err)
		}
	}
}

func TestKPICache_WaitEntryRetriesAfterInvalidateOnErrorAndCanceledFlight(t *testing.T) {
	t.Run("retries invalidated failing flight", func(t *testing.T) {
		s := &Store{CacheTTL: time.Minute, CacheMaxEntries: 8}
		entered := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32

		errCh := make(chan error, 1)
		valCh := make(chan int, 1)
		go func() {
			v, err := cachedQuery(t.Context(), s, "inv-err", func(context.Context) (int, error) {
				n := calls.Add(1)
				if n == 1 {
					close(entered)
					<-release
					return 0, errors.New("stale flight err")
				}
				return 99, nil
			})
			valCh <- v
			errCh <- err
		}()

		<-entered
		s.InvalidateCache()
		close(release)

		if err := <-errCh; err != nil {
			t.Fatalf("expected retry to succeed after invalidation, got err=%v", err)
		}
		if v := <-valCh; v != 99 {
			t.Fatalf("val = %d, want 99", v)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("calls = %d, want 2", got)
		}
	})

	t.Run("live waiter retries when flight returns context.Canceled", func(t *testing.T) {
		s := &Store{CacheTTL: time.Minute, CacheMaxEntries: 8}
		var calls atomic.Int32
		v, err := cachedQuery(t.Context(), s, "cancel-retry", func(context.Context) (int, error) {
			if calls.Add(1) == 1 {
				return 0, context.Canceled
			}
			return 55, nil
		})
		if err != nil {
			t.Fatalf("expected live waiter to retry canceled flight, got err=%v", err)
		}
		if v != 55 || calls.Load() != 2 {
			t.Fatalf("got (val=%d, calls=%d), want (55, 2)", v, calls.Load())
		}
	})
}

func TestKPICache_BoundedInvalidationRetriesDuringSlowQuery(t *testing.T) {
	t.Run("returns completed result without caching after retry bound", func(t *testing.T) {
		s := &Store{CacheTTL: time.Minute, QueryTimeout: 2 * time.Second, CacheMaxEntries: 8}

		attemptStarted := make(chan int, 10)
		releaseAttempt := make(chan struct{}, 10)
		var calls atomic.Int32

		type result struct {
			val int
			err error
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		resCh := make(chan result, 1)
		go func() {
			v, err := cachedQuery(ctx, s, "bounded-inv", func(fctx context.Context) (int, error) {
				n := int(calls.Add(1))
				if n <= maxInvalidationRetries+1 {
					attemptStarted <- n
					select {
					case <-releaseAttempt:
					case <-fctx.Done():
						return 0, fctx.Err()
					}
				}
				return n * 100, nil
			})
			resCh <- result{val: v, err: err}
		}()

		for wantAttempt := 1; wantAttempt <= maxInvalidationRetries+1; wantAttempt++ {
			select {
			case got := <-attemptStarted:
				if got != wantAttempt {
					t.Fatalf("attempt = %d, want %d", got, wantAttempt)
				}
			case <-time.After(500 * time.Millisecond):
				t.Fatalf("timed out waiting for attempt %d", wantAttempt)
			}
			// Simulate projection refresh invalidating cache during every in-flight attempt.
			s.InvalidateCache()
			releaseAttempt <- struct{}{}
		}

		var res result
		select {
		case res = <-resCh:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("cachedQuery did not return promptly after maxInvalidationRetries")
		}
		wantVal := (maxInvalidationRetries + 1) * 100
		if res.err != nil || res.val != wantVal {
			t.Fatalf("got (%d, %v), want (%d, nil)", res.val, res.err, wantVal)
		}
		if got := int(calls.Load()); got != maxInvalidationRetries+1 {
			t.Fatalf("calls = %d, want %d", got, maxInvalidationRetries+1)
		}

		// Stale result from invalidated flight must not remain cached; next call computes fresh.
		c := s.getCache()
		c.mu.Lock()
		_, cached := c.entries["bounded-inv"]
		c.mu.Unlock()
		if cached {
			t.Fatal("invalidated final attempt must not remain in cache")
		}

		vNext, err := cachedQuery(t.Context(), s, "bounded-inv", func(context.Context) (int, error) {
			return int(calls.Add(1)) * 100, nil
		})
		wantNext := (maxInvalidationRetries + 2) * 100
		if err != nil || vNext != wantNext {
			t.Fatalf("follow-up got (%d, %v), want (%d, nil)", vNext, err, wantNext)
		}
	})

	t.Run("returns flight error when retry bound exhausted", func(t *testing.T) {
		s := &Store{CacheTTL: time.Minute, QueryTimeout: 2 * time.Second, CacheMaxEntries: 8}
		boom := errors.New("db err on final attempt")
		attemptStarted := make(chan int, 10)
		releaseAttempt := make(chan struct{}, 10)
		var calls atomic.Int32

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		errCh := make(chan error, 1)
		go func() {
			_, err := cachedQuery(ctx, s, "bounded-inv-err", func(fctx context.Context) (int, error) {
				n := int(calls.Add(1))
				attemptStarted <- n
				select {
				case <-releaseAttempt:
				case <-fctx.Done():
					return 0, fctx.Err()
				}
				return 0, boom
			})
			errCh <- err
		}()

		for wantAttempt := 1; wantAttempt <= maxInvalidationRetries+1; wantAttempt++ {
			select {
			case <-attemptStarted:
			case <-time.After(500 * time.Millisecond):
				t.Fatalf("timed out waiting for error attempt %d", wantAttempt)
			}
			s.InvalidateCache()
			releaseAttempt <- struct{}{}
		}

		select {
		case err := <-errCh:
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want boom", err)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("cachedQuery did not return error promptly after maxInvalidationRetries")
		}
	})
}

func TestKPIBulkhead_RetainsSlotUntilDetachedNestedSQLFinishes(t *testing.T) {
	t.Run("first caller timeout keeps slot until shared nested SQL finishes", func(t *testing.T) {
		s := &Store{
			CacheTTL:             time.Minute,
			QueryTimeout:         2 * time.Second,
			CacheMaxEntries:      8,
			MaxConcurrentQueries: 2,
		}

		sqlStarted := make(chan struct{})
		releaseSQL := make(chan struct{})
		var sqlCalls atomic.Int32

		ctx1, cancel1 := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel1()

		req1Err := make(chan error, 1)
		go func() {
			_, err := s.withBulkhead(ctx1, func(bCtx context.Context) (any, error) {
				return cachedQuery(bCtx, s, "targets:shared", func(context.Context) (int, error) {
					if sqlCalls.Add(1) == 1 {
						close(sqlStarted)
						<-releaseSQL
					}
					return 77, nil
				})
			})
			req1Err <- err
		}()

		select {
		case <-sqlStarted:
		case <-time.After(time.Second):
			close(releaseSQL)
			t.Fatal("timed out waiting for nested SQL to start")
		}

		// Second outer request acquires the second bulkhead slot and joins the same flight,
		// keeping the detached SQL flight alive after req1 times out.
		type res2 struct {
			val int
			err error
		}
		req2Ch := make(chan res2, 1)
		go func() {
			raw, err := s.withBulkhead(t.Context(), func(bCtx context.Context) (any, error) {
				return cachedQuery(bCtx, s, "targets:shared", func(context.Context) (int, error) {
					sqlCalls.Add(1)
					return 999, nil
				})
			})
			v, _ := raw.(int)
			req2Ch <- res2{val: v, err: err}
		}()

		c := s.getCache()
		joined := false
		for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
			c.mu.Lock()
			e := c.entries["targets:shared"]
			c.mu.Unlock()
			if e != nil && e.waiters.Load() == 1 {
				joined = true
				break
			}
			time.Sleep(time.Millisecond)
		}
		if !joined {
			close(releaseSQL)
			t.Fatal("second request did not join shared nested flight")
		}

		// Req1 times out and returns immediately, but its bulkhead slot must remain held
		// while the SQL started under that slot is still running.
		select {
		case err := <-req1Err:
			if !errors.Is(err, context.DeadlineExceeded) {
				close(releaseSQL)
				t.Fatalf("req1 err = %v, want DeadlineExceeded", err)
			}
		case <-time.After(time.Second):
			close(releaseSQL)
			t.Fatal("req1 did not return promptly on timeout")
		}

		probeCtx, probeCancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		_, probeErr := s.withBulkhead(probeCtx, func(context.Context) (any, error) {
			return nil, nil
		})
		probeCancel()
		if !errors.Is(probeErr, ErrOverloaded) {
			close(releaseSQL)
			t.Fatalf("third request entered while detached nested SQL still running: err=%v, want ErrOverloaded", probeErr)
		}

		close(releaseSQL)
		r2 := <-req2Ch
		if r2.err != nil || r2.val != 77 {
			t.Fatalf("req2 = (%d, %v), want (77, nil)", r2.val, r2.err)
		}
		if got := sqlCalls.Load(); got != 1 {
			t.Fatalf("sqlCalls = %d, want 1", got)
		}

		// Once nested SQL finishes, the slot is released and a subsequent request succeeds.
		if _, err := s.withBulkhead(t.Context(), func(context.Context) (any, error) {
			return 1, nil
		}); err != nil {
			t.Fatalf("post-completion bulkhead call failed: %v", err)
		}
	})

	t.Run("capacity=1 allows nested cache miss without deadlock", func(t *testing.T) {
		s := &Store{
			CacheTTL:             time.Minute,
			QueryTimeout:         time.Second,
			CacheMaxEntries:      8,
			MaxConcurrentQueries: 1,
		}
		raw, err := s.withBulkhead(t.Context(), func(bCtx context.Context) (any, error) {
			return cachedQuery(bCtx, s, "targets:cap1", func(context.Context) (int, error) {
				return 123, nil
			})
		})
		if err != nil || raw != 123 {
			t.Fatalf("capacity=1 nested miss = (%v, %v), want (123, nil)", raw, err)
		}
	})
}

func TestKPICache_BoundedRetryOnCanceledCompute(t *testing.T) {
	s := &Store{CacheTTL: 5 * time.Second, CacheMaxEntries: 8}
	var calls atomic.Int32
	_, err := cachedQuery(t.Context(), s, "always-canceled", func(context.Context) (int, error) {
		calls.Add(1)
		return 0, context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := calls.Load(); got != int32(maxInvalidationRetries+1) {
		t.Fatalf("calls = %d, want %d (bounded)", got, maxInvalidationRetries+1)
	}
}

func TestQueryPRsRedCached_InvalidatesAtSettlementAndUpdatesAge(t *testing.T) {
	createdAt := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	settlesAt := createdAt.Add(24 * time.Hour)
	now := settlesAt.Add(-30 * time.Minute)
	s := &Store{
		CacheTTL:        time.Hour,
		CacheMaxEntries: 16,
		Now:             func() time.Time { return now },
	}
	f := FilterParams{
		CurFromDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		CurToDate:   time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC),
		Window:      Window14d,
		Page:        1,
		Limit:       20,
	}

	var calls int
	compute := func(context.Context) (prRedCacheEntry, error) {
		calls++
		settled := !now.Before(settlesAt)
		e := prRedCacheEntry{
			nextSettlementAt: &settlesAt,
			resp: PRRedResponse{
				UnsettledRedLanes: 1,
				Lanes:             []RedPRLaneRow{{CreatedAt: createdAt, Settled: settled}},
			},
		}
		if settled {
			e.nextSettlementAt = nil
			e.resp.UnsettledRedLanes, e.resp.SettledRedLanes = 0, 1
		}
		return e, nil
	}

	r1, err := s.queryPRsRedCached(t.Context(), f, compute)
	if err != nil {
		t.Fatalf("first query: %v", err)
	}
	if calls != 1 || r1.Lanes[0].Settled || r1.Lanes[0].AgeSeconds != 23*3600+1800 {
		t.Fatalf("first response = %+v (calls=%d)", r1, calls)
	}

	// Still before settlement: cache hit updates AgeSeconds without recomputing.
	now = settlesAt.Add(-10 * time.Minute)
	r2, err := s.queryPRsRedCached(t.Context(), f, compute)
	if err != nil {
		t.Fatalf("second query: %v", err)
	}
	if calls != 1 || r2.Lanes[0].Settled || r2.Lanes[0].AgeSeconds != 23*3600+3000 {
		t.Fatalf("second response = %+v (calls=%d)", r2, calls)
	}

	// Past 24h settlement cutoff: cache entry is invalidated and recomputed.
	now = settlesAt.Add(5 * time.Minute)
	r3, err := s.queryPRsRedCached(t.Context(), f, compute)
	if err != nil {
		t.Fatalf("third query: %v", err)
	}
	if calls != 2 || !r3.Lanes[0].Settled || r3.SettledRedLanes != 1 || r3.Lanes[0].AgeSeconds != 24*3600+300 {
		t.Fatalf("third response = %+v (calls=%d)", r3, calls)
	}
}
