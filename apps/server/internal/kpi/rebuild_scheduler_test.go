package kpi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNextNightlyRunDelay_NonUTCAndBoundaries(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+30*60)
	est := time.FixedZone("EST", -5*3600)

	cases := []struct {
		name    string
		now     time.Time
		hourUTC int
		want    time.Duration
	}{
		{
			name:    "same day before HourUTC",
			now:     time.Date(2026, 11, 30, 1, 15, 30, 0, time.UTC),
			hourUTC: 3,
			want:    time.Hour + 44*time.Minute + 30*time.Second,
		},
		{
			name:    "exact HourUTC advances +1 day",
			now:     time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC),
			hourUTC: 3,
			want:    24 * time.Hour,
		},
		{
			name:    "past HourUTC advances to next day",
			now:     time.Date(2026, 11, 30, 4, 30, 0, 0, time.UTC),
			hourUTC: 3,
			want:    22*time.Hour + 30*time.Minute,
		},
		{
			name:    "non-UTC IST before HourUTC",
			now:     time.Date(2026, 11, 30, 7, 0, 0, 0, ist), // 01:30 UTC
			hourUTC: 3,
			want:    90 * time.Minute,
		},
		{
			name:    "non-UTC EST past HourUTC crosses UTC day",
			now:     time.Date(2026, 11, 29, 23, 0, 0, 0, est), // 2026-11-30 04:00 UTC
			hourUTC: 3,
			want:    23 * time.Hour,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := nextNightlyRunDelay(tc.now, tc.hourUTC)
			if got != tc.want {
				t.Fatalf("nextNightlyRunDelay(%v, %d) = %v, want %v", tc.now, tc.hourUTC, got, tc.want)
			}
		})
	}
}

func TestRebuildScheduler_StartStopLifecycleAndDefaults(t *testing.T) {
	t.Run("nil Pool is a no-op", func(t *testing.T) {
		sched := &RebuildScheduler{}
		if err := sched.Start(context.Background()); err != nil {
			t.Fatalf("Start(nil pool) err = %v, want nil", err)
		}
		if sched.cancel != nil || sched.done != nil {
			t.Fatal("expected nil Pool Start to avoid launching background loop")
		}
		sched.Stop()
	})

	t.Run("normalizes defaults, idempotent double Start, clean Stop under race", func(t *testing.T) {
		discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))
		sched := &RebuildScheduler{
			Pool:       &pgxpool.Pool{}, // non-nil sentinel; timer stays 1h away so RunOnce is not invoked
			Logger:     discardLogger,
			HourUTC:    25, // invalid -> normalized to 3
			BatchSize:  -5, // invalid -> normalized to 100
			BatchSleep: 0,  // invalid -> normalized to 50ms
			RunTimeout: 0,  // invalid -> normalized to 10m
			Now: func() time.Time {
				return time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)
			},
		}

		ctx := context.Background()
		if err := sched.Start(ctx); err != nil {
			t.Fatalf("first Start: %v", err)
		}
		if sched.HourUTC != defaultNightlyRebuildHourUTC {
			t.Fatalf("HourUTC = %d, want %d", sched.HourUTC, defaultNightlyRebuildHourUTC)
		}
		if sched.BatchSize != defaultNightlyRebuildBatchSize {
			t.Fatalf("BatchSize = %d, want %d", sched.BatchSize, defaultNightlyRebuildBatchSize)
		}
		if sched.BatchSleep != defaultNightlyRebuildSleep {
			t.Fatalf("BatchSleep = %v, want %v", sched.BatchSleep, defaultNightlyRebuildSleep)
		}
		if sched.RunTimeout != defaultNightlyRebuildTimeout {
			t.Fatalf("RunTimeout = %v, want %v", sched.RunTimeout, defaultNightlyRebuildTimeout)
		}

		// Idempotent double Start must be a no-op and not spawn a second goroutine.
		sched.mu.Lock()
		firstDone := sched.done
		sched.mu.Unlock()
		if err := sched.Start(ctx); err != nil {
			t.Fatalf("second Start: %v", err)
		}
		sched.mu.Lock()
		secondDone := sched.done
		sched.mu.Unlock()
		if secondDone != firstDone {
			t.Fatal("double Start replaced done channel instead of no-op")
		}

		sched.Stop()
		sched.Stop() // double Stop is safe
	})

	t.Run("RunOnce with nil Pool returns error and preserves Store cache", func(t *testing.T) {
		const cachedVal = "cached-val"
		store := &Store{CacheTTL: time.Minute}
		v1, err := cachedQuery(context.Background(), store, "rebuild-cache-key", func(context.Context) (string, error) {
			return cachedVal, nil
		})
		if err != nil || v1 != cachedVal {
			t.Fatalf("seed cache = (%q, %v)", v1, err)
		}

		sched := &RebuildScheduler{
			Pool:   nil,
			Store:  store,
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		if _, err := sched.RunOnce(context.Background()); err == nil {
			t.Fatal("RunOnce(nil pool) expected error, got nil")
		}

		// Cache must remain intact when GroupsRebuilt == 0.
		calls := 0
		v2, err := cachedQuery(context.Background(), store, "rebuild-cache-key", func(context.Context) (string, error) {
			calls++
			return "recomputed", nil
		})
		if err != nil || v2 != cachedVal || calls != 0 {
			t.Fatalf("expected cache preserved after failed RunOnce, got val=%q calls=%d err=%v", v2, calls, err)
		}
	})

	t.Run("concurrent Start and Stop never panic or overlap", func(t *testing.T) {
		sched := &RebuildScheduler{
			Pool:   &pgxpool.Pool{},
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Now: func() time.Time {
				return time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)
			},
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 10 {
					_ = sched.Start(context.Background())
					sched.Stop()
				}
			}()
		}
		wg.Wait()
		sched.Stop()
	})
}

