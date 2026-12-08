package kpi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// QueryTestState computes GET /api/v1/tests/{id}/state from tests,
// kpi_test_commit_outcomes, kpi_daily_test_executions, and verdicts (without error_context).
func (s *Store) QueryTestState(ctx context.Context, testID uuid.UUID, f FilterParams) (TestStateResponse, error) {
	if s == nil || s.Pool == nil {
		return TestStateResponse{}, errors.New("kpi store pool is nil")
	}
	// One snapshot so total_commits, flaky_commit_count_14d and total_runs agree
	// even if a rollup refresh commits between the reads.
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return TestStateResponse{}, fmt.Errorf("begin test state tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var resp TestStateResponse
	var firstSeenAt, lastSeenAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT t.id::text, t.test_key, t.zephyr_key, t.file, t.full_title, t.repository,
		       COALESCE(a.app, NULLIF(split_part(t.repository, '/', 2), ''), t.repository) AS app,
		       t.framework, t.first_seen_at, t.last_seen_at
		  FROM tests t
		  LEFT JOIN LATERAL (
		      SELECT ap.app
		      FROM apps ap
		      WHERE lower(ap.repository) = lower(t.repository)
		      ORDER BY (ap.repository = t.repository) DESC
		      LIMIT 1
		  ) a ON true
		 WHERE t.id = $1
	`, testID).Scan(
		&resp.TestID, &resp.TestKey, &resp.ZephyrKey, &resp.File, &resp.FullTitle,
		&resp.Repository, &resp.App, &resp.Framework, &firstSeenAt, &lastSeenAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return TestStateResponse{}, ErrNotFound
	}
	if err != nil {
		return TestStateResponse{}, fmt.Errorf("load test %s: %w", testID, err)
	}

	curFromState, curToState, _, _ := WindowBounds(s.now(), flakyStateWindowDays(f.WindowDays))
	winFrom := curFromState
	if !f.CurFromDate.IsZero() {
		winFrom = f.CurFromDate
	}
	fixedLookbackFrom := curToState.AddDate(0, 0, -90)
	if !f.CurFromDate.IsZero() && f.CurFromDate.Before(fixedLookbackFrom) {
		fixedLookbackFrom = f.CurFromDate
	}

	bc := &sqlFilterBuilder{}
	cTestPH := bc.add(testID)
	cFilters := appendCommitFilters(bc, "c", f)

	var (
		totalCommits       int
		minCommitFirstSeen *time.Time
		maxCommitLastSeen  *time.Time
	)
	err = tx.QueryRow(ctx, `
		SELECT
			COUNT(DISTINCT c.commit_sha)::integer,
			MIN(c.first_seen_at),
			MAX(c.last_seen_at)
		  FROM kpi_test_commit_outcomes c
		 WHERE c.test_id = `+cTestPH+cFilters,
		bc.args...,
	).Scan(&totalCommits, &minCommitFirstSeen, &maxCommitLastSeen)
	if err != nil {
		return TestStateResponse{}, fmt.Errorf("query test commit outcomes %s: %w", testID, err)
	}

	flakyCommits14d, flakyCommitsWin, historicalFlakyCommits, runsAfterLastFlaky, err := queryTestFlakyHistoryQ(
		ctx, tx, testID, f, fixedLookbackFrom, curFromState, winFrom, curToState,
	)
	if err != nil {
		return TestStateResponse{}, fmt.Errorf("query test flaky commits %s: %w", testID, err)
	}

	be := &sqlFilterBuilder{}
	eTestPH := be.add(testID)
	eFilters := be.appendSignatureExecFilters("e", f)

	var totalRuns int
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(e.run_count), 0)::integer
		  FROM kpi_daily_test_executions e
		 WHERE e.test_id = `+eTestPH+eFilters,
		be.args...,
	).Scan(&totalRuns)
	if err != nil {
		return TestStateResponse{}, fmt.Errorf("query test executions %s: %w", testID, err)
	}

	latestLabel, err := loadLatestTestVerdictLabel(ctx, tx, testID, f)
	if err != nil {
		return TestStateResponse{}, err
	}

	if minCommitFirstSeen != nil && minCommitFirstSeen.Before(firstSeenAt) {
		firstSeenAt = *minCommitFirstSeen
	}
	if maxCommitLastSeen != nil && maxCommitLastSeen.After(lastSeenAt) {
		lastSeenAt = *maxCommitLastSeen
	}

	state, isFlaky := classifyTestStateWithWindowHistory(
		flakyCommits14d, flakyCommitsWin, totalCommits, historicalFlakyCommits, runsAfterLastFlaky, firstSeenAt, curFromState,
	)

	resp.State = state
	resp.IsFlaky = isFlaky
	resp.FlakyCommitCount14d = flakyCommits14d
	resp.TotalCommits = totalCommits
	resp.TotalRuns = totalRuns
	resp.FirstSeenAt = firstSeenAt
	resp.LastSeenAt = lastSeenAt
	resp.LatestVerdictLabel = latestLabel
	return resp, nil
}

func loadLatestTestVerdictLabel(ctx context.Context, tx pgx.Tx, testID uuid.UUID, f FilterParams) (*string, error) {
	b := &sqlFilterBuilder{}
	testPH := b.add(testID)
	var where strings.Builder
	fmt.Fprintf(&where, "v.test_id = %s AND v.superseded_at IS NULL", testPH)
	where.WriteString(appendVerdictScopeFilters(b, f))

	// error_context is deliberately omitted from SELECT so it can never leak.
	var label string
	err := tx.QueryRow(ctx, `
		SELECT v.label
		  FROM verdicts v
		 WHERE `+where.String()+`
		 ORDER BY v.created_at DESC, v.id DESC
		 LIMIT 1
	`, b.args...).Scan(&label)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load latest test verdict label %s: %w", testID, err)
	}
	return &label, nil
}

