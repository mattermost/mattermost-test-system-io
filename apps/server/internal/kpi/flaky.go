package kpi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func appendCommitFilters(b *sqlFilterBuilder, alias string, f FilterParams) string {
	var sb strings.Builder
	sb.WriteString(b.appendCommonFilters(alias, f, true))
	if f.Platform != "" {
		ph := b.add(f.Platform)
		fmt.Fprintf(&sb, " AND %s.platform = %s", alias, ph)
	}
	return sb.String()
}

func buildAppFlakyCounts(
	curByApp map[string]int,
	priorByApp map[string]int,
	priorHasData bool,
	priorHasDataByApp map[string]bool,
) []AppFlakyCount {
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
	return byApp
}

func (s *Store) queryFlakyCountsByAppQ(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	fromDate, toDate time.Time,
) (int, map[string]int, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	var where strings.Builder
	fmt.Fprintf(&where, "c.metric_date >= %s AND c.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendCommitFilters(b, "c", f))

	rows, err := q.Query(ctx, `
		WITH commit_agg AS (
			SELECT
				c.repository,
				c.commit_sha,
				c.test_id,
				c.project,
				c.platform,
				MAX(c.app) AS app,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed
			  FROM kpi_test_commit_outcomes c
			 WHERE `+where.String()+`
			 GROUP BY c.repository, c.commit_sha, c.test_id, c.project, c.platform
		),
		flaky_tests AS (
			SELECT
				test_id,
				project,
				platform,
				MAX(app) AS app
			  FROM commit_agg
			 WHERE is_mixed
			 GROUP BY test_id, project, platform
			HAVING COUNT(*) >= 2
		)
		SELECT app, COUNT(*)::integer
		  FROM flaky_tests
		 GROUP BY app
	`, b.args...)
	if err != nil {
		return 0, nil, fmt.Errorf("query flaky counts by app: %w", err)
	}
	defer rows.Close()

	byApp := map[string]int{}
	total := 0
	for rows.Next() {
		var app string
		var cnt int
		if err := rows.Scan(&app, &cnt); err != nil {
			return 0, nil, fmt.Errorf("scan flaky count by app: %w", err)
		}
		byApp[app] = cnt
		total += cnt
	}
	return total, byApp, rows.Err()
}

// queryFlakyRateAgg returns the flaky test count (numerator), distinct tested
// (test_id, project, platform) count (denominator), and percentage rate for the
// given date window. Returns nil rate when totalTests == 0.
func (s *Store) queryFlakyRateAgg(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	fromDate, toDate time.Time,
) (flakyCount int, totalTests int, rate *float64, err error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	var where strings.Builder
	fmt.Fprintf(&where, "c.metric_date >= %s AND c.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendCommitFilters(b, "c", f))

	err = q.QueryRow(ctx, `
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
			 WHERE `+where.String()+`
			 GROUP BY c.repository, c.commit_sha, c.test_id, c.project, c.platform
		),
		test_agg AS (
			SELECT
				test_id,
				project,
				platform,
				COUNT(*) FILTER (WHERE is_mixed)::integer AS flaky_commits,
				SUM(commit_runs)::bigint AS total_runs
			  FROM commit_agg
			 GROUP BY test_id, project, platform
		)
		SELECT
			COUNT(*) FILTER (WHERE flaky_commits >= 2)::integer,
			COUNT(*) FILTER (WHERE total_runs > 0)::integer
		  FROM test_agg
	`, b.args...).Scan(&flakyCount, &totalTests)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("query flaky rate agg: %w", err)
	}
	return flakyCount, totalTests, pctPtr(flakyCount, totalTests), nil
}

func (s *Store) queryPriorFlakyCountsByAppQ(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	fromDate, toDate time.Time,
) (bool, int, map[string]int, map[string]bool, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(fromDate)
	toPH := b.add(toDate)
	var where strings.Builder
	fmt.Fprintf(&where, "c.metric_date >= %s AND c.metric_date <= %s", fromPH, toPH)
	where.WriteString(appendCommitFilters(b, "c", f))

	rows, err := q.Query(ctx, `
		SELECT DISTINCT c.app
		  FROM kpi_test_commit_outcomes c
		 WHERE `+where.String(),
		b.args...,
	)
	if err != nil {
		return false, 0, nil, nil, fmt.Errorf("check prior flaky baseline: %w", err)
	}
	defer rows.Close()

	priorHasDataByApp := map[string]bool{}
	for rows.Next() {
		var app string
		if err := rows.Scan(&app); err != nil {
			return false, 0, nil, nil, fmt.Errorf("scan prior flaky baseline app: %w", err)
		}
		priorHasDataByApp[app] = true
	}
	if err := rows.Err(); err != nil {
		return false, 0, nil, nil, fmt.Errorf("iterate prior flaky baseline: %w", err)
	}
	if len(priorHasDataByApp) == 0 {
		return false, 0, map[string]int{}, priorHasDataByApp, nil
	}

	total, byApp, err := s.queryFlakyCountsByAppQ(ctx, q, f, fromDate, toDate)
	if err != nil {
		return false, 0, nil, nil, err
	}
	return true, total, byApp, priorHasDataByApp, nil
}

func (s *Store) populateFlakyLastRunURLs(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	rows []FlakyTestRow,
	lastFlakyLanes [][]string,
) error {
	if len(rows) == 0 {
		return nil
	}
	type flakyURLKey struct {
		testID, project, platform, repo, sha string
	}
	seen := make(map[flakyURLKey]struct{}, len(rows))
	repos := make([]string, 0, len(rows))
	shas := make([]string, 0, len(rows))
	testIDs := make([]uuid.UUID, 0, len(rows))
	projects := make([]string, 0, len(rows))
	platforms := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Repository == "" || r.LastCommitSHA == "" || r.TestID == "" {
			continue
		}
		tid, err := uuid.Parse(r.TestID)
		if err != nil {
			continue
		}
		proj, plat := "", ""
		if r.Project != nil {
			proj = *r.Project
		}
		if r.Platform != nil {
			plat = *r.Platform
		}
		k := flakyURLKey{testID: tid.String(), project: proj, platform: plat, repo: r.Repository, sha: r.LastCommitSHA}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		repos = append(repos, r.Repository)
		shas = append(shas, r.LastCommitSHA)
		testIDs = append(testIDs, tid)
		projects = append(projects, proj)
		platforms = append(platforms, plat)
	}
	if len(repos) == 0 {
		return nil
	}

	b := &sqlFilterBuilder{}
	reposPH := b.add(repos)
	shasPH := b.add(shas)
	testIDsPH := b.add(testIDs)
	projectsPH := b.add(projects)
	platformsPH := b.add(platforms)
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	stageFilter := ""
	if f.Stage != "" {
		stageFilter = " AND rg.stage = " + b.add(f.Stage)
	}
	// Restrict to groups where this exact (test_id, project, platform) failed or flaked
	// so later passing reruns on the same commit/lane never overwrite LastRunURL.
	dbRows, err := q.Query(ctx, `
		SELECT DISTINCT ON (u.test_id, u.project, u.platform, rg.repository, rg.commit_sha, rg.name)
		       u.test_id::text, u.project, u.platform,
		       rg.id::text, rg.repository, rg.commit_sha, COALESCE(rg.branch, ''), rg.name,
		       COALESCE(rg.run_group, ''), COALESCE(rg.gh_run_id, ''), COALESCE(rg.gh_run_attempt, ''),
		       rg.created_at
		  FROM UNNEST(`+reposPH+`::text[], `+shasPH+`::text[], `+testIDsPH+`::uuid[], `+projectsPH+`::text[], `+platformsPH+`::text[])
		    AS u(repo, sha, test_id, project, platform)
		  JOIN report_groups rg
		    ON rg.repository = u.repo AND rg.commit_sha = u.sha
		  JOIN kpi_group_rollups gr
		    ON gr.report_group_id = rg.id
		   AND gr.is_all_platforms = false
		   AND gr.platform = u.platform
		 WHERE (rg.created_at AT TIME ZONE 'UTC')::date >= `+fromPH+`
		   AND (rg.created_at AT TIME ZONE 'UTC')::date <= `+toPH+stageFilter+`
		   AND (gr.tests_failed > 0 OR gr.tests_flaky > 0)
		   AND gr.test_counts ? u.test_id::text
		   AND (
		         COALESCE((gr.test_counts -> u.test_id::text ->> 'fail')::int, 0) > 0
		      OR COALESCE((gr.test_counts -> u.test_id::text ->> 'flaky')::int, 0) > 0
		   )
		   AND EXISTS (
		         SELECT 1
		           FROM reports rp
		           JOIN suites s ON s.report_id = rp.id
		           JOIN test_cases tc ON tc.suite_id = s.id
		          WHERE rp.report_group_id = rg.id
		            AND COALESCE(NULLIF(rp.platform, ''), NULLIF(rg.platform, ''), '') = u.platform
		            AND tc.test_id = u.test_id
		            AND COALESCE(tc.project, '') = u.project
		            AND COALESCE(tc.status, '') NOT IN ('passed', 'skipped', 'pending', '')
		   )
		 ORDER BY u.test_id, u.project, u.platform, rg.repository, rg.commit_sha, rg.name,
		          rg.created_at DESC
	`, b.args...)
	if err != nil {
		return fmt.Errorf("query flaky last run urls: %w", err)
	}
	defer dbRows.Close()

	byKey := map[flakyURLKey][]flakyRunEntry{}
	for dbRows.Next() {
		var testID, project, platform, groupID, repo, sha, branch, name, runGroup, ghRunID, ghRunAttempt string
		var createdAt time.Time
		if err := dbRows.Scan(&testID, &project, &platform, &groupID, &repo, &sha, &branch, &name, &runGroup, &ghRunID, &ghRunAttempt, &createdAt); err != nil {
			return fmt.Errorf("scan flaky last run url: %w", err)
		}
		u := appendGroupIDParam(buildRunURL(repo, branch, sha, name, runGroup, ghRunID, ghRunAttempt), groupID)
		if u != "/" {
			k := flakyURLKey{testID: testID, project: project, platform: platform, repo: repo, sha: sha}
			byKey[k] = append(byKey[k], flakyRunEntry{lane: name, url: u, createdAt: createdAt})
		}
	}
	if err := dbRows.Err(); err != nil {
		return fmt.Errorf("iterate flaky last run urls: %w", err)
	}

	for i := range rows {
		proj, plat := derefOrEmpty(rows[i].Project), derefOrEmpty(rows[i].Platform)
		entries := byKey[flakyURLKey{
			testID:   rows[i].TestID,
			project:  proj,
			platform: plat,
			repo:     rows[i].Repository,
			sha:      rows[i].LastCommitSHA,
		}]
		if len(entries) == 0 {
			continue
		}
		if i < len(lastFlakyLanes) && len(lastFlakyLanes[i]) > 0 {
			rows[i].LastRunURL = pickNewestFlakyRunURL(entries, lastFlakyLanes[i])
		}
		if rows[i].LastRunURL == "" {
			rows[i].LastRunURL = pickNewestFlakyRunURL(entries, rows[i].Lanes)
		}
		if rows[i].LastRunURL == "" {
			rows[i].LastRunURL = pickNewestFlakyRunURL(entries, nil)
		}
	}
	return nil
}

