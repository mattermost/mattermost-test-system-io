package kpi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
)

const (
	defaultRebuildBatchSize = 100
	maxRebuildBatchSize     = 1000
	rebuildAdvisoryLockKey  = "kpi_rollup_rebuild"
)

// RebuildOptions configures a batched KPI rollup rebuild over report_groups.
type RebuildOptions struct {
	Since      *time.Time
	Until      *time.Time
	Repository string
	BatchSize  int
	MaxBatches int
	Sleep      time.Duration
	StaleOnly  bool
	DryRun     bool
	Logger     *slog.Logger
}

// RebuildSummary summarizes a RebuildGroupRollups execution.
type RebuildSummary struct {
	DryRun        bool   `json:"dry_run"`
	GroupsScanned int    `json:"groups_scanned"`
	GroupsRebuilt int    `json:"groups_rebuilt"`
	GroupsFailed  int    `json:"groups_failed"`
	BatchesRun    int    `json:"batches_run"`
	DurationMs    int64  `json:"duration_ms"`
	LastGroupID   string `json:"last_group_id,omitempty"`
	SkippedLocked bool   `json:"skipped_locked"`
}

type rebuildCursor struct {
	createdAt time.Time
	id        uuid.UUID
}

// RebuildGroupRollups scans report_groups by keyset pagination (newest-first) and
// incrementally refreshes each group's KPI rollups via RefreshGroupRollups without
// truncating rollup tables (preserving pruned orchestration_runs metadata).
func RebuildGroupRollups(
	ctx context.Context,
	pool *pgxpool.Pool,
	opts RebuildOptions,
) (RebuildSummary, error) {
	if pool == nil {
		return RebuildSummary{}, errors.New("kpi rebuild: pool is nil")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	batchSize := normalizeRebuildBatchSize(opts.BatchSize)
	normRepo := strings.TrimSpace(authapi.NormalizeRepository(opts.Repository))
	started := time.Now()
	summary := RebuildSummary{DryRun: opts.DryRun}

	if !opts.DryRun {
		releaseLock, locked, err := acquireRebuildAdvisoryLock(ctx, pool)
		if err != nil {
			return summary, err
		}
		if !locked {
			summary.SkippedLocked = true
			summary.DurationMs = time.Since(started).Milliseconds()
			return summary, nil
		}
		defer releaseLock()
	}

	var cur *rebuildCursor
	for {
		if err := ctx.Err(); err != nil {
			summary.DurationMs = time.Since(started).Milliseconds()
			return summary, err
		}
		if opts.MaxBatches > 0 && summary.BatchesRun >= opts.MaxBatches {
			break
		}

		batch, err := fetchRebuildBatch(ctx, pool, opts, normRepo, cur, batchSize)
		if err != nil {
			summary.DurationMs = time.Since(started).Milliseconds()
			return summary, err
		}
		if len(batch) == 0 {
			break
		}

		summary.BatchesRun++
		cur, err = processRebuildBatch(ctx, pool, logger, opts.DryRun, batch, &summary)
		if err != nil {
			summary.DurationMs = time.Since(started).Milliseconds()
			return summary, err
		}
		if len(batch) < batchSize {
			break
		}
		if err := sleepWithContext(ctx, opts.Sleep); err != nil {
			summary.DurationMs = time.Since(started).Milliseconds()
			return summary, err
		}
	}

	summary.DurationMs = time.Since(started).Milliseconds()
	return summary, nil
}

func normalizeRebuildBatchSize(batchSize int) int {
	if batchSize <= 0 {
		return defaultRebuildBatchSize
	}
	if batchSize > maxRebuildBatchSize {
		return maxRebuildBatchSize
	}
	return batchSize
}

func acquireRebuildAdvisoryLock(ctx context.Context, pool *pgxpool.Pool) (func(), bool, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("kpi rebuild: acquire lock connection: %w", err)
	}
	var locked bool
	if err := conn.QueryRow(ctx,
		`SELECT pg_try_advisory_lock(hashtextextended($1, 0))`,
		rebuildAdvisoryLockKey,
	).Scan(&locked); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("kpi rebuild: acquire advisory lock: %w", err)
	}
	if !locked {
		conn.Release()
		return nil, false, nil
	}
	release := func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		if _, err := conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, rebuildAdvisoryLockKey); err != nil {
			// Never return a still-locked session connection back to pgxpool.
			if rawConn := conn.Hijack(); rawConn != nil {
				_ = rawConn.Close(unlockCtx)
			}
			return
		}
		conn.Release()
	}
	return release, true, nil
}

