package kpi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
)

const (
	legacyDefaultLimit = 50
	legacyMaxLimit     = 100
	legacyMaxPage      = 1000
)

// FlakyResponse is the legacy V1 wire shape still consumed by Go SSR KPI pages until SEC-11649.
type FlakyResponse struct {
	Filters         FilterParams    `json:"filters"`
	WindowDays      int             `json:"window_days"`
	MinFlakyCommits int             `json:"min_flaky_commits"`
	TotalFlakyTests int             `json:"total_flaky_tests"`
	ByApp           []AppFlakyCount `json:"by_app"`
	LaneCoverage    LaneCoverage    `json:"lane_coverage"`
	Pagination      Pagination      `json:"pagination"`
	Tests           []FlakyTestRow  `json:"tests"`
}

// FailuresResponse is the legacy V1 wire shape still consumed by Go SSR KPI pages until SEC-11649.
type FailuresResponse struct {
	Filters      FilterParams             `json:"filters"`
	WindowDays   int                      `json:"window_days"`
	Summary      RecurringFailuresSummary `json:"summary"`
	LaneCoverage LaneCoverage             `json:"lane_coverage"`
	Pagination   Pagination               `json:"pagination"`
	Failures     []RecurringFailureRow    `json:"failures"`
}

// PRTriageVerdictsResponse holds legacy V1 AI-triage verdict SSR counts and rows until SEC-11649.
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

// ParseSummaryParams parses and validates query parameters for legacy KPI summary callers.
func ParseSummaryParams(q url.Values, now time.Time) (FilterParams, error) {
	return parseLegacyParams(q, now, Window30d, SortLaneAsc, isValidLegacySummarySort, false)
}

// ParseFlakyParams parses and validates query parameters for legacy flaky KPI callers.
func ParseFlakyParams(q url.Values, now time.Time) (FilterParams, error) {
	return parseLegacyParams(q, now, Window14d, SortFlakyCommitsDesc, isValidLegacyFlakySort, true)
}

// ParsePRsRedParams parses and validates query parameters for legacy PR false-red callers.
func ParsePRsRedParams(q url.Values, now time.Time) (FilterParams, error) {
	return parseLegacyParams(q, now, Window30d, SortCreatedDesc, isValidLegacyPRRedSort, true)
}

// ParseFailuresParams parses and validates query parameters for legacy recurring failures callers.
func ParseFailuresParams(q url.Values, now time.Time) (FilterParams, error) {
	return parseLegacyParams(q, now, Window30d, SortOccurrencesDesc, isValidLegacyFailuresSort, true)
}

// ParseFailureDetailParams parses and validates query parameters for legacy failure detail callers.
func ParseFailureDetailParams(q url.Values, now time.Time) (FilterParams, error) {
	// The detail operation declares no sort, page or limit; only scope and window apply.
	f, err := parseLegacyParams(q, now, Window30d, SortOccurrencesDesc, func(string) bool { return true }, false)
	if err == nil && !isValidLegacyFailuresSort(f.Sort) {
		// An unknown sort must not reach the cache key or the breadcrumb back to the list.
		f.Sort = SortOccurrencesDesc
	}
	return f, err
}

// ParseTriagePage parses an optional triage_page query parameter, defaulting to 1.
func ParseTriagePage(raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 || n > legacyMaxPage || n-1 > math.MaxInt/legacyMaxLimit {
		return 0, fmt.Errorf("%w: triage_page must be an integer between 1 and %d", ErrValidation, legacyMaxPage)
	}
	return n, nil
}

