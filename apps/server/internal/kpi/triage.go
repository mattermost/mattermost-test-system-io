package kpi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

type dailyTriageAgg struct {
	totalRuns              int
	completedRuns          int
	incompleteRuns         int
	inProgressRuns         int
	failedRunsCount        int
	triagedRunsCount       int
	failedTestOccurrences  int
	triagedTestOccurrences int
	verdictsTotal          int
	verdictsReused         int
}

type timedOutSplit struct {
	total      int
	completed  int
	incomplete int
	inProgress int
}

func (s *Store) queryTriageSummary(ctx context.Context, f FilterParams) (*TriageSummary, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin triage summary tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	agg, whereStr, whereArgs, err := queryDailyTriageAgg(ctx, tx, f)
	if err != nil {
		return nil, err
	}
	toSplit, timedOutByRepo, err := queryTimedOutSplit(ctx, tx, f)
	if err != nil {
		return nil, err
	}
	labelCounts, err := queryVerdictLabelMix(ctx, tx, whereStr, whereArgs)
	if err != nil {
		return nil, err
	}

	summary := buildTriageSummary(agg, toSplit, labelCounts)
	summary.RunCompletion.TimedOutByRepo = timedOutByRepo

	switch f.Stage {
	case "pr":
		cp := summary.RunCompletion
		summary.PRRunCompletion = &cp
	case "":
		prFilter := f
		prFilter.Stage = "pr"
		prAgg, _, _, err := queryDailyTriageAgg(ctx, tx, prFilter)
		if err != nil {
			return nil, err
		}
		prSplit, _, err := queryTimedOutSplit(ctx, tx, prFilter)
		if err != nil {
			return nil, err
		}
		prRC := computeRunCompletion(prAgg, prSplit)
		summary.PRRunCompletion = &prRC
	}
	return &summary, nil
}

func queryDailyTriageAgg(ctx context.Context, tx pgx.Tx, f FilterParams) (dailyTriageAgg, string, []any, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)

	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	var agg dailyTriageAgg
	err := tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(m.total_runs), 0)::integer,
			COALESCE(SUM(m.completed_runs), 0)::integer,
			COALESCE(SUM(m.incomplete_runs), 0)::integer,
			COALESCE(SUM(m.in_progress_runs), 0)::integer,
			COALESCE(SUM(m.failed_runs_count), 0)::integer,
			COALESCE(SUM(m.triaged_runs_count), 0)::integer,
			COALESCE(SUM(m.failed_test_occurrences), 0)::integer,
			COALESCE(SUM(m.triaged_test_occurrences), 0)::integer,
			COALESCE(SUM(m.verdicts_total), 0)::integer,
			COALESCE(SUM(m.verdicts_reused), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String(),
		b.args...,
	).Scan(
		&agg.totalRuns, &agg.completedRuns, &agg.incompleteRuns, &agg.inProgressRuns,
		&agg.failedRunsCount, &agg.triagedRunsCount,
		&agg.failedTestOccurrences, &agg.triagedTestOccurrences,
		&agg.verdictsTotal, &agg.verdictsReused,
	)
	if err != nil {
		return dailyTriageAgg{}, "", nil, fmt.Errorf("query triage summary: %w", err)
	}
	return agg, where.String(), b.args, nil
}

