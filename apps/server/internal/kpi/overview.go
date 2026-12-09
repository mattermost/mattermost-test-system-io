package kpi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// OverviewHealthRollup summarizes how many of the 5 headline KPIs are on track, at risk, or off track.
type OverviewHealthRollup struct {
	OnTrack       int    `json:"on_track"`
	AtRisk        int    `json:"at_risk"`
	OffTrack      int    `json:"off_track"`
	NotApplicable int    `json:"not_applicable"`
	PeriodLabel   string `json:"period_label"`
	SummaryText   string `json:"summary_text"`
}

// OverviewKpiCard represents one graded headline KPI card on GET /api/v1/kpi/overview.
type OverviewKpiCard struct {
	Metric         string      `json:"metric"`
	Slug           string      `json:"slug"`
	Title          string      `json:"title"`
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
	Sparkline      []*float64  `json:"sparkline"`
	Href           string      `json:"href"`
	Subtext        string      `json:"subtext,omitempty"`
}

// OverviewCardsPanel bundles the 5 graded KPI cards and health rollup strip.
type OverviewCardsPanel struct {
	Cards        []OverviewKpiCard    `json:"cards"`
	HealthRollup OverviewHealthRollup `json:"health_rollup"`
	totalRunsAll int
}

// RepoWeeklyTrendSeries holds weekly trend points for one repository.
type RepoWeeklyTrendSeries struct {
	Repository  string             `json:"repository"`
	DisplayName string             `json:"display_name"`
	Series      []WeeklyTrendPoint `json:"series"`
}

// OverviewWeeklyTrendsPanel holds overall + per-repo weekly trend series across all 5 metrics.
type OverviewWeeklyTrendsPanel struct {
	Overall []WeeklyTrendPoint      `json:"overall"`
	ByRepo  []RepoWeeklyTrendSeries `json:"by_repo"`
}

// OverviewMoMCell holds one metric's value and grade for one calendar month.
type OverviewMoMCell struct {
	Metric       string      `json:"metric"`
	Value        *float64    `json:"value"`
	DisplayValue string      `json:"display_value"`
	SampleSize   int         `json:"sample_size"`
	Grade        GradeResult `json:"grade"`
}

// OverviewMoMRow represents one UTC calendar month row in the 3-month MoM table.
type OverviewMoMRow struct {
	MonthKey   string            `json:"month_key"`
	MonthLabel string            `json:"month_label"`
	IsCurrent  bool              `json:"is_current"`
	IsPartial  bool              `json:"is_partial"`
	Metrics    []OverviewMoMCell `json:"metrics"`
}

// OverviewMoMPanel holds the trailing 3-month month-over-month comparison table.
type OverviewMoMPanel struct {
	Months []OverviewMoMRow `json:"months"`
}

// OverviewScorecardRow summarizes all 5 KPIs for one repository.
type OverviewScorecardRow struct {
	Repository       string      `json:"repository"`
	DisplayName      string      `json:"display_name"`
	IsOrchestrated   bool        `json:"is_orchestrated"`
	RunsCount        int         `json:"runs_count"`
	MainPassRate     GradeResult `json:"main_pass_rate"`
	FirstTryTestRate GradeResult `json:"first_try_test_rate"`
	PRFalseRedRate   GradeResult `json:"pr_false_red_rate"`
	FlakyTestRate    GradeResult `json:"flaky_test_rate"`
	PRRunTimeP50Ms   GradeResult `json:"pr_run_time_p50_ms"`
	Href             string      `json:"href"`
}

// OverviewScorecardPanel wraps the per-repository scorecard table.
type OverviewScorecardPanel struct {
	Repos []OverviewScorecardRow `json:"repos"`
}

// OverviewTopFailureItem summarizes one top recurring failure pattern on Overview.
type OverviewTopFailureItem struct {
	SignatureID     string   `json:"signature_id"`
	Category        string   `json:"category"`
	CategoryClass   string   `json:"category_class"`
	ShortSummary    string   `json:"short_summary"`
	State           string   `json:"state"`
	OccurrenceCount int      `json:"occurrence_count"`
	RatePer1k       *float64 `json:"rate_per_1k"`
	AffectedRunPct  *float64 `json:"affected_run_pct,omitempty"`
	TrendDirection  string   `json:"trend_direction"`
	Href            string   `json:"href"`
}

// OverviewTopFailuresPanel holds the top failure patterns action card.
type OverviewTopFailuresPanel struct {
	Items      []OverviewTopFailureItem `json:"items"`
	TotalCount int                      `json:"total_count"`
	Href       string                   `json:"href"`
}

// OverviewTopFlakyItem summarizes one top flaky test on Overview.
type OverviewTopFlakyItem struct {
	TestID           string  `json:"test_id"`
	FullTitle        string  `json:"full_title"`
	Repository       string  `json:"repository"`
	FlakyCommitCount int     `json:"flaky_commit_count"`
	TotalCommitCount int     `json:"total_commit_count"`
	TotalRuns        int     `json:"total_runs"`
	FlakeRate        float64 `json:"flake_rate"`
	ImpactScore      int     `json:"impact_score"`
	LastRunURL       string  `json:"last_run_url,omitempty"`
	Href             string  `json:"href"`
}

// OverviewTopFlakyPanel holds the top flaky tests action card.
type OverviewTopFlakyPanel struct {
	Items      []OverviewTopFlakyItem `json:"items"`
	TotalCount int                    `json:"total_count"`
	Href       string                 `json:"href"`
}

// OverviewTriagePanel holds the AI triage verdicts summary action card.
type OverviewTriagePanel struct {
	TotalVerdicts    int                 `json:"total_verdicts"`
	TriagedPRs       int                 `json:"triaged_prs"`
	UnblockedCount   int                 `json:"unblocked_count"`
	BlockedCount     int                 `json:"blocked_count"`
	NeedsReviewCount int                 `json:"needs_review_count"`
	ConflictCount    int                 `json:"conflict_count"`
	ReuseRate        *float64            `json:"reuse_rate"`
	Reasons          []TriageReasonCount `json:"reasons,omitempty"`
	UnblockReasons   []TriageReasonCount `json:"unblock_reasons"`
	BlockReasons     []TriageReasonCount `json:"block_reasons"`
	Href             string              `json:"href"`
}

// OverviewResponse is the wire shape for GET /api/v1/kpi/overview.
type OverviewResponse struct {
	ComputedAt        time.Time                              `json:"computed_at"`
	Filters           FilterParams                           `json:"filters"`
	HighlightedMetric string                                 `json:"highlighted_metric"`
	SampleSize        int                                    `json:"sample_size"`
	FilterOptions     FilterOptions                          `json:"filter_options"`
	Notices           []string                               `json:"notices"`
	Degraded          bool                                   `json:"degraded"`
	Cards             PanelResult[OverviewCardsPanel]        `json:"cards"`
	WeeklyTrends      PanelResult[OverviewWeeklyTrendsPanel] `json:"weekly_trends"`
	MoMTable          PanelResult[OverviewMoMPanel]          `json:"mom_table"`
	Scorecard         PanelResult[OverviewScorecardPanel]    `json:"scorecard"`
	TopFailures       PanelResult[OverviewTopFailuresPanel]  `json:"top_failures"`
	TopFlaky          PanelResult[OverviewTopFlakyPanel]     `json:"top_flaky"`
	TriageSummary     PanelResult[OverviewTriagePanel]       `json:"triage_summary"`
}

// QueryOverview computes GET /api/v1/kpi/overview using 1 outer conditional cache/bulkhead
// slot and 7 concurrent 3s RunPanel sections that degrade independently without poisoning cache.
func (s *Store) QueryOverview(
	ctx context.Context,
	f FilterParams,
	highlightedMetric string,
) (OverviewResponse, error) {
	if s == nil || s.Pool == nil {
		return OverviewResponse{}, errors.New("kpi store pool is nil")
	}
	var notices []string
	highlightedMetric = SanitizeEnumParam("metric", highlightedMetric, MetricMainPassRate,
		[]string{
			MetricMainPassRate, MetricFirstTryTestRate, MetricPRFalseRedRate,
			MetricFlakyTestRate, MetricPRRunTimeP50Ms,
		},
		map[string]string{
			"main-pass": MetricMainPassRate,
			"first-try": MetricFirstTryTestRate,
			"false-red": MetricPRFalseRedRate,
			"flaky":     MetricFlakyTestRate,
			"run-time":  MetricPRRunTimeP50Ms,
		}, &notices)

	res, err := cachedQueryConditional(ctx, s, filterCacheKey("overview", f, highlightedMetric), func(ctx context.Context) (OverviewResponse, bool, error) {
		ov, computeErr := s.queryOverviewUncached(ctx, f, highlightedMetric)
		if computeErr != nil {
			return OverviewResponse{}, false, computeErr
		}
		return ov, !ov.Degraded, nil
	})
	if err != nil {
		return OverviewResponse{}, err
	}
	res.Notices = notices
	return res, nil
}

