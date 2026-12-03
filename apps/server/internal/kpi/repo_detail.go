package kpi

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
)

// RepoDetailHeader captures repository metadata, tracking mode, and platform availability.
type RepoDetailHeader struct {
	Repository         string   `json:"repository"`
	DisplayName        string   `json:"display_name"`
	TrackingMode       string   `json:"tracking_mode"`
	IsOrchestrated     bool     `json:"is_orchestrated"`
	AvailablePlatforms []string `json:"available_platforms"`
	MainRunsCount      int      `json:"main_runs_count"`
	PRRunsCount        int      `json:"pr_runs_count"`
	TotalRunsCount     int      `json:"total_runs_count"`
}

// RepoPlatformRow compares metrics across platforms (e.g. Android vs iOS) for multi-platform repos.
type RepoPlatformRow struct {
	Platform         string      `json:"platform"`
	RunsCount        int         `json:"runs_count"`
	MainPassRate     GradeResult `json:"main_pass_rate"`
	FirstTryTestRate GradeResult `json:"first_try_test_rate"`
	PRFalseRedRate   GradeResult `json:"pr_false_red_rate"`
	FlakyTestRate    GradeResult `json:"flaky_test_rate"`
}

// RepoDetailResponse is the wire shape for GET /api/v1/kpi/repos/{repo}.
type RepoDetailResponse struct {
	ComputedAt         time.Time                              `json:"computed_at"`
	Repository         string                                 `json:"repository"`
	Filters            FilterParams                           `json:"filters"`
	SampleSize         int                                    `json:"sample_size"`
	Notices            []string                               `json:"notices"`
	Degraded           bool                                   `json:"degraded"`
	Header             PanelResult[RepoDetailHeader]          `json:"header"`
	Tiles              PanelResult[[]OverviewKpiCard]         `json:"tiles"`
	WeeklyTrends       PanelResult[OverviewWeeklyTrendsPanel] `json:"weekly_trends"`
	PlatformComparison PanelResult[[]RepoPlatformRow]         `json:"platform_comparison"`
	Lanes              PanelResult[MetricLanesPanel]          `json:"lanes"`
	TopFailures        PanelResult[OverviewTopFailuresPanel]  `json:"top_failures"`
	TopFlaky           PanelResult[OverviewTopFlakyPanel]     `json:"top_flaky"`
}

// QueryRepoDetail computes GET /api/v1/kpi/repos/{repo} for a canonical or short repository slug.
// Unrecognized repository slugs safely fall back to HTTP 200 with a fallback notice.
func (s *Store) QueryRepoDetail(ctx context.Context, repoSlug string, f FilterParams) (RepoDetailResponse, error) {
	if s == nil || s.Pool == nil {
		return RepoDetailResponse{}, errors.New("kpi store pool is nil")
	}
	normSlug := authapi.NormalizeRepository(repoSlug)
	var canonicalRepo string
	var unknownNotice string
	switch {
	case normSlug == "":
		unknownNotice = fmt.Sprintf("unknown repo %q; showing fallback summary", repoSlug)
	case !utf8.ValidString(normSlug) || HasASCIIControlChar(normSlug):
		unknownNotice = "invalid repo parameter; showing fallback summary"
	case utf8.RuneCountInString(normSlug) > maxRepoLen:
		unknownNotice = fmt.Sprintf("repo exceeds %d characters; showing fallback summary", maxRepoLen)
	default:
		var err error
		canonicalRepo, err = ResolveCanonicalRepo(ctx, s.Pool, repoSlug)
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				return RepoDetailResponse{}, err
			}
			canonicalRepo = ""
			unknownNotice = fmt.Sprintf("unknown repo %q; showing fallback summary", repoSlug)
		}
	}
	f.Repo = canonicalRepo

	resp, qErr := cachedQueryConditional(ctx, s, filterCacheKey("repo-detail", f, canonicalRepo), func(ctx context.Context) (RepoDetailResponse, bool, error) {
		r, err := s.queryRepoDetailUncached(ctx, canonicalRepo, f)
		if err != nil {
			return RepoDetailResponse{}, false, err
		}
		return r, !r.Degraded, nil
	})
	if qErr != nil {
		return RepoDetailResponse{}, qErr
	}
	if unknownNotice != "" {
		AppendNoticeUnique(&resp.Notices, unknownNotice)
	}
	return resp, nil
}