// Flaky state filter constants for redesigned GET /api/v1/kpi/flaky.
const (
	FlakyStateAll     = "all"
	FlakyStateNew     = "new"
	FlakyStateOngoing = "ongoing"
	FlakyStateFixed   = "fixed"
)

// FlakyIndexSummary holds the 4 summary tiles and graded flaky_rate for GET /api/v1/kpi/flaky.
type FlakyIndexSummary struct {
	FlakyRate       GradeResult `json:"flaky_rate"`
	FlakyCount      int         `json:"flaky_count"`
	TotalTested     int         `json:"total_tested"`
	PriorFlakyRate  *float64    `json:"prior_flaky_rate"`
	ComparisonText  string      `json:"comparison_text"`
	DirectionLabel  string      `json:"direction_label"`
	TargetLabel     string      `json:"target_label"`
	StateWindowDays int         `json:"state_window_days"`
	NewCount        int         `json:"new_count"`
	OngoingCount    int         `json:"ongoing_count"`
	FixedCount      int         `json:"fixed_count"`
	AllCount        int         `json:"all_count"`
}

type flakyRunEntry struct {
	lane      string
	url       string
	createdAt time.Time
}

func derefOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func pickNewestFlakyRunURL(entries []flakyRunEntry, matchLanes []string) string {
	var laneSet map[string]struct{}
	if len(matchLanes) > 0 {
		laneSet = make(map[string]struct{}, len(matchLanes))
		for _, ln := range matchLanes {
			laneSet[ln] = struct{}{}
		}
	}
	var best *flakyRunEntry
	for i := range entries {
		if laneSet != nil {
			if _, ok := laneSet[entries[i].lane]; !ok {
				continue
			}
		}
		if best == nil || entries[i].createdAt.After(best.createdAt) {
			best = &entries[i]
		}
	}
	if best == nil {
		return ""
	}
	return best.url
}