func parseLegacyParams(
	q url.Values,
	now time.Time,
	defaultWindow, defaultSort string,
	validSort func(string) bool,
	withPagination bool,
) (FilterParams, error) {
	app := strings.TrimSpace(q.Get("app"))
	if err := validateLegacyTextFilter("app", app, maxAppLen); err != nil {
		return FilterParams{}, err
	}

	repo := authapi.NormalizeRepository(q.Get("repo"))
	if err := validateLegacyTextFilter("repo", repo, maxRepoLen); err != nil {
		return FilterParams{}, err
	}

	stage := strings.TrimSpace(q.Get("stage"))
	if stage != "" && !isValidStage(stage) {
		return FilterParams{}, fmt.Errorf("%w: stage must be one of pr, main, release, nightly, manual, other", ErrValidation)
	}

	lane := strings.TrimSpace(q.Get("lane"))
	if err := validateLegacyTextFilter("lane", lane, maxLaneLen); err != nil {
		return FilterParams{}, err
	}

	platform := strings.TrimSpace(q.Get("platform"))
	if err := validateLegacyTextFilter("platform", platform, maxPlatformLen); err != nil {
		return FilterParams{}, err
	}

	window := strings.TrimSpace(q.Get("window"))
	if window == "" {
		window = defaultWindow
	}
	days, ok := WindowDays(window)
	if !ok {
		return FilterParams{}, fmt.Errorf("%w: window must be one of 7d, 14d, 30d, 90d", ErrValidation)
	}

	sortBy := strings.TrimSpace(q.Get("sort"))
	if sortBy == "" {
		sortBy = defaultSort
	}
	if !validSort(sortBy) {
		return FilterParams{}, fmt.Errorf("%w: invalid sort %q", ErrValidation, sortBy)
	}

	var page, limit int
	if withPagination {
		page = 1
		if rawPage := strings.TrimSpace(q.Get("page")); rawPage != "" {
			n, err := strconv.Atoi(rawPage)
			if err != nil || n < 1 || n > legacyMaxPage || n-1 > math.MaxInt/legacyMaxLimit {
				return FilterParams{}, fmt.Errorf("%w: page must be an integer between 1 and %d", ErrValidation, legacyMaxPage)
			}
			page = n
		}

		limit = legacyDefaultLimit
		if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
			n, err := strconv.Atoi(rawLimit)
			if err != nil || n < 1 || n > legacyMaxLimit {
				return FilterParams{}, fmt.Errorf("%w: limit must be an integer between 1 and %d", ErrValidation, legacyMaxLimit)
			}
			limit = n
		}
		if err := validatePaginationParams(FilterParams{Page: page, Limit: limit}); err != nil {
			return FilterParams{}, err
		}
	}

	curFrom, curTo, priorFrom, priorTo := WindowBounds(now, days)
	return FilterParams{
		App:           app,
		Repo:          repo,
		Stage:         stage,
		Lane:          lane,
		Platform:      platform,
		Window:        window,
		WindowDays:    days,
		Sort:          sortBy,
		Page:          page,
		Limit:         limit,
		CurFromDate:   curFrom,
		CurToDate:     curTo,
		PriorFromDate: priorFrom,
		PriorToDate:   priorTo,
	}, nil
}

func validateLegacyTextFilter(name, val string, maxLen int) error {
	if !utf8.ValidString(val) || strings.ContainsRune(val, 0) {
		return fmt.Errorf("%w: %s contains invalid UTF-8 or NUL byte", ErrValidation, name)
	}
	if utf8.RuneCountInString(val) > maxLen {
		return fmt.Errorf("%w: %s exceeds %d characters", ErrValidation, name, maxLen)
	}
	return nil
}

func isValidLegacySummarySort(s string) bool {
	switch s {
	case SortLaneAsc, SortPassRateAsc, SortPassRateDesc, SortDurationDesc, SortDurationAsc:
		return true
	default:
		return false
	}
}

func isValidLegacyFlakySort(s string) bool {
	switch s {
	case SortFlakyCommitsDesc, SortFlakeRateDesc, SortTotalRunsDesc, SortLastFlakyDesc, SortNameAsc:
		return true
	default:
		return false
	}
}

func isValidLegacyPRRedSort(s string) bool {
	switch s {
	case SortCreatedDesc, SortAgeDesc, SortPRDesc, SortLaneAsc, SortReasonAsc:
		return true
	default:
		return false
	}
}

func isValidLegacyFailuresSort(s string) bool {
	switch s {
	case SortOccurrencesDesc, SortCountDesc, SortRateDesc, SortTrendDesc, SortLastSeenDesc, SortNameAsc:
		return true
	default:
		return false
	}
}

// LoadFilterOptions returns available filter values for legacy KPI SSR dropdowns.
func (s *Store) LoadFilterOptions(ctx context.Context, f FilterParams) (FilterOptions, error) {
	return s.LoadFilterOptionsForScope(ctx, f, FilterScopeAll)
}

