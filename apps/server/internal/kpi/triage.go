package kpi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

var reTriageSummaryAICost = regexp.MustCompile(`(?i)ai calls:\s*(\d+)\s*\(\$([0-9]+(?:\.[0-9]+)?)\)`)

// maxTriageAICostUSD bounds a parsed cost so rounding and sums stay finite and JSON-encodable.
const maxTriageAICostUSD = 1e9

// roundTriageCostUSD rounds to four decimals; ok is false for a negative, non-finite or
// implausibly large amount.
func roundTriageCostUSD(v float64) (float64, bool) {
	if math.IsNaN(v) || v < 0 || v > maxTriageAICostUSD {
		return 0, false
	}
	return math.Round(v*10000) / 10000, true
}

// parseTriageSummaryCost extracts AI call count and USD cost (rounded to four decimals) from
// triage workflow summaries such as "AI calls: 2 ($0.0143)". An invalid amount reports ok=false.
func parseTriageSummaryCost(summary string) (calls int, costUSD float64, ok bool) {
	m := reTriageSummaryAICost.FindStringSubmatch(summary)
	if len(m) != 3 {
		return 0, 0, false
	}
	c, err1 := strconv.Atoi(m[1])
	v, err2 := strconv.ParseFloat(m[2], 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	rounded, valid := roundTriageCostUSD(v)
	if !valid {
		return 0, 0, false
	}
	return c, rounded, true
}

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

func (s *Store) queryTriageSummaryQ(ctx context.Context, q dbQuerier, f FilterParams) (*TriageSummary, error) {
	agg, whereStr, whereArgs, err := queryDailyTriageAgg(ctx, q, f)
	if err != nil {
		return nil, err
	}
	toSplit, timedOutByRepo, err := queryTimedOutSplit(ctx, q, f)
	if err != nil {
		return nil, err
	}
	labelCounts, err := queryVerdictLabelMix(ctx, q, whereStr, whereArgs)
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
		prAgg, _, _, err := queryDailyTriageAgg(ctx, q, prFilter)
		if err != nil {
			return nil, err
		}
		prSplit, _, err := queryTimedOutSplit(ctx, q, prFilter)
		if err != nil {
			return nil, err
		}
		prRC := computeRunCompletion(prAgg, prSplit)
		summary.PRRunCompletion = &prRC
	}
	return &summary, nil
}

