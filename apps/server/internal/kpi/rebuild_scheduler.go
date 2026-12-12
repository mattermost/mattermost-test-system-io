package kpi

import (
	"cmp"
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// RebuildScheduler rebuilds the KPI rollups of the trailing Window once a day at
// HourUTC and invalidates the Store cache when any group was rebuilt.
type RebuildScheduler struct {
	Pool    *pgxpool.Pool
	Store   *Store
	Logger  *slog.Logger
	HourUTC int
	Window  time.Duration

	cancel context.CancelFunc
	done   chan struct{}
}

// Start launches the nightly loop. It is a no-op without a Pool or when already started.
func (s *RebuildScheduler) Start(ctx context.Context) error {
	if s.Pool == nil || s.cancel != nil {
		return nil
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	go s.loop(ctx, cmp.Or(s.Logger, slog.Default()))
	return nil
}

// Stop cancels the loop and waits for it to exit. Safe to call more than once.
func (s *RebuildScheduler) Stop() {
	if s.cancel == nil {
		return
	}
	s.cancel()
	<-s.done
	s.cancel = nil
}

func (s *RebuildScheduler) loop(ctx context.Context, logger *slog.Logger) {
	defer close(s.done)
	for {
		timer := time.NewTimer(nextNightlyRunDelay(time.Now(), s.HourUTC))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		opts := RebuildOptions{Logger: logger}
		if s.Window > 0 {
			since := time.Now().Add(-s.Window)
			opts.Since = &since
		}
		summary, err := RebuildGroupRollups(ctx, s.Pool, opts)
		if summary.GroupsRebuilt > 0 {
			s.Store.InvalidateCache()
		}
		if err != nil && ctx.Err() == nil {
			logger.Error("kpi nightly rebuild failed", slog.String("error", err.Error()))
		}
	}
}

func nextNightlyRunDelay(now time.Time, hourUTC int) time.Duration {
	u := now.UTC()
	target := time.Date(u.Year(), u.Month(), u.Day(), hourUTC, 0, 0, 0, time.UTC)
	if !target.After(u) {
		target = target.AddDate(0, 0, 1)
	}
	return target.Sub(u)
}
