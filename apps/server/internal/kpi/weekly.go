package kpi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PartialWeekLabel labels incomplete UTC Monday-start boundary or in-progress weeks.
const PartialWeekLabel = "Partial week"

// ComputePRRunTimeMedian returns a copy of p50Ms when sampleCount > 0 and nil otherwise (KPI 5).
func ComputePRRunTimeMedian(p50Ms *float64, sampleCount int) *float64 {
	if p50Ms == nil || sampleCount <= 0 {
		return nil
	}
	v := *p50Ms
	return &v
}

// WeeklyBucketMeta describes one UTC Monday-start weekly bucket in a query range.
type WeeklyBucketMeta struct {
	WeekStart   time.Time `json:"-"`
	WeekKey     string    `json:"week_start"`
	IsPartial   bool      `json:"is_partial"`
	BucketLabel string    `json:"bucket_label,omitempty"`
}

// BuildUTCMondayWeeks enumerates UTC Monday-start weeks covering [fromDate, toDate].
// A week is marked IsPartial=true with BucketLabel="Partial week" when it is clipped
// on the left (fromDate > weekStart), clipped on the right (toDate < weekEnd), or
// still in progress relative to now (now < nextMonday).
func BuildUTCMondayWeeks(fromDate, toDate, now time.Time) []WeeklyBucketMeta {
	fromDay := utcDate(fromDate)
	toDay := utcDate(toDate)
	if fromDay.After(toDay) {
		return []WeeklyBucketMeta{}
	}

	firstWeek := truncateToUTCWeekMonday(fromDay)
	lastWeek := truncateToUTCWeekMonday(toDay)
	nowUTC := now.UTC()

	out := make([]WeeklyBucketMeta, 0, int(lastWeek.Sub(firstWeek).Hours()/(24*7))+1)
	for wStart := firstWeek; !wStart.After(lastWeek); wStart = wStart.AddDate(0, 0, 7) {
		wEnd := wStart.AddDate(0, 0, 6)
		nextMonday := wStart.AddDate(0, 0, 7)
		isPartial := fromDay.After(wStart) || toDay.Before(wEnd) || nowUTC.Before(nextMonday)
		label := ""
		if isPartial {
			label = PartialWeekLabel
		}
		out = append(out, WeeklyBucketMeta{
			WeekStart:   wStart,
			WeekKey:     wStart.Format("2006-01-02"),
			IsPartial:   isPartial,
			BucketLabel: label,
		})
	}
	return out
}

// WeeklyTrendPoint represents one UTC Monday-start weekly bucket for redesigned KPI trend charts.
// Empty weeks (HasActivity == false) and zero-denominator metrics are strictly nil (never 0 or 0%).
type WeeklyTrendPoint struct {
	WeekStart              string   `json:"week_start"`
	IsPartial              bool     `json:"is_partial"`
	BucketLabel            string   `json:"bucket_label,omitempty"`
	HasActivity            bool     `json:"has_activity"`
	MainPassRate           *float64 `json:"main_pass_rate"`
	MainLanePassRate       *float64 `json:"main_lane_pass_rate"`
	MainStrictLanePassRate *float64 `json:"main_strict_lane_pass_rate"`
	MainTestsTotal         *int     `json:"main_tests_total"`
	MainLanesTotal         *int     `json:"main_lanes_total"`
	FirstTryTestRate       *float64 `json:"first_try_test_rate"`
	FirstTryPassed         *int     `json:"first_try_passed"`
	FirstTryTotal          *int     `json:"first_try_total"`
	PRFalseRedRate         *float64 `json:"pr_false_red_rate"`
	PRFalseRedCount        *int     `json:"pr_false_red_count"`
	PRSettledRedCount      *int     `json:"pr_settled_red_count"`
	FlakyTestRate          *float64 `json:"flaky_test_rate"`
	FlakyTestCount         *int     `json:"flaky_test_count"`
	FlakyTestsTotal        *int     `json:"flaky_tests_total"`
	E2EP50Ms               *float64 `json:"e2e_p50_ms"`
	E2EP90Ms               *float64 `json:"e2e_p90_ms"`
	E2ESampleCount         *int     `json:"e2e_sample_count"`
	RecurringFailuresCount *int     `json:"recurring_failures_count"`
	TriageCoverageRate     *float64 `json:"triage_coverage_rate"`
}