func (s *Store) panelTimeout() time.Duration {
	if s != nil && s.PanelTimeout > 0 {
		return s.PanelTimeout
	}
	return DefaultPanelTimeout
}

func (s *Store) queryOverviewUncached(
	ctx context.Context,
	f FilterParams,
	highlightedMetric string,
) (OverviewResponse, error) {
	refNow := s.effectiveRefNow(f)
	timeout := s.panelTimeout()

	filterOpts, optErr := s.loadFilterOptionsScopedUncached(ctx, f, FilterScopeAll)
	if optErr != nil {
		filterOpts = emptyFilterOptions()
	}

	trendLoader := newSharedWeeklyTrend(ctx, timeout, s.queryWeeklyTrendUncached)

	var (
		cardsPanel     PanelResult[OverviewCardsPanel]
		weeklyPanel    PanelResult[OverviewWeeklyTrendsPanel]
		momPanel       PanelResult[OverviewMoMPanel]
		scorecardPanel PanelResult[OverviewScorecardPanel]
		failuresPanel  PanelResult[OverviewTopFailuresPanel]
		flakyPanel     PanelResult[OverviewTopFlakyPanel]
		triagePanel    PanelResult[OverviewTriagePanel]
	)

	var wg sync.WaitGroup
	wg.Add(7)

	go func() {
		defer wg.Done()
		cardsPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewCardsPanel, error) {
			return s.computeOverviewCards(pCtx, f, refNow, trendLoader)
		})
	}()

	go func() {
		defer wg.Done()
		weeklyPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewWeeklyTrendsPanel, error) {
			return s.computeOverviewWeeklyTrends(pCtx, f, filterOpts.Repos, refNow, trendLoader)
		})
	}()

	go func() {
		defer wg.Done()
		momPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewMoMPanel, error) {
			return s.computeOverviewMoM(pCtx, f, refNow)
		})
	}()

	go func() {
		defer wg.Done()
		scorecardPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewScorecardPanel, error) {
			return s.computeOverviewScorecard(pCtx, f, refNow)
		})
	}()

	go func() {
		defer wg.Done()
		failuresPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewTopFailuresPanel, error) {
			return s.computeOverviewTopFailures(pCtx, f)
		})
	}()

	go func() {
		defer wg.Done()
		flakyPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewTopFlakyPanel, error) {
			return s.computeOverviewTopFlaky(pCtx, f)
		})
	}()

	go func() {
		defer wg.Done()
		triagePanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewTriagePanel, error) {
			return s.computeOverviewTriage(pCtx, f)
		})
	}()

	wg.Wait()

	degraded := optErr != nil ||
		cardsPanel.Error != nil ||
		weeklyPanel.Error != nil ||
		momPanel.Error != nil ||
		scorecardPanel.Error != nil ||
		failuresPanel.Error != nil ||
		flakyPanel.Error != nil ||
		triagePanel.Error != nil

	sampleSize := 0
	if cardsPanel.Data != nil {
		sampleSize = cardsPanel.Data.totalRunsAll
		// If totalRunsAll is 0, fall back to max card sampleSize when available.
		if sampleSize == 0 {
			for _, c := range cardsPanel.Data.Cards {
				if c.SampleSize > sampleSize {
					sampleSize = c.SampleSize
				}
			}
		}
	}

	return OverviewResponse{
		ComputedAt:        s.now(),
		Filters:           f,
		HighlightedMetric: highlightedMetric,
		SampleSize:        sampleSize,
		FilterOptions:     filterOpts,
		Notices:           []string{},
		Degraded:          degraded,
		Cards:             cardsPanel,
		WeeklyTrends:      weeklyPanel,
		MoMTable:          momPanel,
		Scorecard:         scorecardPanel,
		TopFailures:       failuresPanel,
		TopFlaky:          flakyPanel,
		TriageSummary:     triagePanel,
	}, nil
}

type windowAggregateStats struct {
	mainLanesPassed  int
	mainLanesTotal   int
	mainRunsTotal    int
	firstTryPassed   int
	firstTryTotal    int
	prFalseRedCount  int
	prSettledRed     int
	flakyCount       int
	flakyTotalTested int
	durP50Ms         *float64
	durSampleCount   int
	totalRunsAll     int
}

type prFalseRedQueryFn func(ctx context.Context, f FilterParams, fromDate, toDate, settledCutoff time.Time) (int, int, error)

func (s *Store) queryPRFalseRedRateForDatesPool(ctx context.Context, f FilterParams, fromDate, toDate, settledCutoff time.Time) (int, int, error) {
	return s.queryPRFalseRedRateForDates(ctx, s.Pool, f, fromDate, toDate, settledCutoff)
}

func (s *Store) queryWindowAggregateStats(
	ctx context.Context,
	f FilterParams,
	fromDate, toDate, settledCutoff time.Time,
) (windowAggregateStats, error) {
	return s.queryWindowAggregateStatsWith(ctx, s.Pool, s.queryPRFalseRedRateForDatesPool, f, fromDate, toDate, settledCutoff)
}

func (s *Store) queryWindowAggregateStatsWith(
	ctx context.Context,
	q dbQuerier,
	prFalseRedFn prFalseRedQueryFn,
	f FilterParams,
	fromDate, toDate, settledCutoff time.Time,
) (windowAggregateStats, error) {
	var out windowAggregateStats

	// 1. Main pass rate, first-try rate, total runs.
	bm := &sqlFilterBuilder{}
	mFrom := bm.add(fromDate)
	mTo := bm.add(toDate)
	var mWhere strings.Builder
	fmt.Fprintf(&mWhere, "m.metric_date >= %s AND m.metric_date <= %s", mFrom, mTo)
	mWhere.WriteString(bm.appendCommonFilters("m", f, true))
	mWhere.WriteString(appendPlatformScope(bm, "m", f.Platform))

	err := q.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(m.attempt1_lanes_passed) FILTER (WHERE m.stage = 'main'), 0)::integer,
			COALESCE(SUM(m.attempt1_lanes_total) FILTER (WHERE m.stage = 'main'), 0)::integer,
			COALESCE(SUM(m.total_runs) FILTER (WHERE m.stage = 'main'), 0)::integer,
			COALESCE(SUM(m.attempt1_first_attempt_passed_count) FILTER (WHERE m.stage = 'main'), 0)::integer,
			COALESCE(SUM(m.attempt1_tests_run) FILTER (WHERE m.stage = 'main'), 0)::integer,
			COALESCE(SUM(m.total_runs), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+mWhere.String(),
		bm.args...,
	).Scan(
		&out.mainLanesPassed, &out.mainLanesTotal, &out.mainRunsTotal,
		&out.firstTryPassed, &out.firstTryTotal, &out.totalRunsAll,
	)
	if err != nil {
		return out, fmt.Errorf("overview main agg: %w", err)
	}

	// 2. PR duration median.
	bd := &sqlFilterBuilder{}
	dFrom := bd.add(fromDate)
	dTo := bd.add(toDate)
	var dWhere strings.Builder
	fmt.Fprintf(&dWhere, "m.stage = 'pr' AND m.metric_date >= %s AND m.metric_date <= %s", dFrom, dTo)
	dWhere.WriteString(bd.appendCommonFilters("m", f, true))
	dWhere.WriteString(appendPlatformScope(bd, "m", f.Platform))

	err = q.QueryRow(ctx, `
		SELECT
			PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY d.val),
			COUNT(d.val)::integer
		  FROM kpi_daily_lane_metrics m
		 CROSS JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val)
		 WHERE `+dWhere.String(),
		bd.args...,
	).Scan(&out.durP50Ms, &out.durSampleCount)
	if err != nil {
		return out, fmt.Errorf("overview duration agg: %w", err)
	}

	// 3. Settled PR false-red rate (intrinsically PR-stage; empty when another stage is requested).
	if (f.Stage == "" || f.Stage == "pr") && prFalseRedFn != nil {
		falseRed, settledRed, err := prFalseRedFn(ctx, f, fromDate, toDate, settledCutoff)
		if err != nil {
			return out, err
		}
		out.prFalseRedCount = falseRed
		out.prSettledRed = settledRed
	}

	// 4. Flaky test rate.
	fc, tt, _, err := s.queryFlakyRateAgg(ctx, q, f, fromDate, toDate)
	if err != nil {
		return out, err
	}
	out.flakyCount = fc
	out.flakyTotalTested = tt

	return out, nil
}