// FlakyIndexResponse is the wire shape for redesigned GET /api/v1/kpi/flaky.
type FlakyIndexResponse struct {
	ComputedAt      time.Time                `json:"computed_at"`
	Filters         FilterParams             `json:"filters"`
	FilterOptions   FilterOptions            `json:"filter_options"`
	StateFilter     string                   `json:"state_filter"`
	SearchQuery     string                   `json:"search_query,omitempty"`
	WindowDays      int                      `json:"window_days"`
	MinFlakyCommits int                      `json:"min_flaky_commits"`
	SampleSize      int                      `json:"sample_size"`
	Notices         []string                 `json:"notices"`
	Summary         FlakyIndexSummary        `json:"summary"`
	ByApp           []AppFlakyCount          `json:"by_app"`
	LaneCoverage    LaneCoverage             `json:"lane_coverage"`
	WeeklySeries    []WeeklyTrendPoint       `json:"weekly_series"`
	Page            CursorPage[FlakyTestRow] `json:"page"`
}

const maxFlakyCursorTitleBytes = 384

type flakyCursor struct {
	Sort           string    `json:"s"`
	TestID         string    `json:"t"`
	Project        string    `json:"p"`
	Platform       string    `json:"pl"`
	Impact         int       `json:"im"`
	FlakyCount     int       `json:"fc"`
	TotalRuns      int       `json:"tr"`
	FlakeRate      float64   `json:"fr"`
	LastFlakyAt    time.Time `json:"lf"`
	FullTitle      string    `json:"ft,omitempty"`
	TitleTruncated bool      `json:"tt,omitempty"`
	Dir            string    `json:"dir,omitempty"`
}

// QueryFlakyIndex computes the redesigned GET /api/v1/kpi/flaky response with
// Impact default sort, New/Ongoing/Fixed state classification, weekly flaky rate series,
// graded flaky_rate summary tile, and keyset CursorPage pagination (default 25, max 100).
func (s *Store) QueryFlakyIndex(
	ctx context.Context,
	f FilterParams,
	stateFilter string,
	searchQ string,
	rawCursor string,
) (FlakyIndexResponse, error) {
	if s == nil || s.Pool == nil {
		return FlakyIndexResponse{}, errors.New("kpi store pool is nil")
	}
	if f.Limit <= 0 {
		f.Limit = DefaultKeysetLimit
	}
	if f.Limit > MaxKeysetLimit {
		f.Limit = MaxKeysetLimit
	}
	if f.Sort == "" {
		f.Sort = SortImpactDesc
	}
	var notices []string
	stateFilter = SanitizeEnumParam("state", stateFilter, FlakyStateAll,
		[]string{FlakyStateAll, FlakyStateNew, FlakyStateOngoing, FlakyStateFixed},
		map[string]string{"still_flaky": FlakyStateOngoing, "still flaky": FlakyStateOngoing},
		&notices)
	searchQ = SanitizeSearchQuery(searchQ, 128, &notices)

	cur, hasCur := DecodeCursorPermissive(rawCursor, func(c flakyCursor) bool {
		return isValidFlakyCursor(f.Sort, c)
	}, &notices)
	cursorKey := ""
	if hasCur {
		cursorKey = rawCursor
	}

	res, err := cachedQueryConditional(ctx, s, filterCacheKey("flaky-index", f, stateFilter+":"+searchQ+":"+cursorKey), func(ctx context.Context) (FlakyIndexResponse, bool, error) {
		return s.queryFlakyIndexUncached(ctx, f, stateFilter, searchQ, cur, hasCur)
	})
	if err != nil {
		return FlakyIndexResponse{}, err
	}
	res.Notices = notices
	return res, nil
}