// QuerySummaryWithRecurring computes summary metrics, reusing a precomputed RecurringFailuresSummary when provided.
func (s *Store) QuerySummaryWithRecurring(
	ctx context.Context,
	f FilterParams,
	precomputed *RecurringFailuresSummary,
) (SummaryResponse, error) {
	if s == nil || s.Pool == nil {
		return SummaryResponse{}, errors.New("kpi store pool is nil")
	}
	resp, err := cachedQuery(ctx, s, filterCacheKey("summary-core", f, ""), func(ctx context.Context) (SummaryResponse, error) {
		return s.querySummaryCoreUncached(ctx, f)
	})
	if err != nil {
		return SummaryResponse{}, err
	}
	if precomputed != nil {
		cp := *precomputed
		resp.RecurringFailures = &cp
		return resp, nil
	}
	recurring, err := cachedQuery(ctx, s, filterCacheKey("summary-recurring", f, ""), func(ctx context.Context) (*RecurringFailuresSummary, error) {
		return s.queryRecurringFailuresSummary(ctx, f)
	})
	if err != nil {
		return SummaryResponse{}, err
	}
	if recurring != nil {
		cp := *recurring
		resp.RecurringFailures = &cp
	}
	return resp, nil
}

// QueryFailuresFiltered computes recurring failures for legacy Go SSR pages.
func (s *Store) QueryFailuresFiltered(ctx context.Context, f FilterParams, activeOnly bool) (FailuresResponse, error) {
	if s == nil || s.Pool == nil {
		return FailuresResponse{}, errors.New("kpi store pool is nil")
	}
	if err := validatePaginationParams(f); err != nil {
		return FailuresResponse{}, err
	}
	extra := "all"
	if activeOnly {
		extra = "active"
	}
	return cachedQuery(ctx, s, filterCacheKey("failures", f, extra), func(ctx context.Context) (FailuresResponse, error) {
		return s.queryFailuresFilteredUncached(ctx, f, activeOnly)
	})
}

