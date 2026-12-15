package reports

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/events"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// DefaultStalenessTimeout is the idle window after which an in-flight report
// group is flipped to `incomplete`. Pairs with the bursty nature of report
// uploads — shards upload only at queue-empty, so the gap between healthy
// shards' uploads can legitimately reach tens of minutes. 1 hour is well
// past the worst legitimate case while still surfacing actually-stuck runs
// within a single working hour.
const DefaultStalenessTimeout = 1 * time.Hour

// DefaultReaperInterval is how often the reaper sweeps for stale groups.
// Coarser than the orchestration reaper (5s) because the staleness threshold
// is hours, not seconds.
const DefaultReaperInterval = 1 * time.Minute

// stalenessEnvVar is the env override knob name. Value is interpreted as
// milliseconds; non-positive values fall back to DefaultStalenessTimeout.
const stalenessEnvVar = "TSIO_REPORTS_STALENESS_TIMEOUT_MS"

// reaperBatchLimit caps how many groups a single tick processes. Bounded
// work keeps a runaway tick from monopolising the pool.
const reaperBatchLimit = 100

// reaperKPIBudget bounds per-tick KPI summary and rollup catch-up work so
// lock contention or large batches cannot starve RetryStalledResults.
const reaperKPIBudget = 15 * time.Second

// Reaper periodically flips report_groups whose last_upload_at is older
// than the configured staleness window from `in_progress` to `incomplete`.
// It is the ground truth for "this run is stuck"; the UI may render a
// shorter-window heuristic optimistically, but the DB only commits to the
// terminal state after the reaper has spoken.
type Reaper struct {
	Pool      *pgxpool.Pool
	Publisher *events.Publisher
	Logger    *slog.Logger
	Timeout   time.Duration
	Interval  time.Duration
	// Results, when set, re-reads the results of shards whose extraction failed (see RetryStalledResults).
	Results *Handlers
	// KPIInvalidator, when set, clears cached KPI read responses after reaper rollup updates.
	KPIInvalidator kpi.CacheInvalidator

	// Optional test seams; nil in production.
	refreshStaleSummaries func(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, limit int, rule teststatus.Rule) (int, error)
	refreshStaleRollups   func(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, limit int) (int, error)

	mu           sync.Mutex
	cancel       context.CancelFunc
	done         chan struct{}
	stoppingDone chan struct{}
}

// Start launches the reaper goroutine. Returns immediately; the goroutine
// runs until ctx is canceled or Stop is called. Calling Start twice is a
// no-op.
func (r *Reaper) Start(ctx context.Context) error {
	r.mu.Lock()
	for r.stoppingDone != nil {
		sd := r.stoppingDone
		r.mu.Unlock()
		<-sd
		r.mu.Lock()
	}
	defer r.mu.Unlock()

	if r.cancel != nil {
		return nil
	}

	if r.Timeout <= 0 {
		r.Timeout = resolveStalenessTimeout()
	}
	if r.Interval <= 0 {
		r.Interval = DefaultReaperInterval
	}
	if r.Logger == nil {
		r.Logger = slog.Default()
	}

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.cancel = cancel
	r.done = done

	go r.loop(runCtx, done)
	return nil
}

// Stop cancels the reaper goroutine and blocks until it exits. Safe to call
// multiple times.
func (r *Reaper) Stop() {
	r.mu.Lock()
	for r.stoppingDone != nil {
		sd := r.stoppingDone
		r.mu.Unlock()
		<-sd
		r.mu.Lock()
	}
	cancel := r.cancel
	done := r.done
	if cancel == nil {
		r.mu.Unlock()
		return
	}
	r.cancel = nil
	r.done = nil
	r.stoppingDone = done
	r.mu.Unlock()

	cancel()
	if done != nil {
		<-done
	}
	r.mu.Lock()
	if r.stoppingDone == done {
		r.stoppingDone = nil
	}
	r.mu.Unlock()
}