func isValidFlakyCursor(sortBy string, c flakyCursor) bool {
	if c.Sort != sortBy || c.TestID == "" || !isValidCursorDir(c.Dir) {
		return false
	}
	if c.TitleTruncated && sortBy != SortNameAsc {
		return false
	}
	_, err := uuid.Parse(c.TestID)
	return err == nil
}

func (s *Store) queryFlakyIndexUncached(
	ctx context.Context,
	f FilterParams,
	stateFilter string,
	searchQ string,
	cur flakyCursor,
	hasCur bool,
) (FlakyIndexResponse, bool, error) {
	refNow := s.effectiveRefNow(f)
	targets, err := s.ResolveTargets(ctx, f.Repo, refNow)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}

	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return FlakyIndexResponse{}, false, fmt.Errorf("begin flaky index read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cov, err := s.queryLaneCoverageQ(ctx, tx, f, "", true, nil)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}

	curFlakyCnt, curTotalTested, curRate, err := s.queryFlakyRateAgg(ctx, tx, f, f.CurFromDate, f.CurToDate)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	_, priorTotalTested, priorRate, err := s.queryFlakyRateAgg(ctx, tx, f, f.PriorFromDate, f.PriorToDate)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	if priorTotalTested == 0 {
		priorRate = nil
	}

	_, curByApp, err := s.queryFlakyCountsByAppQ(ctx, tx, f, f.CurFromDate, f.CurToDate)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	priorHasData, _, priorByApp, priorHasDataByApp, err := s.queryPriorFlakyCountsByAppQ(ctx, tx, f, f.PriorFromDate, f.PriorToDate)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	byApp := buildFlakyByAppCounts(curByApp, priorHasData, priorByApp, priorHasDataByApp)

	// Weekly flaky rate series (UTC Monday aligned, nil on empty weeks).
	metas := BuildUTCMondayWeeks(f.CurFromDate, f.CurToDate, refNow)
	weeks := make([]time.Time, len(metas))
	for i, m := range metas {
		weeks[i] = m.WeekStart
	}
	activity, err := s.queryWeeklyActivity(ctx, tx, f)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	weeklyFlaky, err := s.queryWeeklyFlakyRates(ctx, tx, f, weeks)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	weeklySeries := buildWeeklyTrendPoints(metas, weeklyTrendInputs{
		activityByWeek: activity,
		flakyByWeek:    weeklyFlaky,
	})

	// Load candidate flaky rows across current window + fixed lookback.
	allCandidates, lastFlakyLanesMap, err := s.queryFlakyIndexCandidates(ctx, tx, f)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}

	filtered, newCount, ongoingCount, fixedCount := filterFlakyIndexCandidates(allCandidates, stateFilter, searchQ)
	sortFlakyIndexRows(filtered, f.Sort)
	page, err := sliceFlakyCursorPage(filtered, cur, hasCur, f)
	if err != nil {
		return FlakyIndexResponse{}, false, err
	}
	shouldCache := true
	if err := s.populateFlakyPageRunURLs(ctx, tx, f, page.Items, lastFlakyLanesMap); err != nil {
		shouldCache = false
		slog.Default().Warn("kpi flaky last run url enrichment failed", slog.String("error", err.Error()))
	}
	// Release the snapshot connection before the options loader acquires one from the pool.
	_ = tx.Rollback(ctx)

	target := targets[MetricFlakyTestRate]
	grade := GradeWithCounts(MetricFlakyTestRate, curRate, target, curFlakyCnt, curTotalTested, curTotalTested, priorRate, priorTotalTested, 0, "")
	allCount := newCount + ongoingCount + fixedCount
	stateWinDays := flakyStateWindowDays(f.WindowDays)
	filterOpts, optErr := s.loadFilterOptionsScopedUncached(ctx, f, FilterScopeFlaky)
	if optErr != nil {
		filterOpts = emptyFilterOptions()
	}

	return FlakyIndexResponse{
		ComputedAt:      s.now(),
		Filters:         f,
		FilterOptions:   filterOpts,
		StateFilter:     stateFilter,
		SearchQuery:     searchQ,
		WindowDays:      f.WindowDays,
		MinFlakyCommits: 2,
		SampleSize:      curTotalTested,
		Notices:         []string{},
		Summary: FlakyIndexSummary{
			FlakyRate:       grade,
			FlakyCount:      curFlakyCnt,
			TotalTested:     curTotalTested,
			PriorFlakyRate:  priorRate,
			ComparisonText:  FormatComparisonTextWithSamples(MetricFlakyTestRate, curRate, curTotalTested, priorRate, priorTotalTested),
			DirectionLabel:  DirectionLabelWithSamples(MetricFlakyTestRate, curRate, curTotalTested, priorRate, priorTotalTested),
			TargetLabel:     target.Label,
			StateWindowDays: stateWinDays,
			NewCount:        newCount,
			OngoingCount:    ongoingCount,
			FixedCount:      fixedCount,
			AllCount:        allCount,
		},
		ByApp:        byApp,
		LaneCoverage: cov,
		WeeklySeries: weeklySeries,
		Page:         page,
	}, shouldCache, nil
}