func (s *Store) queryRepoDetailUncached(ctx context.Context, repo string, f FilterParams) (RepoDetailResponse, error) {
	refNow := s.effectiveRefNow(f)
	timeout := s.panelTimeout()
	trendLoader := newSharedWeeklyTrend(ctx, timeout, s.queryWeeklyTrendUncached)

	var (
		headerPanel   PanelResult[RepoDetailHeader]
		tilesPanel    PanelResult[[]OverviewKpiCard]
		weeklyPanel   PanelResult[OverviewWeeklyTrendsPanel]
		platformPanel PanelResult[[]RepoPlatformRow]
		lanesPanel    PanelResult[MetricLanesPanel]
		failuresPanel PanelResult[OverviewTopFailuresPanel]
		flakyPanel    PanelResult[OverviewTopFlakyPanel]
	)

	var wg sync.WaitGroup
	wg.Add(7)

	go func() {
		defer wg.Done()
		headerPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (RepoDetailHeader, error) {
			return s.computeRepoHeader(pCtx, repo, f)
		})
	}()

	go func() {
		defer wg.Done()
		tilesPanel = RunPanel(ctx, timeout, func(pCtx context.Context) ([]OverviewKpiCard, error) {
			cardsPanel, err := s.computeOverviewCards(pCtx, f, refNow, trendLoader)
			if err != nil {
				return nil, err
			}
			// Ensure unorchestrated PR duration tile explicitly carries "Not tracked".
			for i := range cardsPanel.Cards {
				if cardsPanel.Cards[i].Metric == MetricPRRunTimeP50Ms && cardsPanel.Cards[i].SampleSize == 0 {
					cardsPanel.Cards[i].Grade.Status = GradeNotApplicable
					cardsPanel.Cards[i].Grade.Label = "Not tracked"
				}
			}
			return cardsPanel.Cards, nil
		})
	}()

	go func() {
		defer wg.Done()
		weeklyPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (OverviewWeeklyTrendsPanel, error) {
			var weeklyRepos []string
			if repo != "" {
				weeklyRepos = []string{repo}
			}
			return s.computeOverviewWeeklyTrends(pCtx, f, weeklyRepos, refNow, trendLoader)
		})
	}()

	go func() {
		defer wg.Done()
		platformPanel = RunPanel(ctx, timeout, func(pCtx context.Context) ([]RepoPlatformRow, error) {
			return s.computeRepoPlatformComparison(pCtx, repo, f, refNow)
		})
	}()

	go func() {
		defer wg.Done()
		lanesPanel = RunPanel(ctx, timeout, func(pCtx context.Context) (MetricLanesPanel, error) {
			return s.computeRepoLanes(pCtx, f, refNow)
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

	wg.Wait()

	sampleSize := 0
	if headerPanel.Data != nil {
		sampleSize = headerPanel.Data.TotalRunsCount
	}

	degraded := headerPanel.Error != nil ||
		tilesPanel.Error != nil ||
		weeklyPanel.Error != nil ||
		platformPanel.Error != nil ||
		lanesPanel.Error != nil ||
		failuresPanel.Error != nil ||
		flakyPanel.Error != nil

	return RepoDetailResponse{
		ComputedAt:         s.now(),
		Repository:         repo,
		Filters:            f,
		SampleSize:         sampleSize,
		Notices:            []string{},
		Degraded:           degraded,
		Header:             headerPanel,
		Tiles:              tilesPanel,
		WeeklyTrends:       weeklyPanel,
		PlatformComparison: platformPanel,
		Lanes:              lanesPanel,
		TopFailures:        failuresPanel,
		TopFlaky:           flakyPanel,
	}, nil
}

func (s *Store) computeRepoHeader(ctx context.Context, repo string, f FilterParams) (RepoDetailHeader, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, false))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	var totalRuns, orchRuns, uploadRuns, mainRuns, prRuns int
	err := s.Pool.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(m.total_runs), 0)::integer,
			COALESCE(SUM(m.orchestrated_runs), 0)::integer,
			COALESCE(SUM(m.upload_only_runs), 0)::integer,
			COALESCE(SUM(m.total_runs) FILTER (WHERE m.stage = 'main'), 0)::integer,
			COALESCE(SUM(m.total_runs) FILTER (WHERE m.stage = 'pr'), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String(),
		b.args...,
	).Scan(&totalRuns, &orchRuns, &uploadRuns, &mainRuns, &prRuns)
	if err != nil {
		return RepoDetailHeader{}, fmt.Errorf("repo header counts: %w", err)
	}

	pb := &sqlFilterBuilder{}
	pFromPH := pb.add(f.CurFromDate)
	pToPH := pb.add(f.CurToDate)
	var platWhere strings.Builder
	fmt.Fprintf(&platWhere, "metric_date BETWEEN %s AND %s AND is_all_platforms = false AND platform <> ''", pFromPH, pToPH)
	if repo != "" {
		repoPH := pb.add(repo)
		fmt.Fprintf(&platWhere, " AND lower(repository) = lower(%s)", repoPH)
	}
	platforms, err := s.queryDistinctStrings(ctx, `
		SELECT DISTINCT platform
		  FROM kpi_daily_lane_metrics
		 WHERE `+platWhere.String()+`
		 ORDER BY platform ASC
	`, pb.args...)
	if err != nil {
		return RepoDetailHeader{}, err
	}
	if len(platforms) < 2 {
		platforms = []string{}
	}

	mode := "upload_only"
	if orchRuns > 0 && uploadRuns > 0 {
		mode = "mixed"
	} else if orchRuns > 0 {
		mode = "orchestrated"
	}

	displayName := RepoDisplayName(repo)
	if repo == "" {
		displayName = "All repositories"
	}

	return RepoDetailHeader{
		Repository:         repo,
		DisplayName:        displayName,
		TrackingMode:       mode,
		IsOrchestrated:     orchRuns > 0,
		AvailablePlatforms: platforms,
		MainRunsCount:      mainRuns,
		PRRunsCount:        prRuns,
		TotalRunsCount:     totalRuns,
	}, nil
}

