package kpi

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultNightlyRebuildHourUTC   = 3
	defaultNightlyRebuildWindow    = 90 * 24 * time.Hour
	defaultNightlyRebuildTimeout   = 10 * time.Minute
	defaultNightlyRebuildBatchSize = 100
	defaultNightlyRebuildSleep     = 50 * time.Millisecond
)

type rebuildContinuation struct {
	since  *time.Time
	cursor *rebuildCursor
}

type rebuildPassDeps struct {
	acquireLock  func(ctx context.Context) (func(), bool, error)
	fetchBatch   func(ctx context.Context, opts RebuildOptions, cur *rebuildCursor, batchSize int) ([]rebuildCursor, error)
	refreshGroup func(ctx context.Context, groupID uuid.UUID) error
}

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

	runMu  sync.Mutex
	resume *rebuildContinuation
	deps   *rebuildPassDeps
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

// RunOnce executes a single rebuild pass for the configured window, resuming from
// any interrupted continuation cursor and invalidating the Store cache when any
// rollups were rebuilt.
func (s *RebuildScheduler) RunOnce(ctx context.Context) (RebuildSummary, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	if s.Pool == nil && (s.deps == nil || s.deps.fetchBatch == nil) {
		return RebuildSummary{}, errors.New("kpi rebuild: pool is nil")
	}
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}

	runTimeout := s.RunTimeout
	if runTimeout <= 0 {
		runTimeout = defaultNightlyRebuildTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	var since *time.Time
	var startCur *rebuildCursor
	if s.resume != nil {
		since = s.resume.since
		startCur = s.resume.cursor
	} else if s.Window > 0 {
		t := s.now().Add(-s.Window)
		since = &t
	}

	opts := RebuildOptions{
		Since:     since,
		BatchSize: s.BatchSize,
		Sleep:     s.BatchSleep,
		Logger:    logger,
	}
	batchSize := normalizeRebuildBatchSize(opts.BatchSize)
	started := time.Now()
	summary := RebuildSummary{}

	deps := s.passDeps()
	releaseLock, locked, err := deps.acquireLock(runCtx)
	if err != nil {
		return summary, err
	}
	if !locked {
		summary.SkippedLocked = true
		summary.DurationMs = time.Since(started).Milliseconds()
		return summary, nil
	}
	defer releaseLock()

	cur := startCur
	cleanCur := startCur
	anyFailure := false

	for {
		if err := runCtx.Err(); err != nil {
			return s.finishInterruptedPass(started, since, cleanCur, &summary, err)
		}

		batch, err := deps.fetchBatch(runCtx, opts, cur, batchSize)
		if err != nil {
			return s.finishInterruptedPass(started, since, cleanCur, &summary, err)
		}
		if len(batch) == 0 {
			break
		}

		summary.BatchesRun++
		cur, cleanCur, anyFailure, err = s.processSchedulerBatch(runCtx, logger, deps.refreshGroup, batch, cur, cleanCur, anyFailure, &summary)
		if err != nil {
			return s.finishInterruptedPass(started, since, cleanCur, &summary, err)
		}
		if len(batch) < batchSize {
			break
		}
		if err := sleepWithContext(runCtx, opts.Sleep); err != nil {
			return s.finishInterruptedPass(started, since, cleanCur, &summary, err)
		}
	}

	s.resume = nil
	s.finalizePassSummary(started, &summary)
	return summary, nil
}

func (s *RebuildScheduler) processSchedulerBatch(
	ctx context.Context,
	logger *slog.Logger,
	refreshGroup func(context.Context, uuid.UUID) error,
	batch []rebuildCursor,
	cur, cleanCur *rebuildCursor,
	anyFailure bool,
	summary *RebuildSummary,
) (*rebuildCursor, *rebuildCursor, bool, error) {
	for i := range batch {
		if err := ctx.Err(); err != nil {
			return cur, cleanCur, anyFailure, err
		}
		item := batch[i]
		summary.GroupsScanned++
		summary.LastGroupID = item.id.String()
		cur = &item

		if err := refreshGroup(ctx, item.id); err != nil {
			if ctx.Err() != nil {
				return cur, cleanCur, anyFailure, ctx.Err()
			}
			summary.GroupsFailed++
			anyFailure = true
			logger.Warn("kpi rebuild: refresh group failed",
				slog.String("group_id", item.id.String()),
				slog.String("error", err.Error()))
			continue
		}
		summary.GroupsRebuilt++
		if !anyFailure {
			cleanCur = &item
		}
	}
	return cur, cleanCur, anyFailure, nil
}

func (s *RebuildScheduler) finishInterruptedPass(
	started time.Time,
	since *time.Time,
	cleanCur *rebuildCursor,
	summary *RebuildSummary,
	err error,
) (RebuildSummary, error) {
	var savedCur *rebuildCursor
	if cleanCur != nil {
		c := *cleanCur
		savedCur = &c
	}
	var savedSince *time.Time
	if since != nil {
		t := *since
		savedSince = &t
	}
	s.resume = &rebuildContinuation{
		since:  savedSince,
		cursor: savedCur,
	}
	s.finalizePassSummary(started, summary)
	return *summary, err
}

func (s *RebuildScheduler) finalizePassSummary(started time.Time, summary *RebuildSummary) {
	summary.DurationMs = time.Since(started).Milliseconds()
	if summary.GroupsRebuilt > 0 && s.Store != nil {
		s.Store.InvalidateCache()
	}
}

func (s *RebuildScheduler) passDeps() rebuildPassDeps {
	if s.deps != nil {
		return *s.deps
	}
	return rebuildPassDeps{
		acquireLock: func(ctx context.Context) (func(), bool, error) {
			return acquireRebuildAdvisoryLock(ctx, s.Pool)
		},
		fetchBatch: func(ctx context.Context, opts RebuildOptions, cur *rebuildCursor, batchSize int) ([]rebuildCursor, error) {
			return fetchRebuildBatch(ctx, s.Pool, opts, "", cur, batchSize)
		},
		refreshGroup: func(ctx context.Context, groupID uuid.UUID) error {
			return RefreshGroupRollups(ctx, s.Pool, groupID)
		},
	}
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