type weeklyFlakyRateBucket struct {
	flakyCount int
	totalTests int
}

type weeklyTrendInputs struct {
	activityByWeek map[string]bool
	mainByWeek     map[string]weeklyMainBucket
	flakyByWeek    map[string]weeklyFlakyRateBucket
	durByWeek      map[string]weeklyDurationBucket
	falseRedByWeek map[string]weeklyPRFalseRedBucket
	failuresByWeek map[string]int
	triageByWeek   map[string]*float64
}

func buildWeeklyTrendPoints(metas []WeeklyBucketMeta, in weeklyTrendInputs) []WeeklyTrendPoint {
	series := make([]WeeklyTrendPoint, 0, len(metas))
	for _, meta := range metas {
		wk := meta.WeekKey
		mb, hasMain := in.mainByWeek[wk]
		fb, hasFalseRed := in.falseRedByWeek[wk]
		db, hasDur := in.durByWeek[wk]
		flb, hasFlaky := in.flakyByWeek[wk]
		rfCount, hasFailures := in.failuresByWeek[wk]
		triageRate := in.triageByWeek[wk]

		hasActivity := in.activityByWeek[wk] ||
			(hasMain && (mb.testsRun > 0 || mb.lanesTotal > 0)) ||
			(hasFalseRed && fb.settledRed > 0) ||
			(hasDur && db.sampleCount > 0)

		pt := WeeklyTrendPoint{
			WeekStart:   wk,
			IsPartial:   meta.IsPartial,
			BucketLabel: meta.BucketLabel,
			HasActivity: hasActivity,
		}
		if !hasActivity {
			series = append(series, pt)
			continue
		}

		if hasMain && mb.lanesTotal > 0 {
			pt.MainPassRate = pctPtr(mb.lanesPass, mb.lanesTotal)
			pt.MainLanePassRate = pctPtr(mb.lanesPass, mb.lanesTotal)
			pt.MainLanesTotal = intPtr(mb.lanesTotal)
		}
		if hasMain && mb.strictTotal > 0 {
			pt.MainStrictLanePassRate = pctPtr(mb.strictPass, mb.strictTotal)
		}
		if hasMain && mb.testsRun > 0 {
			pt.MainTestsTotal = intPtr(mb.testsRun)
			pt.FirstTryTestRate = pctPtr(mb.firstPass, mb.testsRun)
			pt.FirstTryPassed = intPtr(mb.firstPass)
			pt.FirstTryTotal = intPtr(mb.testsRun)
		}
		if hasFalseRed && fb.settledRed > 0 {
			pt.PRFalseRedRate = pctPtr(fb.falseRed, fb.settledRed)
			pt.PRFalseRedCount = intPtr(fb.falseRed)
			pt.PRSettledRedCount = intPtr(fb.settledRed)
		}
		if hasFlaky && flb.totalTests > 0 {
			pt.FlakyTestRate = pctPtr(flb.flakyCount, flb.totalTests)
			pt.FlakyTestCount = intPtr(flb.flakyCount)
			pt.FlakyTestsTotal = intPtr(flb.totalTests)
		}
		if hasDur && db.sampleCount > 0 {
			pt.E2EP50Ms = db.p50Ms
			pt.E2EP90Ms = db.p90Ms
			pt.E2ESampleCount = intPtr(db.sampleCount)
		}
		if hasFailures {
			pt.RecurringFailuresCount = intPtr(rfCount)
		}
		pt.TriageCoverageRate = triageRate

		series = append(series, pt)
	}
	return series
}

