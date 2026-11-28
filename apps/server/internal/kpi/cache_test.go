package kpi

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKPICache_SingleflightCollapsesConcurrentCalls(t *testing.T) {
	s := &Store{CacheTTL: 5 * time.Second, CacheMaxEntries: 16}

	var calls atomic.Int32
	gate := make(chan struct{})
	leaderStarted := make(chan struct{})
	const workers = 50
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			val, err := cachedQuery(t.Context(), s, "same-key", func(context.Context) (int, error) {
				if calls.Add(1) == 1 {
					close(leaderStarted)
					<-gate
				}
				return 42, nil
			})
			if err != nil {
				errs <- err
				return
			}
			if val != 42 {
				errs <- fmt.Errorf("got %d, want 42", val)
			}
		}()
	}

	<-leaderStarted
	c := s.getCache()
	joined := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		e := c.entries["same-key"]
		c.mu.Unlock()
		if e != nil && e.waiters.Load() == workers-1 {
			joined = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(gate)
	wg.Wait()
	close(errs)
	if !joined {
		t.Fatal("timed out waiting for concurrent workers to join singleflight entry")
	}

	for err := range errs {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("compute calls = %d, want 1", got)
	}
}

func TestKPICache_BoundedEvictionAndErrorNonCaching(t *testing.T) {
	s := &Store{CacheTTL: 5 * time.Second, CacheMaxEntries: 8}

	// Failed compute must not populate cache.
	boom := errors.New("db down")
	var attempts atomic.Int32
	for range 2 {
		v, err := cachedQuery(t.Context(), s, "err-key", func(context.Context) (int, error) {
			if attempts.Add(1) == 1 {
				return 0, boom
			}
			return 7, nil
		})
		if attempts.Load() == 1 && !errors.Is(err, boom) {
			t.Fatalf("first call err = %v, want boom", err)
		}
		if attempts.Load() == 2 && (err != nil || v != 7) {
			t.Fatalf("retry call = (%d, %v), want (7, nil)", v, err)
		}
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2 (errors must not be cached)", attempts.Load())
	}

	// Inserting maxEntries + 20 keys must bound map size.
	for i := range 28 {
		key := fmt.Sprintf("key-%d", i)
		v, err := cachedQuery(t.Context(), s, key, func(context.Context) (int, error) { return i, nil })
		if err != nil || v != i {
			t.Fatalf("cachedQuery(%s) = (%d, %v)", key, v, err)
		}
	}
	c := s.getCache()
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n > 8 {
		t.Fatalf("cache entries = %d, want <= 8", n)
	}
}

func TestKPIBulkhead_CapsConcurrencyAndRejectsTimeout(t *testing.T) {
	s := &Store{MaxConcurrentQueries: 2}

	var active, peak atomic.Int32
	release := make(chan struct{})
	var closeOnce sync.Once
	releaseAll := func() { closeOnce.Do(func() { close(release) }) }
	var wg sync.WaitGroup
	t.Cleanup(func() {
		releaseAll()
		wg.Wait()
	})

	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.withBulkhead(t.Context(), func(context.Context) (any, error) {
				cur := active.Add(1)
				for {
					prev := peak.Load()
					if cur <= prev || peak.CompareAndSwap(prev, cur) {
						break
					}
				}
				<-release
				active.Add(-1)
				return nil, nil
			})
			if err != nil {
				t.Errorf("holder err = %v", err)
			}
		}()
	}

	// Wait until both bulkhead slots are occupied.
	deadline := time.Now().Add(time.Second)
	for active.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if active.Load() != 2 {
		t.Fatalf("active = %d, want 2", active.Load())
	}

	// Third caller with short deadline must fail with ErrOverloaded.
	shortCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, err := s.withBulkhead(shortCtx, func(context.Context) (any, error) {
		t.Fatal("third caller entered full bulkhead")
		return nil, nil
	})
	if !errors.Is(err, ErrOverloaded) {
		t.Fatalf("blocked caller err = %v, want ErrOverloaded", err)
	}

	releaseAll()
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency = %d, want 2", peak.Load())
	}
}

