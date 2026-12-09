package kpi

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const stageMain = "main"

// MetricDetailHero holds the graded hero card and metric definition for GET /api/v1/kpi/metrics/{metric}.
type MetricDetailHero struct {
	Metric         string      `json:"metric"`
	Slug           string      `json:"slug"`
	Title          string      `json:"title"`
	Definition     string      `json:"definition"`
	Value          *float64    `json:"value"`
	PriorValue     *float64    `json:"prior_value"`
	DisplayValue   string      `json:"display_value"`
	ComparisonText string      `json:"comparison_text"`
	DirectionLabel string      `json:"direction_label"`
	Target         TargetSpec  `json:"target"`
	TargetLabel    string      `json:"target_label"`
	Grade          GradeResult `json:"grade"`
	SampleSize     int         `json:"sample_size"`
	SampleLabel    string      `json:"sample_label"`
}

// MetricRepoShareRow shows one repository's share of failures or samples for a metric.
type MetricRepoShareRow struct {
	Repository   string  `json:"repository"`
	DisplayName  string  `json:"display_name"`
	Count        int     `json:"count"`
	Total        int     `json:"total"`
	SharePercent float64 `json:"share_percent"`
}

// MetricLaneRow represents one lane row sorted worst-first on metric/repo detail pages.
type MetricLaneRow struct {
	Repository           string       `json:"repository"`
	DisplayName          string       `json:"display_name"`
	Lane                 string       `json:"lane"`
	Stage                string       `json:"stage"`
	RunsCount            int          `json:"runs_count"`
	PassedCount          int          `json:"passed_count"`
	FailedCount          int          `json:"failed_count"`
	TotalCount           int          `json:"total_count,omitempty"`
	Value                *float64     `json:"value"`
	DisplayValue         string       `json:"display_value"`
	Grade                GradeResult  `json:"grade"`
	FirstTryValue        *float64     `json:"first_try_value,omitempty"`
	FirstTryDisplayValue string       `json:"first_try_display_value,omitempty"`
	FirstTryPassed       int          `json:"first_try_passed,omitempty"`
	FirstTryTotal        int          `json:"first_try_total,omitempty"`
	FirstTryGrade        *GradeResult `json:"first_try_grade,omitempty"`
	FalseRedValue        *float64     `json:"false_red_value,omitempty"`
	FalseRedDisplayValue string       `json:"false_red_display_value,omitempty"`
	FalseRedCount        int          `json:"false_red_count,omitempty"`
	FalseRedSettledCount int          `json:"false_red_settled_count,omitempty"`
	FalseRedGrade        *GradeResult `json:"false_red_grade,omitempty"`
	IsPerfect            bool         `json:"is_perfect"`
	IsLowSample          bool         `json:"is_low_sample"`
	IsOrchestrated       bool         `json:"is_orchestrated"`
}

// MetricLanesPanel wraps worst-first lane rows and the count of 100%-passing lanes.
type MetricLanesPanel struct {
	Items               []MetricLaneRow `json:"items"`
	PerfectLanesCount   int             `json:"perfect_lanes_count"`
	TotalLanesCount     int             `json:"total_lanes_count"`
	UnorchestratedRepos []string        `json:"unorchestrated_repos,omitempty"`
}

// MetricRetriedTestRow represents one main-branch attempt-1 test that needed retries most.
type MetricRetriedTestRow struct {
	TestID      string   `json:"test_id"`
	FullTitle   string   `json:"full_title"`
	Repository  string   `json:"repository"`
	DisplayName string   `json:"display_name"`
	RetryCount  int      `json:"retry_count"`
	RunsCount   int      `json:"runs_count"`
	Lanes       []string `json:"lanes"`
	Href        string   `json:"href"`
}

// MetricReasonRow summarizes a top failure signature in the metric's stage.
type MetricReasonRow struct {
	SignatureID     string `json:"signature_id"`
	Category        string `json:"category"`
	CategoryClass   string `json:"category_class"`
	ShortSummary    string `json:"short_summary"`
	OccurrenceCount int    `json:"occurrence_count"`
	GroupCount      int    `json:"group_count"`
	Href            string `json:"href"`
}