func queryTimedOutSplit(ctx context.Context, tx pgx.Tx, f FilterParams) (timedOutSplit, map[string]int, error) {
	// Query kpi_group_rollups only for the explicit orch_status='timed_out' split
	// so timed-out runs are neither double-counted nor dropped from completion_rate.
	bt := &sqlFilterBuilder{}
	tFromPH := bt.add(f.CurFromDate)
	tToPH := bt.add(f.CurToDate)
	var tWhere strings.Builder
	fmt.Fprintf(&tWhere, "gr.orch_status = 'timed_out' AND gr.metric_date >= %s AND gr.metric_date <= %s", tFromPH, tToPH)
	tWhere.WriteString(bt.appendCommonFilters("gr", f, true))
	tWhere.WriteString(appendPlatformScope(bt, "gr", f.Platform))

	var toSplit timedOutSplit
	timedOutByRepo := map[string]int{}
	toRows, err := tx.Query(ctx, `
		SELECT
			gr.repository,
			COUNT(*)::integer,
			COUNT(*) FILTER (WHERE gr.is_completed)::integer,
			COUNT(*) FILTER (WHERE gr.group_status = 'incomplete')::integer,
			COUNT(*) FILTER (WHERE gr.group_status = 'in_progress')::integer
		  FROM kpi_group_rollups gr
		 WHERE `+tWhere.String()+`
		 GROUP BY gr.repository
	`, bt.args...)
	if err != nil {
		return timedOutSplit{}, nil, fmt.Errorf("query timed out runs split: %w", err)
	}
	defer toRows.Close()

	for toRows.Next() {
		var (
			repo                      string
			tot, comp, incomp, inProg int
		)
		if err := toRows.Scan(&repo, &tot, &comp, &incomp, &inProg); err != nil {
			return timedOutSplit{}, nil, fmt.Errorf("scan timed out runs split: %w", err)
		}
		toSplit.total += tot
		toSplit.completed += comp
		toSplit.incomplete += incomp
		toSplit.inProgress += inProg
		if repo != "" && tot > 0 {
			timedOutByRepo[repo] += tot
		}
	}
	if err := toRows.Err(); err != nil {
		return timedOutSplit{}, nil, fmt.Errorf("iterate timed out runs split: %w", err)
	}
	return toSplit, timedOutByRepo, nil
}