func flakyIdentityKey(r FlakyTestRow) string {
	proj, plat := "", ""
	if r.Project != nil {
		proj = *r.Project
	}
	if r.Platform != nil {
		plat = *r.Platform
	}
	return r.TestID + "\x1f" + proj + "\x1f" + plat
}

func flakyStateWindowDays(windowDays int) int {
	if windowDays > 0 && windowDays < TrendWindowDays {
		return windowDays
	}
	return TrendWindowDays
}

func (s *Store) queryFlakyIndexCandidates(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
) ([]FlakyTestRow, map[string][]string, error) {
	stateDays := flakyStateWindowDays(f.WindowDays)
	stateWindowStart := f.CurToDate.AddDate(0, 0, -(stateDays - 1))
	fixedLookbackFrom := f.CurToDate.AddDate(0, 0, -90)
	if f.CurFromDate.Before(fixedLookbackFrom) {
		fixedLookbackFrom = f.CurFromDate
	}

	b := &sqlFilterBuilder{}
	lookbackPH := b.add(fixedLookbackFrom)
	winFromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	priorFromPH := b.add(f.PriorFromDate)
	priorToPH := b.add(f.PriorToDate)
	t14PH := b.add(stateWindowStart)
	filters := appendCommitFilters(b, "c", f)

	rows, err := q.Query(ctx, `
		WITH commit_agg AS (
			SELECT
				c.repository,
				c.commit_sha,
				c.test_id,
				c.project,
				c.platform,
				MAX(c.app) AS app,
				-- A commit turns flaky once it has both a pass and a fail, not at its first run.
				GREATEST(MIN(c.metric_date) FILTER (WHERE c.pass_count > 0),
				         MIN(c.metric_date) FILTER (WHERE c.fail_count > 0)) AS mixed_since_date,
				MAX(c.metric_date) AS max_metric_date,
				MAX(c.last_seen_at) AS last_seen_at,
				SUM(c.run_count)::integer AS commit_runs,
				(SUM(c.pass_count) > 0 AND SUM(c.fail_count) > 0) AS is_mixed,
				(SUM(c.pass_count) FILTER (WHERE c.metric_date >= `+winFromPH+`) > 0
				 AND SUM(c.fail_count) FILTER (WHERE c.metric_date >= `+winFromPH+`) > 0) AS win_is_mixed,
				COALESCE(SUM(c.run_count) FILTER (WHERE c.metric_date >= `+winFromPH+`), 0)::integer AS win_commit_runs,
				(SUM(c.pass_count) FILTER (WHERE c.metric_date >= `+priorFromPH+` AND c.metric_date <= `+priorToPH+`) > 0
				 AND SUM(c.fail_count) FILTER (WHERE c.metric_date >= `+priorFromPH+` AND c.metric_date <= `+priorToPH+`) > 0) AS prior_is_mixed,
				(SUM(c.pass_count) FILTER (WHERE c.metric_date >= `+t14PH+`) > 0
				 AND SUM(c.fail_count) FILTER (WHERE c.metric_date >= `+t14PH+`) > 0) AS is_mixed_14d,
				ARRAY_AGG(DISTINCT c.lane) AS commit_lanes,
				COALESCE(ARRAY_AGG(DISTINCT c.lane) FILTER (WHERE c.fail_count > 0), '{}'::text[]) AS fail_lanes
			  FROM kpi_test_commit_outcomes c
			 WHERE c.metric_date >= `+lookbackPH+`
			   AND c.metric_date <= `+toPH+filters+`
			 GROUP BY c.repository, c.commit_sha, c.test_id, c.project, c.platform
		),
		test_agg AS (
			SELECT
				ca.test_id,
				ca.project,
				ca.platform,
				MAX(ca.repository) AS repository,
				MAX(ca.app) AS app,
				COUNT(*) FILTER (WHERE ca.win_is_mixed)::integer AS win_flaky_commits,
				COUNT(*) FILTER (WHERE ca.win_commit_runs > 0 OR ca.win_is_mixed)::integer AS win_total_commits,
				COALESCE(SUM(ca.win_commit_runs), 0)::integer AS win_total_runs,
				COUNT(*) FILTER (WHERE ca.prior_is_mixed)::integer AS prior_flaky_commits,
				COUNT(*) FILTER (WHERE ca.is_mixed_14d)::integer AS flaky_commits_14d,
				COUNT(*) FILTER (WHERE ca.is_mixed)::integer AS all_flaky_commits,
				COUNT(*) FILTER (WHERE ca.commit_runs > 0 OR ca.is_mixed)::integer AS all_total_commits,
				COALESCE(SUM(ca.commit_runs), 0)::integer AS all_total_runs,
				MIN(ca.mixed_since_date) FILTER (WHERE ca.is_mixed) AS first_flaky_date,
				MAX(ca.last_seen_at) FILTER (WHERE ca.is_mixed) AS last_flaky_at,
				MAX(ca.max_metric_date) FILTER (WHERE ca.is_mixed) AS last_flaky_date,
				(ARRAY_AGG(ca.commit_sha ORDER BY ca.last_seen_at DESC, ca.commit_sha ASC)
					FILTER (WHERE ca.is_mixed))[1] AS last_commit_sha
			  FROM commit_agg ca
			 GROUP BY ca.test_id, ca.project, ca.platform
			HAVING COUNT(*) FILTER (WHERE ca.win_is_mixed) >= 2
			    OR (
			        COUNT(*) FILTER (WHERE ca.is_mixed) >= 1
			        AND COUNT(*) FILTER (WHERE ca.is_mixed_14d) = 0
			    )
		),
		after_runs AS (
			SELECT
				ta.test_id,
				ta.project,
				ta.platform,
				COALESCE(SUM(c.run_count), 0)::integer AS runs_after
			  FROM test_agg ta
			  JOIN kpi_test_commit_outcomes c
			    ON c.test_id = ta.test_id
			   AND c.project = ta.project
			   AND c.platform = ta.platform
			   AND c.metric_date > ta.last_flaky_date
			   AND c.metric_date <= `+toPH+filters+`
			 GROUP BY ta.test_id, ta.project, ta.platform
		),
		qualified AS (
			SELECT
				ta.*,
				COALESCE(ar.runs_after, 0)::integer AS runs_after_last_flaky,
				CASE
					WHEN ta.win_flaky_commits >= 2 AND ta.first_flaky_date >= `+t14PH+` AND ta.prior_flaky_commits < 2 THEN '`+FlakyStateNew+`'
					WHEN ta.win_flaky_commits >= 2 THEN '`+FlakyStateOngoing+`'
					ELSE '`+FlakyStateFixed+`'
				END AS flaky_state
			  FROM test_agg ta
			  LEFT JOIN after_runs ar
			    ON ar.test_id = ta.test_id AND ar.project = ta.project AND ar.platform = ta.platform
			 WHERE ta.win_flaky_commits >= 2
			    OR COALESCE(ar.runs_after, 0) >= 5
		),
		test_lanes AS (
			SELECT
				ca.test_id,
				ca.project,
				ca.platform,
				COALESCE(ARRAY_AGG(DISTINCT l.lane ORDER BY l.lane), '{}'::text[]) AS lanes
			  FROM commit_agg ca
			  JOIN qualified qf
			    ON qf.test_id = ca.test_id AND qf.project = ca.project AND qf.platform = ca.platform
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
			  JOIN qualified qf
			    ON qf.test_id = ca2.test_id AND qf.project = ca2.project AND qf.platform = ca2.platform
			   AND ca2.repository = qf.repository AND ca2.commit_sha = qf.last_commit_sha
			 CROSS JOIN LATERAL UNNEST(ca2.fail_lanes) AS fl
			 WHERE ca2.is_mixed
			 GROUP BY ca2.test_id, ca2.project, ca2.platform
		)
		SELECT
			qf.test_id::text,
			t.test_key,
			t.zephyr_key,
			t.file,
			t.full_title,
			qf.repository,
			NULLIF(qf.app, ''),
			t.framework,
			NULLIF(qf.project, ''),
			NULLIF(qf.platform, ''),
			CASE WHEN qf.flaky_state = '`+FlakyStateFixed+`' THEN qf.all_flaky_commits ELSE qf.win_flaky_commits END,
			CASE WHEN qf.flaky_state = '`+FlakyStateFixed+`' THEN qf.all_total_commits ELSE qf.win_total_commits END,
			CASE WHEN qf.flaky_state = '`+FlakyStateFixed+`' THEN qf.all_total_runs ELSE qf.win_total_runs END,
			qf.flaky_state,
			qf.runs_after_last_flaky,
			qf.last_flaky_at,
			qf.last_commit_sha,
			COALESCE(tl.lanes, '{}'::text[]),
			COALESCE(lfl.fail_lanes, '{}'::text[])
		  FROM qualified qf
		  JOIN tests t ON t.id = qf.test_id
		  LEFT JOIN test_lanes tl
		    ON tl.test_id = qf.test_id AND tl.project = qf.project AND tl.platform = qf.platform
		  LEFT JOIN last_fail_lanes lfl
		    ON lfl.test_id = qf.test_id AND lfl.project = qf.project AND lfl.platform = qf.platform
	`, b.args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query flaky index candidates: %w", err)
	}
	defer rows.Close()

	out := []FlakyTestRow{}
	lastLanesMap := map[string][]string{}
	for rows.Next() {
		var r FlakyTestRow
		var lastLanes []string
		if err := rows.Scan(
			&r.TestID, &r.TestKey, &r.ZephyrKey, &r.File, &r.FullTitle,
			&r.Repository, &r.App, &r.Framework, &r.Project, &r.Platform,
			&r.FlakyCommitCount, &r.TotalCommitCount, &r.TotalRuns,
			&r.State, &r.RunsAfterLastFlaky,
			&r.LastFlakyAt, &r.LastCommitSHA, &r.Lanes, &lastLanes,
		); err != nil {
			return nil, nil, fmt.Errorf("scan flaky index candidate: %w", err)
		}
		r.Lanes = ensureNonNilSlice(r.Lanes)
		if r.TotalCommitCount > 0 {
			r.FlakeRate = float64(r.FlakyCommitCount) * 100.0 / float64(r.TotalCommitCount)
		}
		r.ImpactScore = r.FlakyCommitCount * r.TotalRuns
		out = append(out, r)
		lastLanesMap[flakyIdentityKey(r)] = ensureNonNilSlice(lastLanes)
	}
	return out, lastLanesMap, rows.Err()
}