// MetricFailedRunRow represents one recent failed report group in the metric's stage.
type MetricFailedRunRow struct {
	ReportGroupID string    `json:"report_group_id"`
	Repository    string    `json:"repository"`
	DisplayName   string    `json:"display_name"`
	Lane          string    `json:"lane"`
	Stage         string    `json:"stage"`
	Branch        string    `json:"branch"`
	CommitSHA     string    `json:"commit_sha"`
	ShortSHA      string    `json:"short_sha"`
	GHPRNumber    *int      `json:"gh_pr_number"`
	CreatedAt     time.Time `json:"created_at"`
	RunURL        string    `json:"run_url"`
	TestsFailed   int       `json:"tests_failed"`
	TestsTotal    int       `json:"tests_total"`
	DurationMs    *int64    `json:"duration_ms"`
}

// MetricDetailResponse is the wire shape for GET /api/v1/kpi/metrics/{metric}.
type MetricDetailResponse struct {
	ComputedAt         time.Time                              `json:"computed_at"`
	Metric             string                                 `json:"metric"`
	Slug               string                                 `json:"slug"`
	Filters            FilterParams                           `json:"filters"`
	FilterOptions      FilterOptions                          `json:"filter_options"`
	SampleSize         int                                    `json:"sample_size"`
	Notices            []string                               `json:"notices"`
	Degraded           bool                                   `json:"degraded"`
	Hero               PanelResult[MetricDetailHero]          `json:"hero"`
	WeeklyTrend        PanelResult[OverviewWeeklyTrendsPanel] `json:"weekly_trend"`
	FailureShareByRepo PanelResult[[]MetricRepoShareRow]      `json:"failure_share_by_repo"`
	Lanes              PanelResult[MetricLanesPanel]          `json:"lanes"`
	TopReasons         PanelResult[[]MetricReasonRow]         `json:"top_reasons"`
	FailedRuns         PanelResult[[]MetricFailedRunRow]      `json:"failed_runs"`
	RetriedTests       PanelResult[[]MetricRetriedTestRow]    `json:"retried_tests,omitempty"`
}

// ResolveMetricSlug maps a URL slug or canonical metric ID to (canonicalMetric, canonicalSlug, ok).
func ResolveMetricSlug(raw string) (metric string, slug string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "main-pass", MetricMainPassRate:
		return MetricMainPassRate, "main-pass", true
	case "first-try", MetricFirstTryTestRate:
		return MetricFirstTryTestRate, "first-try", true
	case "run-time", MetricPRRunTimeP50Ms:
		return MetricPRRunTimeP50Ms, "run-time", true
	default:
		return "", "", false
	}
}

// QueryMetricDetail computes GET /api/v1/kpi/metrics/{metric} using 1 outer conditional
// cache slot and concurrent 3s RunPanel sections.
func (s *Store) QueryMetricDetail(ctx context.Context, metricSlug string, f FilterParams) (MetricDetailResponse, error) {
	if s == nil || s.Pool == nil {
		return MetricDetailResponse{}, errors.New("kpi store pool is nil")
	}
	metric, slug, ok := ResolveMetricSlug(metricSlug)
	if !ok {
		return MetricDetailResponse{}, ErrNotFound
	}
	return cachedQueryConditional(ctx, s, filterCacheKey("metric-detail", f, slug), func(ctx context.Context) (MetricDetailResponse, bool, error) {
		resp, err := s.queryMetricDetailUncached(ctx, metric, slug, f)
		if err != nil {
			return MetricDetailResponse{}, false, err
		}
		return resp, !resp.Degraded, nil
	})
}