func fetchRebuildBatch(
	ctx context.Context,
	pool *pgxpool.Pool,
	opts RebuildOptions,
	normRepo string,
	cur *rebuildCursor,
	batchSize int,
) ([]rebuildCursor, error) {
	b := &sqlFilterBuilder{}
	var where strings.Builder
	where.WriteString("1=1")

	if opts.Since != nil {
		ph := b.add(opts.Since.UTC())
		fmt.Fprintf(&where, " AND g.created_at >= %s", ph)
	}
	if opts.Until != nil {
		ph := b.add(opts.Until.UTC())
		fmt.Fprintf(&where, " AND g.created_at < %s", ph)
	}
	if normRepo != "" {
		ph := b.add(normRepo)
		if strings.Contains(normRepo, "/") {
			fmt.Fprintf(&where, " AND lower(g.repository) = lower(%s)", ph)
		} else {
			fmt.Fprintf(&where, " AND (lower(g.repository) = lower(%s) OR lower(split_part(g.repository, '/', 2)) = lower(%s))", ph, ph)
		}
	}
	if opts.StaleOnly {
		where.WriteString(" AND " + staleGroupRollupsPredicate)
	}
	if cur != nil {
		tsPH := b.add(cur.createdAt)
		idPH := b.add(cur.id)
		fmt.Fprintf(&where, " AND (g.created_at < %s OR (g.created_at = %s AND g.id < %s))", tsPH, tsPH, idPH)
	}

	limitPH := b.add(batchSize)
	rows, err := pool.Query(ctx, `
		SELECT g.id, g.created_at
		  FROM report_groups g
		 WHERE `+where.String()+`
		 ORDER BY g.created_at DESC, g.id DESC
		 LIMIT `+limitPH,
		b.args...,
	)
	if err != nil {
		return nil, fmt.Errorf("kpi rebuild: list groups: %w", err)
	}
	defer rows.Close()

	var batch []rebuildCursor
	for rows.Next() {
		var item rebuildCursor
		if err := rows.Scan(&item.id, &item.createdAt); err != nil {
			return nil, fmt.Errorf("kpi rebuild: scan group: %w", err)
		}
		batch = append(batch, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("kpi rebuild: iterate groups: %w", err)
	}
	return batch, nil
}

func processRebuildBatch(
	ctx context.Context,
	pool *pgxpool.Pool,
	logger *slog.Logger,
	dryRun bool,
	batch []rebuildCursor,
	summary *RebuildSummary,
) (*rebuildCursor, error) {
	var cur *rebuildCursor
	for i := range batch {
		if err := ctx.Err(); err != nil {
			return cur, err
		}
		item := batch[i]
		summary.GroupsScanned++
		summary.LastGroupID = item.id.String()
		cur = &item

		if dryRun {
			continue
		}
		if err := RefreshGroupRollups(ctx, pool, item.id); err != nil {
			if ctx.Err() != nil {
				return cur, ctx.Err()
			}
			summary.GroupsFailed++
			logger.Warn("kpi rebuild: refresh group failed",
				slog.String("group_id", item.id.String()),
				slog.String("error", err.Error()))
			continue
		}
		summary.GroupsRebuilt++
	}
	return cur, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