func queryVerdictLabelMix(ctx context.Context, tx pgx.Tx, where string, args []any) (map[string]int, error) {
	rows, err := tx.Query(ctx, `
		SELECT e.key, COALESCE(SUM(e.value::bigint), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 CROSS JOIN LATERAL jsonb_each_text(m.verdict_label_counts) AS e(key, value)
		 WHERE `+where+`
		 GROUP BY e.key
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query verdict label mix: %w", err)
	}
	defer rows.Close()

	counts := map[string]int{}
	for rows.Next() {
		var label string
		var cnt int
		if err := rows.Scan(&label, &cnt); err != nil {
			return nil, fmt.Errorf("scan verdict label mix: %w", err)
		}
		if cnt > 0 {
			counts[label] += cnt
		}
	}
	return counts, rows.Err()
}

func computeRunCompletion(agg dailyTriageAgg, toSplit timedOutSplit) RunCompletionSummary {
	completed := max(0, agg.completedRuns-toSplit.completed)
	incomplete := max(0, agg.incompleteRuns-toSplit.incomplete)
	inProgress := max(0, agg.inProgressRuns-toSplit.inProgress)
	denom := agg.totalRuns - inProgress
	return RunCompletionSummary{
		TotalRuns:      agg.totalRuns,
		CompletedRuns:  completed,
		IncompleteRuns: incomplete,
		InProgressRuns: inProgress,
		TimedOutRuns:   toSplit.total,
		CompletionRate: pctPtr(completed, denom),
	}
}

func buildTriageSummary(agg dailyTriageAgg, toSplit timedOutSplit, rawLabels map[string]int) TriageSummary {
	totalLabels := 0
	for _, cnt := range rawLabels {
		if cnt > 0 {
			totalLabels += cnt
		}
	}
	labelMix := make([]TriageLabelMix, 0, len(rawLabels))
	for label, cnt := range rawLabels {
		if cnt <= 0 || totalLabels <= 0 {
			continue
		}
		labelMix = append(labelMix, TriageLabelMix{
			Label: label,
			Count: cnt,
			Share: float64(cnt) * 100.0 / float64(totalLabels),
		})
	}
	sort.Slice(labelMix, func(i, j int) bool {
		if labelMix[i].Count != labelMix[j].Count {
			return labelMix[i].Count > labelMix[j].Count
		}
		return labelMix[i].Label < labelMix[j].Label
	})

	return TriageSummary{
		RunCoverageRate:        pctPtr(agg.triagedRunsCount, agg.failedRunsCount),
		TestCoverageRate:       pctPtr(agg.triagedTestOccurrences, agg.failedTestOccurrences),
		FailedRunsCount:        agg.failedRunsCount,
		TriagedRunsCount:       agg.triagedRunsCount,
		FailedTestOccurrences:  agg.failedTestOccurrences,
		TriagedTestOccurrences: agg.triagedTestOccurrences,
		VerdictReuseRate:       pctPtr(agg.verdictsReused, agg.verdictsTotal),
		VerdictsTotal:          agg.verdictsTotal,
		VerdictsReused:         agg.verdictsReused,
		LabelMix:               labelMix,
		RunCompletion:          computeRunCompletion(agg, toSplit),
	}
}

func (s *Store) queryWeeklyTriageCoverage(ctx context.Context, f FilterParams, weeks []time.Time) (map[string]*float64, error) {
	out := make(map[string]*float64, len(weeks))
	if len(weeks) == 0 {
		return out, nil
	}

	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)

	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	rows, err := s.Pool.Query(ctx, `
		SELECT
			date_trunc('week', m.metric_date::timestamp)::date AS week_start,
			COALESCE(SUM(m.failed_runs_count), 0)::integer,
			COALESCE(SUM(m.triaged_runs_count), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String()+`
		 GROUP BY week_start
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("query weekly triage coverage: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var ws time.Time
		var failedRuns, triagedRuns int
		if err := rows.Scan(&ws, &failedRuns, &triagedRuns); err != nil {
			return nil, fmt.Errorf("scan weekly triage coverage: %w", err)
		}
		out[ws.UTC().Format("2006-01-02")] = pctPtr(triagedRuns, failedRuns)
	}
	return out, rows.Err()
}

// TriageReasonCount aggregates how many verdicts used a given rule/source reason.
type TriageReasonCount struct {
	Reason string
	Count  int
}

// PRTriageVerdictRow represents one non-superseded AI triage verdict on a PR E2E run.
// verdicts.error_context is deliberately excluded and never queried.
type PRTriageVerdictRow struct {
	ID                 string
	ReportGroupID      string
	HasWorkflowSummary bool
	Repository         string
	PRNumber           int
	Lane               string
	CommitSHA          string
	RunURL             string
	TestTitle          string
	SignatureID        string
	ErrorClass         string
	ErrorMessage       string
	Label              string
	Outcome            string
	DecidedBy          string
	Rule               string
	Confidence         *float64
	Model              string
	Summary            string
	TriageURL          string
	Reused             bool
	CreatedAt          time.Time
}

// PRTriageVerdictsResponse holds SSR counts, unblock/block reasons, and recent verdict rows for PR runs.
type PRTriageVerdictsResponse struct {
	UnblockedPRCount      int
	UnblockedVerdictCount int
	BlockedPRCount        int
	BlockedVerdictCount   int
	OtherVerdictCount     int
	TotalTriagedPRCount   int
	TotalVerdicts         int
	ReusedCount           int
	UnblockReasons        []TriageReasonCount
	BlockReasons          []TriageReasonCount
	Verdicts              []PRTriageVerdictRow
	Pagination            Pagination
}

// TriageGroupDetail holds one report group's metadata, optional stored Markdown workflow summary,
// and all active verdicts attached to that group. verdicts.error_context is never queried.
type TriageGroupDetail struct {
	ReportGroupID string
	Repository    string
	Branch        string
	CommitSHA     string
	Lane          string
	Framework     string
	Stage         string
	Status        string
	GHRunID       string
	GHRunAttempt  string
	PRNumber      *int
	RunURL        string
	TriageURL     string
	TriageSummary string
	CreatedAt     time.Time
	Verdicts      []PRTriageVerdictRow
}

const (
	triageOutcomeUnblocked = "unblocked"
	triageOutcomeBlocked   = "blocked"
)

var (
	triageBlockedLabels   = []string{"kept_red", triageOutcomeBlocked, "caused by PR", "app bug", "broken on branch", "machine failure"}
	triageBlockedRules    = []string{"adjudicator_blame", "adjudicator_veto", "reproducible_regression", "OWNED_BY_PR"}
	triageUnblockedLabels = []string{"cleared", triageOutcomeUnblocked, "flaky", "broken on main", "fixed on main", "test bug", "server compat"}

	triageBlockedSQL   = "(v.label IN (" + sqlQuoteList(triageBlockedLabels) + ") OR COALESCE(v.rule, '') IN (" + sqlQuoteList(triageBlockedRules) + "))"
	triageUnblockedSQL = "(NOT " + triageBlockedSQL + " AND v.label IN (" + sqlQuoteList(triageUnblockedLabels) + "))"
)

func sqlQuoteList(vals []string) string {
	quoted := make([]string, len(vals))
	for i, v := range vals {
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

func classifyTriageOutcome(label, rule string) string {
	if slices.Contains(triageBlockedLabels, label) || slices.Contains(triageBlockedRules, rule) {
		return triageOutcomeBlocked
	}
	if slices.Contains(triageUnblockedLabels, label) {
		return triageOutcomeUnblocked
	}
	return label
}

// QueryPRTriageVerdicts loads AI-triage verdict counts, unblock/block reasons, and optional rows
// for PR report groups matching f. Note: intentionally includes all PR lanes (not restricted to
// kpi_e2e_lanes) so upgrade/non-default PR runs with triage verdicts are always visible.
func (s *Store) QueryPRTriageVerdicts(
	ctx context.Context,
	f FilterParams,
	outcomeFilter string,
	limit int,
) (PRTriageVerdictsResponse, error) {
	return s.QueryPRTriageVerdictsPage(ctx, f, outcomeFilter, 1, limit)
}

// QueryPRTriageVerdictsPage returns paginated AI-triage verdicts and aggregate counts for PR runs.
func (s *Store) QueryPRTriageVerdictsPage(
	ctx context.Context,
	f FilterParams,
	outcomeFilter string,
	page, limit int,
) (PRTriageVerdictsResponse, error) {
	if s == nil || s.Pool == nil {
		return PRTriageVerdictsResponse{}, errors.New("kpi store pool is nil")
	}
	if limit > 0 {
		if page < 1 || page > maxPage {
			return PRTriageVerdictsResponse{}, fmt.Errorf("%w: triage_page must be between 1 and %d", ErrValidation, maxPage)
		}
		if limit > maxLimit {
			return PRTriageVerdictsResponse{}, fmt.Errorf("%w: limit must not exceed %d", ErrValidation, maxLimit)
		}
		pagFilter := f
		pagFilter.Page = page
		pagFilter.Limit = limit
		if err := validatePaginationParams(pagFilter); err != nil {
			return PRTriageVerdictsResponse{}, err
		}
	} else {
		page = 1
	}
	return cachedQuery(ctx, s, filterCacheKey("pr-triage", f, fmt.Sprintf("%s:%d:%d", outcomeFilter, page, limit)), func(ctx context.Context) (PRTriageVerdictsResponse, error) {
		return s.queryPRTriageVerdictsUncached(ctx, f, outcomeFilter, page, limit)
	})
}

func (s *Store) queryPRTriageVerdictsUncached(
	ctx context.Context,
	f FilterParams,
	outcomeFilter string,
	page, limit int,
) (PRTriageVerdictsResponse, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return PRTriageVerdictsResponse{}, fmt.Errorf("begin pr triage tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)

	var where strings.Builder
	fmt.Fprintf(&where,
		"v.superseded_at IS NULL AND gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.metric_date >= %s AND gr.metric_date <= %s",
		fromPH, toPH,
	)
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	var resp PRTriageVerdictsResponse
	err = tx.QueryRow(ctx, `
		WITH scoped AS (
			SELECT
				(gr.repository || '#' || gr.gh_pr_number) AS pr_key,
				`+triageBlockedSQL+` AS is_blocked,
				`+triageUnblockedSQL+` AS is_unblocked,
				v.reused_from_id IS NOT NULL AS is_reused
			  FROM verdicts v
			  JOIN report_groups rg ON rg.id = v.report_group_id
			  JOIN kpi_group_rollups gr ON gr.report_group_id = rg.id
			 WHERE `+where.String()+`
		),
		per_pr AS (
			SELECT
				pr_key,
				BOOL_OR(is_blocked) AS any_blocked,
				BOOL_OR(is_unblocked) AS any_unblocked
			  FROM scoped
			 GROUP BY pr_key
		),
		pr_counts AS (
			SELECT
				COUNT(*)::integer AS total_prs,
				COUNT(*) FILTER (WHERE any_unblocked AND NOT any_blocked)::integer AS unblocked_prs,
				COUNT(*) FILTER (WHERE any_blocked)::integer AS blocked_prs
			  FROM per_pr
		),
		verdict_counts AS (
			SELECT
				COUNT(*) FILTER (WHERE is_unblocked)::integer AS unblocked_verdicts,
				COUNT(*) FILTER (WHERE is_blocked)::integer AS blocked_verdicts,
				COUNT(*) FILTER (WHERE NOT is_unblocked AND NOT is_blocked)::integer AS other_verdicts,
				COUNT(*)::integer AS total_verdicts,
				COUNT(*) FILTER (WHERE is_reused)::integer AS reused_verdicts
			  FROM scoped
		)
		SELECT
			p.total_prs,
			p.unblocked_prs,
			p.blocked_prs,
			v.unblocked_verdicts,
			v.blocked_verdicts,
			v.other_verdicts,
			v.total_verdicts,
			v.reused_verdicts
		  FROM pr_counts p CROSS JOIN verdict_counts v
	`,
		b.args...,
	).Scan(
		&resp.TotalTriagedPRCount,
		&resp.UnblockedPRCount,
		&resp.BlockedPRCount,
		&resp.UnblockedVerdictCount,
		&resp.BlockedVerdictCount,
		&resp.OtherVerdictCount,
		&resp.TotalVerdicts,
		&resp.ReusedCount,
	)
	if err != nil {
		return PRTriageVerdictsResponse{}, fmt.Errorf("query pr triage summary: %w", err)
	}
	if resp.TotalVerdicts == 0 {
		resp.Verdicts = []PRTriageVerdictRow{}
		return resp, nil
	}

	reasonRows, err := tx.Query(ctx, `
		SELECT
			CASE
				WHEN `+triageBlockedSQL+` THEN 'blocked'
				WHEN `+triageUnblockedSQL+` THEN 'unblocked'
				ELSE ''
			END AS outcome,
			COALESCE(NULLIF(BTRIM(v.rule), ''), NULLIF(BTRIM(v.decided_by), ''), 'ai') AS reason,
			COUNT(*)::integer
		  FROM verdicts v
		  JOIN report_groups rg ON rg.id = v.report_group_id
		  JOIN kpi_group_rollups gr ON gr.report_group_id = rg.id
		 WHERE `+where.String()+`
		   AND (`+triageUnblockedSQL+` OR `+triageBlockedSQL+`)
		 GROUP BY outcome, reason
		 ORDER BY COUNT(*) DESC, reason ASC
	`, b.args...)
	if err != nil {
		return PRTriageVerdictsResponse{}, fmt.Errorf("query pr triage reasons: %w", err)
	}
	for reasonRows.Next() {
		var outcome, reason string
		var cnt int
		if err := reasonRows.Scan(&outcome, &reason, &cnt); err != nil {
			reasonRows.Close()
			return PRTriageVerdictsResponse{}, fmt.Errorf("scan pr triage reason: %w", err)
		}
		switch outcome {
		case triageOutcomeUnblocked:
			resp.UnblockReasons = append(resp.UnblockReasons, TriageReasonCount{Reason: reason, Count: cnt})
		case triageOutcomeBlocked:
			resp.BlockReasons = append(resp.BlockReasons, TriageReasonCount{Reason: reason, Count: cnt})
		}
	}
	if err := reasonRows.Err(); err != nil {
		reasonRows.Close()
		return PRTriageVerdictsResponse{}, fmt.Errorf("iterate pr triage reasons: %w", err)
	}
	reasonRows.Close()

	resp.Verdicts = []PRTriageVerdictRow{}
	if limit <= 0 {
		return resp, nil
	}

	filteredTotal := resp.TotalVerdicts
	switch outcomeFilter {
	case triageOutcomeUnblocked:
		filteredTotal = resp.UnblockedVerdictCount
		where.WriteString(" AND " + triageUnblockedSQL)
	case triageOutcomeBlocked:
		filteredTotal = resp.BlockedVerdictCount
		where.WriteString(" AND " + triageBlockedSQL)
	}
	totalPages := 0
	if filteredTotal > 0 {
		totalPages = (filteredTotal + limit - 1) / limit
	}
	resp.Pagination = Pagination{
		Page:       page,
		Limit:      limit,
		Total:      filteredTotal,
		TotalPages: totalPages,
	}
	offset := (page - 1) * limit
	if offset >= filteredTotal {
		return resp, nil
	}
	limitPH := b.add(limit)
	offsetPH := b.add(offset)

	rows, err := tx.Query(ctx, `
		SELECT
			v.id::text,
			v.report_group_id::text,
			(COALESCE(rg.triage_summary, '') <> '') AS has_summary,
			gr.repository,
			gr.gh_pr_number,
			gr.lane,
			gr.commit_sha,
			COALESCE(rg.branch, ''),
			COALESCE(rg.run_group, ''),
			COALESCE(rg.gh_run_id, ''),
			COALESCE(rg.gh_run_attempt, ''),
			COALESCE(t.full_title, ''),
			COALESCE(COALESCE(fs.merged_into_id, fs.id)::text, ''),
			COALESCE(fs.error_class, ''),
			COALESCE(fs.normalized_message, ''),
			v.label,
			COALESCE(v.decided_by, ''),
			COALESCE(v.rule, ''),
			v.confidence::double precision,
			COALESCE(v.model, ''),
			COALESCE(v.summary, ''),
			COALESCE(v.triage_url, ''),
			(v.reused_from_id IS NOT NULL),
			v.created_at
		  FROM verdicts v
		  JOIN report_groups rg ON rg.id = v.report_group_id
		  JOIN kpi_group_rollups gr ON gr.report_group_id = rg.id
		  LEFT JOIN tests t ON t.id = v.test_id
		  LEFT JOIN failure_signatures fs ON fs.id = v.signature_id
		 WHERE `+where.String()+`
		 ORDER BY v.created_at DESC, v.id DESC
		 LIMIT `+limitPH+` OFFSET `+offsetPH,
		b.args...,
	)
	if err != nil {
		return PRTriageVerdictsResponse{}, fmt.Errorf("query pr triage verdicts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		r, err := scanPRTriageVerdictRow(rows)
		if err != nil {
			return PRTriageVerdictsResponse{}, err
		}
		resp.Verdicts = append(resp.Verdicts, r)
	}
	if err := rows.Err(); err != nil {
		return PRTriageVerdictsResponse{}, fmt.Errorf("iterate pr triage verdicts: %w", err)
	}
	return resp, nil
}

// QueryTriageSummaryByGroup loads report group metadata, stored workflow Markdown summary, and active verdicts.
func (s *Store) QueryTriageSummaryByGroup(ctx context.Context, groupID uuid.UUID) (TriageGroupDetail, error) {
	if s == nil || s.Pool == nil {
		return TriageGroupDetail{}, errors.New("kpi store pool is nil")
	}
	raw, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
		return s.queryTriageSummaryByGroupUncached(ctx, groupID)
	})
	if err != nil {
		return TriageGroupDetail{}, err
	}
	return raw.(TriageGroupDetail), nil
}

func (s *Store) queryTriageSummaryByGroupUncached(ctx context.Context, groupID uuid.UUID) (TriageGroupDetail, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return TriageGroupDetail{}, fmt.Errorf("begin group triage detail tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var d TriageGroupDetail
	var branch, runGroup string
	err = tx.QueryRow(ctx, `
		SELECT
			rg.id::text,
			COALESCE(rg.repository, ''),
			COALESCE(rg.branch, ''),
			COALESCE(rg.commit_sha, ''),
			COALESCE(rg.name, ''),
			COALESCE(rg.run_group, ''),
			COALESCE(rg.framework, ''),
			COALESCE(rg.stage, ''),
			COALESCE(rg.status, ''),
			COALESCE(rg.gh_run_id, ''),
			COALESCE(rg.gh_run_attempt, ''),
			rg.gh_pr_number,
			COALESCE(rg.triage_summary, ''),
			rg.created_at
		  FROM report_groups rg
		 WHERE rg.id = $1
	`, groupID).Scan(
		&d.ReportGroupID, &d.Repository, &branch, &d.CommitSHA, &d.Lane, &runGroup,
		&d.Framework, &d.Stage, &d.Status, &d.GHRunID, &d.GHRunAttempt,
		&d.PRNumber, &d.TriageSummary, &d.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return TriageGroupDetail{}, ErrNotFound
	}
	if err != nil {
		return TriageGroupDetail{}, fmt.Errorf("query triage report group: %w", err)
	}
	d.Branch = stripBranchRefPrefix(branch)
	d.RunURL = buildRunURL(d.Repository, branch, d.CommitSHA, d.Lane, runGroup, d.GHRunID, d.GHRunAttempt)

	rows, err := tx.Query(ctx, `
		SELECT
			v.id::text,
			v.report_group_id::text,
			(COALESCE(rg.triage_summary, '') <> '') AS has_summary,
			COALESCE(rg.repository, ''),
			COALESCE(rg.gh_pr_number, 0),
			COALESCE(rg.name, ''),
			COALESCE(rg.commit_sha, ''),
			COALESCE(rg.branch, ''),
			COALESCE(rg.run_group, ''),
			COALESCE(rg.gh_run_id, ''),
			COALESCE(rg.gh_run_attempt, ''),
			COALESCE(t.full_title, ''),
			COALESCE(COALESCE(fs.merged_into_id, fs.id)::text, ''),
			COALESCE(fs.error_class, ''),
			COALESCE(fs.normalized_message, ''),
			v.label,
			COALESCE(v.decided_by, ''),
			COALESCE(v.rule, ''),
			v.confidence::double precision,
			COALESCE(v.model, ''),
			COALESCE(v.summary, ''),
			COALESCE(v.triage_url, ''),
			(v.reused_from_id IS NOT NULL),
			v.created_at
		  FROM verdicts v
		  JOIN report_groups rg ON rg.id = v.report_group_id
		  LEFT JOIN tests t ON t.id = v.test_id
		  LEFT JOIN failure_signatures fs ON fs.id = v.signature_id
		 WHERE v.report_group_id = $1
		   AND v.superseded_at IS NULL
		 ORDER BY v.created_at DESC, v.id DESC
	`, groupID)
	if err != nil {
		return TriageGroupDetail{}, fmt.Errorf("query group triage verdicts: %w", err)
	}
	defer rows.Close()

	d.Verdicts = []PRTriageVerdictRow{}
	for rows.Next() {
		r, err := scanPRTriageVerdictRow(rows)
		if err != nil {
			return TriageGroupDetail{}, err
		}
		if d.TriageURL == "" && r.TriageURL != "" {
			d.TriageURL = r.TriageURL
		}
		d.Verdicts = append(d.Verdicts, r)
	}
	if err := rows.Err(); err != nil {
		return TriageGroupDetail{}, fmt.Errorf("iterate group triage verdicts: %w", err)
	}
	return d, nil
}

func scanPRTriageVerdictRow(rows pgx.Rows) (PRTriageVerdictRow, error) {
	var r PRTriageVerdictRow
	var branch, runGroup, ghRunID, ghRunAttempt string
	if err := rows.Scan(
		&r.ID, &r.ReportGroupID, &r.HasWorkflowSummary,
		&r.Repository, &r.PRNumber, &r.Lane, &r.CommitSHA,
		&branch, &runGroup, &ghRunID, &ghRunAttempt,
		&r.TestTitle, &r.SignatureID, &r.ErrorClass, &r.ErrorMessage,
		&r.Label, &r.DecidedBy, &r.Rule, &r.Confidence, &r.Model,
		&r.Summary, &r.TriageURL, &r.Reused, &r.CreatedAt,
	); err != nil {
		return PRTriageVerdictRow{}, fmt.Errorf("scan pr triage verdict row: %w", err)
	}
	r.Summary = verdicts.RedactString(r.Summary)
	r.RunURL = buildRunURL(r.Repository, branch, r.CommitSHA, r.Lane, runGroup, ghRunID, ghRunAttempt)
	r.Outcome = classifyTriageOutcome(r.Label, r.Rule)
	return r, nil
}