func (s *Store) queryMetricDetailUncached(
	ctx context.Context,
	metric, slug string,
	f FilterParams,
) (MetricDetailResponse, error) {
	refNow := s.effectiveRefNow(f)
	timeout := s.panelTimeout()
	stage := stageMain
	optScope := FilterScopeMain
	if metric == MetricPRRunTimeP50Ms {
		stage = "pr"
		optScope = FilterScopeRunTime
	}

	filterOpts, optErr := s.loadFilterOptionsScopedUncached(ctx, f, optScope)
	if optErr != nil {
		filterOpts = emptyFilterOptions()
	}

	var (
		heroPanel         PanelResult[MetricDetailHero]
		weeklyPanel       PanelResult[OverviewWeeklyTrendsPanel]
		sharePanel        PanelResult[[]MetricRepoShareRow]
		lanesPanel        PanelResult[MetricLanesPanel]
		reasonPanel       PanelResult[[]MetricReasonRow]
		runsPanel         PanelResult[[]MetricFailedRunRow]
		retriedTestsPanel PanelResult[[]MetricRetriedTestRow]
	)

	var wg sync.WaitGroup
	wg.Add(6)
	if metric == MetricFirstTryTestRate {
		wg.Add(1)
	}

	go func() {
		defer wg.Done()
		heroPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (MetricDetailHero, error) {
			return s.computeMetricHero(pCtx, metric, slug, f, refNow)
		})
	}()

	go func() {
		defer wg.Done()
		weeklyPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewWeeklyTrendsPanel, error) {
			return s.computeOverviewWeeklyTrends(pCtx, f, filterOpts.Repos, refNow, nil)
		})
	}()

	go func() {
		defer wg.Done()
		sharePanel = RunPanel(ctx, timeout, func(pCtx context.Context) ([]MetricRepoShareRow, error) {
			return s.computeMetricFailureShareByRepo(pCtx, metric, f)
		})
	}()

	go func() {
		defer wg.Done()
		lanesPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (MetricLanesPanel, error) {
			return s.computeMetricLanes(pCtx, metric, f, refNow)
		})
	}()

	go func() {
		defer wg.Done()
		reasonPanel = RunPanel(ctx, timeout, func(pCtx context.Context) ([]MetricReasonRow, error) {
			return s.computeMetricTopReasons(pCtx, stage, f)
		})
	}()

	go func() {
		defer wg.Done()
		runsPanel = RunPanel(ctx, timeout, func(pCtx context.Context) ([]MetricFailedRunRow, error) {
			return s.computeMetricFailedRuns(pCtx, metric, stage, f)
		})
	}()

	if metric == MetricFirstTryTestRate {
		go func() {
			defer wg.Done()
			retriedTestsPanel = RunPanel(ctx, timeout, func(pCtx context.Context) ([]MetricRetriedTestRow, error) {
				return s.computeMetricRetriedTests(pCtx, f)
			})
		}()
	}

	wg.Wait()

	sampleSize := 0
	if heroPanel.Data != nil {
		sampleSize = heroPanel.Data.SampleSize
	}

	degraded := optErr != nil ||
		heroPanel.Error != nil ||
		weeklyPanel.Error != nil ||
		sharePanel.Error != nil ||
		lanesPanel.Error != nil ||
		reasonPanel.Error != nil ||
		runsPanel.Error != nil ||
		retriedTestsPanel.Error != nil

	return MetricDetailResponse{
		ComputedAt:         s.now(),
		Metric:             metric,
		Slug:               slug,
		Filters:            f,
		FilterOptions:      filterOpts,
		SampleSize:         sampleSize,
		Notices:            []string{},
		Degraded:           degraded,
		Hero:               heroPanel,
		WeeklyTrend:        weeklyPanel,
		FailureShareByRepo: sharePanel,
		Lanes:              lanesPanel,
		TopReasons:         reasonPanel,
		FailedRuns:         runsPanel,
		RetriedTests:       retriedTestsPanel,
	}, nil
}

