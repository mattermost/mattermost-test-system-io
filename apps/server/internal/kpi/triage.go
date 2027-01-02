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

var reTriageFrameFile = regexp.MustCompile(`^(?:(?:.*? |[^\s(/]+)\((?:<repo>/)?(.+?)(?::\d+){0,2}\)|(?:.*<repo>/|async )?(.+?)(?::\d+){0,2}\)*)$`)

// maxTriageAICalls bounds a parsed call count so the totals across report groups cannot overflow an int.
const maxTriageAICalls = 1_000_000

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
	if err1 != nil || err2 != nil || c < 0 || c > maxTriageAICalls {
		return 0, 0, false
	}
	rounded, valid := roundTriageCostUSD(v)
	if !valid {
		return 0, 0, false
	}
	return c, rounded, true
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
	topFrame           string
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

// TriageIndexSummary holds the 5 summary tiles on the SSR /kpi/triage.
type TriageIndexSummary struct {
	TotalVerdicts        int      `json:"total_verdicts"`
	TriagedPRs           int      `json:"triaged_prs"`
	UnblockedCount       int      `json:"unblocked_count"`
	BlockedCount         int      `json:"blocked_count"`
	NeedsReviewCount     int      `json:"needs_review_count"`
	ConflictCount        int      `json:"conflict_count"`
	ConflictVerdictCount int      `json:"conflict_verdict_count"`
	LowConfidenceCount   int      `json:"low_confidence_count"`
	ReusedCount          int      `json:"reused_count"`
	ReuseRate            *float64 `json:"reuse_rate"`
	TotalAICostUSD       *float64 `json:"total_ai_cost_usd,omitempty"`
	AICallsCount         int      `json:"ai_calls_count,omitempty"`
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

// TriageIndexResponse is the wire shape for the SSR /kpi/triage.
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

// QueryTriageIndex computes the SSR /kpi/triage with page-numbered pagination,
// conflict detection, UTC Monday weekly stacked bars, and confidence distribution.
func (s *Store) QueryTriageIndex(
	ctx context.Context,
	f FilterParams,
	verdictFilter string,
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

	res, err := cachedQueryConditional(ctx, s, filterCacheKey("triage-index", f, verdictFilter), func(ctx context.Context) (TriageIndexResponse, bool, error) {
		resp, err := s.queryTriageIndexUncached(ctx, f, verdictFilter)
		return resp, err == nil && !resp.FilterOptions.loadFailed, err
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
			fv.metric_date,
			COALESCE(CASE WHEN c.id IS NOT NULL THEN c.top_frame ELSE fs.top_frame END, '')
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
	page := pageOf(filtered, f.Page, f.Limit)
	filterOpts := s.loadFilterOptionsOrEmpty(ctx, f, FilterScopeTriage)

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
	core := CoreSignatureKey(errCls, r.ErrorMessage)
	if core == "" {
		return r.SignatureID
	}
	if m := reTriageFrameFile.FindStringSubmatch(r.topFrame); m != nil {
		return core + "\x00" + m[1] + m[2]
	}
	return core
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
	var topFrame string
	r, err := scanPRTriageVerdictRowExtra(rows, &metricDate, &topFrame)
	if err != nil {
		return PRTriageVerdictRow{}, err
	}
	r.metricDate = metricDate
	r.topFrame = topFrame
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
	r.DecidedBy, r.Rule, r.Model = verdicts.RedactString(r.DecidedBy), verdicts.RedactString(r.Rule), verdicts.RedactString(r.Model)
	return r, nil
}