type sharedWeeklyTrend struct {
	once      sync.Once
	done      chan struct{}
	parentCtx context.Context
	timeout   time.Duration
	fetch     func(context.Context, FilterParams) ([]WeeklyTrendPoint, error)
	points    []WeeklyTrendPoint
	err       error
}

func newSharedWeeklyTrend(
	parentCtx context.Context,
	timeout time.Duration,
	fetch func(context.Context, FilterParams) ([]WeeklyTrendPoint, error),
) *sharedWeeklyTrend {
	return &sharedWeeklyTrend{
		done:      make(chan struct{}),
		parentCtx: parentCtx,
		timeout:   timeout,
		fetch:     fetch,
	}
}

func (sh *sharedWeeklyTrend) load(ctx context.Context, f FilterParams) ([]WeeklyTrendPoint, error) {
	sh.once.Do(func() {
		sparkFrom := truncateToUTCWeekMonday(f.CurToDate).AddDate(0, 0, -12*7)
		unionFrom := sparkFrom
		if !f.CurFromDate.IsZero() {
			if fromDay := utcDate(f.CurFromDate); fromDay.Before(unionFrom) {
				unionFrom = fromDay
			}
		}
		unionFilter := f
		unionFilter.CurFromDate = unionFrom

		go func() {
			defer close(sh.done)
			defer func() {
				if r := recover(); r != nil {
					sh.err = fmt.Errorf("shared weekly trend panic: %v", r)
				}
			}()
			wCtx, cancel := context.WithTimeout(sh.parentCtx, sh.timeout)
			defer cancel()
			sh.points, sh.err = sh.fetch(wCtx, unionFilter)
		}()
	})
	select {
	case <-sh.done:
		return sh.points, sh.err
	default:
	}
	select {
	case <-sh.done:
		return sh.points, sh.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func needsW0LeftClip(f FilterParams) bool {
	if f.CurFromDate.IsZero() {
		return false
	}
	fromDay := utcDate(f.CurFromDate)
	if !f.CurToDate.IsZero() && fromDay.After(utcDate(f.CurToDate)) {
		return false
	}
	sparkFrom := truncateToUTCWeekMonday(f.CurToDate).AddDate(0, 0, -12*7)
	w0 := truncateToUTCWeekMonday(fromDay)
	return fromDay.After(sparkFrom) && fromDay.After(w0)
}

func (sh *sharedWeeklyTrend) loadOverall(ctx context.Context, f FilterParams, refNow time.Time) ([]WeeklyTrendPoint, error) {
	unionPoints, err := sh.load(ctx, f)
	if err != nil {
		return nil, err
	}
	overall := sliceOverallTrendPoints(unionPoints, f, refNow)
	if len(overall) > 0 && needsW0LeftClip(f) {
		// Recompute only the left-clipped boundary week w0 so pre-window days [w0 .. CurFromDate-1] never leak into overall[0].
		fromDay := utcDate(f.CurFromDate)
		w0End := truncateToUTCWeekMonday(fromDay).AddDate(0, 0, 6)
		if !f.CurToDate.IsZero() {
			if curTo := utcDate(f.CurToDate); w0End.After(curTo) {
				w0End = curTo
			}
		}
		w0Filter := f
		w0Filter.CurFromDate = fromDay
		w0Filter.CurToDate = w0End
		w0Pts, err := sh.fetch(ctx, w0Filter)
		if err != nil {
			return nil, err
		}
		if len(w0Pts) > 0 {
			overall[0] = w0Pts[0]
		}
	}
	return overall, nil
}

func sliceSparkPoints(unionPoints []WeeklyTrendPoint, curToDate time.Time) []WeeklyTrendPoint {
	sparkFromKey := truncateToUTCWeekMonday(curToDate).AddDate(0, 0, -12*7).Format("2006-01-02")
	sparkPoints := make([]WeeklyTrendPoint, 0, 13)
	for _, pt := range unionPoints {
		if pt.WeekStart >= sparkFromKey {
			sparkPoints = append(sparkPoints, pt)
		}
	}
	if len(sparkPoints) > 13 {
		sparkPoints = sparkPoints[len(sparkPoints)-13:]
	}
	return sparkPoints
}

func sliceOverallTrendPoints(unionPoints []WeeklyTrendPoint, f FilterParams, refNow time.Time) []WeeklyTrendPoint {
	sparkFrom := truncateToUTCWeekMonday(f.CurToDate).AddDate(0, 0, -12*7)
	if f.CurFromDate.IsZero() {
		return append([]WeeklyTrendPoint(nil), unionPoints...)
	}
	fromDay := utcDate(f.CurFromDate)
	if !f.CurToDate.IsZero() && fromDay.After(utcDate(f.CurToDate)) {
		return []WeeklyTrendPoint{}
	}
	if !fromDay.After(sparkFrom) {
		return append([]WeeklyTrendPoint(nil), unionPoints...)
	}
	firstWeekKey := truncateToUTCWeekMonday(fromDay).Format("2006-01-02")
	overall := make([]WeeklyTrendPoint, 0, len(unionPoints))
	for _, pt := range unionPoints {
		if pt.WeekStart >= firstWeekKey {
			overall = append(overall, pt)
		}
	}
	if len(overall) > 0 {
		if curMetas := BuildUTCMondayWeeks(fromDay, f.CurToDate, refNow); len(curMetas) > 0 {
			overall[0].IsPartial = curMetas[0].IsPartial
			overall[0].BucketLabel = curMetas[0].BucketLabel
		}
	}
	return overall
}

func (s *Store) computeOverviewCards(
	ctx context.Context,
	f FilterParams,
	refNow time.Time,
	trendLoader *sharedWeeklyTrend,
) (OverviewCardsPanel, error) {
	return s.computeOverviewCardsWith(ctx, s.Pool, s.queryPRFalseRedRateForDatesPool, f, refNow, trendLoader)
}

func (s *Store) computeOverviewCardsWith(
	ctx context.Context,
	q dbQuerier,
	prFalseRedFn prFalseRedQueryFn,
	f FilterParams,
	refNow time.Time,
	trendLoader *sharedWeeklyTrend,
) (OverviewCardsPanel, error) {
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)
	targets, err := s.ResolveTargets(ctx, f.Repo, refNow)
	if err != nil {
		return OverviewCardsPanel{}, err
	}

	cur, err := s.queryWindowAggregateStatsWith(ctx, q, prFalseRedFn, f, f.CurFromDate, f.CurToDate, settledCutoff)
	if err != nil {
		return OverviewCardsPanel{}, err
	}
	prior, err := s.queryWindowAggregateStatsWith(ctx, q, prFalseRedFn, f, f.PriorFromDate, f.PriorToDate, settledCutoff)
	if err != nil {
		return OverviewCardsPanel{}, err
	}

	// Build 13-week trailing sparklines ending on f.CurToDate; omit sparklines if weekly trend fails
	// or approaches the panel deadline so RunPanel preserves the already-computed headline cards.
	sparkCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		margin := min(50*time.Millisecond, max(time.Millisecond, remaining/5))
		if remaining <= margin {
			cCtx, cancel := context.WithCancel(ctx)
			cancel()
			sparkCtx = cCtx
		} else {
			cCtx, cancel := context.WithDeadline(ctx, deadline.Add(-margin))
			defer cancel()
			sparkCtx = cCtx
		}
	}
	var sparkPoints []WeeklyTrendPoint
	if trendLoader != nil {
		if unionPoints, wErr := trendLoader.load(sparkCtx, f); wErr == nil {
			sparkPoints = sliceSparkPoints(unionPoints, f.CurToDate)
		}
	} else {
		sparkFrom := truncateToUTCWeekMonday(f.CurToDate).AddDate(0, 0, -12*7)
		sparkFilter := f
		sparkFilter.CurFromDate = sparkFrom
		if pts, wErr := s.queryWeeklyTrendUncached(sparkCtx, sparkFilter); wErr == nil {
			sparkPoints = pts
			if len(sparkPoints) > 13 {
				sparkPoints = sparkPoints[len(sparkPoints)-13:]
			}
		}
	}
	extractSpark := func(pick func(WeeklyTrendPoint) *float64) []*float64 {
		arr := make([]*float64, len(sparkPoints))
		for i, pt := range sparkPoints {
			arr[i] = pick(pt)
		}
		return arr
	}

	mainVal := pctPtr(cur.mainLanesPassed, cur.mainLanesTotal)
	mainPrior := pctPtr(prior.mainLanesPassed, prior.mainLanesTotal)
	firstTryVal := pctPtr(cur.firstTryPassed, cur.firstTryTotal)
	firstTryPrior := pctPtr(prior.firstTryPassed, prior.firstTryTotal)
	falseRedVal := pctPtr(cur.prFalseRedCount, cur.prSettledRed)
	falseRedPrior := pctPtr(prior.prFalseRedCount, prior.prSettledRed)
	flakyVal := pctPtr(cur.flakyCount, cur.flakyTotalTested)
	flakyPrior := pctPtr(prior.flakyCount, prior.flakyTotalTested)
	durVal := ComputePRRunTimeMedian(cur.durP50Ms, cur.durSampleCount)
	durPrior := ComputePRRunTimeMedian(prior.durP50Ms, prior.durSampleCount)

	makeCard := func(
		metric, slug, title string,
		val, priorVal *float64,
		numer, denom, sampleSize, priorSampleSize int,
		sampleLabel, href, subtext string,
		spark []*float64,
	) OverviewKpiCard {
		t := targets[metric]
		g := GradeWithCounts(metric, val, t, numer, denom, sampleSize, priorVal, priorSampleSize, 0, "")
		return OverviewKpiCard{
			Metric:         metric,
			Slug:           slug,
			Title:          title,
			Value:          val,
			PriorValue:     priorVal,
			DisplayValue:   FormatMetricValue(metric, val),
			ComparisonText: FormatComparisonTextWithSamples(metric, val, sampleSize, priorVal, priorSampleSize),
			DirectionLabel: DirectionLabelWithSamples(metric, val, sampleSize, priorVal, priorSampleSize),
			Target:         t,
			TargetLabel:    t.Label,
			Grade:          g,
			SampleSize:     sampleSize,
			SampleLabel:    sampleLabel,
			Sparkline:      spark,
			Href:           href,
			Subtext:        subtext,
		}
	}

	cards := []OverviewKpiCard{
		makeCard(
			MetricMainPassRate, "main-pass", "Main pass rate",
			mainVal, mainPrior, cur.mainLanesPassed, cur.mainLanesTotal, cur.mainLanesTotal, prior.mainLanesTotal,
			FormatFractionText(cur.mainLanesPassed, cur.mainLanesTotal, "main runs"),
			"/kpi/main-pass",
			"",
			extractSpark(func(p WeeklyTrendPoint) *float64 { return p.MainPassRate }),
		),
		makeCard(
			MetricFirstTryTestRate, "first-try", "First-try test pass rate",
			firstTryVal, firstTryPrior, cur.firstTryPassed, cur.firstTryTotal, cur.firstTryTotal, prior.firstTryTotal,
			FormatFractionText(cur.firstTryPassed, cur.firstTryTotal, "tests"),
			"/kpi/first-try",
			"",
			extractSpark(func(p WeeklyTrendPoint) *float64 { return p.FirstTryTestRate }),
		),
		makeCard(
			MetricPRFalseRedRate, "false-red", "PR false-red rate",
			falseRedVal, falseRedPrior, cur.prFalseRedCount, cur.prSettledRed, cur.prSettledRed, prior.prSettledRed,
			FormatFractionText(cur.prFalseRedCount, cur.prSettledRed, "settled red PR runs"),
			"/kpi/false-red",
			"",
			extractSpark(func(p WeeklyTrendPoint) *float64 { return p.PRFalseRedRate }),
		),
		makeCard(
			MetricFlakyTestRate, "flaky", "Flaky test rate",
			flakyVal, flakyPrior, cur.flakyCount, cur.flakyTotalTested, cur.flakyTotalTested, prior.flakyTotalTested,
			FormatFractionText(cur.flakyCount, cur.flakyTotalTested, "tested"),
			"/kpi/flaky",
			"",
			extractSpark(func(p WeeklyTrendPoint) *float64 { return p.FlakyTestRate }),
		),
		makeCard(
			MetricPRRunTimeP50Ms, "run-time", "PR run time (median)",
			durVal, durPrior, 0, cur.durSampleCount, cur.durSampleCount, prior.durSampleCount,
			fmt.Sprintf("%s orchestrated PR %s", formatIntComma(cur.durSampleCount), pluralWord(cur.durSampleCount, "run", "runs")),
			"/kpi/run-time",
			"",
			extractSpark(func(p WeeklyTrendPoint) *float64 { return p.E2EP50Ms }),
		),
	}

	var rollup OverviewHealthRollup
	rollup.PeriodLabel = "Last " + f.Window
	for _, c := range cards {
		switch c.Grade.Status {
		case GradeOnTrack:
			rollup.OnTrack++
		case GradeAtRisk:
			rollup.AtRisk++
		case GradeOffTrack:
			rollup.OffTrack++
		default:
			rollup.NotApplicable++
		}
	}
	rollup.SummaryText = fmt.Sprintf("%d on track · %d at risk · %d off track", rollup.OnTrack, rollup.AtRisk, rollup.OffTrack)

	return OverviewCardsPanel{
		Cards:        cards,
		HealthRollup: rollup,
		totalRunsAll: cur.totalRunsAll,
	}, nil
}