func queryDailyTriageAgg(ctx context.Context, q dbQuerier, f FilterParams) (dailyTriageAgg, string, []any, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)

	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	var agg dailyTriageAgg
	err := q.QueryRow(ctx, `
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

func queryTimedOutSplit(ctx context.Context, q dbQuerier, f FilterParams) (timedOutSplit, map[string]int, error) {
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
	toRows, err := q.Query(ctx, `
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

func queryVerdictLabelMix(ctx context.Context, q dbQuerier, where string, args []any) (map[string]int, error) {
	rows, err := q.Query(ctx, `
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

func (s *Store) queryWeeklyTriageCoverageQ(ctx context.Context, q dbQuerier, f FilterParams, weeks []time.Time) (map[string]*float64, error) {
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

	rows, err := q.Query(ctx, `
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
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// PRTriageVerdictRow represents one non-superseded AI triage verdict on a PR E2E run.
// verdicts.error_context is deliberately excluded and never queried.
type PRTriageVerdictRow struct {
	ID                 string   `json:"id"`
	ReportGroupID      string   `json:"report_group_id"`
	HasWorkflowSummary bool     `json:"has_workflow_summary"`
	AICostUSD          *float64 `json:"ai_cost_usd,omitempty"`
	aiCallsCount       int
	Repository         string    `json:"repository"`
	PRNumber           int       `json:"pr_number"`
	Lane               string    `json:"lane"`
	CommitSHA          string    `json:"commit_sha"`
	RunURL             string    `json:"run_url"`
	TestTitle          string    `json:"test_title"`
	SignatureID        string    `json:"signature_id"`
	ErrorClass         string    `json:"error_class"`
	ErrorMessage       string    `json:"error_message"`
	Label              string    `json:"label"`
	Outcome            string    `json:"outcome"`
	DecidedBy          string    `json:"decided_by"`
	Rule               string    `json:"rule"`
	Confidence         *float64  `json:"confidence"`
	Model              string    `json:"model"`
	Summary            string    `json:"summary"`
	TriageURL          string    `json:"triage_url"`
	Reused             bool      `json:"reused"`
	IsConflict         bool      `json:"is_conflict"`
	NeedsReview        bool      `json:"needs_review"`
	CreatedAt          time.Time `json:"created_at"`
	metricDate         time.Time
}

// TriageGroupDetail holds one report group's metadata, optional stored Markdown workflow summary,
// and all active verdicts attached to that group. verdicts.error_context is never queried.
type TriageGroupDetail struct {
	ReportGroupID string               `json:"report_group_id"`
	Repository    string               `json:"repository"`
	Branch        string               `json:"branch"`
	CommitSHA     string               `json:"commit_sha"`
	Lane          string               `json:"lane"`
	Framework     string               `json:"framework"`
	Stage         string               `json:"stage"`
	Status        string               `json:"status"`
	GHRunID       string               `json:"gh_run_id"`
	GHRunAttempt  string               `json:"gh_run_attempt"`
	PRNumber      *int                 `json:"pr_number"`
	RunURL        string               `json:"run_url"`
	TriageURL     string               `json:"triage_url"`
	TriageSummary string               `json:"triage_summary"`
	AICostUSD     *float64             `json:"ai_cost_usd,omitempty"`
	AICallsCount  int                  `json:"ai_calls_count,omitempty"`
	CreatedAt     time.Time            `json:"created_at"`
	RunCreatedAt  time.Time            `json:"run_created_at"`
	Verdicts      []PRTriageVerdictRow `json:"verdicts"`
	ComputedAt    time.Time            `json:"computed_at"`
}

// TriageFilterAll and sibling TriageFilter* constants define allowlisted triage verdict filters.
const (
	triageOutcomeUnblocked = "unblocked"
	triageOutcomeBlocked   = "blocked"

	TriageFilterAll         = "all"
	TriageFilterUnblocked   = "unblocked"
	TriageFilterBlocked     = "blocked"
	TriageFilterNeedsReview = "needs_review"
)

var (
	triageBlockedLabels   = []string{"kept_red", triageOutcomeBlocked, "product-bug", "caused by PR", "app bug", "broken on branch", "machine failure"}
	triageBlockedRules    = []string{"adjudicator_blame", "adjudicator_veto", "reproducible_regression", "OWNED_BY_PR"}
	triageUnblockedLabels = []string{"cleared", triageOutcomeUnblocked, "flaky-infra", "flaky", "broken on main", "fixed on main", "test bug", "server compat"}
)

func classifyTriageOutcome(label, rule string) string {
	if slices.Contains(triageBlockedLabels, label) || slices.Contains(triageBlockedRules, rule) {
		return triageOutcomeBlocked
	}
	if slices.Contains(triageUnblockedLabels, label) {
		return triageOutcomeUnblocked
	}
	return label
}

// QueryTriageSummaryByGroup loads report group metadata, stored workflow Markdown summary, and active verdicts.
func (s *Store) QueryTriageSummaryByGroup(ctx context.Context, groupID uuid.UUID) (TriageGroupDetail, error) {
	if s == nil || s.Pool == nil {
		return TriageGroupDetail{}, errors.New("kpi store pool is nil")
	}
	res, err := cachedQuery(ctx, s, "triage-group:"+groupID.String(), func(ctx context.Context) (TriageGroupDetail, error) {
		return s.queryTriageSummaryByGroupUncached(ctx, groupID)
	})
	if err != nil {
		return TriageGroupDetail{}, err
	}
	return res, nil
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
		WITH RECURSIVE
		group_verdicts AS (
			SELECT
				v.id,
				v.report_group_id,
				COALESCE(rg.triage_summary, '') AS triage_summary,
				COALESCE(rg.repository, '') AS repository,
				COALESCE(rg.gh_pr_number, 0) AS gh_pr_number,
				COALESCE(rg.name, '') AS lane,
				COALESCE(rg.commit_sha, '') AS commit_sha,
				COALESCE(rg.branch, '') AS branch,
				COALESCE(rg.run_group, '') AS run_group,
				COALESCE(rg.gh_run_id, '') AS gh_run_id,
				COALESCE(rg.gh_run_attempt, '') AS gh_run_attempt,
				v.test_id,
				v.signature_id,
				v.label,
				COALESCE(v.decided_by, '') AS decided_by,
				COALESCE(v.rule, '') AS rule,
				v.confidence,
				COALESCE(v.model, '') AS model,
				COALESCE(v.summary, '') AS summary,
				COALESCE(v.triage_url, '') AS triage_url,
				v.reused_from_id,
				v.created_at
			  FROM verdicts v
			  JOIN report_groups rg ON rg.id = v.report_group_id
			 WHERE v.report_group_id = $1
			   AND v.superseded_at IS NULL
		),
		`+sigRootCTEsBodySQL("WHERE fs.id IN (SELECT DISTINCT signature_id FROM group_verdicts WHERE signature_id IS NOT NULL)")+`
		SELECT
			gv.id::text,
			gv.report_group_id::text,
			gv.triage_summary,
			gv.repository,
			gv.gh_pr_number,
			gv.lane,
			gv.commit_sha,
			gv.branch,
			gv.run_group,
			gv.gh_run_id,
			gv.gh_run_attempt,
			COALESCE(t.full_title, ''),
			COALESCE(sr.canonical_id::text, gv.signature_id::text, ''),
			COALESCE(c.error_class, fs.error_class, ''),
			COALESCE(c.normalized_message, fs.normalized_message, ''),
			gv.label,
			gv.decided_by,
			gv.rule,
			gv.confidence::double precision,
			gv.model,
			gv.summary,
			gv.triage_url,
			(gv.reused_from_id IS NOT NULL),
			gv.created_at
		  FROM group_verdicts gv
		  LEFT JOIN tests t ON t.id = gv.test_id
		  LEFT JOIN failure_signatures fs ON fs.id = gv.signature_id
		  LEFT JOIN sig_root sr ON sr.sig_id = gv.signature_id
		  LEFT JOIN failure_signatures c ON c.id = sr.canonical_id
		 ORDER BY gv.created_at DESC, gv.id DESC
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
	d.RunCreatedAt = d.CreatedAt
	if len(d.Verdicts) > 0 {
		// Verdicts are ordered created_at DESC; align header timestamp with the latest verdict.
		d.CreatedAt = d.Verdicts[0].CreatedAt
	}
	if calls, cost, ok := parseTriageSummaryCost(d.TriageSummary); ok {
		d.AICostUSD = &cost
		d.AICallsCount = calls
	}
	d.ComputedAt = s.now()
	return d, nil
}

// OverturnRatePlaceholder describes the planned AI triage overturn rate tracking tile.
type OverturnRatePlaceholder struct {
	Tracked     bool   `json:"tracked"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// TriageIndexSummary holds the 5 summary tiles on GET /api/v1/kpi/triage.
type TriageIndexSummary struct {
	TotalVerdicts        int                     `json:"total_verdicts"`
	TriagedPRs           int                     `json:"triaged_prs"`
	UnblockedCount       int                     `json:"unblocked_count"`
	BlockedCount         int                     `json:"blocked_count"`
	NeedsReviewCount     int                     `json:"needs_review_count"`
	ConflictCount        int                     `json:"conflict_count"`
	ConflictVerdictCount int                     `json:"conflict_verdict_count"`
	LowConfidenceCount   int                     `json:"low_confidence_count"`
	ReusedCount          int                     `json:"reused_count"`
	ReuseRate            *float64                `json:"reuse_rate"`
	TotalAICostUSD       *float64                `json:"total_ai_cost_usd,omitempty"`
	AICallsCount         int                     `json:"ai_calls_count,omitempty"`
	OverturnRate         OverturnRatePlaceholder `json:"overturn_rate"`
}

// TriageConflict captures opposite AI triage outcomes for the same (repository, pr, canonical_signature_id).
type TriageConflict struct {
	Repository       string               `json:"repository"`
	GHPRNumber       int                  `json:"gh_pr_number"`
	SignatureID      string               `json:"signature_id"`
	SignatureSummary string               `json:"signature_summary"`
	Unblocked        []PRTriageVerdictRow `json:"unblocked"`
	Blocked          []PRTriageVerdictRow `json:"blocked"`
}

// TriageWeeklyCount captures one UTC Monday-start week of stacked AI triage verdict counts.
type TriageWeeklyCount struct {
	WeekStart   string `json:"week_start"`
	IsPartial   bool   `json:"is_partial"`
	BucketLabel string `json:"bucket_label,omitempty"`
	Unblocked   int    `json:"unblocked"`
	Blocked     int    `json:"blocked"`
	Other       int    `json:"other"`
	Total       int    `json:"total"`
}

// TriageConfidenceDist buckets verdicts by confidence score.
type TriageConfidenceDist struct {
	Below70  int `json:"below_70"`
	Mid70_85 int `json:"mid_70_85"`
	Above85  int `json:"above_85"`
	Unscored int `json:"unscored"`
}

// TriageIndexResponse is the wire shape for GET /api/v1/kpi/triage.
type TriageIndexResponse struct {
	ComputedAt             time.Time                      `json:"computed_at"`
	Filters                FilterParams                   `json:"filters"`
	FilterOptions          FilterOptions                  `json:"filter_options"`
	VerdictFilter          string                         `json:"verdict_filter"`
	SampleSize             int                            `json:"sample_size"`
	Notices                []string                       `json:"notices"`
	Summary                TriageIndexSummary             `json:"summary"`
	Conflicts              []TriageConflict               `json:"conflicts"`
	WeeklyCounts           []TriageWeeklyCount            `json:"weekly_counts"`
	ConfidenceDistribution TriageConfidenceDist           `json:"confidence_distribution"`
	UnblockReasons         []TriageReasonCount            `json:"unblock_reasons"`
	BlockReasons           []TriageReasonCount            `json:"block_reasons"`
	Page                   CursorPage[PRTriageVerdictRow] `json:"page"`
}

type triageCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        string    `json:"i"`
	Dir       string    `json:"dir,omitempty"`
}

// QueryTriageIndex computes GET /api/v1/kpi/triage with keyset pagination,
// conflict detection, UTC Monday weekly stacked bars, confidence distribution, and OverturnRate placeholder.
func (s *Store) QueryTriageIndex(
	ctx context.Context,
	f FilterParams,
	verdictFilter string,
	rawCursor string,
) (TriageIndexResponse, error) {
	if s == nil || s.Pool == nil {
		return TriageIndexResponse{}, errors.New("kpi store pool is nil")
	}
	if f.Limit <= 0 {
		f.Limit = DefaultKeysetLimit
	}
	if f.Limit > MaxKeysetLimit {
		f.Limit = MaxKeysetLimit
	}
	var notices []string
	verdictFilter = SanitizeEnumParam("verdict", verdictFilter, TriageFilterAll,
		[]string{TriageFilterAll, TriageFilterUnblocked, TriageFilterBlocked, TriageFilterNeedsReview},
		nil, &notices)

	cur, hasCur := DecodeCursorPermissive(rawCursor, func(c triageCursor) bool {
		_, err := uuid.Parse(c.ID)
		return err == nil && !c.CreatedAt.IsZero() && isValidCursorDir(c.Dir)
	}, &notices)
	cursorKey := ""
	if hasCur {
		cursorKey = rawCursor
	}

	res, err := cachedQuery(ctx, s, filterCacheKey("triage-index", f, verdictFilter+":"+cursorKey), func(ctx context.Context) (TriageIndexResponse, error) {
		return s.queryTriageIndexUncached(ctx, f, verdictFilter, cur, hasCur)
	})
	if err != nil {
		return TriageIndexResponse{}, err
	}
	if f.Stage != "" && f.Stage != "pr" {
		notices = append(notices, fmt.Sprintf("stage=%q filter ignored for triage: triage index always evaluates PR verdicts", f.Stage))
	}
	res.Notices = append(notices, res.Notices...)
	return res, nil
}

func (s *Store) queryTriageIndexUncached(
	ctx context.Context,
	f FilterParams,
	verdictFilter string,
	cur triageCursor,
	hasCur bool,
) (TriageIndexResponse, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return TriageIndexResponse{}, fmt.Errorf("begin triage index tx: %w", err)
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

	// Load all matching non-superseded PR verdicts (bounded & indexed on metric_date/report_group_id, no error_context).
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE
		filtered_verdicts AS (
			SELECT
				v.id,
				v.report_group_id,
				COALESCE(rg.triage_summary, '') AS triage_summary,
				gr.repository,
				gr.gh_pr_number,
				gr.lane,
				gr.commit_sha,
				COALESCE(rg.branch, '') AS branch,
				COALESCE(rg.run_group, '') AS run_group,
				COALESCE(rg.gh_run_id, '') AS gh_run_id,
				COALESCE(rg.gh_run_attempt, '') AS gh_run_attempt,
				v.test_id,
				v.signature_id,
				v.label,
				COALESCE(v.decided_by, '') AS decided_by,
				COALESCE(v.rule, '') AS rule,
				v.confidence,
				COALESCE(v.model, '') AS model,
				COALESCE(v.summary, '') AS summary,
				COALESCE(v.triage_url, '') AS triage_url,
				v.reused_from_id,
				v.created_at,
				gr.metric_date
			  FROM verdicts v
			  JOIN report_groups rg ON rg.id = v.report_group_id
			  JOIN kpi_group_rollups gr ON gr.report_group_id = rg.id
			 WHERE `+where.String()+`
		),
		`+sigRootCTEsBodySQL("WHERE fs.id IN (SELECT DISTINCT signature_id FROM filtered_verdicts WHERE signature_id IS NOT NULL)")+`
		SELECT
			fv.id::text,
			fv.report_group_id::text,
			fv.triage_summary,
			fv.repository,
			fv.gh_pr_number,
			fv.lane,
			fv.commit_sha,
			fv.branch,
			fv.run_group,
			fv.gh_run_id,
			fv.gh_run_attempt,
			COALESCE(t.full_title, ''),
			COALESCE(sr.canonical_id::text, fv.signature_id::text, ''),
			COALESCE(c.error_class, fs.error_class, ''),
			COALESCE(c.normalized_message, fs.normalized_message, ''),
			fv.label,
			fv.decided_by,
			fv.rule,
			fv.confidence::double precision,
			fv.model,
			fv.summary,
			fv.triage_url,
			(fv.reused_from_id IS NOT NULL),
			fv.created_at,
			fv.metric_date
		  FROM filtered_verdicts fv
		  LEFT JOIN tests t ON t.id = fv.test_id
		  LEFT JOIN failure_signatures fs ON fs.id = fv.signature_id
		  LEFT JOIN sig_root sr ON sr.sig_id = fv.signature_id
		  LEFT JOIN failure_signatures c ON c.id = sr.canonical_id
		 ORDER BY fv.created_at DESC, fv.id DESC
	`, b.args...)
	if err != nil {
		return TriageIndexResponse{}, fmt.Errorf("query triage index rows: %w", err)
	}
	defer rows.Close()

	allRows := []PRTriageVerdictRow{}
	for rows.Next() {
		r, scanErr := scanPRTriageVerdictRowWithMetricDate(rows)
		if scanErr != nil {
			return TriageIndexResponse{}, scanErr
		}
		allRows = append(allRows, r)
	}
	if err := rows.Err(); err != nil {
		return TriageIndexResponse{}, fmt.Errorf("iterate triage index rows: %w", err)
	}
	rows.Close()
	// Release the snapshot connection before the options loader acquires one from the pool.
	_ = tx.Rollback(ctx)

	refNow := s.effectiveRefNow(f)
	agg := aggregateTriageIndexRows(allRows, BuildUTCMondayWeeks(f.CurFromDate, f.CurToDate, refNow))
	filtered, needsReviewCount, conflictVerdictCount, lowConfidenceCount := filterAndFlagTriageRows(allRows, agg.isConflictKey, verdictFilter)
	page := sliceCursorPage(
		filtered, hasCur, hasCur && cur.Dir == cursorDirPrev, f.Limit,
		func(r PRTriageVerdictRow) bool { return triageRowBeforeCursor(r, cur) },
		func(r PRTriageVerdictRow) bool { return triageRowAfterCursor(r, cur) },
		func(r PRTriageVerdictRow, dir string) triageCursor {
			return triageCursor{CreatedAt: r.CreatedAt, ID: r.ID, Dir: dir}
		},
	)
	filterOpts, optErr := s.loadFilterOptionsScopedUncached(ctx, f, FilterScopeTriage)
	if optErr != nil {
		filterOpts = emptyFilterOptions()
	}

	return TriageIndexResponse{
		ComputedAt:    s.now(),
		Filters:       f,
		FilterOptions: filterOpts,
		VerdictFilter: verdictFilter,
		SampleSize:    len(allRows),
		Notices:       []string{},
		Summary: TriageIndexSummary{
			TotalVerdicts:        len(allRows),
			TriagedPRs:           len(agg.prSet),
			UnblockedCount:       agg.unblockedCount,
			BlockedCount:         agg.blockedCount,
			NeedsReviewCount:     needsReviewCount,
			ConflictCount:        len(agg.conflicts),
			ConflictVerdictCount: conflictVerdictCount,
			LowConfidenceCount:   lowConfidenceCount,
			ReusedCount:          agg.reusedCount,
			ReuseRate:            pctPtr(agg.reusedCount, len(allRows)),
			TotalAICostUSD:       agg.totalAICostUSD,
			AICallsCount:         agg.aiCallsCount,
			OverturnRate: OverturnRatePlaceholder{
				Tracked:     false,
				Label:       "Not tracked yet",
				Description: "Override tracking planned",
			},
		},
		Conflicts:              agg.conflicts,
		WeeklyCounts:           agg.weeklyOut,
		ConfidenceDistribution: agg.dist,
		UnblockReasons:         mapToSortedReasons(agg.unblockReasonsMap),
		BlockReasons:           mapToSortedReasons(agg.blockReasonsMap),
		Page:                   page,
	}, nil
}

type triageConflictKey struct {
	repo   string
	pr     int
	sigKey string
}

func triageConflictSigKey(r PRTriageVerdictRow) string {
	var errCls *string
	if strings.TrimSpace(r.ErrorClass) != "" {
		ec := strings.TrimSpace(r.ErrorClass)
		errCls = &ec
	}
	return nonEmptyOr(CoreSignatureKey(errCls, r.ErrorMessage), r.SignatureID)
}

type triageAggResult struct {
	prSet             map[string]struct{}
	unblockReasonsMap map[string]int
	blockReasonsMap   map[string]int
	dist              TriageConfidenceDist
	unblockedCount    int
	blockedCount      int
	reusedCount       int
	totalAICostUSD    *float64
	aiCallsCount      int
	weeklyOut         []TriageWeeklyCount
	isConflictKey     map[triageConflictKey]bool
	conflicts         []TriageConflict
}

func aggregateTriageIndexRows(allRows []PRTriageVerdictRow, metas []WeeklyBucketMeta) triageAggResult {
	weeklyMap := make(map[string]*TriageWeeklyCount, len(metas))
	weeklyOut := make([]TriageWeeklyCount, 0, len(metas))
	for _, m := range metas {
		weeklyOut = append(weeklyOut, TriageWeeklyCount{
			WeekStart:   m.WeekKey,
			IsPartial:   m.IsPartial,
			BucketLabel: m.BucketLabel,
		})
	}
	for i := range weeklyOut {
		weeklyMap[weeklyOut[i].WeekStart] = &weeklyOut[i]
	}

	res := triageAggResult{
		prSet:             map[string]struct{}{},
		unblockReasonsMap: map[string]int{},
		blockReasonsMap:   map[string]int{},
		weeklyOut:         weeklyOut,
	}
	type conflictBucket struct {
		unblocked []PRTriageVerdictRow
		blocked   []PRTriageVerdictRow
	}
	conflictGroups := map[triageConflictKey]conflictBucket{}
	seenGroupCost := map[string]struct{}{}
	var totalCostSum float64
	var hasCost bool

	for _, r := range allRows {
		res.prSet[fmt.Sprintf("%s#%d", r.Repository, r.PRNumber)] = struct{}{}
		if r.Reused {
			res.reusedCount++
		}
		if r.ReportGroupID != "" && r.AICostUSD != nil {
			if _, seen := seenGroupCost[r.ReportGroupID]; !seen {
				seenGroupCost[r.ReportGroupID] = struct{}{}
				totalCostSum += *r.AICostUSD
				res.aiCallsCount += r.aiCallsCount
				hasCost = true
			}
		}
		classifyConfidenceBucket(r.Confidence, &res.dist)

		bucketTime := r.metricDate
		if bucketTime.IsZero() {
			bucketTime = r.CreatedAt
		}
		wk := truncateToUTCWeekMonday(bucketTime).Format("2006-01-02")
		wBucket := weeklyMap[wk]
		reason := nonEmptyOr(strings.TrimSpace(r.Rule), nonEmptyOr(strings.TrimSpace(r.DecidedBy), "ai"))
		recordTriageOutcomeStats(r.Outcome, reason, wBucket, &res)

		sigKey := triageConflictSigKey(r)
		if sigKey != "" && (r.Outcome == triageOutcomeUnblocked || r.Outcome == triageOutcomeBlocked) {
			ck := triageConflictKey{repo: r.Repository, pr: r.PRNumber, sigKey: sigKey}
			grp := conflictGroups[ck]
			if r.Outcome == triageOutcomeUnblocked {
				grp.unblocked = append(grp.unblocked, r)
			} else {
				grp.blocked = append(grp.blocked, r)
			}
			conflictGroups[ck] = grp
		}
	}
	if rounded, ok := roundTriageCostUSD(totalCostSum); hasCost && ok {
		res.totalAICostUSD = &rounded
	}

	res.isConflictKey = map[triageConflictKey]bool{}
	res.conflicts = []TriageConflict{}
	for ck, grp := range conflictGroups {
		if len(grp.unblocked) == 0 || len(grp.blocked) == 0 {
			continue
		}
		res.isConflictKey[ck] = true
		for i := range grp.unblocked {
			grp.unblocked[i].IsConflict = true
			grp.unblocked[i].NeedsReview = true
		}
		for i := range grp.blocked {
			grp.blocked[i].IsConflict = true
			grp.blocked[i].NeedsReview = true
		}
		var sigSummary string
		if len(grp.unblocked) > 0 {
			var errCls *string
			if grp.unblocked[0].ErrorClass != "" {
				ec := grp.unblocked[0].ErrorClass
				errCls = &ec
			}
			_, _, sigSummary = ClassifyAndSummarizeFailure(errCls, grp.unblocked[0].ErrorMessage)
		}
		sigID := nonEmptyOr(grp.unblocked[0].SignatureID, nonEmptyOr(grp.blocked[0].SignatureID, ck.sigKey))
		res.conflicts = append(res.conflicts, TriageConflict{
			Repository:       ck.repo,
			GHPRNumber:       ck.pr,
			SignatureID:      sigID,
			SignatureSummary: sigSummary,
			Unblocked:        grp.unblocked,
			Blocked:          grp.blocked,
		})
	}
	sort.Slice(res.conflicts, func(i, j int) bool {
		if res.conflicts[i].GHPRNumber != res.conflicts[j].GHPRNumber {
			return res.conflicts[i].GHPRNumber > res.conflicts[j].GHPRNumber
		}
		if res.conflicts[i].Repository != res.conflicts[j].Repository {
			return res.conflicts[i].Repository < res.conflicts[j].Repository
		}
		return res.conflicts[i].SignatureID < res.conflicts[j].SignatureID
	})
	return res
}

func classifyConfidenceBucket(conf *float64, dist *TriageConfidenceDist) {
	if conf == nil {
		dist.Unscored++
		return
	}
	c := *conf
	switch {
	case c < 0.70:
		dist.Below70++
	case c <= 0.85:
		dist.Mid70_85++
	default:
		dist.Above85++
	}
}

func recordTriageOutcomeStats(outcome, reason string, wBucket *TriageWeeklyCount, res *triageAggResult) {
	switch outcome {
	case triageOutcomeUnblocked:
		res.unblockedCount++
		res.unblockReasonsMap[reason]++
		if wBucket != nil {
			wBucket.Unblocked++
			wBucket.Total++
		}
	case triageOutcomeBlocked:
		res.blockedCount++
		res.blockReasonsMap[reason]++
		if wBucket != nil {
			wBucket.Blocked++
			wBucket.Total++
		}
	default:
		if wBucket != nil {
			wBucket.Other++
			wBucket.Total++
		}
	}
}

func filterAndFlagTriageRows(
	allRows []PRTriageVerdictRow,
	isConflictKey map[triageConflictKey]bool,
	verdictFilter string,
) (filtered []PRTriageVerdictRow, needsReviewCount, conflictVerdictCount, lowConfidenceCount int) {
	filtered = make([]PRTriageVerdictRow, 0, len(allRows))
	for i := range allRows {
		r := &allRows[i]
		sigKey := triageConflictSigKey(*r)
		ck := triageConflictKey{repo: r.Repository, pr: r.PRNumber, sigKey: sigKey}
		r.IsConflict = sigKey != "" && isConflictKey[ck]
		isLowConf := r.Confidence != nil && *r.Confidence < 0.70
		isOther := r.Outcome != triageOutcomeUnblocked && r.Outcome != triageOutcomeBlocked
		if r.IsConflict {
			conflictVerdictCount++
		}
		if isLowConf {
			lowConfidenceCount++
		}
		r.NeedsReview = r.IsConflict || isLowConf || isOther
		if r.NeedsReview {
			needsReviewCount++
		}
		if triageRowMatchesVerdict(*r, verdictFilter) {
			filtered = append(filtered, *r)
		}
	}
	return filtered, needsReviewCount, conflictVerdictCount, lowConfidenceCount
}

func triageRowMatchesVerdict(r PRTriageVerdictRow, verdictFilter string) bool {
	switch verdictFilter {
	case TriageFilterUnblocked:
		return r.Outcome == triageOutcomeUnblocked
	case TriageFilterBlocked:
		return r.Outcome == triageOutcomeBlocked
	case TriageFilterNeedsReview:
		return r.NeedsReview
	default:
		return true
	}
}

func triageRowAfterCursor(r PRTriageVerdictRow, cur triageCursor) bool {
	return r.CreatedAt.Before(cur.CreatedAt) || (r.CreatedAt.Equal(cur.CreatedAt) && r.ID < cur.ID)
}

func triageRowBeforeCursor(r PRTriageVerdictRow, cur triageCursor) bool {
	return r.CreatedAt.After(cur.CreatedAt) || (r.CreatedAt.Equal(cur.CreatedAt) && r.ID > cur.ID)
}

func mapToSortedReasons(m map[string]int) []TriageReasonCount {
	out := make([]TriageReasonCount, 0, len(m))
	for reason, cnt := range m {
		if cnt > 0 {
			out = append(out, TriageReasonCount{Reason: reason, Count: cnt})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

func scanPRTriageVerdictRow(rows pgx.Rows) (PRTriageVerdictRow, error) {
	return scanPRTriageVerdictRowExtra(rows)
}

func scanPRTriageVerdictRowWithMetricDate(rows pgx.Rows) (PRTriageVerdictRow, error) {
	var metricDate time.Time
	r, err := scanPRTriageVerdictRowExtra(rows, &metricDate)
	if err != nil {
		return PRTriageVerdictRow{}, err
	}
	r.metricDate = metricDate
	return r, nil
}

func scanPRTriageVerdictRowExtra(rows pgx.Rows, extra ...any) (PRTriageVerdictRow, error) {
	var r PRTriageVerdictRow
	var triageSummary, branch, runGroup, ghRunID, ghRunAttempt string
	dest := []any{
		&r.ID, &r.ReportGroupID, &triageSummary,
		&r.Repository, &r.PRNumber, &r.Lane, &r.CommitSHA,
		&branch, &runGroup, &ghRunID, &ghRunAttempt,
		&r.TestTitle, &r.SignatureID, &r.ErrorClass, &r.ErrorMessage,
		&r.Label, &r.DecidedBy, &r.Rule, &r.Confidence, &r.Model,
		&r.Summary, &r.TriageURL, &r.Reused, &r.CreatedAt,
	}
	dest = append(dest, extra...)
	if err := rows.Scan(dest...); err != nil {
		return PRTriageVerdictRow{}, fmt.Errorf("scan pr triage verdict row: %w", err)
	}
	r.Summary = verdicts.RedactString(r.Summary)
	r.ErrorMessage = verdicts.RedactString(StripLastLogLines(r.ErrorMessage))
	r.HasWorkflowSummary = triageSummary != ""
	if calls, cost, ok := parseTriageSummaryCost(triageSummary); ok {
		r.AICostUSD = &cost
		r.aiCallsCount = calls
	}
	r.RunURL = buildRunURL(r.Repository, branch, r.CommitSHA, r.Lane, runGroup, ghRunID, ghRunAttempt)
	r.Outcome = classifyTriageOutcome(r.Label, r.Rule)
	return r, nil
}
