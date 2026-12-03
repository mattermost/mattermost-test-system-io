package kpi

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultNightlyRebuildHourUTC   = 3
	defaultNightlyRebuildWindow    = 90 * 24 * time.Hour
	defaultNightlyRebuildTimeout   = 10 * time.Minute
	defaultNightlyRebuildBatchSize = 100
	defaultNightlyRebuildSleep     = 50 * time.Millisecond
)

// RebuildScheduler runs a nightly KPI rollup rebuild pass at a configured UTC hour
// and invalidates the Store cache whenever any groups are rebuilt.
type RebuildScheduler struct {
	Pool       *pgxpool.Pool
	Store      *Store
	Logger     *slog.Logger
	HourUTC    int
	Window     time.Duration
	BatchSize  int
	BatchSleep time.Duration
	RunTimeout time.Duration
	Now        func() time.Time

	mu           sync.Mutex
	cancel       context.CancelFunc
	done         chan struct{}
	stoppingDone chan struct{}
}

// Start launches the background nightly rebuild scheduler. Calling Start twice is a no-op.
func (s *RebuildScheduler) Start(ctx context.Context) error {
	for {
		s.mu.Lock()
		if s.cancel != nil {
			s.mu.Unlock()
			return nil
		}
		if prevDone := s.stoppingDone; prevDone != nil {
			s.mu.Unlock()
			<-prevDone
			continue
		}
		if s.Pool == nil {
			s.mu.Unlock()
			return nil
		}
		if s.Logger == nil {
			s.Logger = slog.Default()
		}
		if s.HourUTC < 0 || s.HourUTC > 23 {
			s.HourUTC = defaultNightlyRebuildHourUTC
		}
		if s.BatchSize <= 0 {
			s.BatchSize = defaultNightlyRebuildBatchSize
		}
		if s.BatchSleep <= 0 {
			s.BatchSleep = defaultNightlyRebuildSleep
		}
		if s.RunTimeout <= 0 {
			s.RunTimeout = defaultNightlyRebuildTimeout
		}

		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		s.cancel = cancel
		s.done = done
		s.mu.Unlock()

		go s.loop(runCtx, done)
		return nil
	}
}

// Stop cancels the scheduler goroutine and waits for exit.
func (s *RebuildScheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	done := s.done
	if cancel == nil {
		prevDone := s.stoppingDone
		s.mu.Unlock()
		if prevDone != nil {
			<-prevDone
		}
		return
	}
	s.cancel = nil
	s.done = nil
	s.stoppingDone = done
	s.mu.Unlock()

	cancel()
	if done != nil {
		<-done
	}

	s.mu.Lock()
	if s.stoppingDone == done {
		s.stoppingDone = nil
	}
	s.mu.Unlock()
}

func (s *RebuildScheduler) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *RebuildScheduler) loop(ctx context.Context, done chan struct{}) {
	defer close(done)

	s.Logger.Info("kpi nightly rebuild scheduler started",
		slog.Int("hour_utc", s.HourUTC),
		slog.Duration("window", s.Window))

	for {
		delay := nextNightlyRunDelay(s.now(), s.HourUTC)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.Logger.Info("kpi nightly rebuild scheduler stopped")
			return
		case <-timer.C:
			summary, err := s.RunOnce(ctx)
			if err != nil && ctx.Err() == nil {
				s.Logger.Error("kpi nightly rebuild failed", slog.String("error", err.Error()))
				continue
			}
			if ctx.Err() == nil {
				s.Logger.Info("kpi nightly rebuild finished",
					slog.Int("groups_scanned", summary.GroupsScanned),
					slog.Int("groups_rebuilt", summary.GroupsRebuilt),
					slog.Int("groups_failed", summary.GroupsFailed),
					slog.Bool("skipped_locked", summary.SkippedLocked),
					slog.Int64("duration_ms", summary.DurationMs))
			}
		}
	}
}

// RunOnce executes a single rebuild pass for the configured window and invalidates
// the Store cache when any rollups were rebuilt.
func (s *RebuildScheduler) RunOnce(ctx context.Context) (RebuildSummary, error) {
	runTimeout := s.RunTimeout
	if runTimeout <= 0 {
		runTimeout = defaultNightlyRebuildTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	var since *time.Time
	if s.Window > 0 {
		t := s.now().Add(-s.Window)
		since = &t
	}

	summary, err := RebuildGroupRollups(runCtx, s.Pool, RebuildOptions{
		Since:     since,
		BatchSize: s.BatchSize,
		Sleep:     s.BatchSleep,
		Logger:    s.Logger,
	})
	if summary.GroupsRebuilt > 0 && s.Store != nil {
		s.Store.InvalidateCache()
	}
	return summary, err
}

func nextNightlyRunDelay(now time.Time, hourUTC int) time.Duration {
	u := now.UTC()
	target := time.Date(u.Year(), u.Month(), u.Day(), hourUTC, 0, 0, 0, time.UTC)
	if !target.After(u) {
		target = target.AddDate(0, 0, 1)
	}
	delay := target.Sub(u)
	if delay <= 0 {
		return time.Second
	}
	return delay
}