func (s *Store) computeOverviewWeeklyTrends(
	ctx context.Context,
	f FilterParams,
	repos []string,
	refNow time.Time,
	trendLoader *sharedWeeklyTrend,
) (OverviewWeeklyTrendsPanel, error) {
	var overall []WeeklyTrendPoint
	if trendLoader != nil {
		var err error
		overall, err = trendLoader.loadOverall(ctx, f, refNow)
		if err != nil {
			return OverviewWeeklyTrendsPanel{}, err
		}
	} else {
		var err error
		overall, err = s.queryWeeklyTrendUncached(ctx, f)
		if err != nil {
			return OverviewWeeklyTrendsPanel{}, err
		}
	}

	byRepo := []RepoWeeklyTrendSeries{}
	if f.Repo == "" && len(repos) > 0 {
		metas := BuildUTCMondayWeeks(f.CurFromDate, f.CurToDate, refNow)
		repoInputs, err := s.queryWeeklyTrendInputsByRepoQ(ctx, s.Pool, f, metas, refNow)
		if err != nil {
			return OverviewWeeklyTrendsPanel{}, err
		}
		byRepo = buildRepoWeeklyTrendSeries(metas, repos, repoInputs)
	} else if f.Repo != "" {
		byRepo = append(byRepo, RepoWeeklyTrendSeries{
			Repository:  f.Repo,
			DisplayName: RepoDisplayName(f.Repo),
			Series:      overall,
		})
	}

	return OverviewWeeklyTrendsPanel{
		Overall: overall,
		ByRepo:  byRepo,
	}, nil
}