func (s *Store) computeRepoPlatformComparison(
	ctx context.Context,
	repo string,
	f FilterParams,
	refNow time.Time,
) ([]RepoPlatformRow, error) {
	platforms, err := s.queryDistinctStrings(ctx, `
		SELECT DISTINCT platform
		  FROM kpi_daily_lane_metrics
		 WHERE metric_date BETWEEN $1 AND $2
		   AND is_all_platforms = false
		   AND platform <> ''
		   AND lower(repository) = lower($3)
		 ORDER BY platform ASC
	`, f.CurFromDate, f.CurToDate, repo)
	if err != nil {
		return nil, err
	}
	if len(platforms) < 2 {
		return []RepoPlatformRow{}, nil
	}

	targets, err := s.ResolveTargets(ctx, repo, refNow)
	if err != nil {
		targets = DefaultTargets()
	}
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)

	out := make([]RepoPlatformRow, 0, len(platforms))
	for _, plat := range platforms {
		pf := f
		pf.Platform = plat
		st, err := s.queryWindowAggregateStats(ctx, pf, f.CurFromDate, f.CurToDate, settledCutoff)
		if err != nil {
			return nil, err
		}
		out = append(out, RepoPlatformRow{
			Platform:         plat,
			RunsCount:        st.totalRunsAll,
			MainPassRate:     GradeWithCounts(MetricMainPassRate, pctPtr(st.mainLanesPassed, st.mainLanesTotal), targets[MetricMainPassRate], st.mainLanesPassed, st.mainLanesTotal, st.mainLanesTotal, nil, 0, 5, ""),
			FirstTryTestRate: GradeWithCounts(MetricFirstTryTestRate, pctPtr(st.firstTryPassed, st.firstTryTotal), targets[MetricFirstTryTestRate], st.firstTryPassed, st.firstTryTotal, st.firstTryTotal, nil, 0, 5, ""),
			PRFalseRedRate:   GradeWithCounts(MetricPRFalseRedRate, pctPtr(st.prFalseRedCount, st.prSettledRed), targets[MetricPRFalseRedRate], st.prFalseRedCount, st.prSettledRed, st.prSettledRed, nil, 0, 5, ""),
			FlakyTestRate:    GradeWithCounts(MetricFlakyTestRate, pctPtr(st.flakyCount, st.flakyTotalTested), targets[MetricFlakyTestRate], st.flakyCount, st.flakyTotalTested, st.flakyTotalTested, nil, 0, 5, ""),
		})
	}
	return out, nil
}