// QueryWeeklyTrend returns UTC Monday-start weekly series across all KPIs with strict
// nil semantics on empty weeks and IsPartial / "Partial week" metadata.
func (s *Store) QueryWeeklyTrend(ctx context.Context, f FilterParams) ([]WeeklyTrendPoint, error) {
	if s == nil || s.Pool == nil {
		return nil, errors.New("kpi store pool is nil")
	}
	return cachedQuery(ctx, s, filterCacheKey("weekly-trend", f, ""), func(ctx context.Context) ([]WeeklyTrendPoint, error) {
		return s.queryWeeklyTrendUncached(ctx, f)
	})
}

func (s *Store) queryWeeklyTrendUncached(ctx context.Context, f FilterParams) ([]WeeklyTrendPoint, error) {
	refNow := s.effectiveRefNow(f)
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)

	metas := BuildUTCMondayWeeks(f.CurFromDate, f.CurToDate, refNow)
	weeks := make([]time.Time, len(metas))
	for i, m := range metas {
		weeks[i] = m.WeekStart
	}

	activity, err := s.queryWeeklyActivity(ctx, s.Pool, f)
	if err != nil {
		return nil, err
	}
	weeklyMain, err := s.queryWeeklyMainPassRatesQ(ctx, s.Pool, f)
	if err != nil {
		return nil, err
	}
	weeklyFlaky, err := s.queryWeeklyFlakyRates(ctx, s.Pool, f, weeks)
	if err != nil {
		return nil, err
	}
	weeklyDur, err := s.queryWeeklyE2EDurationQ(ctx, s.Pool, f)
	if err != nil {
		return nil, err
	}
	weeklyFalseRed, err := s.queryWeeklyPRFalseRedRatesQ(ctx, s.Pool, f, settledCutoff)
	if err != nil {
		return nil, err
	}
	weeklyFailures, err := s.queryWeeklyRecurringFailureCountsQ(ctx, s.Pool, f, weeks)
	if err != nil {
		return nil, err
	}
	weeklyTriage, err := s.queryWeeklyTriageCoverageQ(ctx, s.Pool, f, weeks)
	if err != nil {
		return nil, err
	}

	return buildWeeklyTrendPoints(metas, weeklyTrendInputs{
		activityByWeek: activity,
		mainByWeek:     weeklyMain,
		flakyByWeek:    weeklyFlaky,
		durByWeek:      weeklyDur,
		falseRedByWeek: weeklyFalseRed,
		failuresByWeek: weeklyFailures,
		triageByWeek:   weeklyTriage,
	}), nil
}