func buildRepoWeeklyTrendSeries(
	metas []WeeklyBucketMeta,
	repos []string,
	repoInputs map[string]weeklyTrendInputs,
) []RepoWeeklyTrendSeries {
	byRepo := make([]RepoWeeklyTrendSeries, 0, len(repos))
	for _, repo := range repos {
		in, ok := repoInputs[repo]
		if !ok {
			in = weeklyTrendInputs{}
		}
		byRepo = append(byRepo, RepoWeeklyTrendSeries{
			Repository:  repo,
			DisplayName: RepoDisplayName(repo),
			Series:      buildWeeklyTrendPoints(metas, in),
		})
	}
	return byRepo
}

func (s *Store) queryWeeklyTrendInputsByRepoQ(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	metas []WeeklyBucketMeta,
	refNow time.Time,
) (map[string]weeklyTrendInputs, error) {
	out := map[string]weeklyTrendInputs{}
	ensureRepo := func(repo string) weeklyTrendInputs {
		in, ok := out[repo]
		if !ok {
			in = weeklyTrendInputs{
				activityByWeek: map[string]bool{},
				mainByWeek:     map[string]weeklyMainBucket{},
				flakyByWeek:    map[string]weeklyFlakyRateBucket{},
				durByWeek:      map[string]weeklyDurationBucket{},
				falseRedByWeek: map[string]weeklyPRFalseRedBucket{},
				failuresByWeek: map[string]int{},
				triageByWeek:   map[string]*float64{},
			}
			out[repo] = in
		}
		return in
	}

	// 1. Lane metrics grouped by (repository, week_start): activity, main pass, first-try, triage coverage.
	bm := &sqlFilterBuilder{}
	mFrom := bm.add(f.CurFromDate)
	mTo := bm.add(f.CurToDate)
	var mWhere strings.Builder
	fmt.Fprintf(&mWhere, "m.metric_date >= %s AND m.metric_date <= %s", mFrom, mTo)
	mWhere.WriteString(bm.appendCommonFilters("m", f, true))
	mWhere.WriteString(appendPlatformScope(bm, "m", f.Platform))
	wkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "m", "m")

	mRows, err := q.Query(ctx, `
		SELECT m.repository, `+wkExpr+` AS wk,
		       COALESCE(SUM(m.total_runs), 0)::integer,
		       COALESCE(SUM(m.attempt1_first_attempt_passed_count) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_tests_run) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_passed) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_total) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_strict_pass) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_strict_elig) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.failed_runs_count), 0)::integer,
		       COALESCE(SUM(m.triaged_runs_count), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+mWhere.String()+`
		 GROUP BY 1, 2
	`, bm.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly by repo lane metrics: %w", err)
	}
	defer mRows.Close()

	for mRows.Next() {
		var repo, wk string
		var runs, failedRuns, triagedRuns int
		var mb weeklyMainBucket
		if err := mRows.Scan(
			&repo, &wk, &runs,
			&mb.firstPass, &mb.testsRun, &mb.lanesPass, &mb.lanesTotal, &mb.strictPass, &mb.strictTotal,
			&failedRuns, &triagedRuns,
		); err != nil {
			return nil, err
		}
		in := ensureRepo(repo)
		if runs > 0 {
			in.activityByWeek[wk] = true
		}
		if mb.lanesTotal > 0 || mb.testsRun > 0 {
			in.mainByWeek[wk] = mb
		}
		if failedRuns > 0 {
			in.triageByWeek[wk] = pctPtr(triagedRuns, failedRuns)
		}
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}

	// 1b. Mark any repo/week with commit-outcome test runs strictly within [CurFromDate, CurToDate] as active
	// (matching queryWeeklyActivity; never let the 14-day trailing flaky lookback mark an empty gap week active).
	ba := &sqlFilterBuilder{}
	aFrom := ba.add(f.CurFromDate)
	aTo := ba.add(f.CurToDate)
	var aWhere strings.Builder
	fmt.Fprintf(&aWhere, "c.metric_date >= %s AND c.metric_date <= %s", aFrom, aTo)
	aWhere.WriteString(appendCommitFilters(ba, "c", f))
	cWkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "c", "c")
	aRows, err := q.Query(ctx, `
		SELECT c.repository, `+cWkExpr+` AS wk
		  FROM kpi_test_commit_outcomes c
		 WHERE `+aWhere.String()+`
		 GROUP BY 1, 2
		HAVING COALESCE(SUM(c.run_count), 0) > 0
	`, ba.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly by repo commit activity: %w", err)
	}
	defer aRows.Close()
	for aRows.Next() {
		var repo, wk string
		if err := aRows.Scan(&repo, &wk); err != nil {
			return nil, err
		}
		ensureRepo(repo).activityByWeek[wk] = true
	}
	if err := aRows.Err(); err != nil {
		return nil, err
	}

	// 2. Duration grouped by (repository, week_start).
	bd := &sqlFilterBuilder{}
	dFrom := bd.add(f.CurFromDate)
	dTo := bd.add(f.CurToDate)
	var dWhere strings.Builder
	fmt.Fprintf(&dWhere, "m.stage = 'pr' AND m.metric_date >= %s AND m.metric_date <= %s", dFrom, dTo)
	dWhere.WriteString(bd.appendCommonFilters("m", f, true))
	dWhere.WriteString(appendPlatformScope(bd, "m", f.Platform))
	dRows, err := q.Query(ctx, `
		SELECT m.repository, `+wkExpr+` AS wk,
		       PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY d.val),
		       PERCENTILE_CONT(0.9) WITHIN GROUP (ORDER BY d.val),
		       COUNT(d.val)::integer
		  FROM kpi_daily_lane_metrics m
		 CROSS JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val)
		 WHERE `+dWhere.String()+`
		 GROUP BY 1, 2
	`, bd.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly by repo duration: %w", err)
	}
	defer dRows.Close()
	for dRows.Next() {
		var repo, wk string
		var db weeklyDurationBucket
		if err := dRows.Scan(&repo, &wk, &db.p50Ms, &db.p90Ms, &db.sampleCount); err != nil {
			return nil, err
		}
		ensureRepo(repo).durByWeek[wk] = db
	}
	if err := dRows.Err(); err != nil {
		return nil, err
	}

	// 3. False-red grouped by (repository, week_start).
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)
	override := parseConfiguredE2ELanes(s.E2ELanes)
	bf := &sqlFilterBuilder{}
	fFrom := bf.add(f.CurFromDate)
	fTo := bf.add(f.CurToDate)
	fCut := bf.add(settledCutoff)
	var fWhere strings.Builder
	fmt.Fprintf(&fWhere, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fFrom, fTo, fCut)
	fWhere.WriteString(appendE2ELanesFilter(bf, "gr", override))
	fWhere.WriteString(bf.appendCommonFilters("gr", f, true))
	fWhere.WriteString(appendPlatformScope(bf, "gr", f.Platform))
	grWkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "gr", "gr")
	fRows, err := q.Query(ctx, `
		SELECT gr.repository, `+grWkExpr+` AS wk,
		       COUNT(*) FILTER (WHERE `+rerunGreenExpr("gr")+`)::integer,
		       COUNT(*)::integer
		  FROM kpi_group_rollups gr
		 WHERE `+fWhere.String()+`
		 GROUP BY 1, 2
	`, bf.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly by repo false-red: %w", err)
	}
	defer fRows.Close()
	for fRows.Next() {
		var repo, wk string
		var fb weeklyPRFalseRedBucket
		if err := fRows.Scan(&repo, &wk, &fb.falseRed, &fb.settledRed); err != nil {
			return nil, err
		}
		ensureRepo(repo).falseRedByWeek[wk] = fb
	}
	if err := fRows.Err(); err != nil {
		return nil, err
	}

	// 4. Flaky rate grouped by (repository, week_start).
	if err := populateWeeklyFlakyRatesByRepo(ctx, q, f, metas, ensureRepo); err != nil {
		return nil, err
	}

	// 5. Recurring failure canonical-signature counts grouped by (repository, week_start).
	if err := populateWeeklyRecurringFailureCountsByRepo(ctx, q, f, metas, ensureRepo); err != nil {
		return nil, err
	}

	return out, nil
}

func populateWeeklyRecurringFailureCountsByRepo(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	metas []WeeklyBucketMeta,
	ensureRepo func(string) weeklyTrendInputs,
) error {
	if len(metas) == 0 {
		return nil
	}
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	where := fmt.Sprintf("m.metric_date >= %s AND m.metric_date <= %s AND m.occurrence_count > 0%s",
		fromPH, toPH, b.appendSignatureExecFilters("m", f))

	rows, err := q.Query(ctx, `
		WITH RECURSIVE
		window_sigs AS (
			SELECT m.repository, m.metric_date, m.signature_id
			  FROM kpi_daily_signature_metrics m
			 WHERE `+where+`
		),
		distinct_sigs AS (
			SELECT DISTINCT signature_id FROM window_sigs
		),
		sig_up AS (
			SELECT fs.id AS start_id, fs.id AS cur_id, fs.merged_into_id, ARRAY[fs.id] AS path, 0 AS depth
			  FROM failure_signatures fs
			  JOIN distinct_sigs d ON d.signature_id = fs.id
			UNION ALL
			SELECT u.start_id, p.id AS cur_id, p.merged_into_id, u.path || p.id, u.depth + 1
			  FROM sig_up u
			  JOIN failure_signatures p ON p.id = u.merged_into_id
			 WHERE u.merged_into_id IS NOT NULL
			   AND NOT (p.id = ANY(u.path))
		),
		terminal_up AS (
			SELECT DISTINCT ON (start_id)
			       start_id,
			       cur_id,
			       merged_into_id,
			       path
			  FROM sig_up
			 ORDER BY start_id, depth DESC
		),
		sig_root AS (
			SELECT start_id AS sig_id,
			       `+canonicalRootExprSQL+` AS canonical_id
			  FROM terminal_up
		),
		weekly_distinct AS (
			SELECT DISTINCT
			       ws.repository,
			       date_trunc('week', ws.metric_date::timestamp)::date AS week_start,
			       sr.canonical_id
			  FROM window_sigs ws
			  JOIN sig_root sr ON sr.sig_id = ws.signature_id
		)
		SELECT repository, to_char(week_start, 'YYYY-MM-DD'), COUNT(*)::integer
		  FROM weekly_distinct
		 GROUP BY repository, week_start
	`, b.args...)
	if err != nil {
		return fmt.Errorf("weekly by repo recurring failures: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var repo, wk string
		var cnt int
		if err := rows.Scan(&repo, &wk, &cnt); err != nil {
			return fmt.Errorf("scan weekly by repo recurring failures: %w", err)
		}
		ensureRepo(repo).failuresByWeek[wk] = cnt
	}
	return rows.Err()
}

func populateWeeklyFlakyRatesByRepo(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	metas []WeeklyBucketMeta,
	ensureRepo func(string) weeklyTrendInputs,
) error {
	if len(metas) == 0 {
		return nil
	}
	weekStarts := make([]string, len(metas))
	flakyFroms := make([]string, len(metas))
	flakyTos := make([]string, len(metas))
	var minFrom, maxTo time.Time
	for i, m := range metas {
		sliceTo := m.WeekStart.AddDate(0, 0, 6)
		if sliceTo.After(f.CurToDate) {
			sliceTo = f.CurToDate
		}
		flakyFrom := sliceTo.AddDate(0, 0, -13)
		if i == 0 || flakyFrom.Before(minFrom) {
			minFrom = flakyFrom
		}
		if i == 0 || sliceTo.After(maxTo) {
			maxTo = sliceTo
		}
		weekStarts[i] = m.WeekKey
		flakyFroms[i] = flakyFrom.Format("2006-01-02")
		flakyTos[i] = sliceTo.Format("2006-01-02")
	}
	bc := &sqlFilterBuilder{}
	wkArrPH := bc.add(weekStarts)
	fromArrPH := bc.add(flakyFroms)
	toArrPH := bc.add(flakyTos)
	minPH := bc.add(minFrom)
	maxPH := bc.add(maxTo)
	commitWhere := appendCommitFilters(bc, "c", f)
	cRows, err := q.Query(ctx, `
		WITH week_windows AS (
			SELECT *
			  FROM UNNEST(`+wkArrPH+`::date[], `+fromArrPH+`::date[], `+toArrPH+`::date[]) AS w(week_start, flaky_from, flaky_to)
		),
		commit_agg AS (
			SELECT
				w.week_start,
				c.repository,
				c.commit_sha,
				c.test_id,
				c.project,
				c.platform,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed,
				SUM(c.run_count) AS commit_runs
			  FROM week_windows w
			  JOIN kpi_test_commit_outcomes c
			    ON c.metric_date >= `+minPH+`
			   AND c.metric_date <= `+maxPH+`
			   AND c.metric_date >= w.flaky_from
			   AND c.metric_date <= w.flaky_to`+commitWhere+`
			 GROUP BY w.week_start, c.repository, c.commit_sha, c.test_id, c.project, c.platform
		),
		test_agg AS (
			SELECT
				week_start,
				repository,
				test_id,
				project,
				platform,
				COUNT(*) FILTER (WHERE is_mixed)::integer AS flaky_commits,
				SUM(commit_runs)::bigint AS total_runs
			  FROM commit_agg
			 GROUP BY week_start, repository, test_id, project, platform
		)
		SELECT
			repository,
			to_char(week_start, 'YYYY-MM-DD'),
			COUNT(*) FILTER (WHERE flaky_commits >= 2)::integer,
			COUNT(*) FILTER (WHERE total_runs > 0)::integer
		  FROM test_agg
		 GROUP BY repository, week_start
	`, bc.args...)
	if err != nil {
		return fmt.Errorf("weekly by repo flaky: %w", err)
	}
	defer cRows.Close()
	for cRows.Next() {
		var repo, wk string
		var bkt weeklyFlakyRateBucket
		if err := cRows.Scan(&repo, &wk, &bkt.flakyCount, &bkt.totalTests); err != nil {
			return err
		}
		ensureRepo(repo).flakyByWeek[wk] = bkt
	}
	return cRows.Err()
}

func (s *Store) computeOverviewMoM(ctx context.Context, f FilterParams, refNow time.Time) (OverviewMoMPanel, error) {
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)
	targets, err := s.ResolveTargets(ctx, f.Repo, refNow)
	if err != nil {
		return OverviewMoMPanel{}, err
	}

	u := refNow.UTC()
	curMonthStart := time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
	today := utcDate(u)

	type monthRange struct {
		start     time.Time
		end       time.Time
		isCurrent bool
		isPartial bool
	}
	ranges := make([]monthRange, 3)
	for i := 0; i < 3; i++ {
		mStart := curMonthStart.AddDate(0, -(2 - i), 0)
		mEnd := mStart.AddDate(0, 1, -1)
		isCur := i == 2
		isPartial := false
		if isCur && mEnd.After(today) {
			mEnd = today
			isPartial = true
		}
		ranges[i] = monthRange{start: mStart, end: mEnd, isCurrent: isCur, isPartial: isPartial}
	}

	stats := make([]windowAggregateStats, 3)
	for i, mr := range ranges {
		st, err := s.queryWindowAggregateStats(ctx, f, mr.start, mr.end, settledCutoff)
		if err != nil {
			return OverviewMoMPanel{}, err
		}
		stats[i] = st
	}

	rows := make([]OverviewMoMRow, 0, 3)
	for i, mr := range ranges {
		cur := stats[i]
		var prev *windowAggregateStats
		if i > 0 && i-1 < len(stats) {
			prev = &stats[i-1]
		}
		makeCell := func(metric string, val *float64, numer, denom, sample int, prevVal *float64, prevSample int) OverviewMoMCell {
			return OverviewMoMCell{
				Metric:       metric,
				Value:        val,
				DisplayValue: FormatMetricValue(metric, val),
				SampleSize:   sample,
				Grade:        GradeWithCounts(metric, val, targets[metric], numer, denom, sample, prevVal, prevSample, 0, ""),
			}
		}

		var prevMain, prevFirst, prevFalse, prevFlaky, prevDur *float64
		var prevMainN, prevFirstN, prevFalseN, prevFlakyN, prevDurN int
		if prev != nil {
			prevMain = pctPtr(prev.mainLanesPassed, prev.mainLanesTotal)
			prevFirst = pctPtr(prev.firstTryPassed, prev.firstTryTotal)
			prevFalse = pctPtr(prev.prFalseRedCount, prev.prSettledRed)
			prevFlaky = pctPtr(prev.flakyCount, prev.flakyTotalTested)
			prevDur = ComputePRRunTimeMedian(prev.durP50Ms, prev.durSampleCount)
			prevMainN = prev.mainLanesTotal
			prevFirstN = prev.firstTryTotal
			prevFalseN = prev.prSettledRed
			prevFlakyN = prev.flakyTotalTested
			prevDurN = prev.durSampleCount
		}

		rows = append(rows, OverviewMoMRow{
			MonthKey:   mr.start.Format("2006-01"),
			MonthLabel: mr.start.Format("Jan 2006"),
			IsCurrent:  mr.isCurrent,
			IsPartial:  mr.isPartial,
			Metrics: []OverviewMoMCell{
				makeCell(MetricMainPassRate, pctPtr(cur.mainLanesPassed, cur.mainLanesTotal), cur.mainLanesPassed, cur.mainLanesTotal, cur.mainLanesTotal, prevMain, prevMainN),
				makeCell(MetricFirstTryTestRate, pctPtr(cur.firstTryPassed, cur.firstTryTotal), cur.firstTryPassed, cur.firstTryTotal, cur.firstTryTotal, prevFirst, prevFirstN),
				makeCell(MetricPRFalseRedRate, pctPtr(cur.prFalseRedCount, cur.prSettledRed), cur.prFalseRedCount, cur.prSettledRed, cur.prSettledRed, prevFalse, prevFalseN),
				makeCell(MetricFlakyTestRate, pctPtr(cur.flakyCount, cur.flakyTotalTested), cur.flakyCount, cur.flakyTotalTested, cur.flakyTotalTested, prevFlaky, prevFlakyN),
				makeCell(MetricPRRunTimeP50Ms, ComputePRRunTimeMedian(cur.durP50Ms, cur.durSampleCount), 0, cur.durSampleCount, cur.durSampleCount, prevDur, prevDurN),
			},
		})
	}
	return OverviewMoMPanel{Months: rows}, nil
}

func (s *Store) computeOverviewScorecard(ctx context.Context, f FilterParams, refNow time.Time) (OverviewScorecardPanel, error) {
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)

	type repoBucket struct {
		orchRuns         int
		totalRuns        int
		mainLanesPassed  int
		mainLanesTotal   int
		firstTryPassed   int
		firstTryTotal    int
		prFalseRedCount  int
		prSettledRed     int
		flakyCount       int
		flakyTotalTested int
		durP50Ms         *float64
		durSamples       int
	}
	byRepo := map[string]*repoBucket{}
	ensure := func(repo string) *repoBucket {
		b := byRepo[repo]
		if b == nil {
			b = &repoBucket{}
			byRepo[repo] = b
		}
		return b
	}

	// 1. Lane metrics by repo.
	bm := &sqlFilterBuilder{}
	mFrom := bm.add(f.CurFromDate)
	mTo := bm.add(f.CurToDate)
	var mWhere strings.Builder
	fmt.Fprintf(&mWhere, "m.metric_date >= %s AND m.metric_date <= %s", mFrom, mTo)
	mWhere.WriteString(bm.appendCommonFilters("m", f, true))
	mWhere.WriteString(appendPlatformScope(bm, "m", f.Platform))

	mRows, err := s.Pool.Query(ctx, `
		SELECT m.repository,
		       COALESCE(SUM(m.total_runs), 0)::integer,
		       COALESCE(SUM(m.orchestrated_runs), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_passed) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_total) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_first_attempt_passed_count) FILTER (WHERE m.stage = 'main'), 0)::integer,
		       COALESCE(SUM(m.attempt1_tests_run) FILTER (WHERE m.stage = 'main'), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+mWhere.String()+`
		 GROUP BY m.repository
	`, bm.args...)
	if err != nil {
		return OverviewScorecardPanel{}, fmt.Errorf("scorecard lane metrics: %w", err)
	}
	defer mRows.Close()
	for mRows.Next() {
		var repo string
		var totRuns, orchRuns, mlp, mlt, ftp, ftt int
		if err := mRows.Scan(&repo, &totRuns, &orchRuns, &mlp, &mlt, &ftp, &ftt); err != nil {
			return OverviewScorecardPanel{}, err
		}
		rb := ensure(repo)
		rb.totalRuns += totRuns
		rb.orchRuns += orchRuns
		rb.mainLanesPassed += mlp
		rb.mainLanesTotal += mlt
		rb.firstTryPassed += ftp
		rb.firstTryTotal += ftt
	}
	if err := mRows.Err(); err != nil {
		return OverviewScorecardPanel{}, err
	}

	// 2. Duration by repo (intrinsically PR-stage; empty when another stage is requested).
	if f.Stage == "" || f.Stage == "pr" {
		durByRepo, err := s.queryE2EDurationByRepo(ctx, s.Pool, f)
		if err != nil {
			return OverviewScorecardPanel{}, err
		}
		for repo, d := range durByRepo {
			rb := ensure(repo)
			rb.durP50Ms = d.P50Ms
			rb.durSamples = d.SampleCount
		}
	}

	// 3. PR false-red by repo.
	override := parseConfiguredE2ELanes(s.E2ELanes)
	bf := &sqlFilterBuilder{}
	fFrom := bf.add(f.CurFromDate)
	fTo := bf.add(f.CurToDate)
	fCut := bf.add(settledCutoff)
	var fWhere strings.Builder
	fmt.Fprintf(&fWhere, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fFrom, fTo, fCut)
	fWhere.WriteString(appendE2ELanesFilter(bf, "gr", override))
	fWhere.WriteString(bf.appendCommonFilters("gr", f, true))
	fWhere.WriteString(appendPlatformScope(bf, "gr", f.Platform))
	fRows, err := s.Pool.Query(ctx, `
		SELECT gr.repository,
		       COUNT(*) FILTER (WHERE `+rerunGreenExpr("gr")+`)::integer,
		       COUNT(*)::integer
		  FROM kpi_group_rollups gr
		 WHERE `+fWhere.String()+`
		 GROUP BY gr.repository
	`, bf.args...)
	if err != nil {
		return OverviewScorecardPanel{}, fmt.Errorf("scorecard false-red: %w", err)
	}
	defer fRows.Close()
	for fRows.Next() {
		var repo string
		var fr, sr int
		if err := fRows.Scan(&repo, &fr, &sr); err != nil {
			return OverviewScorecardPanel{}, err
		}
		rb := ensure(repo)
		rb.prFalseRedCount += fr
		rb.prSettledRed += sr
	}
	if err := fRows.Err(); err != nil {
		return OverviewScorecardPanel{}, err
	}

	// 4. Flaky rate by repo.
	bc := &sqlFilterBuilder{}
	cFrom := bc.add(f.CurFromDate)
	cTo := bc.add(f.CurToDate)
	var cWhere strings.Builder
	fmt.Fprintf(&cWhere, "c.metric_date >= %s AND c.metric_date <= %s", cFrom, cTo)
	cWhere.WriteString(appendCommitFilters(bc, "c", f))
	cRows, err := s.Pool.Query(ctx, `
		WITH commit_agg AS (
			SELECT
				c.repository,
				c.commit_sha,
				c.test_id,
				c.project,
				c.platform,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed,
				SUM(c.run_count) AS commit_runs
			  FROM kpi_test_commit_outcomes c
			 WHERE `+cWhere.String()+`
			 GROUP BY c.repository, c.commit_sha, c.test_id, c.project, c.platform
		),
		test_agg AS (
			SELECT
				repository,
				test_id,
				project,
				platform,
				COUNT(*) FILTER (WHERE is_mixed)::integer AS flaky_commits,
				SUM(commit_runs)::bigint AS total_runs
			  FROM commit_agg
			 GROUP BY repository, test_id, project, platform
		)
		SELECT
			repository,
			COUNT(*) FILTER (WHERE flaky_commits >= 2)::integer,
			COUNT(*) FILTER (WHERE total_runs > 0)::integer
		  FROM test_agg
		 GROUP BY repository
	`, bc.args...)
	if err != nil {
		return OverviewScorecardPanel{}, fmt.Errorf("scorecard flaky rate: %w", err)
	}
	defer cRows.Close()
	for cRows.Next() {
		var repo string
		var fc, tt int
		if err := cRows.Scan(&repo, &fc, &tt); err != nil {
			return OverviewScorecardPanel{}, err
		}
		rb := ensure(repo)
		rb.flakyCount += fc
		rb.flakyTotalTested += tt
	}
	if err := cRows.Err(); err != nil {
		return OverviewScorecardPanel{}, err
	}

	repos := make([]OverviewScorecardRow, 0, len(byRepo))
	for repo, rb := range byRepo {
		if rb.totalRuns == 0 && rb.flakyTotalTested == 0 && rb.prSettledRed == 0 {
			continue
		}
		targets, tErr := s.ResolveTargets(ctx, repo, refNow)
		if tErr != nil {
			return OverviewScorecardPanel{}, fmt.Errorf("scorecard targets %s: %w", repo, tErr)
		}
		isOrch := rb.orchRuns > 0 || rb.durSamples > 0
		durVal := ComputePRRunTimeMedian(rb.durP50Ms, rb.durSamples)
		prRunTimeGrade := GradeWithCounts(MetricPRRunTimeP50Ms, durVal, targets[MetricPRRunTimeP50Ms], 0, rb.durSamples, rb.durSamples, nil, 0, 0, "")
		if !isOrch {
			prRunTimeGrade.Status = GradeNotApplicable
			prRunTimeGrade.Label = "Not tracked"
			prRunTimeGrade.GapText = "Not orchestrated yet"
		}

		repos = append(repos, OverviewScorecardRow{
			Repository:       repo,
			DisplayName:      RepoDisplayName(repo),
			IsOrchestrated:   isOrch,
			RunsCount:        rb.totalRuns,
			MainPassRate:     GradeWithCounts(MetricMainPassRate, pctPtr(rb.mainLanesPassed, rb.mainLanesTotal), targets[MetricMainPassRate], rb.mainLanesPassed, rb.mainLanesTotal, rb.mainLanesTotal, nil, 0, 0, ""),
			FirstTryTestRate: GradeWithCounts(MetricFirstTryTestRate, pctPtr(rb.firstTryPassed, rb.firstTryTotal), targets[MetricFirstTryTestRate], rb.firstTryPassed, rb.firstTryTotal, rb.firstTryTotal, nil, 0, 0, ""),
			PRFalseRedRate:   GradeWithCounts(MetricPRFalseRedRate, pctPtr(rb.prFalseRedCount, rb.prSettledRed), targets[MetricPRFalseRedRate], rb.prFalseRedCount, rb.prSettledRed, rb.prSettledRed, nil, 0, 0, ""),
			FlakyTestRate:    GradeWithCounts(MetricFlakyTestRate, pctPtr(rb.flakyCount, rb.flakyTotalTested), targets[MetricFlakyTestRate], rb.flakyCount, rb.flakyTotalTested, rb.flakyTotalTested, nil, 0, 0, ""),
			PRRunTimeP50Ms:   prRunTimeGrade,
			Href:             "/kpi?repo=" + url.QueryEscape(repo),
		})
	}
	sort.Slice(repos, func(i, j int) bool {
		if repos[i].RunsCount != repos[j].RunsCount {
			return repos[i].RunsCount > repos[j].RunsCount
		}
		return repos[i].Repository < repos[j].Repository
	})

	return OverviewScorecardPanel{Repos: repos}, nil
}

