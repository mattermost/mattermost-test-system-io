package kpi

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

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
