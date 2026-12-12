package kpi

import (
	"context"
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

func TestRebuildScheduler_StartStopLifecycle(t *testing.T) {
	(&RebuildScheduler{}).Stop()
	if err := (&RebuildScheduler{}).Start(t.Context()); err != nil {
		t.Fatalf("Start(nil pool) = %v, want nil", err)
	}

	sched := &RebuildScheduler{Pool: &pgxpool.Pool{}, HourUTC: (time.Now().UTC().Hour() + 12) % 24}
	if err := sched.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	done := sched.done
	if err := sched.Start(t.Context()); err != nil || sched.done != done {
		t.Fatalf("second Start = %v, replaced loop = %v; want no-op", err, sched.done != done)
	}
	sched.Stop()
	sched.Stop()

	ctx, cancel := context.WithCancel(t.Context())
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("restart: %v", err)
	}
	cancel()
	<-sched.done
	sched.Stop()
}