func (s *Store) computeMetricHero(
	ctx context.Context,
	metric, slug string,
	f FilterParams,
	refNow time.Time,
) (MetricDetailHero, error) {
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)
	targets, err := s.ResolveTargets(ctx, f.Repo, refNow)
	if err != nil {
		return MetricDetailHero{}, err
	}
	cur, err := s.queryWindowAggregateStats(ctx, f, f.CurFromDate, f.CurToDate, settledCutoff)
	if err != nil {
		return MetricDetailHero{}, err
	}
	prior, err := s.queryWindowAggregateStats(ctx, f, f.PriorFromDate, f.PriorToDate, settledCutoff)
	if err != nil {
		return MetricDetailHero{}, err
	}

	var title, def, sampleLabel string
	var val, priorVal *float64
	var numer, denom, sampleSize, priorSampleSize int

	switch metric {
	case MetricMainPassRate:
		title = "Main pass rate"
		def = "Share of attempt-1 main-branch CI lane runs that finished green."
		val = pctPtr(cur.mainLanesPassed, cur.mainLanesTotal)
		priorVal = pctPtr(prior.mainLanesPassed, prior.mainLanesTotal)
		numer, denom = cur.mainLanesPassed, cur.mainLanesTotal
		sampleSize, priorSampleSize = cur.mainLanesTotal, prior.mainLanesTotal
		sampleLabel = FormatFractionText(cur.mainLanesPassed, cur.mainLanesTotal, "main runs")
	case MetricFirstTryTestRate:
		title = "First-try test pass rate"
		def = "Share of attempt-1 main-branch test cases passing on their first attempt without retry."
		val = pctPtr(cur.firstTryPassed, cur.firstTryTotal)
		priorVal = pctPtr(prior.firstTryPassed, prior.firstTryTotal)
		numer, denom = cur.firstTryPassed, cur.firstTryTotal
		sampleSize, priorSampleSize = cur.firstTryTotal, prior.firstTryTotal
		sampleLabel = FormatFractionText(cur.firstTryPassed, cur.firstTryTotal, "tests")
	default: // MetricPRRunTimeP50Ms
		title = "PR run time (median)"
		def = "Median wall-clock duration (p50) across orchestrated PR E2E runs."
		val = ComputePRRunTimeMedian(cur.durP50Ms, cur.durSampleCount)
		priorVal = ComputePRRunTimeMedian(prior.durP50Ms, prior.durSampleCount)
		sampleSize, priorSampleSize = cur.durSampleCount, prior.durSampleCount
		denom = cur.durSampleCount
		sampleLabel = fmt.Sprintf("%s orchestrated PR %s", formatIntComma(cur.durSampleCount), pluralWord(cur.durSampleCount, "run", "runs"))
	}

	target := targets[metric]
	grade := GradeWithCounts(metric, val, target, numer, denom, sampleSize, priorVal, priorSampleSize, 0, "")
	return MetricDetailHero{
		Metric:         metric,
		Slug:           slug,
		Title:          title,
		Definition:     def,
		Value:          val,
		PriorValue:     priorVal,
		DisplayValue:   FormatMetricValue(metric, val),
		ComparisonText: FormatComparisonTextWithSamples(metric, val, sampleSize, priorVal, priorSampleSize),
		DirectionLabel: DirectionLabelWithSamples(metric, val, sampleSize, priorVal, priorSampleSize),
		Target:         target,
		TargetLabel:    target.Label,
		Grade:          grade,
		SampleSize:     sampleSize,
		SampleLabel:    sampleLabel,
	}, nil
}

func (s *Store) computeMetricFailureShareByRepo(ctx context.Context, metric string, f FilterParams) ([]MetricRepoShareRow, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	stage := stageMain
	if metric == MetricPRRunTimeP50Ms {
		stage = "pr"
	}
	var where strings.Builder
	fmt.Fprintf(&where, "m.stage = '%s' AND m.metric_date >= %s AND m.metric_date <= %s", stage, fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, false))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	rows, err := s.Pool.Query(ctx, `
		SELECT m.repository,
		       COALESCE(SUM(m.attempt1_lanes_passed), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_total), 0)::integer,
		       COALESCE(SUM(m.attempt1_first_attempt_passed_count), 0)::integer,
		       COALESCE(SUM(m.attempt1_tests_run), 0)::integer,
		       COALESCE(SUM(m.duration_count), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String()+`
		 GROUP BY m.repository
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("metric share by repo: %w", err)
	}
	defer rows.Close()

	type rowRaw struct {
		repo  string
		count int
		total int
	}
	var raws []rowRaw
	grandCount := 0
	for rows.Next() {
		var repo string
		var lp, lt, fp, ft, dc int
		if err := rows.Scan(&repo, &lp, &lt, &fp, &ft, &dc); err != nil {
			return nil, err
		}
		var cnt, tot int
		switch metric {
		case MetricMainPassRate:
			cnt = max(0, lt-lp)
			tot = lt
		case MetricFirstTryTestRate:
			cnt = max(0, ft-fp)
			tot = ft
		default:
			cnt = dc
			tot = dc
		}
		if tot == 0 && cnt == 0 {
			continue
		}
		grandCount += cnt
		raws = append(raws, rowRaw{repo: repo, count: cnt, total: tot})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]MetricRepoShareRow, 0, len(raws))
	for _, r := range raws {
		share := 0.0
		if grandCount > 0 {
			share = float64(r.count) * 100.0 / float64(grandCount)
		}
		out = append(out, MetricRepoShareRow{
			Repository:   r.repo,
			DisplayName:  RepoDisplayName(r.repo),
			Count:        r.count,
			Total:        r.total,
			SharePercent: share,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Repository < out[j].Repository
	})
	return out, nil
}