func (r *Reaper) loop(ctx context.Context, done chan struct{}) {
	defer close(done)

	ticker := time.NewTicker(r.Interval)
	defer ticker.Stop()

	r.Logger.Info("reports reaper started",
		slog.Duration("interval", r.Interval),
		slog.Duration("staleness_timeout", r.Timeout))

	for {
		select {
		case <-ctx.Done():
			r.Logger.Info("reports reaper stopped")
			return
		case <-ticker.C:
			// Idle groups first: retrying results never delays them, and the retries have a bounded budget.
			if err := r.markIncomplete(ctx); err != nil {
				r.Logger.Error("reports reaper: mark incomplete", slog.String("error", err.Error()))
			}
			r.refreshKPIRollups(ctx)
			r.RetryStalledResults(ctx)
		}
	}
}

// markIncomplete transitions in-progress groups whose last upload activity
// is older than the staleness window. Each transition publishes a
// ReportUpdated event so dashboards see the new badge without polling.
func (r *Reaper) markIncomplete(ctx context.Context) error {
	if r.Pool == nil {
		return nil
	}
	thresholdMs := int64(r.Timeout / time.Millisecond)
	rows, err := r.Pool.Query(ctx, `
		UPDATE report_groups
		   SET status = 'incomplete', updated_at = now()
		 WHERE id IN (
		     SELECT id FROM report_groups
		      WHERE status = 'in_progress'
		        AND now() - last_upload_at > make_interval(secs => $1::double precision / 1000)
		      ORDER BY last_upload_at ASC
		      LIMIT $2
		 )
		RETURNING id, updated_at
	`, thresholdMs, reaperBatchLimit)
	if err != nil {
		return err
	}
	defer rows.Close()

	var reapedIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var updatedAt time.Time
		if err := rows.Scan(&id, &updatedAt); err != nil {
			return err
		}
		var reportsCount int
		_ = r.Pool.QueryRow(ctx,
			`SELECT count(*) FROM reports WHERE report_group_id = $1`, id).Scan(&reportsCount)
		r.Publisher.ReportUpdated(id, "incomplete", reportsCount, nil, updatedAt)
		r.Logger.Info("report group reaped to incomplete",
			slog.String("group_id", id.String()),
			slog.Int("reports_count", reportsCount))
		reapedIDs = append(reapedIDs, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(reapedIDs) > 0 {
		kpiCtx, cancel := context.WithTimeout(ctx, reaperKPIBudget)
		defer cancel()
		for _, id := range reapedIDs {
			if kpiCtx.Err() != nil {
				break
			}
			kpi.RefreshGroupRollupsBestEffort(kpiCtx, r.Pool, r.Logger, id)
		}
		if r.KPIInvalidator != nil {
			r.KPIInvalidator.InvalidateCache()
		}
	}
	return nil
}

func (r *Reaper) refreshKPIRollups(ctx context.Context) {
	kpiCtx, cancel := context.WithTimeout(ctx, reaperKPIBudget)
	defer cancel()
	logger := r.Logger
	if logger == nil {
		logger = slog.Default()
	}
	var (
		summariesRefreshed int
		rollupsRefreshed   int
		err                error
	)
	// Summaries get at most half the budget, so a summary backlog cannot starve the rollup phase.
	sumCtx, sumCancel := context.WithTimeout(kpiCtx, reaperKPIBudget/2)
	if r.refreshStaleSummaries != nil {
		summariesRefreshed, err = r.refreshStaleSummaries(sumCtx, r.Pool, logger, reaperBatchLimit, r.statusRule())
		if err != nil {
			logger.Warn("reports reaper: refresh stale summaries", slog.String("error", err.Error()))
		}
	} else if r.Pool != nil {
		summariesRefreshed, err = RefreshStaleGroupSummariesCountWithRule(sumCtx, r.Pool, logger, reaperBatchLimit, r.statusRule())
		if err != nil {
			logger.Warn("reports reaper: refresh stale summaries", slog.String("error", err.Error()))
		}
	}
	sumCancel()
	if r.refreshStaleRollups != nil {
		rollupsRefreshed, err = r.refreshStaleRollups(kpiCtx, r.Pool, logger, reaperBatchLimit)
		if err != nil {
			logger.Warn("reports reaper: refresh stale kpi rollups", slog.String("error", err.Error()))
		}
	} else if r.Pool != nil {
		rollupsRefreshed, err = kpi.RefreshStaleGroupRollupsCount(kpiCtx, r.Pool, logger, reaperBatchLimit)
		if err != nil {
			logger.Warn("reports reaper: refresh stale kpi rollups", slog.String("error", err.Error()))
		}
	}
	if (summariesRefreshed > 0 || rollupsRefreshed > 0) && r.KPIInvalidator != nil {
		r.KPIInvalidator.InvalidateCache()
	}
}

// stalledResultsAge is how long a shard whose results could not be read waits before the reaper tries again;
// a tick retries at most stalledResultsBatch of them, starting each within stalledResultsBudget. A shard older
// than stalledResultsMaxAge is not retried again (results deleted from the store fail every read): its group
// stays incomplete, as before.
const (
	stalledResultsAge    = time.Minute
	stalledResultsBatch  = 10
	stalledResultsBudget = 30 * time.Second
	stalledResultsMaxAge = 24 * time.Hour
)

// RetryStalledResults re-reads the stored results of shards whose extraction failed after its inline retries
// (an object-store outage), so they complete once the store is back without a re-upload. A failed attempt
// records the reason again, which puts the shard back at the end of the wait. It also re-reads a shard whose
// read left no reason at all (the server restarted, or the read panicked, after the upload's 200), once that
// read would have run out of time; a screenshot reason does not hide it. The budget only decides whether
// to start another shard: each read has its own limit (Handlers.FinalizeTimeout), so a large shard is not cut
// short on every tick.
func (r *Reaper) RetryStalledResults(parent context.Context) {
	if r.Results == nil || r.Pool == nil {
		return
	}
	deadline := time.Now().Add(stalledResultsBudget)
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	rows, err := r.Pool.Query(ctx, `
		SELECT id, report_group_id FROM reports
		 WHERE status = 'processing'
		   AND json_upload_status = 'completed'
		   AND created_at > now() - make_interval(secs => $6::double precision)
		   AND (
		       (starts_with(error_message, $1) AND updated_at < now() - make_interval(secs => $2::double precision))
		    OR ((error_message IS NULL OR starts_with(error_message, $4))
		        AND updated_at < now() - make_interval(secs => $5::double precision))
		   )
		 ORDER BY updated_at ASC
		 LIMIT $3`, resultsErrorPrefix, stalledResultsAge.Seconds(), stalledResultsBatch,
		screenshotErrorPrefix, (r.Results.finalizeTimeout() + stalledResultsAge).Seconds(), stalledResultsMaxAge.Seconds())
	if err != nil {
		r.Logger.Error("reports reaper: list stalled results", slog.String("error", err.Error()))
		return
	}
	type shard struct{ id, group uuid.UUID }
	var stalled []shard
	for rows.Next() {
		var s shard
		if err := rows.Scan(&s.id, &s.group); err != nil {
			rows.Close()
			r.Logger.Error("reports reaper: scan stalled results", slog.String("error", err.Error()))
			return
		}
		stalled = append(stalled, s)
	}
	rows.Close()
	for _, s := range stalled {
		if parent.Err() != nil || time.Now().After(deadline) {
			return
		}
		r.Results.finalizeResults(parent, s.group, s.id, false)
	}
}

func (r *Reaper) statusRule() teststatus.Rule {
	if r.Results != nil {
		return r.Results.StatusRule
	}
	return teststatus.RuleLegacy
}

// resolveStalenessTimeout reads TSIO_REPORTS_STALENESS_TIMEOUT_MS, falling
// back to DefaultStalenessTimeout on missing/invalid/non-positive values.
func resolveStalenessTimeout() time.Duration {
	v := os.Getenv(stalenessEnvVar)
	if v == "" {
		return DefaultStalenessTimeout
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ms <= 0 {
		return DefaultStalenessTimeout
	}
	return time.Duration(ms) * time.Millisecond
}