func (s *Store) queryFailuresFilteredUncached(ctx context.Context, f FilterParams, activeOnly bool) (FailuresResponse, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return FailuresResponse{}, fmt.Errorf("begin legacy failures read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cov, err := s.queryLaneCoverageQ(ctx, tx, f, "", true, nil)
	if err != nil {
		return FailuresResponse{}, err
	}
	rows, summary, err := s.computeRecurringFailures(ctx, tx, f, true)
	if err != nil {
		return FailuresResponse{}, err
	}
	if activeOnly {
		filtered := make([]RecurringFailureRow, 0, len(rows))
		for _, r := range rows {
			if r.State == FailureStateActive || r.State == FailureStateResurfaced {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	sortRecurringFailures(rows, f.Sort)

	total := len(rows)
	totalPages := 0
	if total > 0 && f.Limit > 0 {
		totalPages = int(math.Ceil(float64(total) / float64(f.Limit)))
	}
	pageRows := paginateLegacyFailures(rows, f.Page, f.Limit)
	return FailuresResponse{
		Filters:      f,
		WindowDays:   f.WindowDays,
		Summary:      summary,
		LaneCoverage: cov,
		Pagination: Pagination{
			Page:       f.Page,
			Limit:      f.Limit,
			Total:      total,
			TotalPages: totalPages,
		},
		Failures: pageRows,
	}, nil
}

func paginateLegacyFailures(rows []RecurringFailureRow, page, limit int) []RecurringFailureRow {
	start, ok := legacyPageOffset(page, limit)
	if !ok || start >= len(rows) {
		return []RecurringFailureRow{}
	}
	end := len(rows)
	if end-start > limit {
		end = start + limit
	}
	return rows[start:end]
}

// QueryFlakyWithRunURLs computes flaky metrics plus best-effort SSR LastRunURL enrichment.
func (s *Store) QueryFlakyWithRunURLs(ctx context.Context, f FilterParams) (FlakyResponse, error) {
	if s == nil || s.Pool == nil {
		return FlakyResponse{}, errors.New("kpi store pool is nil")
	}
	if err := validatePaginationParams(f); err != nil {
		return FlakyResponse{}, err
	}
	return cachedQuery(ctx, s, filterCacheKey("flaky-html", f, ""), func(ctx context.Context) (FlakyResponse, error) {
		return s.queryLegacyFlakyUncached(ctx, f)
	})
}

func (s *Store) queryLegacyFlakyUncached(ctx context.Context, f FilterParams) (FlakyResponse, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return FlakyResponse{}, fmt.Errorf("begin flaky read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cov, err := s.queryLaneCoverageQ(ctx, tx, f, "", true, nil)
	if err != nil {
		return FlakyResponse{}, err
	}
	curTotal, curByApp, err := s.queryFlakyCountsByAppQ(ctx, tx, f, f.CurFromDate, f.CurToDate)
	if err != nil {
		return FlakyResponse{}, err
	}
	priorHasData, _, priorByApp, priorHasDataByApp, err := s.queryPriorFlakyCountsByAppQ(ctx, tx, f, f.PriorFromDate, f.PriorToDate)
	if err != nil {
		return FlakyResponse{}, err
	}

	appSet := map[string]struct{}{}
	for app := range curByApp {
		appSet[app] = struct{}{}
	}
	if priorHasData {
		for app := range priorByApp {
			appSet[app] = struct{}{}
		}
	}
	byApp := make([]AppFlakyCount, 0, len(appSet))
	for app := range appSet {
		c := curByApp[app]
		var pPtr, dPtr *int
		if priorHasDataByApp[app] {
			p := priorByApp[app]
			pPtr = &p
			d := c - p
			dPtr = &d
		}
		byApp = append(byApp, AppFlakyCount{
			App:        app,
			Count:      c,
			PriorCount: pPtr,
			Delta:      dPtr,
		})
	}
	sort.Slice(byApp, func(i, j int) bool {
		if byApp[i].Count != byApp[j].Count {
			return byApp[i].Count > byApp[j].Count
		}
		return byApp[i].App < byApp[j].App
	})

	tests, err := s.queryLegacyFlakyTestRows(ctx, tx, f)
	if err != nil {
		return FlakyResponse{}, err
	}
	totalPages := 0
	if curTotal > 0 {
		totalPages = int(math.Ceil(float64(curTotal) / float64(f.Limit)))
	}
	return FlakyResponse{
		Filters:         f,
		WindowDays:      f.WindowDays,
		MinFlakyCommits: 2,
		TotalFlakyTests: curTotal,
		ByApp:           byApp,
		LaneCoverage:    cov,
		Pagination: Pagination{
			Page:       f.Page,
			Limit:      f.Limit,
			Total:      curTotal,
			TotalPages: totalPages,
		},
		Tests: tests,
	}, nil
}

func (s *Store) queryLegacyFlakyTestRows(ctx context.Context, q dbQuerier, f FilterParams) ([]FlakyTestRow, error) {
	offset, ok := legacyPageOffset(f.Page, f.Limit)
	if !ok {
		return []FlakyTestRow{}, nil
	}

	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "c.metric_date >= %s AND c.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendCommitFilters(b, "c", f))

	if err := validatePaginationParams(f); err != nil {
		return nil, err
	}
	orderBy := legacyFlakyOrderByClause(f.Sort)
	limitPH := b.add(f.Limit)
	offsetPH := b.add(offset)

	rows, err := q.Query(ctx, `
		WITH commit_agg AS (
			SELECT
				c.repository,
				c.commit_sha,
				c.test_id,
				c.project,
				c.platform,
				MAX(c.app) AS app,
				MAX(c.last_seen_at) AS last_seen_at,
				SUM(c.run_count)::integer AS commit_runs,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed,
				ARRAY_AGG(DISTINCT c.lane) AS commit_lanes,
				COALESCE(ARRAY_AGG(DISTINCT c.lane) FILTER (WHERE c.fail_count > 0), '{}'::text[]) AS fail_lanes
			  FROM kpi_test_commit_outcomes c
			 WHERE `+where.String()+`
			 GROUP BY c.repository, c.commit_sha, c.test_id, c.project, c.platform
		),
		test_agg AS (
			SELECT
				ca.test_id,
				ca.project,
				ca.platform,
				MAX(ca.repository) AS repository,
				MAX(ca.app) AS app,
				COUNT(*) FILTER (WHERE ca.is_mixed)::integer AS flaky_commit_count,
				COUNT(*) FILTER (WHERE ca.commit_runs > 0 OR ca.is_mixed)::integer AS total_commit_count,
				COALESCE(SUM(ca.commit_runs), 0)::integer AS total_runs,
				MAX(ca.last_seen_at) FILTER (WHERE ca.is_mixed) AS last_flaky_at,
				(ARRAY_AGG(ca.commit_sha ORDER BY ca.last_seen_at DESC, ca.commit_sha ASC)
					FILTER (WHERE ca.is_mixed))[1] AS last_commit_sha
			  FROM commit_agg ca
			 GROUP BY ca.test_id, ca.project, ca.platform
			HAVING COUNT(*) FILTER (WHERE ca.is_mixed) >= 2
		),
		scored AS (
			SELECT
				ta.test_id,
				t.test_key,
				t.zephyr_key,
				t.file,
				t.full_title,
				ta.repository,
				NULLIF(ta.app, '') AS app,
				t.framework,
				ta.project,
				ta.platform,
				ta.flaky_commit_count,
				ta.total_commit_count,
				ta.total_runs,
				CASE
					WHEN ta.total_commit_count > 0
					THEN (ta.flaky_commit_count::double precision * 100.0) / ta.total_commit_count::double precision
					ELSE 0.0
				END AS flake_rate,
				ta.last_flaky_at,
				ta.last_commit_sha
			  FROM test_agg ta
			  JOIN tests t ON t.id = ta.test_id
		),
		paged AS (
			SELECT
				ROW_NUMBER() OVER (ORDER BY `+orderBy+`) AS rn,
				s.*
			  FROM scored s
			 ORDER BY `+orderBy+`
			 LIMIT `+limitPH+` OFFSET `+offsetPH+`
		),
		test_lanes AS (
			SELECT
				ca.test_id,
				ca.project,
				ca.platform,
				COALESCE(ARRAY_AGG(DISTINCT l.lane ORDER BY l.lane), '{}'::text[]) AS lanes
			  FROM commit_agg ca
			  JOIN paged p
			    ON p.test_id = ca.test_id AND p.project = ca.project AND p.platform = ca.platform
			 CROSS JOIN LATERAL UNNEST(ca.commit_lanes) AS l(lane)
			 GROUP BY ca.test_id, ca.project, ca.platform
		),
		last_fail_lanes AS (
			SELECT
				ca2.test_id,
				ca2.project,
				ca2.platform,
				COALESCE(ARRAY_AGG(DISTINCT fl ORDER BY fl), '{}'::text[]) AS fail_lanes
			  FROM commit_agg ca2
			  JOIN paged p
			    ON p.test_id = ca2.test_id AND p.project = ca2.project AND p.platform = ca2.platform
			   AND ca2.repository = p.repository AND ca2.commit_sha = p.last_commit_sha
			 CROSS JOIN LATERAL UNNEST(ca2.fail_lanes) AS fl
			 WHERE ca2.is_mixed
			 GROUP BY ca2.test_id, ca2.project, ca2.platform
		)
		SELECT
			p.test_id::text,
			p.test_key,
			p.zephyr_key,
			p.file,
			p.full_title,
			p.repository,
			p.app,
			p.framework,
			NULLIF(p.project, ''),
			NULLIF(p.platform, ''),
			p.flaky_commit_count,
			p.total_commit_count,
			p.total_runs,
			p.flake_rate,
			p.last_flaky_at,
			p.last_commit_sha,
			COALESCE(tl.lanes, '{}'::text[]),
			COALESCE(lfl.fail_lanes, '{}'::text[])
		  FROM paged p
		  LEFT JOIN test_lanes tl
		    ON tl.test_id = p.test_id AND tl.project = p.project AND tl.platform = p.platform
		  LEFT JOIN last_fail_lanes lfl
		    ON lfl.test_id = p.test_id AND lfl.project = p.project AND lfl.platform = p.platform
		 ORDER BY p.rn ASC`,
		b.args...,
	)
	if err != nil {
		return nil, fmt.Errorf("query flaky test rows: %w", err)
	}
	defer rows.Close()

	out := []FlakyTestRow{}
	lastFlakyLanes := [][]string{}
	for rows.Next() {
		var r FlakyTestRow
		var lastLanes []string
		if err := rows.Scan(
			&r.TestID, &r.TestKey, &r.ZephyrKey, &r.File, &r.FullTitle,
			&r.Repository, &r.App, &r.Framework, &r.Project, &r.Platform,
			&r.FlakyCommitCount, &r.TotalCommitCount, &r.TotalRuns,
			&r.FlakeRate, &r.LastFlakyAt, &r.LastCommitSHA, &r.Lanes, &lastLanes,
		); err != nil {
			return nil, fmt.Errorf("scan flaky test row: %w", err)
		}
		r.Lanes = ensureNonNilSlice(r.Lanes)
		out = append(out, r)
		lastFlakyLanes = append(lastFlakyLanes, ensureNonNilSlice(lastLanes))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = s.populateFlakyLastRunURLs(ctx, q, f, out, lastFlakyLanes)
	return out, nil
}

func legacyPageOffset(page, limit int) (int, bool) {
	if page < 1 || limit < 1 || page-1 > math.MaxInt/limit {
		return 0, false
	}
	return (page - 1) * limit, true
}

func legacyFlakyOrderByClause(sortBy string) string {
	switch sortBy {
	case SortFlakeRateDesc:
		return "flake_rate DESC, flaky_commit_count DESC, total_runs DESC, test_id ASC, platform ASC, project ASC"
	case SortTotalRunsDesc:
		return "total_runs DESC, flaky_commit_count DESC, test_id ASC, platform ASC, project ASC"
	case SortLastFlakyDesc:
		return "last_flaky_at DESC, flaky_commit_count DESC, test_id ASC, platform ASC, project ASC"
	case SortNameAsc:
		return "full_title ASC, platform ASC, project ASC, test_id ASC"
	default:
		return "flaky_commit_count DESC, flake_rate DESC, total_runs DESC, test_id ASC, platform ASC, project ASC"
	}
}

func legacySQLQuoteList(vals []string) string {
	quoted := make([]string, len(vals))
	for i, v := range vals {
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// QueryPRTriageVerdicts loads AI-triage verdict counts and optional rows for legacy Go SSR pages.
func (s *Store) QueryPRTriageVerdicts(
	ctx context.Context,
	f FilterParams,
	outcomeFilter string,
	limit int,
) (PRTriageVerdictsResponse, error) {
	return s.QueryPRTriageVerdictsPage(ctx, f, outcomeFilter, 1, limit)
}

// QueryPRTriageVerdictsPage returns paginated AI-triage verdicts and aggregate counts for legacy Go SSR pages.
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
		if page < 1 || page > legacyMaxPage {
			return PRTriageVerdictsResponse{}, fmt.Errorf("%w: triage_page must be between 1 and %d", ErrValidation, legacyMaxPage)
		}
		if limit > legacyMaxLimit {
			return PRTriageVerdictsResponse{}, fmt.Errorf("%w: limit must not exceed %d", ErrValidation, legacyMaxLimit)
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
		return s.queryLegacyPRTriageVerdictsUncached(ctx, f, outcomeFilter, page, limit)
	})
}

func (s *Store) queryLegacyPRTriageVerdictsUncached(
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

	blockedSQL := "(v.label IN (" + legacySQLQuoteList(triageBlockedLabels) + ") OR COALESCE(v.rule, '') IN (" + legacySQLQuoteList(triageBlockedRules) + "))"
	unblockedSQL := "(NOT " + blockedSQL + " AND v.label IN (" + legacySQLQuoteList(triageUnblockedLabels) + "))"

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
				`+blockedSQL+` AS is_blocked,
				`+unblockedSQL+` AS is_unblocked,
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
				WHEN `+blockedSQL+` THEN 'blocked'
				WHEN `+unblockedSQL+` THEN 'unblocked'
				ELSE ''
			END AS outcome,
			COALESCE(NULLIF(BTRIM(v.rule), ''), NULLIF(BTRIM(v.decided_by), ''), 'ai') AS reason,
			COUNT(*)::integer
		  FROM verdicts v
		  JOIN report_groups rg ON rg.id = v.report_group_id
		  JOIN kpi_group_rollups gr ON gr.report_group_id = rg.id
		 WHERE `+where.String()+`
		   AND (`+unblockedSQL+` OR `+blockedSQL+`)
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
		where.WriteString(" AND " + unblockedSQL)
	case triageOutcomeBlocked:
		filteredTotal = resp.BlockedVerdictCount
		where.WriteString(" AND " + blockedSQL)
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
