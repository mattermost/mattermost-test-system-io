package reports

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

type spyKPIInvalidator struct {
	calls atomic.Int32
}

func (s *spyKPIInvalidator) InvalidateCache() {
	s.calls.Add(1)
}

func TestReaper_RefreshKPIRollupsInvalidatesCacheOnSummaryRefresh(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("stale summary refresh triggers rollup update and invalidates cache even when rollup count is 0", func(t *testing.T) {
		inv := &spyKPIInvalidator{}
		r := &Reaper{
			Logger:         logger,
			KPIInvalidator: inv,
			refreshStaleSummaries: func(context.Context, *pgxpool.Pool, *slog.Logger, int, teststatus.Rule) (int, error) {
				return 1, nil
			},
			refreshStaleRollups: func(context.Context, *pgxpool.Pool, *slog.Logger, int) (int, error) {
				return 0, nil
			},
		}
		r.refreshKPIRollups(context.Background())
		if got := inv.calls.Load(); got != 1 {
			t.Fatalf("InvalidateCache calls = %d, want 1", got)
		}
	})

	t.Run("rollup count > 0 invalidates cache when summaries refreshed is 0", func(t *testing.T) {
		inv := &spyKPIInvalidator{}
		r := &Reaper{
			Logger:         logger,
			KPIInvalidator: inv,
			refreshStaleSummaries: func(context.Context, *pgxpool.Pool, *slog.Logger, int, teststatus.Rule) (int, error) {
				return 0, nil
			},
			refreshStaleRollups: func(context.Context, *pgxpool.Pool, *slog.Logger, int) (int, error) {
				return 2, nil
			},
		}
		r.refreshKPIRollups(context.Background())
		if got := inv.calls.Load(); got != 1 {
			t.Fatalf("InvalidateCache calls = %d, want 1", got)
		}
	})

	t.Run("no refreshes skips invalidation", func(t *testing.T) {
		inv := &spyKPIInvalidator{}
		r := &Reaper{
			Logger:         logger,
			KPIInvalidator: inv,
			refreshStaleSummaries: func(context.Context, *pgxpool.Pool, *slog.Logger, int, teststatus.Rule) (int, error) {
				return 0, nil
			},
			refreshStaleRollups: func(context.Context, *pgxpool.Pool, *slog.Logger, int) (int, error) {
				return 0, nil
			},
		}
		r.refreshKPIRollups(context.Background())
		if got := inv.calls.Load(); got != 0 {
			t.Fatalf("InvalidateCache calls = %d, want 0", got)
		}
	})
}

func TestReaper_StartStopConcurrent(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &Reaper{
		Interval: 5 * time.Millisecond,
		Logger:   logger,
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.Start(context.Background()); err != nil {
				t.Errorf("Start failed: %v", err)
			}
			r.Stop()
		}()
	}
	wg.Wait()
	r.Stop()
}

func TestReaper_NilPoolTickDoesNotPanic(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &Reaper{
		Interval: 1 * time.Millisecond,
		Logger:   logger,
	}
	if err := r.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	r.Stop()
}