func TestKPICache_FailedFlightSharedWithWaitersAndBoundsInFlight(t *testing.T) {
	s := &Store{CacheTTL: 5 * time.Second, CacheMaxEntries: 3}

	// Concurrent waiters on a failing flight must receive the same error without retry storms.
	boom := errors.New("transient db failure")
	gate := make(chan struct{})
	var calls atomic.Int32
	var wg sync.WaitGroup
	const waiters = 12
	errs := make(chan error, waiters)
	leaderStarted := make(chan struct{})
	for range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := cachedQuery(t.Context(), s, "fail-shared", func(context.Context) (int, error) {
				if calls.Add(1) == 1 {
					close(leaderStarted)
					<-gate
				}
				return 0, boom
			})
			errs <- err
		}()
	}
	<-leaderStarted
	cFail := s.getCache()
	waitDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitDeadline) {
		cFail.mu.Lock()
		e := cFail.entries["fail-shared"]
		cFail.mu.Unlock()
		if e != nil && e.waiters.Load() == waiters-1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(gate)
	wg.Wait()
	close(errs)

	for err := range errs {
		if !errors.Is(err, boom) {
			t.Fatalf("waiter got err = %v, want boom", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("failed flight compute calls = %d, want 1 (no waiter retry storm)", got)
	}
	// A subsequent call after the flight finishes retries cleanly.
	v, err := cachedQuery(t.Context(), s, "fail-shared", func(context.Context) (int, error) {
		calls.Add(1)
		return 99, nil
	})
	if err != nil || v != 99 || calls.Load() != 2 {
		t.Fatalf("subsequent retry got (%d, %v), calls=%d", v, err, calls.Load())
	}

	// All slots occupied in-flight must bypass cache rather than exceeding CacheMaxEntries.
	release := make(chan struct{})
	var inFlight atomic.Int32
	var wgSat sync.WaitGroup
	for i := range 7 {
		wgSat.Add(1)
		go func(idx int) {
			defer wgSat.Done()
			_, err := cachedQuery(t.Context(), s, fmt.Sprintf("sat-%d", idx), func(context.Context) (int, error) {
				inFlight.Add(1)
				<-release
				return idx, nil
			})
			if err != nil {
				t.Errorf("sat-%d err: %v", idx, err)
			}
		}(i)
	}
	deadline := time.Now().Add(time.Second)
	for inFlight.Load() < 7 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	enteredAll := inFlight.Load() == 7
	c := s.getCache()
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	close(release)
	wgSat.Wait()
	if !enteredAll {
		t.Fatalf("saturation inFlight = %d, want 7 (must bypass rather than block)", inFlight.Load())
	}
	if n > 3 {
		t.Fatalf("cache entries during saturation = %d, want <= 3", n)
	}

	// Evicting completed entries stops their timers.
	func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range c.entries {
			if e.timer == nil {
				t.Fatal("expected cached entry to have active expiry timer")
			}
		}
		for k, e := range c.entries {
			c.deleteEntryLocked(k, e)
			if e.timer != nil {
				t.Fatal("deleteEntryLocked must stop and clear entry timer")
			}
		}
	}()
}

func TestKPICache_LeaderCancelDoesNotPoisonWaiters(t *testing.T) {
	s := &Store{CacheTTL: time.Minute, CacheMaxEntries: 4}
	leaderStarted := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	ctxA, cancelA := context.WithCancel(t.Context())
	defer cancelA()

	errA := make(chan error, 1)
	go func() {
		_, err := cachedQuery(ctxA, s, "cancel-shared", func(fctx context.Context) (int, error) {
			calls.Add(1)
			close(leaderStarted)
			<-release
			if fctx.Err() != nil {
				return 0, fctx.Err()
			}
			return 77, nil
		})
		errA <- err
	}()
	<-leaderStarted

	type resB struct {
		val int
		err error
	}
	chB := make(chan resB, 1)
	go func() {
		v, err := cachedQuery(t.Context(), s, "cancel-shared", func(context.Context) (int, error) {
			calls.Add(1)
			return 999, nil
		})
		chB <- resB{val: v, err: err}
	}()

	c := s.getCache()
	bJoined := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		e := c.entries["cancel-shared"]
		c.mu.Unlock()
		if e != nil && e.waiters.Load() == 1 {
			bJoined = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !bJoined {
		close(release)
		t.Fatal("timed out waiting for caller B to join active flight")
	}

	// Canceling caller A must unblock caller A immediately without waiting for release
	// and without aborting the shared flight for waiter B.
	cancelA()
	select {
	case err := <-errA:
		if !errors.Is(err, context.Canceled) {
			close(release)
			t.Fatalf("canceled leader err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("canceled first caller blocked waiting on slow shared flight")
	}

	close(release)

	b := <-chB
	if b.err != nil || b.val != 77 {
		t.Fatalf("waiter B = (%d, %v), want (77, nil)", b.val, b.err)
	}
	v3, err3 := cachedQuery(t.Context(), s, "cancel-shared", func(context.Context) (int, error) {
		calls.Add(1)
		return 888, nil
	})
	if err3 != nil || v3 != 77 || calls.Load() != 1 {
		t.Fatalf("cached follow-up = (%d, %v) calls=%d, want (77, nil) calls=1", v3, err3, calls.Load())
	}
}