func flakyRowMatchesSearch(r FlakyTestRow, qLow string) bool {
	if strings.Contains(strings.ToLower(r.FullTitle), qLow) ||
		strings.Contains(strings.ToLower(r.File), qLow) ||
		strings.Contains(strings.ToLower(r.TestKey), qLow) ||
		strings.Contains(strings.ToLower(r.Repository), qLow) {
		return true
	}
	if r.ZephyrKey != nil && strings.Contains(strings.ToLower(*r.ZephyrKey), qLow) {
		return true
	}
	for _, ln := range r.Lanes {
		if strings.Contains(strings.ToLower(ln), qLow) {
			return true
		}
	}
	return false
}

func flakyRowTieKey(r FlakyTestRow) (string, string, string) {
	proj, plat := "", ""
	if r.Project != nil {
		proj = *r.Project
	}
	if r.Platform != nil {
		plat = *r.Platform
	}
	return r.TestID, plat, proj
}

func cmpDescFloat(a, b float64) int {
	if a > b {
		return -1
	}
	if a < b {
		return 1
	}
	return 0
}

func cmpDescInt(a, b int) int {
	if a > b {
		return -1
	}
	if a < b {
		return 1
	}
	return 0
}

func cmpFlakyPrimary(a, b FlakyTestRow, sortBy string) int {
	switch sortBy {
	case SortFlakeRateDesc:
		if c := cmpDescFloat(a.FlakeRate, b.FlakeRate); c != 0 {
			return c
		}
		if c := cmpDescInt(a.FlakyCommitCount, b.FlakyCommitCount); c != 0 {
			return c
		}
		return cmpDescInt(a.TotalRuns, b.TotalRuns)
	case SortFlakyCommitsDesc:
		if c := cmpDescInt(a.FlakyCommitCount, b.FlakyCommitCount); c != 0 {
			return c
		}
		if c := cmpDescFloat(a.FlakeRate, b.FlakeRate); c != 0 {
			return c
		}
		return cmpDescInt(a.TotalRuns, b.TotalRuns)
	case SortTotalRunsDesc:
		if c := cmpDescInt(a.TotalRuns, b.TotalRuns); c != 0 {
			return c
		}
		return cmpDescInt(a.FlakyCommitCount, b.FlakyCommitCount)
	case SortLastFlakyDesc:
		if !a.LastFlakyAt.Equal(b.LastFlakyAt) {
			if a.LastFlakyAt.After(b.LastFlakyAt) {
				return -1
			}
			return 1
		}
		return cmpDescInt(a.FlakyCommitCount, b.FlakyCommitCount)
	case SortNameAsc:
		return strings.Compare(a.FullTitle, b.FullTitle)
	default: // SortImpactDesc
		if c := cmpDescInt(a.ImpactScore, b.ImpactScore); c != 0 {
			return c
		}
		if c := cmpDescInt(a.FlakyCommitCount, b.FlakyCommitCount); c != 0 {
			return c
		}
		return cmpDescInt(a.TotalRuns, b.TotalRuns)
	}
}