func (s *Store) computeRepoLanes(ctx context.Context, f FilterParams, refNow time.Time) (MetricLanesPanel, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	rows, err := s.Pool.Query(ctx, `
		SELECT m.repository, m.lane, m.stage,
		       COALESCE(SUM(m.total_runs), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_passed), 0)::integer,
		       COALESCE(SUM(m.attempt1_lanes_total), 0)::integer,
		       COALESCE(SUM(m.attempt1_first_attempt_passed_count), 0)::integer,
		       COALESCE(SUM(m.attempt1_tests_run), 0)::integer,
		       COALESCE(SUM(m.failed_runs_count), 0)::integer,
		       COALESCE(SUM(m.orchestrated_runs), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String()+`
		 GROUP BY m.repository, m.lane, m.stage
	`, b.args...)
	if err != nil {
		return MetricLanesPanel{}, fmt.Errorf("repo lanes: %w", err)
	}
	defer rows.Close()

	// Settled PR false-red counts per (repository, lane) so PR lanes are graded on false-red only.
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)
	override := parseConfiguredE2ELanes(s.E2ELanes)
	fb := &sqlFilterBuilder{}
	fFrom := fb.add(f.CurFromDate)
	fTo := fb.add(f.CurToDate)
	fCut := fb.add(settledCutoff)
	var fWhere strings.Builder
	fmt.Fprintf(&fWhere, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fFrom, fTo, fCut)
	fWhere.WriteString(appendE2ELanesFilter(fb, "gr", override))
	fWhere.WriteString(fb.appendCommonFilters("gr", f, false))
	fWhere.WriteString(appendPlatformScope(fb, "gr", f.Platform))

	type laneFRCounts struct {
		falseRed int
		settled  int
	}
	frByLane := map[string]laneFRCounts{}
	fRows, fErr := s.Pool.Query(ctx, `
		SELECT gr.repository, gr.lane,
		       COUNT(*) FILTER (WHERE `+rerunGreenExpr("gr")+`)::integer,
		       COUNT(*)::integer
		  FROM kpi_group_rollups gr
		 WHERE `+fWhere.String()+`
		 GROUP BY gr.repository, gr.lane
	`, fb.args...)
	if fErr != nil {
		return MetricLanesPanel{}, fmt.Errorf("repo false-red by lane: %w", fErr)
	}
	defer fRows.Close()
	for fRows.Next() {
		var r, l string
		var fr, sr int
		if scanErr := fRows.Scan(&r, &l, &fr, &sr); scanErr != nil {
			return MetricLanesPanel{}, fmt.Errorf("scan repo false-red by lane: %w", scanErr)
		}
		frByLane[r+"\x1f"+l] = laneFRCounts{falseRed: fr, settled: sr}
	}
	if fErr := fRows.Err(); fErr != nil {
		return MetricLanesPanel{}, fmt.Errorf("repo false-red by lane rows: %w", fErr)
	}

	targets, tErr := s.ResolveTargets(ctx, f.Repo, refNow)
	if tErr != nil {
		targets = DefaultTargets()
	}

	items := []MetricLaneRow{}
	perfectCount := 0
	for rows.Next() {
		var repo, lane, stage string
		var totRuns, att1Pass, att1Tot, fp, ft, failedRuns, orchRuns int
		if err := rows.Scan(&repo, &lane, &stage, &totRuns, &att1Pass, &att1Tot, &fp, &ft, &failedRuns, &orchRuns); err != nil {
			return MetricLanesPanel{}, err
		}
		if totRuns == 0 {
			continue
		}
		passed := att1Pass
		total := att1Tot
		if total == 0 {
			total = totRuns
			passed = max(0, totRuns-failedRuns)
		}
		val := pctPtr(passed, total)

		row := MetricLaneRow{
			Repository:     repo,
			DisplayName:    RepoDisplayName(repo),
			Lane:           lane,
			Stage:          stage,
			RunsCount:      totRuns,
			PassedCount:    passed,
			FailedCount:    max(0, total-passed),
			TotalCount:     total,
			Value:          val,
			DisplayValue:   FormatMetricValue(MetricMainPassRate, val),
			IsLowSample:    totRuns < DefaultMinSampleSize,
			IsOrchestrated: orchRuns > 0,
		}

		if stage == "pr" {
			// Grade PR lanes on false-red rate only; keep PR pass rate ungraded plain text.
			frc := frByLane[repo+"\x1f"+lane]
			frVal := pctPtr(frc.falseRed, frc.settled)
			naReason := ""
			if frc.settled == 0 {
				naReason = "No red runs"
			}
			frGrade := GradeWithCounts(MetricPRFalseRedRate, frVal, targets[MetricPRFalseRedRate], frc.falseRed, frc.settled, frc.settled, nil, 0, DefaultMinSampleSize, naReason)
			row.FalseRedValue = frVal
			row.FalseRedDisplayValue = FormatMetricValue(MetricPRFalseRedRate, frVal)
			row.FalseRedCount = frc.falseRed
			row.FalseRedSettledCount = frc.settled
			row.FalseRedGrade = &frGrade
			row.Grade = frGrade
			row.IsLowSample = totRuns < DefaultMinSampleSize
		} else {
			grade := GradeWithCounts(MetricMainPassRate, val, targets[MetricMainPassRate], passed, total, totRuns, nil, 0, DefaultMinSampleSize, "")
			row.Grade = grade
			if ft > 0 {
				ftVal := pctPtr(fp, ft)
				ftGrade := GradeWithCounts(MetricFirstTryTestRate, ftVal, targets[MetricFirstTryTestRate], fp, ft, totRuns, nil, 0, DefaultMinSampleSize, "")
				row.FirstTryValue = ftVal
				row.FirstTryDisplayValue = FormatMetricValue(MetricFirstTryTestRate, ftVal)
				row.FirstTryPassed = fp
				row.FirstTryTotal = ft
				row.FirstTryGrade = &ftGrade
			}
			isPerf := val != nil && *val >= 100.0-1e-9 && totRuns >= DefaultMinSampleSize
			row.IsPerfect = isPerf
			if isPerf {
				perfectCount++
			}
		}

		items = append(items, row)
	}
	if err := rows.Err(); err != nil {
		return MetricLanesPanel{}, err
	}

	gradeRank := func(st GradeStatus) int {
		switch st {
		case GradeOffTrack:
			return 0
		case GradeAtRisk:
			return 1
		case GradeOnTrack:
			return 2
		default:
			return 3
		}
	}

	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		ra, rb := gradeRank(a.Grade.Status), gradeRank(b.Grade.Status)
		if ra != rb {
			return ra < rb
		}
		if a.RunsCount != b.RunsCount {
			return a.RunsCount > b.RunsCount
		}
		if a.Stage != b.Stage {
			return a.Stage < b.Stage
		}
		return a.Lane < b.Lane
	})

	return MetricLanesPanel{
		Items:             items,
		PerfectLanesCount: perfectCount,
		TotalLanesCount:   len(items),
	}, nil
}