func (s *Store) computeMetricLanes(ctx context.Context, metric string, f FilterParams, refNow time.Time) (MetricLanesPanel, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	stage := stageMain
	if metric == MetricPRRunTimeP50Ms {
		stage = "pr"
	}
	var where strings.Builder
	fmt.Fprintf(&where, "m.stage = '%s' AND m.metric_date >= %s AND m.metric_date <= %s", stage, fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, false))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	var items []MetricLaneRow
	unorchRepoSet := map[string]struct{}{}
	orchRepoSet := map[string]struct{}{}
	if metric == MetricPRRunTimeP50Ms {
		var durErr error
		items, unorchRepoSet, orchRepoSet, durErr = s.queryMetricDurationLaneRows(ctx, b, where.String(), stage, refNow)
		if durErr != nil {
			return MetricLanesPanel{}, durErr
		}
	} else {
		var passErr error
		items, passErr = s.queryMetricPassLaneRows(ctx, metric, b, where.String(), stage, refNow)
		if passErr != nil {
			return MetricLanesPanel{}, passErr
		}
	}

	perfectCount := 0
	for _, it := range items {
		if it.IsPerfect {
			perfectCount++
		}
	}

	var unorchestratedRepos []string
	if metric == MetricPRRunTimeP50Ms {
		for repo := range unorchRepoSet {
			if _, hasOrch := orchRepoSet[repo]; !hasOrch {
				unorchestratedRepos = append(unorchestratedRepos, RepoDisplayName(repo))
			}
		}
		sort.Strings(unorchestratedRepos)
	}

	sortMetricLaneRows(metric, items)

	return MetricLanesPanel{
		Items:               items,
		PerfectLanesCount:   perfectCount,
		TotalLanesCount:     len(items),
		UnorchestratedRepos: unorchestratedRepos,
	}, nil
}

func sortMetricLaneRows(metric string, items []MetricLaneRow) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if metric == MetricPRRunTimeP50Ms {
			if (a.Value == nil) != (b.Value == nil) {
				return a.Value != nil
			}
			if a.Value != nil && b.Value != nil && *a.Value != *b.Value {
				return *a.Value > *b.Value
			}
			if a.Repository != b.Repository {
				return a.Repository < b.Repository
			}
			return a.Lane < b.Lane
		}
		if a.IsLowSample != b.IsLowSample {
			return !a.IsLowSample
		}
		if (a.Value == nil) != (b.Value == nil) {
			return a.Value != nil
		}
		if a.Value != nil && b.Value != nil && *a.Value != *b.Value {
			return *a.Value < *b.Value // lowest pass rate first
		}
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		return a.Lane < b.Lane
	})
}