func cmpFlakyRow(a, b FlakyTestRow, sortBy string) int {
	if c := cmpFlakyPrimary(a, b, sortBy); c != 0 {
		return c
	}
	at, apl, apr := flakyRowTieKey(a)
	bt, bpl, bpr := flakyRowTieKey(b)
	if c := strings.Compare(at, bt); c != 0 {
		return c
	}
	if c := strings.Compare(apl, bpl); c != 0 {
		return c
	}
	return strings.Compare(apr, bpr)
}

func buildFlakyByAppCounts(
	curByApp map[string]int,
	priorHasData bool,
	priorByApp map[string]int,
	priorHasDataByApp map[string]bool,
) []AppFlakyCount {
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
		byApp = append(byApp, AppFlakyCount{App: app, Count: c, PriorCount: pPtr, Delta: dPtr})
	}
	sort.Slice(byApp, func(i, j int) bool {
		if byApp[i].Count != byApp[j].Count {
			return byApp[i].Count > byApp[j].Count
		}
		return byApp[i].App < byApp[j].App
	})
	return byApp
}

func filterFlakyIndexCandidates(
	allCandidates []FlakyTestRow,
	stateFilter, searchQ string,
) (filtered []FlakyTestRow, newCount, ongoingCount, fixedCount int) {
	filtered = make([]FlakyTestRow, 0, len(allCandidates))
	qLow := strings.ToLower(searchQ)
	for _, r := range allCandidates {
		switch r.State {
		case FlakyStateNew:
			newCount++
		case FlakyStateOngoing:
			ongoingCount++
		case FlakyStateFixed:
			fixedCount++
		}
		if stateFilter != FlakyStateAll && r.State != stateFilter {
			continue
		}
		if qLow != "" && !flakyRowMatchesSearch(r, qLow) {
			continue
		}
		filtered = append(filtered, r)
	}
	return filtered, newCount, ongoingCount, fixedCount
}