func (s *Store) queryWeeklyActivity(ctx context.Context, q dbQuerier, f FilterParams) (map[string]bool, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	wkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "m", "m")
	rows, err := q.Query(ctx, `
		SELECT `+wkExpr+` AS wk,
		       COALESCE(SUM(m.total_runs), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String()+`
		 GROUP BY 1
		HAVING COALESCE(SUM(m.total_runs), 0) > 0
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly activity: %w", err)
	}
	defer rows.Close()

	out := map[string]bool{}
	for rows.Next() {
		var wk string
		var runs int
		if err := rows.Scan(&wk, &runs); err != nil {
			return nil, fmt.Errorf("scan weekly activity: %w", err)
		}
		if runs > 0 {
			out[wk] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Also mark any week with commit-outcome test runs as active when lane rows are filtered differently.
	if err := s.queryWeeklyCommitActivityWithRepo(ctx, q, f, false, func(_, wk string) {
		out[wk] = true
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) queryWeeklyCommitActivityWithRepo(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	byRepo bool,
	onRow func(repo, wk string),
) error {
	bc := &sqlFilterBuilder{}
	cFromPH := bc.add(f.CurFromDate)
	cToPH := bc.add(f.CurToDate)
	var cWhere strings.Builder
	fmt.Fprintf(&cWhere, "c.metric_date >= %s AND c.metric_date <= %s", cFromPH, cToPH)
	cWhere.WriteString(appendCommitFilters(bc, "c", f))
	cWkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "c", "c")
	repoSel, groupBy := "''", "1, 2"
	if byRepo {
		repoSel = "c.repository"
	}
	cRows, err := q.Query(ctx, `
		SELECT `+repoSel+`, `+cWkExpr+` AS wk
		  FROM kpi_test_commit_outcomes c
		 WHERE `+cWhere.String()+`
		 GROUP BY `+groupBy+`
		HAVING COALESCE(SUM(c.run_count), 0) > 0
	`, bc.args...)
	if err != nil {
		return fmt.Errorf("weekly commit activity: %w", err)
	}
	defer cRows.Close()
	for cRows.Next() {
		var repo, wk string
		if err := cRows.Scan(&repo, &wk); err != nil {
			return fmt.Errorf("scan weekly commit activity: %w", err)
		}
		onRow(repo, wk)
	}
	return cRows.Err()
}

func (s *Store) queryWeeklyFlakyRates(ctx context.Context, q dbQuerier, f FilterParams, weeks []time.Time) (map[string]weeklyFlakyRateBucket, error) {
	out := map[string]weeklyFlakyRateBucket{}
	err := s.queryWeeklyFlakyRatesWithRepo(ctx, q, f, weeks, false, func(_ string, wk string, bkt weeklyFlakyRateBucket) {
		out[wk] = bkt
	})
	return out, err
}

func (s *Store) queryWeeklyFlakyRatesWithRepo(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	weeks []time.Time,
	byRepo bool,
	onRow func(repo, wk string, bkt weeklyFlakyRateBucket),
) error {
	if len(weeks) == 0 {
		return nil
	}

	weekStarts := make([]string, len(weeks))
	flakyFroms := make([]string, len(weeks))
	flakyTos := make([]string, len(weeks))
	var minFrom, maxTo time.Time

	for i, wStart := range weeks {
		sliceTo := wStart.AddDate(0, 0, 6)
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
		weekStarts[i] = wStart.Format("2006-01-02")
		flakyFroms[i] = flakyFrom.Format("2006-01-02")
		flakyTos[i] = sliceTo.Format("2006-01-02")
	}

	b := &sqlFilterBuilder{}
	wkArrPH := b.add(weekStarts)
	fromArrPH := b.add(flakyFroms)
	toArrPH := b.add(flakyTos)
	minPH := b.add(minFrom)
	maxPH := b.add(maxTo)

	repoCol, repoPrefix, repoOutSel := "repository", "", "''"
	if byRepo {
		repoPrefix = repoCol + ", "
		repoOutSel = repoCol
	}

	commitWhere := appendCommitFilters(b, "c", f)
	rows, err := q.Query(ctx, `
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
				`+repoPrefix+`test_id,
				project,
				platform,
				COUNT(*) FILTER (WHERE is_mixed)::integer AS flaky_commits,
				SUM(commit_runs)::bigint AS total_runs
			  FROM commit_agg
			 GROUP BY week_start, `+repoPrefix+`test_id, project, platform
		)
		SELECT
			`+repoOutSel+`,
			to_char(week_start, 'YYYY-MM-DD'),
			COUNT(*) FILTER (WHERE flaky_commits >= 2)::integer,
			COUNT(*) FILTER (WHERE total_runs > 0)::integer
		  FROM test_agg
		 GROUP BY `+repoPrefix+`week_start
	`, b.args...)
	if err != nil {
		return fmt.Errorf("weekly flaky rate: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var repo, wk string
		var bkt weeklyFlakyRateBucket
		if err := rows.Scan(&repo, &wk, &bkt.flakyCount, &bkt.totalTests); err != nil {
			return fmt.Errorf("scan weekly flaky rate: %w", err)
		}
		onRow(repo, wk, bkt)
	}
	return rows.Err()
}

func intPtr(v int) *int { return &v }