func (s *Store) queryMetricDurationLaneRows(
	ctx context.Context,
	b *sqlFilterBuilder,
	whereClause string,
	stage string,
	refNow time.Time,
) (items []MetricLaneRow, unorchRepoSet map[string]struct{}, orchRepoSet map[string]struct{}, err error) {
	items = []MetricLaneRow{}
	unorchRepoSet = map[string]struct{}{}
	orchRepoSet = map[string]struct{}{}
	rows, err := s.Pool.Query(ctx, `
			WITH lane_base AS (
				SELECT m.repository, m.lane,
				       COALESCE(SUM(m.total_runs), 0)::integer AS total_runs,
				       COALESCE(SUM(m.orchestrated_runs), 0)::integer AS orch_runs
			  FROM kpi_daily_lane_metrics m
			 WHERE `+whereClause+`
			 GROUP BY m.repository, m.lane
		),
		lane_dur AS (
			SELECT m.repository, m.lane,
			       PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY d.val) AS p50_ms,
			       COUNT(d.val)::integer AS sample_count
			  FROM kpi_daily_lane_metrics m
			 CROSS JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val)
			 WHERE `+whereClause+` AND d.val > 0
			 GROUP BY m.repository, m.lane
		)
		SELECT lb.repository, lb.lane, lb.total_runs, lb.orch_runs,
		       ld.p50_ms, COALESCE(ld.sample_count, 0)::integer
		  FROM lane_base lb
		  LEFT JOIN lane_dur ld ON ld.repository = lb.repository AND ld.lane = lb.lane
	`, b.args...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("metric lanes duration: %w", err)
	}
	defer rows.Close()

	type rawDurLane struct {
		repo, lane string
		sampleCnt  int
		val        *float64
	}
	var pending []rawDurLane
	for rows.Next() {
		var repo, lane string
		var totRuns, orchRuns, sampleCnt int
		var p50 *float64
		if err := rows.Scan(&repo, &lane, &totRuns, &orchRuns, &p50, &sampleCnt); err != nil {
			return nil, nil, nil, err
		}
		val := ComputePRRunTimeMedian(p50, sampleCnt)
		if orchRuns == 0 || sampleCnt == 0 || val == nil {
			if totRuns > 0 {
				unorchRepoSet[repo] = struct{}{}
			}
			continue
		}
		orchRepoSet[repo] = struct{}{}
		pending = append(pending, rawDurLane{repo: repo, lane: lane, sampleCnt: sampleCnt, val: val})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	rows.Close()

	targetCache := map[string]map[string]TargetSpec{}
	for _, r := range pending {
		targets, ok := targetCache[r.repo]
		if !ok {
			var tErr error
			targets, tErr = s.ResolveTargets(ctx, r.repo, refNow)
			if tErr != nil {
				return nil, nil, nil, fmt.Errorf("metric lanes targets %s: %w", r.repo, tErr)
			}
			targetCache[r.repo] = targets
		}
		grade := GradeWithCounts(MetricPRRunTimeP50Ms, r.val, targets[MetricPRRunTimeP50Ms], 0, r.sampleCnt, r.sampleCnt, nil, 0, 5, "")
		items = append(items, MetricLaneRow{
			Repository:     r.repo,
			DisplayName:    RepoDisplayName(r.repo),
			Lane:           r.lane,
			Stage:          stage,
			RunsCount:      r.sampleCnt,
			Value:          r.val,
			DisplayValue:   FormatMetricValue(MetricPRRunTimeP50Ms, r.val),
			Grade:          grade,
			IsLowSample:    r.sampleCnt > 0 && r.sampleCnt < 5,
			IsOrchestrated: true,
		})
	}
	return items, unorchRepoSet, orchRepoSet, nil
}

func (s *Store) queryMetricPassLaneRows(
	ctx context.Context,
	metric string,
	b *sqlFilterBuilder,
	whereClause string,
	stage string,
	refNow time.Time,
) ([]MetricLaneRow, error) {
	items := []MetricLaneRow{}
	rows, err := s.Pool.Query(ctx, `
		SELECT m.repository, m.lane,
		       COALESCE(SUM(m.attempt1_lanes_passed), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_total), 0)::integer,
		       COALESCE(SUM(m.attempt1_first_attempt_passed_count), 0)::integer,
		       COALESCE(SUM(m.attempt1_tests_run), 0)::integer,
		       COALESCE(SUM(m.orchestrated_runs), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+whereClause+`
		 GROUP BY m.repository, m.lane
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("metric lanes pass: %w", err)
	}
	defer rows.Close()

	type rawPassLane struct {
		repo, lane         string
		lp, lt, fp, ft, or int
	}
	var pending []rawPassLane
	for rows.Next() {
		var repo, lane string
		var lp, lt, fp, ft, orchRuns int
		if err := rows.Scan(&repo, &lane, &lp, &lt, &fp, &ft, &orchRuns); err != nil {
			return nil, err
		}
		pending = append(pending, rawPassLane{repo: repo, lane: lane, lp: lp, lt: lt, fp: fp, ft: ft, or: orchRuns})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	targetCache := map[string]map[string]TargetSpec{}
	for _, r := range pending {
		targets, ok := targetCache[r.repo]
		if !ok {
			var tErr error
			targets, tErr = s.ResolveTargets(ctx, r.repo, refNow)
			if tErr != nil {
				return nil, fmt.Errorf("metric lanes targets %s: %w", r.repo, tErr)
			}
			targetCache[r.repo] = targets
		}
		var passed, total, runs int
		var val *float64
		if metric == MetricFirstTryTestRate {
			passed, total, runs = r.fp, r.ft, r.lt
			val = pctPtr(r.fp, r.ft)
		} else {
			passed, total, runs = r.lp, r.lt, r.lt
			val = pctPtr(r.lp, r.lt)
		}
		if total == 0 && runs == 0 {
			continue
		}
		grade := GradeWithCounts(metric, val, targets[metric], passed, total, runs, nil, 0, 5, "")
		items = append(items, MetricLaneRow{
			Repository:     r.repo,
			DisplayName:    RepoDisplayName(r.repo),
			Lane:           r.lane,
			Stage:          stage,
			RunsCount:      runs,
			PassedCount:    passed,
			FailedCount:    max(0, total-passed),
			TotalCount:     total,
			Value:          val,
			DisplayValue:   FormatMetricValue(metric, val),
			Grade:          grade,
			IsPerfect:      val != nil && *val >= 100.0-1e-9 && runs >= 5,
			IsLowSample:    runs > 0 && runs < 5,
			IsOrchestrated: r.or > 0,
		})
	}
	return items, nil
}
func (s *Store) computeMetricTopReasons(ctx context.Context, stage string, f FilterParams) ([]MetricReasonRow, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	fScoped := f
	if stage != "" {
		fScoped.Stage = stage
	}
	where := fmt.Sprintf("m.metric_date >= %s AND m.metric_date <= %s AND m.occurrence_count > 0%s",
		fromPH, toPH, b.appendSignatureExecFilters("m", fScoped))

	rows, err := s.Pool.Query(ctx, `
		WITH RECURSIVE
		rollups AS (
			SELECT m.signature_id, m.occurrence_count, m.report_group_id
			  FROM kpi_group_signature_rollups m
			 WHERE `+where+`
		),
		`+sigRootCTEsBodySQL("WHERE fs.id IN (SELECT DISTINCT signature_id FROM rollups)")+`
		SELECT
			sr.canonical_id::text AS canonical_id,
			c.error_class,
			c.normalized_message,
			COALESCE(SUM(r.occurrence_count), 0)::integer AS occ,
			ARRAY_AGG(DISTINCT r.report_group_id) AS group_ids
		  FROM rollups r
		  JOIN sig_root sr ON sr.sig_id = r.signature_id
		  JOIN failure_signatures c ON c.id = sr.canonical_id
		 GROUP BY canonical_id, c.error_class, c.normalized_message
		 ORDER BY occ DESC, canonical_id ASC
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("metric top reasons: %w", err)
	}
	defer rows.Close()

	// Daily rollups split groups per platform and signature, so summing group_count
	// double counts; union report group IDs per displayed reason instead.
	grouped := map[string]*MetricReasonRow{}
	groupIDs := map[string]map[uuid.UUID]struct{}{}
	order := []string{}
	for rows.Next() {
		var sigID, normMsg string
		var errCls *string
		var occ int
		var gids []uuid.UUID
		if err := rows.Scan(&sigID, &errCls, &normMsg, &occ, &gids); err != nil {
			return nil, err
		}
		cat, catCls, shortSum := ClassifyAndSummarizeFailure(errCls, normMsg)
		key := CoreSignatureKey(errCls, normMsg)
		if key == "" {
			key = sigID
		}
		for _, gid := range gids {
			addToSet(groupIDs, key, gid)
		}
		if existing := grouped[key]; existing != nil {
			existing.OccurrenceCount += occ
			continue
		}
		grouped[key] = &MetricReasonRow{
			SignatureID:     sigID,
			Category:        cat,
			CategoryClass:   catCls,
			ShortSummary:    shortSum,
			OccurrenceCount: occ,
			Href:            "/kpi/failures/" + sigID,
		}
		order = append(order, key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]MetricReasonRow, 0, len(order))
	for _, k := range order {
		row := *grouped[k]
		row.GroupCount = len(groupIDs[k])
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].OccurrenceCount != out[j].OccurrenceCount {
			return out[i].OccurrenceCount > out[j].OccurrenceCount
		}
		return out[i].SignatureID < out[j].SignatureID
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}

func buildMetricFailedRunsQuery(metric, stage string, f FilterParams) (string, []any) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	orderBy := "gr.group_created_at DESC, gr.report_group_id DESC"
	if metric == MetricPRRunTimeP50Ms {
		fmt.Fprintf(&where, "gr.stage = 'pr' AND gr.is_completed = true AND gr.has_orchestration = true AND gr.total_duration_ms IS NOT NULL AND gr.total_duration_ms > 0 AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
		orderBy = "gr.total_duration_ms DESC, gr.group_created_at DESC, gr.report_group_id DESC"
	} else {
		fmt.Fprintf(&where, "gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
		if stage != "" {
			stagePH := b.add(stage)
			fmt.Fprintf(&where, " AND gr.stage = %s", stagePH)
		}
	}
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	query := `
		SELECT
			gr.report_group_id,
			gr.repository,
			gr.lane,
			gr.stage,
			COALESCE(rg.branch, ''),
			COALESCE(rg.run_group, ''),
			gr.commit_sha,
			gr.gh_run_id,
			gr.gh_run_attempt,
			gr.gh_pr_number,
			gr.group_created_at,
			gr.tests_failed,
			gr.tests_total,
			gr.total_duration_ms
		  FROM kpi_group_rollups gr
		  JOIN report_groups rg ON rg.id = gr.report_group_id
		 WHERE ` + where.String() + `
		 ORDER BY ` + orderBy + `
		 LIMIT 20
	`
	return query, b.args
}

func (s *Store) computeMetricFailedRuns(ctx context.Context, metric, stage string, f FilterParams) ([]MetricFailedRunRow, error) {
	query, args := buildMetricFailedRunsQuery(metric, stage, f)
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("metric failed runs: %w", err)
	}
	defer rows.Close()

	out := []MetricFailedRunRow{}
	for rows.Next() {
		var gid uuid.UUID
		var repo, lane, stg, rawBranch, runGroup, sha, ghRunID, ghAttempt string
		var prNum *int
		var createdAt time.Time
		var testsFailed, testsTotal int
		var durMs *int64
		if err := rows.Scan(
			&gid, &repo, &lane, &stg, &rawBranch, &runGroup, &sha, &ghRunID, &ghAttempt,
			&prNum, &createdAt, &testsFailed, &testsTotal, &durMs,
		); err != nil {
			return nil, err
		}
		shortSHA := sha
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}
		out = append(out, MetricFailedRunRow{
			ReportGroupID: gid.String(),
			Repository:    repo,
			DisplayName:   RepoDisplayName(repo),
			Lane:          lane,
			Stage:         stg,
			Branch:        stripBranchRefPrefix(rawBranch),
			CommitSHA:     sha,
			ShortSHA:      shortSHA,
			GHPRNumber:    prNum,
			CreatedAt:     createdAt,
			RunURL:        buildRunURL(repo, rawBranch, sha, lane, runGroup, ghRunID, ghAttempt),
			TestsFailed:   testsFailed,
			TestsTotal:    testsTotal,
			DurationMs:    durMs,
		})
	}
	return out, rows.Err()
}

func buildMetricRetriedTestsQuery(f FilterParams) (string, []any) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var groupWhere strings.Builder
	fmt.Fprintf(&groupWhere, "gr.stage = 'main' AND gr.is_attempt1 = true AND gr.metric_date >= %s AND gr.metric_date <= %s", fromPH, toPH)
	groupWhere.WriteString(b.appendCommonFilters("gr", f, false))
	groupWhere.WriteString(appendPlatformScope(b, "gr", f.Platform))

	reportGroupJoin := ""
	outerWhere := "tc.retry_count > 0 AND tc.test_id IS NOT NULL"
	if f.Platform != "" {
		platPH := b.add(f.Platform)
		reportGroupJoin = "\n\t\t  JOIN report_groups rg ON rg.id = gr.report_group_id"
		outerWhere += " AND COALESCE(NULLIF(r.platform, ''), NULLIF(rg.platform, ''), '') = " + platPH
	}

	// Cap scanned main groups before joining reports/suites/test_cases on wide windows.
	query := `
		WITH candidate_groups AS (
			SELECT gr.report_group_id, gr.repository, gr.lane
			  FROM kpi_group_rollups gr
			 WHERE ` + groupWhere.String() + `
			 ORDER BY gr.group_created_at DESC, gr.report_group_id DESC
			 LIMIT 500
		)
		SELECT
			tc.test_id::text,
			t.full_title,
			gr.repository,
			COUNT(*)::integer AS retry_count,
			COUNT(DISTINCT gr.report_group_id)::integer AS runs_count,
			COALESCE(ARRAY_AGG(DISTINCT gr.lane ORDER BY gr.lane), '{}'::text[]) AS lanes
		  FROM candidate_groups gr` + reportGroupJoin + `
		  JOIN reports r ON r.report_group_id = gr.report_group_id
		  JOIN suites s ON s.report_id = r.id
		  JOIN test_cases tc ON tc.suite_id = s.id
		  JOIN tests t ON t.id = tc.test_id
		 WHERE ` + outerWhere + `
		 GROUP BY tc.test_id, t.full_title, gr.repository
		 ORDER BY retry_count DESC, runs_count DESC, tc.test_id ASC
		 LIMIT 15
	`
	return query, b.args
}

func (s *Store) computeMetricRetriedTests(ctx context.Context, f FilterParams) ([]MetricRetriedTestRow, error) {
	query, args := buildMetricRetriedTestsQuery(f)
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("metric retried tests: %w", err)
	}
	defer rows.Close()

	out := []MetricRetriedTestRow{}
	for rows.Next() {
		var row MetricRetriedTestRow
		if err := rows.Scan(&row.TestID, &row.FullTitle, &row.Repository, &row.RetryCount, &row.RunsCount, &row.Lanes); err != nil {
			return nil, err
		}
		row.DisplayName = RepoDisplayName(row.Repository)
		row.Lanes = ensureNonNilSlice(row.Lanes)
		row.Href = "/kpi/tests/" + row.TestID
		out = append(out, row)
	}
	return out, rows.Err()
}