func queryTestFlakyHistoryQ(
	ctx context.Context,
	q dbQuerier,
	testID uuid.UUID,
	f FilterParams,
	fixedLookbackFrom, curFromState, winFrom, curToState time.Time,
) (flakyCommits14d, flakyCommitsWin, historicalFlakyCommits, runsAfterLastFlaky int, err error) {
	bf := &sqlFilterBuilder{}
	fTestPH := bf.add(testID)
	fLookbackPH := bf.add(fixedLookbackFrom)
	fToPH := bf.add(curToState)
	fT14PH := bf.add(curFromState)
	fWinPH := bf.add(winFrom)
	fFilters := appendCommitFilters(bf, "c", f)

	err = q.QueryRow(ctx, `
		WITH commit_window AS (
			SELECT
				c.repository,
				c.commit_sha,
				c.project,
				c.platform,
				MAX(c.metric_date) AS max_metric_date,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed,
				(SUM(c.pass_count) FILTER (WHERE c.metric_date >= `+fT14PH+`) > 0
				 AND SUM(c.fail_count) FILTER (WHERE c.metric_date >= `+fT14PH+`) > 0) AS is_mixed_14d,
				(SUM(c.pass_count) FILTER (WHERE c.metric_date >= `+fWinPH+`) > 0
				 AND SUM(c.fail_count) FILTER (WHERE c.metric_date >= `+fWinPH+`) > 0) AS is_mixed_win
			  FROM kpi_test_commit_outcomes c
			 WHERE c.test_id = `+fTestPH+`
			   AND c.metric_date >= `+fLookbackPH+`
			   AND c.metric_date <= `+fToPH+fFilters+`
			 GROUP BY c.repository, c.commit_sha, c.project, c.platform
		),
		per_slice AS (
			SELECT
				project,
				platform,
				COUNT(*) FILTER (WHERE is_mixed_14d)::integer AS flaky_commits_14d,
				COUNT(*) FILTER (WHERE is_mixed_win)::integer AS flaky_commits_win,
				COUNT(*) FILTER (WHERE is_mixed)::integer AS historical_flaky_commits,
				MAX(max_metric_date) FILTER (WHERE is_mixed) AS last_flaky_date
			  FROM commit_window
			 GROUP BY project, platform
		),
		-- Runs after the last flaky day count only within the same project/platform
		-- slice, matching the flaky index's Fixed rule.
		slice_runs_after AS (
			SELECT
				ps.project,
				ps.platform,
				COALESCE(SUM(c.run_count), 0)::integer AS runs_after
			  FROM per_slice ps
			  JOIN kpi_test_commit_outcomes c
			    ON c.test_id = `+fTestPH+`
			   AND c.project = ps.project
			   AND c.platform = ps.platform
			   AND c.metric_date > ps.last_flaky_date
			   AND c.metric_date <= `+fToPH+fFilters+`
			 WHERE ps.historical_flaky_commits > 0
			   AND ps.flaky_commits_14d = 0
			   AND ps.flaky_commits_win < 2
			 GROUP BY ps.project, ps.platform
		)
		SELECT
			COALESCE(MAX(flaky_commits_14d), 0)::integer,
			COALESCE(MAX(flaky_commits_win), 0)::integer,
			COALESCE(MAX(historical_flaky_commits), 0)::integer,
			COALESCE((SELECT MAX(runs_after) FROM slice_runs_after), 0)::integer
		  FROM per_slice
	`, bf.args...).Scan(&flakyCommits14d, &flakyCommitsWin, &historicalFlakyCommits, &runsAfterLastFlaky)
	return flakyCommits14d, flakyCommitsWin, historicalFlakyCommits, runsAfterLastFlaky, err
}

func classifyTestState(flakyCommits14d, totalCommits int, firstSeenAt, curFrom14d time.Time) (string, bool) {
	if flakyCommits14d >= 2 {
		return TestStateFlaky, true
	}
	if !firstSeenAt.UTC().Before(curFrom14d) || totalCommits <= 1 {
		return TestStateNew, false
	}
	return TestStateKnown, false
}

func classifyTestStateWithHistory(
	flakyCommits14d, totalCommits, historicalFlakyCommits, runsAfterLastFlaky int,
	firstSeenAt, curFrom14d time.Time,
) (string, bool) {
	return classifyTestStateWithWindowHistory(
		flakyCommits14d, flakyCommits14d, totalCommits, historicalFlakyCommits, runsAfterLastFlaky,
		firstSeenAt, curFrom14d,
	)
}

func classifyTestStateWithWindowHistory(
	flakyCommits14d, flakyCommitsWin, totalCommits, historicalFlakyCommits, runsAfterLastFlaky int,
	firstSeenAt, curFrom14d time.Time,
) (string, bool) {
	if flakyCommits14d >= 2 {
		return TestStateFlaky, true
	}
	if flakyCommits14d == 0 && flakyCommitsWin < 2 && historicalFlakyCommits > 0 && runsAfterLastFlaky >= 5 {
		return TestStateFixed, false
	}
	return classifyTestState(flakyCommits14d, totalCommits, firstSeenAt, curFrom14d)
}