func TestRebuildScheduler_ResumesAfterDeadlineAndRetriesFailures(t *testing.T) {
	baseTime := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	items := []rebuildCursor{
		{createdAt: baseTime.Add(-1 * time.Hour), id: uuid.MustParse("01900000-0000-7000-8000-000000000004")},
		{createdAt: baseTime.Add(-2 * time.Hour), id: uuid.MustParse("01900000-0000-7000-8000-000000000003")},
		{createdAt: baseTime.Add(-3 * time.Hour), id: uuid.MustParse("01900000-0000-7000-8000-000000000002")},
		{createdAt: baseTime.Add(-4 * time.Hour), id: uuid.MustParse("01900000-0000-7000-8000-000000000001")},
	}

	t.Run("resumes within unfinished window after timeout and resets on completion", func(t *testing.T) {
		nowVal := baseTime
		var seen []uuid.UUID
		var sinceLog []time.Time
		pass := 0

		sched := &RebuildScheduler{
			Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
			Window:     90 * 24 * time.Hour,
			BatchSize:  2,
			RunTimeout: time.Second,
			Now:        func() time.Time { return nowVal },
			deps: &rebuildPassDeps{
				acquireLock: func(context.Context) (func(), bool, error) { return func() {}, true, nil },
				fetchBatch: func(_ context.Context, opts RebuildOptions, cur *rebuildCursor, batchSize int) ([]rebuildCursor, error) {
					if opts.Since != nil {
						sinceLog = append(sinceLog, *opts.Since)
					}
					var out []rebuildCursor
					for _, it := range items {
						if opts.Since != nil && it.createdAt.Before(*opts.Since) {
							continue
						}
						if cur != nil && !it.createdAt.Before(cur.createdAt) && (!it.createdAt.Equal(cur.createdAt) || it.id.String() >= cur.id.String()) {
							continue
						}
						out = append(out, it)
						if len(out) >= batchSize {
							break
						}
					}
					return out, nil
				},
				refreshGroup: func(_ context.Context, groupID uuid.UUID) error {
					seen = append(seen, groupID)
					if pass == 1 && groupID == items[2].id {
						return context.DeadlineExceeded
					}
					return nil
				},
			},
		}

		// Pass 1: refreshes items[0], items[1], then times out on items[2].
		pass = 1
		pCtx1, cancel1 := context.WithCancel(context.Background())
		sched.deps.refreshGroup = func(_ context.Context, groupID uuid.UUID) error {
			seen = append(seen, groupID)
			if groupID == items[2].id {
				cancel1()
				return context.DeadlineExceeded
			}
			return nil
		}
		sum1, err1 := sched.RunOnce(pCtx1)
		if !errors.Is(err1, context.Canceled) {
			t.Fatalf("pass 1 err = %v, want Canceled", err1)
		}
		if sum1.GroupsRebuilt != 2 || sched.resume == nil || sched.resume.scanCur == nil || sched.resume.scanCur.id != items[1].id {
			t.Fatalf("pass 1 state unexpected: sum=%+v resume=%+v", sum1, sched.resume)
		}

		// Pass 2 (next night, 24h later): resumes at items[2] within pass 1's window, finishes items[2..3], and resets continuation.
		pass = 2
		nowVal = baseTime.Add(24 * time.Hour)
		seen = nil
		sched.deps.refreshGroup = func(_ context.Context, groupID uuid.UUID) error {
			seen = append(seen, groupID)
			return nil
		}
		sum2, err2 := sched.RunOnce(context.Background())
		if err2 != nil {
			t.Fatalf("pass 2 err = %v", err2)
		}
		if sum2.GroupsRebuilt != 2 || !slices.Equal(seen, []uuid.UUID{items[2].id, items[3].id}) {
			t.Fatalf("pass 2 rebuilt=%d seen=%v, want [2, 3]", sum2.GroupsRebuilt, seen)
		}
		if sched.resume != nil {
			t.Fatalf("expected continuation reset after complete pass, got %+v", sched.resume)
		}
		if !sinceLog[len(sinceLog)-1].Equal(baseTime.Add(-90 * 24 * time.Hour)) {
			t.Fatalf("pass 2 did not preserve unfinished since window: %v", sinceLog)
		}

		// Pass 3 starts fresh from new window (starts at items[0]).
		nowVal = baseTime.Add(48 * time.Hour)
		seen = nil
		sum3, err3 := sched.RunOnce(context.Background())
		if err3 != nil || sum3.GroupsRebuilt != 4 || seen[0] != items[0].id {
			t.Fatalf("pass 3 = (%+v, %v) seen=%v, want 4 rebuilt from items[0]", sum3, err3, seen)
		}
	})

	t.Run("advances scan cursor past failed group, retries separately, and preserves on SkippedLocked", func(t *testing.T) {
		ctxFail, cancelFail := context.WithCancel(context.Background())
		locked := false
		var seen []uuid.UUID
		failItem1 := true
		cancelItem3 := true
		sched := &RebuildScheduler{
			Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			Window:    90 * 24 * time.Hour,
			BatchSize: 10,
			Now:       func() time.Time { return baseTime },
			deps: &rebuildPassDeps{
				acquireLock: func(context.Context) (func(), bool, error) {
					if locked {
						return nil, false, nil
					}
					return func() {}, true, nil
				},
				fetchBatch: func(_ context.Context, _ RebuildOptions, cur *rebuildCursor, _ int) ([]rebuildCursor, error) {
					var out []rebuildCursor
					for _, it := range items {
						if cur != nil && !it.createdAt.Before(cur.createdAt) && (!it.createdAt.Equal(cur.createdAt) || it.id.String() >= cur.id.String()) {
							continue
						}
						out = append(out, it)
					}
					return out, nil
				},
				refreshGroup: func(_ context.Context, groupID uuid.UUID) error {
					seen = append(seen, groupID)
					switch groupID {
					case items[1].id:
						if failItem1 {
							return errors.New("transient error")
						}
						return nil
					case items[3].id:
						if cancelItem3 {
							cancelFail()
							return context.Canceled
						}
						return nil
					default:
						return nil
					}
				},
			},
		}

		sum, err := sched.RunOnce(ctxFail)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunOnce err = %v, want Canceled", err)
		}
		if sum.GroupsFailed != 1 || sum.GroupsRebuilt != 2 {
			t.Fatalf("sum = %+v, want 1 failed, 2 rebuilt", sum)
		}
		// Scan cursor must advance to items[2] (past failed items[1]), while items[1] is queued for retry.
		if sched.resume == nil || sched.resume.scanCur == nil || sched.resume.scanCur.id != items[2].id {
			t.Fatalf("scan cursor = %+v, want items[2] (%s)", sched.resume, items[2].id)
		}
		if len(sched.resume.retryPending) != 1 || sched.resume.retryPending[0].id != items[1].id {
			t.Fatalf("retryPending = %+v, want [items[1]]", sched.resume.retryPending)
		}

		// SkippedLocked must preserve both scanCur and retryPending.
		locked = true
		sumLocked, errLocked := sched.RunOnce(context.Background())
		if errLocked != nil || !sumLocked.SkippedLocked {
			t.Fatalf("locked RunOnce = (%+v, %v), want SkippedLocked", sumLocked, errLocked)
		}
		if sched.resume == nil || sched.resume.scanCur == nil || sched.resume.scanCur.id != items[2].id || len(sched.resume.retryPending) != 1 {
			t.Fatalf("SkippedLocked altered continuation: %+v", sched.resume)
		}

		// Next pass retries items[1] (now healthy) and resumes main scan at items[3] without re-scanning items[0] or items[2].
		locked = false
		failItem1 = false
		cancelItem3 = false
		seen = nil
		sum2, err2 := sched.RunOnce(context.Background())
		if err2 != nil || sum2.GroupsRebuilt != 2 || !slices.Equal(seen, []uuid.UUID{items[1].id, items[3].id}) {
			t.Fatalf("pass 2 = (%+v, %v) seen=%v, want 2 rebuilt [items[1], items[3]]", sum2, err2, seen)
		}
		if sched.resume != nil {
			t.Fatalf("expected continuation cleared after pass 2, got %+v", sched.resume)
		}
	})

	t.Run("persistently failing group exhausts retry budget without starving older groups", func(t *testing.T) {
		longItems := make([]rebuildCursor, 6)
		for i := range longItems {
			longItems[i] = rebuildCursor{
				createdAt: baseTime.Add(-time.Duration(i+1) * time.Hour),
				id:        uuid.MustParse("01900000-0000-7000-8000-00000000000" + string(rune('6'-i))),
			}
		}

		var rebuiltIDs []uuid.UUID
		var cancelAfter uuid.UUID
		var passCancel context.CancelFunc

		sched := &RebuildScheduler{
			Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			Window:    90 * 24 * time.Hour,
			BatchSize: 10,
			Now:       func() time.Time { return baseTime },
			deps: &rebuildPassDeps{
				acquireLock: func(context.Context) (func(), bool, error) { return func() {}, true, nil },
				fetchBatch: func(_ context.Context, _ RebuildOptions, cur *rebuildCursor, _ int) ([]rebuildCursor, error) {
					var out []rebuildCursor
					for _, it := range longItems {
						if cur != nil && !it.createdAt.Before(cur.createdAt) && (!it.createdAt.Equal(cur.createdAt) || it.id.String() >= cur.id.String()) {
							continue
						}
						out = append(out, it)
					}
					return out, nil
				},
				refreshGroup: func(_ context.Context, groupID uuid.UUID) error {
					if groupID == longItems[1].id {
						return errors.New("persistent group failure")
					}
					if groupID == cancelAfter {
						passCancel()
						return context.Canceled
					}
					rebuiltIDs = append(rebuiltIDs, groupID)
					return nil
				},
			},
		}

		// Interruption points move forward across passes; persistent failure on longItems[1]
		// never pins scanCur and is dropped after nightlyRebuildMaxRetries retries.
		interruptAt := []uuid.UUID{longItems[3].id, longItems[4].id, longItems[5].id}
		for passIdx, stopID := range interruptAt {
			ctx, cancel := context.WithCancel(context.Background())
			cancelAfter = stopID
			passCancel = cancel
			_, err := sched.RunOnce(ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("pass %d err = %v, want Canceled", passIdx+1, err)
			}
			if sched.resume == nil || sched.resume.scanCur == nil || sched.resume.scanCur.id != longItems[2+passIdx].id {
				t.Fatalf("pass %d scanCur = %+v, want longItems[%d]", passIdx+1, sched.resume, 2+passIdx)
			}
		}

		// After 3 retries (pass 2, 3, and now pass 4's retry), longItems[1] exhausts its budget and drops;
		// longItems[5] completes and the scan finishes.
		cancelAfter = uuid.Nil
		sumFinal, errFinal := sched.RunOnce(context.Background())
		if errFinal != nil {
			t.Fatalf("final pass err = %v", errFinal)
		}
		if sumFinal.GroupsFailed != 1 || sumFinal.GroupsRebuilt != 1 || sched.resume != nil {
			t.Fatalf("final pass unexpected: sum=%+v resume=%+v", sumFinal, sched.resume)
		}
		wantRebuilt := []uuid.UUID{longItems[0].id, longItems[2].id, longItems[3].id, longItems[4].id, longItems[5].id}
		if !slices.Equal(rebuiltIDs, wantRebuilt) {
			t.Fatalf("rebuiltIDs = %v, want all healthy groups %v", rebuiltIDs, wantRebuilt)
		}
	})

	t.Run("retries transient failures at end of complete pass and preserves scanComplete on retry interruption", func(t *testing.T) {
		var calls []uuid.UUID
		item1Attempts := 0
		sched := &RebuildScheduler{
			Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			Window:    90 * 24 * time.Hour,
			BatchSize: 2,
			Now:       func() time.Time { return baseTime },
			deps: &rebuildPassDeps{
				acquireLock: func(context.Context) (func(), bool, error) { return func() {}, true, nil },
				fetchBatch: func(_ context.Context, _ RebuildOptions, cur *rebuildCursor, batchSize int) ([]rebuildCursor, error) {
					var out []rebuildCursor
					for _, it := range items {
						if cur != nil && !it.createdAt.Before(cur.createdAt) && (!it.createdAt.Equal(cur.createdAt) || it.id.String() >= cur.id.String()) {
							continue
						}
						out = append(out, it)
						if len(out) >= batchSize {
							break
						}
					}
					return out, nil
				},
				refreshGroup: func(_ context.Context, groupID uuid.UUID) error {
					calls = append(calls, groupID)
					if groupID == items[1].id {
						item1Attempts++
						if item1Attempts == 1 {
							return errors.New("transient error during scan")
						}
					}
					return nil
				},
			},
		}

		sum, err := sched.RunOnce(context.Background())
		if err != nil {
			t.Fatalf("RunOnce err = %v", err)
		}
		if sum.GroupsScanned != 5 || sum.GroupsRebuilt != 4 || sum.GroupsFailed != 1 || sched.resume != nil {
			t.Fatalf("unexpected complete pass retry summary: sum=%+v resume=%+v", sum, sched.resume)
		}
		wantCalls := []uuid.UUID{items[0].id, items[1].id, items[2].id, items[3].id, items[1].id}
		if !slices.Equal(calls, wantCalls) {
			t.Fatalf("calls = %v, want %v", calls, wantCalls)
		}

		// If end-of-pass retry is interrupted by context cancellation, resume must skip re-scanning batches
		// and only finish retryPending.
		fetchCalls := 0
		item1Attempts = 0
		ctxRetry, cancelRetry := context.WithCancel(context.Background())
		sched.deps.fetchBatch = func(_ context.Context, _ RebuildOptions, cur *rebuildCursor, batchSize int) ([]rebuildCursor, error) {
			fetchCalls++
			var out []rebuildCursor
			for _, it := range items {
				if cur != nil && !it.createdAt.Before(cur.createdAt) && (!it.createdAt.Equal(cur.createdAt) || it.id.String() >= cur.id.String()) {
					continue
				}
				out = append(out, it)
				if len(out) >= batchSize {
					break
				}
			}
			return out, nil
		}
		sched.deps.refreshGroup = func(_ context.Context, groupID uuid.UUID) error {
			if groupID == items[1].id {
				item1Attempts++
				if item1Attempts == 1 {
					return errors.New("transient error during scan")
				}
				if item1Attempts == 2 {
					cancelRetry()
					return context.Canceled
				}
			}
			return nil
		}

		_, errInt := sched.RunOnce(ctxRetry)
		if !errors.Is(errInt, context.Canceled) {
			t.Fatalf("interrupted end-of-pass retry err = %v, want Canceled", errInt)
		}
		if sched.resume == nil || !sched.resume.scanComplete || len(sched.resume.retryPending) != 1 || sched.resume.retryPending[0].id != items[1].id {
			t.Fatalf("unexpected continuation after end-of-pass retry interruption: %+v", sched.resume)
		}

		fetchCallsBeforeResume := fetchCalls
		sumResumed, errResumed := sched.RunOnce(context.Background())
		if errResumed != nil || sumResumed.GroupsRebuilt != 1 || sched.resume != nil || fetchCalls != fetchCallsBeforeResume {
			t.Fatalf("resumed end-of-pass retry = (%+v, %v) fetchDelta=%d resume=%+v", sumResumed, errResumed, fetchCalls-fetchCallsBeforeResume, sched.resume)
		}
	})
}