func (s *Store) computeOverviewTopFailures(ctx context.Context, f FilterParams) (OverviewTopFailuresPanel, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return OverviewTopFailuresPanel{}, fmt.Errorf("begin overview top failures read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, _, err := s.computeRecurringFailures(ctx, tx, f, true)
	if err != nil {
		return OverviewTopFailuresPanel{}, err
	}
	active := make([]RecurringFailureRow, 0, len(rows))
	for _, r := range rows {
		if r.State == FailureStateActive || r.State == FailureStateResurfaced {
			active = append(active, r)
		}
	}
	sortRecurringFailures(active, SortOccurrencesDesc)

	limit := min(5, len(active))
	items := make([]OverviewTopFailureItem, 0, limit)
	for i := 0; i < limit; i++ {
		r := active[i]
		items = append(items, OverviewTopFailureItem{
			SignatureID:     r.SignatureID,
			Category:        r.Category,
			CategoryClass:   r.CategoryClass,
			ShortSummary:    r.ShortSummary,
			State:           r.State,
			OccurrenceCount: r.OccurrenceCount,
			RatePer1k:       r.RatePer1k,
			AffectedRunPct:  r.AffectedRunPct,
			TrendDirection:  r.TrendDirection,
			Href:            "/kpi/failures/" + r.SignatureID,
		})
	}
	return OverviewTopFailuresPanel{
		Items:      items,
		TotalCount: len(active),
		Href:       "/kpi/failures",
	}, nil
}

func (s *Store) computeOverviewTopFlaky(ctx context.Context, f FilterParams) (OverviewTopFlakyPanel, error) {
	candidates, lastLanesMap, err := s.queryFlakyIndexCandidates(ctx, s.Pool, f)
	if err != nil {
		return OverviewTopFlakyPanel{}, err
	}
	active := make([]FlakyTestRow, 0, len(candidates))
	for _, r := range candidates {
		if r.State == FlakyStateNew || r.State == FlakyStateOngoing {
			active = append(active, r)
		}
	}
	sortFlakyIndexRows(active, SortImpactDesc)

	limit := min(5, len(active))
	top := make([]FlakyTestRow, limit)
	matchLanes := make([][]string, limit)
	for i := 0; i < limit; i++ {
		top[i] = active[i]
		matchLanes[i] = lastLanesMap[flakyIdentityKey(active[i])]
	}
	if len(top) > 0 {
		if err := s.populateFlakyLastRunURLs(ctx, s.Pool, f, top, matchLanes); err != nil {
			return OverviewTopFlakyPanel{}, err
		}
	}

	items := make([]OverviewTopFlakyItem, 0, limit)
	for _, r := range top {
		items = append(items, OverviewTopFlakyItem{
			TestID:           r.TestID,
			FullTitle:        r.FullTitle,
			Repository:       r.Repository,
			FlakyCommitCount: r.FlakyCommitCount,
			TotalCommitCount: r.TotalCommitCount,
			TotalRuns:        r.TotalRuns,
			FlakeRate:        r.FlakeRate,
			ImpactScore:      r.ImpactScore,
			LastRunURL:       r.LastRunURL,
			Href:             "/kpi/tests/" + r.TestID,
		})
	}
	return OverviewTopFlakyPanel{
		Items:      items,
		TotalCount: len(active),
		Href:       "/kpi/flaky",
	}, nil
}

func (s *Store) computeOverviewTriage(ctx context.Context, f FilterParams) (OverviewTriagePanel, error) {
	idx, err := s.queryTriageIndexUncached(ctx, f, TriageFilterAll, triageCursor{}, false)
	if err != nil {
		return OverviewTriagePanel{}, err
	}
	unblockReasons := idx.UnblockReasons
	if len(unblockReasons) > 4 {
		unblockReasons = unblockReasons[:4]
	}
	blockReasons := idx.BlockReasons
	if len(blockReasons) > 4 {
		blockReasons = blockReasons[:4]
	}
	mergedMap := make(map[string]int, len(idx.UnblockReasons)+len(idx.BlockReasons))
	for _, rc := range idx.UnblockReasons {
		mergedMap[rc.Reason] += rc.Count
	}
	for _, rc := range idx.BlockReasons {
		mergedMap[rc.Reason] += rc.Count
	}
	reasons := mapToSortedReasons(mergedMap)
	if len(reasons) > 4 {
		reasons = reasons[:4]
	}
	return OverviewTriagePanel{
		TotalVerdicts:    idx.Summary.TotalVerdicts,
		TriagedPRs:       idx.Summary.TriagedPRs,
		UnblockedCount:   idx.Summary.UnblockedCount,
		BlockedCount:     idx.Summary.BlockedCount,
		NeedsReviewCount: idx.Summary.NeedsReviewCount,
		ConflictCount:    idx.Summary.ConflictCount,
		ReuseRate:        idx.Summary.ReuseRate,
		Reasons:          reasons,
		UnblockReasons:   unblockReasons,
		BlockReasons:     blockReasons,
		Href:             "/kpi/triage",
	}, nil
}