func (s *Store) populateFlakyPageRunURLs(
	ctx context.Context,
	tx pgx.Tx,
	f FilterParams,
	pageItems []FlakyTestRow,
	lastFlakyLanesMap map[string][]string,
) error {
	if len(pageItems) == 0 {
		return nil
	}
	matchLanes := make([][]string, len(pageItems))
	urlFilter := f
	for i, item := range pageItems {
		matchLanes[i] = lastFlakyLanesMap[flakyIdentityKey(item)]
		d := utcDate(item.LastFlakyAt)
		if d.Before(urlFilter.CurFromDate) {
			urlFilter.CurFromDate = d
		}
	}
	return s.populateFlakyLastRunURLs(ctx, tx, urlFilter, pageItems, matchLanes)
}

func sortFlakyIndexRows(rows []FlakyTestRow, sortBy string) {
	sort.Slice(rows, func(i, j int) bool {
		return cmpFlakyRow(rows[i], rows[j], sortBy) < 0
	})
}

func truncateUTF8Bytes(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func makeFlakyCursor(sortBy string, r FlakyTestRow, dir string) flakyCursor {
	proj, plat := "", ""
	if r.Project != nil {
		proj = *r.Project
	}
	if r.Platform != nil {
		plat = *r.Platform
	}
	fullTitle := ""
	titleTruncated := false
	if sortBy == SortNameAsc {
		fullTitle, titleTruncated = truncateUTF8Bytes(r.FullTitle, maxFlakyCursorTitleBytes)
	}
	return flakyCursor{
		Sort:           sortBy,
		TestID:         r.TestID,
		Project:        proj,
		Platform:       plat,
		Impact:         r.ImpactScore,
		FlakyCount:     r.FlakyCommitCount,
		TotalRuns:      r.TotalRuns,
		FlakeRate:      r.FlakeRate,
		LastFlakyAt:    r.LastFlakyAt,
		FullTitle:      fullTitle,
		TitleTruncated: titleTruncated,
		Dir:            dir,
	}
}

func resolveFlakyCursor(filtered []FlakyTestRow, cur flakyCursor, hasCur bool) flakyCursor {
	if !hasCur || !cur.TitleTruncated {
		return cur
	}
	for _, r := range filtered {
		_, plat, proj := flakyRowTieKey(r)
		if r.TestID == cur.TestID && plat == cur.Platform && proj == cur.Project {
			cur.FullTitle = r.FullTitle
			cur.TitleTruncated = false
			return cur
		}
	}
	return cur
}

func sliceFlakyCursorPage(filtered []FlakyTestRow, cur flakyCursor, hasCur bool, f FilterParams) (CursorPage[FlakyTestRow], error) {
	cur = resolveFlakyCursor(filtered, cur, hasCur)
	return sliceCursorPageErr(
		filtered, hasCur, hasCur && cur.Dir == cursorDirPrev, f.Limit,
		func(r FlakyTestRow) bool { return flakyRowBeforeCursor(r, cur, f.Sort) },
		func(r FlakyTestRow) bool { return flakyRowAfterCursor(r, cur, f.Sort) },
		func(r FlakyTestRow, dir string) flakyCursor { return makeFlakyCursor(f.Sort, r, dir) },
	)
}

func flakyRowFromCursor(cur flakyCursor) FlakyTestRow {
	proj := cur.Project
	plat := cur.Platform
	return FlakyTestRow{
		TestID:           cur.TestID,
		Project:          &proj,
		Platform:         &plat,
		ImpactScore:      cur.Impact,
		FlakyCommitCount: cur.FlakyCount,
		TotalRuns:        cur.TotalRuns,
		FlakeRate:        cur.FlakeRate,
		LastFlakyAt:      cur.LastFlakyAt,
		FullTitle:        cur.FullTitle,
	}
}

func cmpFlakyRowAgainstCursor(r FlakyTestRow, cur flakyCursor, sortBy string) int {
	if sortBy == SortNameAsc && cur.TitleTruncated {
		if len(r.FullTitle) <= len(cur.FullTitle) {
			if c := strings.Compare(r.FullTitle, cur.FullTitle); c != 0 {
				return c
			}
			// Equal to a truncated prefix means r is strictly shorter than the original title.
			return -1
		}
		if c := strings.Compare(r.FullTitle[:len(cur.FullTitle)], cur.FullTitle); c != 0 {
			return c
		}
		rt, rpl, rpr := flakyRowTieKey(r)
		if c := strings.Compare(rt, cur.TestID); c != 0 {
			return c
		}
		if c := strings.Compare(rpl, cur.Platform); c != 0 {
			return c
		}
		return strings.Compare(rpr, cur.Project)
	}
	return cmpFlakyRow(r, flakyRowFromCursor(cur), sortBy)
}

func flakyRowAfterCursor(r FlakyTestRow, cur flakyCursor, sortBy string) bool {
	return cmpFlakyRowAgainstCursor(r, cur, sortBy) > 0
}

func flakyRowBeforeCursor(r FlakyTestRow, cur flakyCursor, sortBy string) bool {
	return cmpFlakyRowAgainstCursor(r, cur, sortBy) < 0
}
