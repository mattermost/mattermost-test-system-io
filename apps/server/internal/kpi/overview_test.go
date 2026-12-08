package kpi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeRows struct {
	data [][]any
	idx  int
}

func (r *fakeRows) Close()                                       {}
func (r *fakeRows) Err() error                                   { return nil }
func (r *fakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *fakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *fakeRows) Values() ([]any, error)                       { return nil, nil }
func (r *fakeRows) RawValues() [][]byte                          { return nil }
func (r *fakeRows) Conn() *pgx.Conn                              { return nil }
func (r *fakeRows) Next() bool {
	if r.idx >= len(r.data) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeRows) Scan(dest ...any) error {
	row := r.data[r.idx-1]
	if len(dest) != len(row) {
		return fmt.Errorf("scan dest len %d != row len %d", len(dest), len(row))
	}
	for i, val := range row {
		switch d := dest[i].(type) {
		case *string:
			*d = val.(string)
		case *int:
			*d = val.(int)
		case **float64:
			*d = val.(*float64)
		default:
			return fmt.Errorf("unsupported scan type %T", dest[i])
		}
	}
	return nil
}

type fakeRepoTrendQuerier struct {
	commitActivitySQL  string
	commitActivityArgs []any
}

func (q *fakeRepoTrendQuerier) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	switch {
	case strings.Contains(sql, "FROM kpi_daily_lane_metrics m") && strings.Contains(sql, "attempt1_first_attempt_passed_count"):
		// Step 1: lane metrics — active on 2026-10-26 only; empty on 2026-11-02 and 2026-11-09.
		return &fakeRows{data: [][]any{
			{repoDesktop, "2026-10-26", 3, 10, 10, 3, 3, 3, 3, 0, 0},
			{repoMattermost, "2026-10-26", 4, 20, 20, 4, 4, 4, 4, 0, 0},
		}}, nil

	case strings.Contains(sql, "FROM kpi_test_commit_outcomes c") && !strings.Contains(sql, "week_windows"):
		// Step 1b: strict [CurFromDate, CurToDate] commit activity — active on 2026-10-26 and 2026-11-09, NOT 2026-11-02.
		q.commitActivitySQL = sql
		q.commitActivityArgs = append([]any(nil), args...)
		return &fakeRows{data: [][]any{
			{repoDesktop, "2026-10-26"},
			{repoDesktop, "2026-11-09"},
		}}, nil

	case strings.Contains(sql, "FROM kpi_daily_lane_metrics m") && strings.Contains(sql, "PERCENTILE_CONT"):
		return &fakeRows{}, nil

	case strings.Contains(sql, "FROM kpi_group_rollups gr"):
		return &fakeRows{}, nil

	case strings.Contains(sql, "WITH week_windows AS"):
		// Step 4: 14-day trailing flaky lookback returns a non-zero denominator on empty gap week 2026-11-02!
		return &fakeRows{data: [][]any{
			{repoDesktop, "2026-10-26", 0, 2},
			{repoDesktop, "2026-11-02", 0, 1}, // trailing spillover from 2026-10-26
			{repoDesktop, "2026-11-09", 1, 4},
			{repoMattermost, "2026-10-26", 0, 5},
		}}, nil

	case strings.Contains(sql, "FROM kpi_daily_signature_metrics m"):
		// Step 5: canonical recurring failure counts per repo/week.
		return &fakeRows{data: [][]any{
			{repoDesktop, "2026-10-26", 2},
			{repoDesktop, "2026-11-02", 1}, // inactive gap week must still keep RecurringFailuresCount=nil
			{repoDesktop, "2026-11-09", 1},
			{repoMattermost, "2026-10-26", 3},
		}}, nil

	default:
		return nil, fmt.Errorf("unexpected query in fakeRepoTrendQuerier: %s", sql)
	}
}

func (q *fakeRepoTrendQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	return nil
}

func TestQueryWeeklyTrendInputsByRepo_EmptyGapWeekIgnoresTrailingFlakyLookback(t *testing.T) {
	refNow := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	curFrom := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	curTo := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)

	f := FilterParams{
		Window:      Window30d,
		WindowDays:  30,
		CurFromDate: curFrom,
		CurToDate:   curTo,
	}
	metas := BuildUTCMondayWeeks(curFrom, curTo, refNow)
	if len(metas) != 3 {
		t.Fatalf("len(metas) = %d, want 3", len(metas))
	}

	s := &Store{Now: func() time.Time { return refNow }}
	q := &fakeRepoTrendQuerier{}

	inputs, err := s.queryWeeklyTrendInputsByRepoQ(t.Context(), q, f, metas, refNow)
	if err != nil {
		t.Fatalf("queryWeeklyTrendInputsByRepoQ: %v", err)
	}

	// Verify commit-activity query strictly and inclusively bounded by [CurFromDate, CurToDate].
	if !strings.Contains(q.commitActivitySQL, "c.metric_date >= $1") || !strings.Contains(q.commitActivitySQL, "c.metric_date <= $2") {
		t.Fatalf("commit activity query must use inclusive >= $1 and <= $2 bounds, got: %s", q.commitActivitySQL)
	}
	if len(q.commitActivityArgs) < 2 {
		t.Fatalf("expected >= 2 args for commit activity query, got %v", q.commitActivityArgs)
	}
	if !q.commitActivityArgs[0].(time.Time).Equal(curFrom) || !q.commitActivityArgs[1].(time.Time).Equal(curTo) {
		t.Fatalf("commit activity bounds = (%v, %v), want (%v, %v)", q.commitActivityArgs[0], q.commitActivityArgs[1], curFrom, curTo)
	}

	byRepo := buildRepoWeeklyTrendSeries(metas, []string{repoDesktop, repoMattermost}, inputs)
	if len(byRepo) != 2 {
		t.Fatalf("len(byRepo) = %d, want 2", len(byRepo))
	}

	desktop := byRepo[0]
	if desktop.Repository != repoDesktop || len(desktop.Series) != 3 {
		t.Fatalf("unexpected desktop series: %+v", desktop)
	}

	// Week 1 (2026-10-26): active with 0% flaky rate (0/2 tests) and 2 recurring failures.
	w1 := desktop.Series[0]
	if !w1.HasActivity || w1.FlakyTestRate == nil || *w1.FlakyTestRate != 0.0 {
		t.Fatalf("w1 = %+v, want HasActivity=true and FlakyTestRate=0.0", w1)
	}
	if w1.RecurringFailuresCount == nil || *w1.RecurringFailuresCount != 2 {
		t.Fatalf("w1 RecurringFailuresCount = %v, want 2", w1.RecurringFailuresCount)
	}

	// Gap week (2026-11-02): must remain inactive with nil flaky_test_rate and nil recurring_failures_count.
	gap := desktop.Series[1]
	if gap.WeekStart != "2026-11-02" {
		t.Fatalf("gap WeekStart = %q, want 2026-11-02", gap.WeekStart)
	}
	if gap.HasActivity {
		t.Fatalf("gap week HasActivity = true, want false (%+v)", gap)
	}
	if gap.FlakyTestRate != nil || gap.FlakyTestCount != nil || gap.FlakyTestsTotal != nil || gap.RecurringFailuresCount != nil {
		t.Fatalf("gap week metrics must be nil, got rate=%v count=%v total=%v rec=%v",
			gap.FlakyTestRate, gap.FlakyTestCount, gap.FlakyTestsTotal, gap.RecurringFailuresCount)
	}

	// Week 3 (2026-11-09): commit-outcome-only week stays active with 25% flaky rate (1/4 tests) and 1 recurring failure.
	w3 := desktop.Series[2]
	if !w3.HasActivity || w3.FlakyTestRate == nil || *w3.FlakyTestRate != 25.0 {
		t.Fatalf("w3 = %+v, want HasActivity=true and FlakyTestRate=25.0", w3)
	}
	if w3.RecurringFailuresCount == nil || *w3.RecurringFailuresCount != 1 {
		t.Fatalf("w3 RecurringFailuresCount = %v, want 1", w3.RecurringFailuresCount)
	}
}

func TestSharedWeeklyTrend_SingleFetchAndWindowSlicing(t *testing.T) {
	thuNow := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) // Thursday
	friNow := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) // Friday
	satNow := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) // Saturday
	sunNow := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) // Sunday
	tueNow := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC) // Tuesday (30d starts Monday 2026-10-26)

	for _, tc := range []struct {
		name           string
		refNow         time.Time
		window         string
		days           int
		wantFirstKey   string
		wantFirstPart  bool
		wantOverallLen int
		wantCalls      int
	}{
		{"7d_fri_to_thu_clips_w0_with_1_extra_w0_fetch", thuNow, Window7d, 7, "2026-11-16", true, 2, 2},
		{"30d_wed_to_thu_clips_w0_with_1_extra_w0_fetch", thuNow, Window30d, 30, "2026-10-26", true, 5, 2},
		{"90d_sun_clips_w0_with_1_extra_w0_fetch", sunNow, Window90d, 90, "2026-08-31", true, 13, 2},
		{"7d_mon_to_sun_single_fetch", sunNow, Window7d, 7, "2026-11-23", true, 1, 1},
		{"30d_mon_to_tue_single_fetch", tueNow, Window30d, 30, "2026-10-26", false, 5, 1},
		{"90d_fri_single_fetch", friNow, Window90d, 90, "2026-08-24", true, 14, 1},
		{"90d_sat_single_fetch", satNow, Window90d, 90, "2026-08-31", false, 13, 1},
		{"6m_queries_full_span_single_fetch", thuNow, Window6m, 180, "2026-05-25", true, 27, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			curFrom, curTo, _, _ := WindowBounds(tc.refNow, tc.days)
			f := FilterParams{Window: tc.window, WindowDays: tc.days, CurFromDate: curFrom, CurToDate: curTo}

			var fetched []FilterParams
			loader := newSharedWeeklyTrend(t.Context(), time.Second, func(_ context.Context, uf FilterParams) ([]WeeklyTrendPoint, error) {
				fetched = append(fetched, uf)
				metas := BuildUTCMondayWeeks(uf.CurFromDate, uf.CurToDate, tc.refNow)
				pts := make([]WeeklyTrendPoint, len(metas))
				for i, m := range metas {
					pts[i] = WeeklyTrendPoint{
						WeekStart:   m.WeekKey,
						IsPartial:   m.IsPartial,
						BucketLabel: m.BucketLabel,
					}
				}
				return pts, nil
			})

			u1, err := loader.load(t.Context(), f)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			spark := sliceSparkPoints(u1, f.CurToDate)
			if len(spark) != 13 {
				t.Fatalf("len(spark) = %d, want 13", len(spark))
			}

			overall, err := loader.loadOverall(t.Context(), f, tc.refNow)
			if err != nil {
				t.Fatalf("loadOverall: %v", err)
			}
			if len(fetched) != tc.wantCalls {
				t.Fatalf("fetch calls = %d, want %d", len(fetched), tc.wantCalls)
			}
			if len(overall) != tc.wantOverallLen {
				t.Fatalf("len(overall) = %d, want %d", len(overall), tc.wantOverallLen)
			}
			if overall[0].WeekStart != tc.wantFirstKey || overall[0].IsPartial != tc.wantFirstPart {
				t.Fatalf("overall[0] = %+v, want week=%s partial=%v", overall[0], tc.wantFirstKey, tc.wantFirstPart)
			}
			if tc.wantCalls == 2 {
				w0Fetch := fetched[1]
				w0End := truncateToUTCWeekMonday(curFrom).AddDate(0, 0, 6)
				if w0End.After(curTo) {
					w0End = curTo
				}
				if !w0Fetch.CurFromDate.Equal(curFrom) || !w0Fetch.CurToDate.Equal(w0End) {
					t.Fatalf("w0 fetch bounds = (%s, %s), want (%s, %s)",
						w0Fetch.CurFromDate.Format("2006-01-02"), w0Fetch.CurToDate.Format("2006-01-02"),
						curFrom.Format("2006-01-02"), w0End.Format("2006-01-02"))
				}
			}
		})
	}
}

func TestSharedWeeklyTrend_W0LeftClippingAndEdgeCases(t *testing.T) {
	refNow := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) // Thursday

	// Day-level synthetic observations: pre-window [w0 .. CurFromDate-1] has 0/90 passing,
	// while in-window [CurFromDate .. w0+6] has 10/10 passing -> unclipped w0 = 10.0% / 100 vs clipped w0 = 100.0% / 10.
	type dayStat struct {
		passed int
		total  int
	}
	dayStats := map[string]dayStat{
		// 30d w0 (Mon 2026-10-26 .. Sun 2026-11-01), CurFromDate = Wed 2026-10-28
		"2026-10-26": {passed: 0, total: 90},
		"2026-10-28": {passed: 10, total: 10},
		// 7d w0 (Mon 2026-11-16 .. Sun 2026-11-22), CurFromDate = Fri 2026-11-20
		"2026-11-16": {passed: 0, total: 90},
		"2026-11-20": {passed: 10, total: 10},
		// Current partial week (Mon 2026-11-23 .. Thu 2026-11-26)
		"2026-11-23": {passed: 40, total: 50},
	}

	aggregateByFilter := func(uf FilterParams) []WeeklyTrendPoint {
		metas := BuildUTCMondayWeeks(uf.CurFromDate, uf.CurToDate, refNow)
		type agg struct {
			passed int
			total  int
		}
		byWeek := map[string]agg{}
		for d := utcDate(uf.CurFromDate); !d.After(utcDate(uf.CurToDate)); d = d.AddDate(0, 0, 1) {
			st, ok := dayStats[d.Format("2006-01-02")]
			if !ok {
				continue
			}
			wk := truncateToUTCWeekMonday(d).Format("2006-01-02")
			cur := byWeek[wk]
			cur.passed += st.passed
			cur.total += st.total
			byWeek[wk] = cur
		}
		pts := make([]WeeklyTrendPoint, len(metas))
		for i, m := range metas {
			pt := WeeklyTrendPoint{
				WeekStart:   m.WeekKey,
				IsPartial:   m.IsPartial,
				BucketLabel: m.BucketLabel,
			}
			if a, ok := byWeek[m.WeekKey]; ok && a.total > 0 {
				pt.HasActivity = true
				pt.MainPassRate = pctPtr(a.passed, a.total)
				pt.MainLanesTotal = intPtr(a.total)
			}
			pts[i] = pt
		}
		return pts
	}

	for _, tc := range []struct {
		name           string
		curFrom        time.Time
		curTo          time.Time
		window         string
		days           int
		wantSparkW0Idx int
		wantSparkPct   float64
		wantSparkTotal int
		wantOvW0Active bool
		wantOvW0Pct    float64
		wantOvW0Total  int
		wantOvLen      int
	}{
		{
			name:           "7d_tue_to_sun_window_clips_w0_and_preserves_unclipped_sparkline",
			curFrom:        time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
			curTo:          time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
			window:         Window7d,
			days:           7,
			wantSparkW0Idx: 11, // 2026-11-16
			wantSparkPct:   10.0,
			wantSparkTotal: 100,
			wantOvW0Active: true,
			wantOvW0Pct:    100.0,
			wantOvW0Total:  10,
			wantOvLen:      2,
		},
		{
			name:           "30d_wed_to_thu_clips_w0_and_shares_overall_rest",
			curFrom:        time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC),
			curTo:          time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
			window:         Window30d,
			days:           30,
			wantSparkW0Idx: 8, // 2026-10-26
			wantSparkPct:   10.0,
			wantSparkTotal: 100,
			wantOvW0Active: true,
			wantOvW0Pct:    100.0,
			wantOvW0Total:  10,
			wantOvLen:      5,
		},
		{
			name:           "single_week_clipped_with_zero_in_window_activity",
			curFrom:        time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC),
			curTo:          time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC),
			window:         Window7d,
			days:           3,
			wantSparkW0Idx: 12, // 2026-11-23
			wantSparkPct:   80.0,
			wantSparkTotal: 50,
			wantOvW0Active: false,
			wantOvLen:      1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := FilterParams{
				Window:      tc.window,
				WindowDays:  tc.days,
				Repo:        repoMattermost,
				CurFromDate: tc.curFrom,
				CurToDate:   tc.curTo,
			}

			calls := 0
			loader := newSharedWeeklyTrend(t.Context(), time.Second, func(_ context.Context, uf FilterParams) ([]WeeklyTrendPoint, error) {
				calls++
				return aggregateByFilter(uf), nil
			})

			u, err := loader.load(t.Context(), f)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			spark := sliceSparkPoints(u, f.CurToDate)
			if len(spark) != 13 {
				t.Fatalf("len(spark) = %d, want 13", len(spark))
			}
			if !spark[tc.wantSparkW0Idx].HasActivity || spark[tc.wantSparkW0Idx].MainPassRate == nil ||
				*spark[tc.wantSparkW0Idx].MainPassRate != tc.wantSparkPct ||
				*spark[tc.wantSparkW0Idx].MainLanesTotal != tc.wantSparkTotal {
				t.Fatalf("spark[%d] = %+v, want %.1f%% / %d",
					tc.wantSparkW0Idx, spark[tc.wantSparkW0Idx], tc.wantSparkPct, tc.wantSparkTotal)
			}

			// Simulate Overview/RepoDetail single-repo computeOverviewWeeklyTrends path with trendLoader.
			s := &Store{Now: func() time.Time { return refNow }}
			panel, err := s.computeOverviewWeeklyTrends(t.Context(), f, []string{repoMattermost}, refNow, loader)
			if err != nil {
				t.Fatalf("computeOverviewWeeklyTrends: %v", err)
			}
			if calls != 2 {
				t.Fatalf("fetch calls = %d, want 2", calls)
			}
			if len(panel.Overall) != tc.wantOvLen {
				t.Fatalf("len(panel.Overall) = %d, want %d", len(panel.Overall), tc.wantOvLen)
			}
			if len(panel.ByRepo) != 1 || len(panel.ByRepo[0].Series) != tc.wantOvLen {
				t.Fatalf("panel.ByRepo = %+v, want 1 repo series of len %d", panel.ByRepo, tc.wantOvLen)
			}

			// Ground truth (what QueryMetricDetail with trendLoader==nil computes).
			direct := aggregateByFilter(f)
			if len(direct) != tc.wantOvLen {
				t.Fatalf("len(direct) = %d, want %d", len(direct), tc.wantOvLen)
			}

			w0 := panel.Overall[0]
			if !w0.IsPartial || w0.BucketLabel != PartialWeekLabel {
				t.Fatalf("overall[0] partial=%v label=%q, want true / %q", w0.IsPartial, w0.BucketLabel, PartialWeekLabel)
			}
			if tc.wantOvW0Active {
				if !w0.HasActivity || w0.MainPassRate == nil || *w0.MainPassRate != tc.wantOvW0Pct || *w0.MainLanesTotal != tc.wantOvW0Total {
					t.Fatalf("overall[0] = %+v, want %.1f%% / %d", w0, tc.wantOvW0Pct, tc.wantOvW0Total)
				}
			} else if w0.HasActivity || w0.MainPassRate != nil || w0.MainLanesTotal != nil {
				t.Fatalf("overall[0] = %+v, want HasActivity=false and nil metrics", w0)
			}

			// Verify Overview.Overall, Overview.ByRepo[0].Series, and MetricDetail ground truth match for every week.
			for i := range direct {
				ovPt := panel.Overall[i]
				repoPt := panel.ByRepo[0].Series[i]
				dirPt := direct[i]
				if ovPt.WeekStart != dirPt.WeekStart || ovPt.HasActivity != dirPt.HasActivity ||
					ovPt.IsPartial != dirPt.IsPartial || ovPt.BucketLabel != dirPt.BucketLabel ||
					repoPt.WeekStart != dirPt.WeekStart || repoPt.HasActivity != dirPt.HasActivity {
					t.Fatalf("week %d metadata mismatch: overall=%+v byRepo=%+v direct=%+v", i, ovPt, repoPt, dirPt)
				}
				if (ovPt.MainPassRate == nil) != (dirPt.MainPassRate == nil) ||
					(ovPt.MainPassRate != nil && *ovPt.MainPassRate != *dirPt.MainPassRate) ||
					(repoPt.MainPassRate == nil) != (dirPt.MainPassRate == nil) ||
					(repoPt.MainPassRate != nil && *repoPt.MainPassRate != *dirPt.MainPassRate) {
					t.Fatalf("week %d MainPassRate mismatch: overall=%v byRepo=%v direct=%v",
						i, ovPt.MainPassRate, repoPt.MainPassRate, dirPt.MainPassRate)
				}
				if (ovPt.MainLanesTotal == nil) != (dirPt.MainLanesTotal == nil) ||
					(ovPt.MainLanesTotal != nil && *ovPt.MainLanesTotal != *dirPt.MainLanesTotal) {
					t.Fatalf("week %d MainLanesTotal mismatch: overall=%v direct=%v",
						i, ovPt.MainLanesTotal, dirPt.MainLanesTotal)
				}
			}
		})
	}
}

type fakeAggRow struct {
	vals []any
}

func (r fakeAggRow) Scan(dest ...any) error {
	if len(dest) != len(r.vals) {
		return fmt.Errorf("scan dest len %d != vals len %d", len(dest), len(r.vals))
	}
	for i, val := range r.vals {
		switch d := dest[i].(type) {
		case *int:
			*d = val.(int)
		case **float64:
			*d = val.(*float64)
		default:
			return fmt.Errorf("unsupported agg scan type %T", dest[i])
		}
	}
	return nil
}

type recordedQuery struct {
	sql  string
	args []any
}

type fakeWindowAggQuerier struct {
	queries []recordedQuery
}

func (q *fakeWindowAggQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (q *fakeWindowAggQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.queries = append(q.queries, recordedQuery{sql: sql, args: append([]any(nil), args...)})
	switch {
	case strings.Contains(sql, "attempt1_lanes_passed"):
		return fakeAggRow{vals: []any{0, 0, 0, 0, 0, 4}}
	case strings.Contains(sql, "PERCENTILE_CONT"):
		return fakeAggRow{vals: []any{(*float64)(nil), 0}}
	case strings.Contains(sql, "FROM kpi_test_commit_outcomes c"):
		return fakeAggRow{vals: []any{0, 0}}
	default:
		return fakeAggRow{vals: []any{0}}
	}
}

func TestQueryWindowAggregateStats_AppliesStageFilter(t *testing.T) {
	refNow := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	curFrom, curTo, _, _ := WindowBounds(refNow, 14)
	settledCutoff := refNow.Add(-settledAfterHours * time.Hour)
	s := &Store{Now: func() time.Time { return refNow }}

	t.Run("explicit stage=pr filters main-pass and flaky queries while allowing PR metrics", func(t *testing.T) {
		q := &fakeWindowAggQuerier{}
		var prFalseRedCalls int
		prFn := func(context.Context, FilterParams, time.Time, time.Time, time.Time) (int, int, error) {
			prFalseRedCalls++
			return 1, 3, nil
		}
		f := FilterParams{Stage: "pr", CurFromDate: curFrom, CurToDate: curTo}
		st, err := s.queryWindowAggregateStatsWith(t.Context(), q, prFn, f, curFrom, curTo, settledCutoff)
		if err != nil {
			t.Fatalf("queryWindowAggregateStatsWith(stage=pr): %v", err)
		}
		if len(q.queries) != 3 {
			t.Fatalf("expected 3 SQL queries, got %d", len(q.queries))
		}
		for i, want := range []string{"m.stage = $3", "m.stage = $3", "c.stage = $3"} {
			if !strings.Contains(q.queries[i].sql, want) {
				t.Fatalf("query[%d] missing %q: %s", i, want, q.queries[i].sql)
			}
			if len(q.queries[i].args) < 3 || q.queries[i].args[2] != "pr" {
				t.Fatalf("query[%d] args = %v, want arg[2]=\"pr\"", i, q.queries[i].args)
			}
		}
		if prFalseRedCalls != 1 || st.prFalseRedCount != 1 || st.prSettledRed != 3 {
			t.Fatalf("expected PR false-red to run for stage=pr, got calls=%d falseRed=%d settled=%d",
				prFalseRedCalls, st.prFalseRedCount, st.prSettledRed)
		}
	})

	t.Run("explicit stage=main filters PR duration and skips PR false-red", func(t *testing.T) {
		q := &fakeWindowAggQuerier{}
		var prFalseRedCalls int
		prFn := func(context.Context, FilterParams, time.Time, time.Time, time.Time) (int, int, error) {
			prFalseRedCalls++
			return 1, 3, nil
		}
		f := FilterParams{Stage: stageMain, CurFromDate: curFrom, CurToDate: curTo}
		st, err := s.queryWindowAggregateStatsWith(t.Context(), q, prFn, f, curFrom, curTo, settledCutoff)
		if err != nil {
			t.Fatalf("queryWindowAggregateStatsWith(stage=main): %v", err)
		}
		if len(q.queries) != 3 {
			t.Fatalf("expected 3 SQL queries, got %d", len(q.queries))
		}
		if !strings.Contains(q.queries[1].sql, "m.stage = 'pr'") || !strings.Contains(q.queries[1].sql, "m.stage = $3") {
			t.Fatalf("duration query missing conflicting stage filter: %s", q.queries[1].sql)
		}
		if len(q.queries[1].args) < 3 || q.queries[1].args[2] != stageMain {
			t.Fatalf("duration query args = %v, want arg[2]=%q", q.queries[1].args, stageMain)
		}
		if prFalseRedCalls != 0 || st.prFalseRedCount != 0 || st.prSettledRed != 0 {
			t.Fatalf("expected empty PR false-red for stage=main, got calls=%d falseRed=%d settled=%d",
				prFalseRedCalls, st.prFalseRedCount, st.prSettledRed)
		}
	})

	t.Run("omitted stage keeps default unfiltered stage behavior", func(t *testing.T) {
		q := &fakeWindowAggQuerier{}
		var prFalseRedCalls int
		prFn := func(context.Context, FilterParams, time.Time, time.Time, time.Time) (int, int, error) {
			prFalseRedCalls++
			return 0, 0, nil
		}
		f := FilterParams{CurFromDate: curFrom, CurToDate: curTo}
		if _, err := s.queryWindowAggregateStatsWith(t.Context(), q, prFn, f, curFrom, curTo, settledCutoff); err != nil {
			t.Fatalf("queryWindowAggregateStatsWith(omitted stage): %v", err)
		}
		if strings.Contains(q.queries[0].sql, "m.stage = $") {
			t.Fatalf("main agg should not add dynamic stage filter when Stage is omitted: %s", q.queries[0].sql)
		}
		if strings.Contains(q.queries[1].sql, "m.stage = $") {
			t.Fatalf("duration agg should not add dynamic stage filter when Stage is omitted: %s", q.queries[1].sql)
		}
		if prFalseRedCalls != 1 {
			t.Fatalf("expected PR false-red to run when Stage is omitted, got calls=%d", prFalseRedCalls)
		}
	})
}

func TestSharedWeeklyTrend_ContextAwareWaitAndCardsPanelPreservesCards(t *testing.T) {
	refNow := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	curFrom, curTo, priorFrom, priorTo := WindowBounds(refNow, 14)
	f := FilterParams{
		Window:        Window14d,
		WindowDays:    14,
		CurFromDate:   curFrom,
		CurToDate:     curTo,
		PriorFromDate: priorFrom,
		PriorToDate:   priorTo,
	}

	const weekNov23 = "2026-11-23"

	t.Run("load unblocks on caller ctx cancel without aborting shared fetch", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		loader := newSharedWeeklyTrend(t.Context(), 2*time.Second, func(_ context.Context, _ FilterParams) ([]WeeklyTrendPoint, error) {
			close(started)
			<-release
			return []WeeklyTrendPoint{{WeekStart: weekNov23, HasActivity: true}}, nil
		})

		waitCtx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		_, err := loader.load(waitCtx, f)
		if !errors.Is(err, context.DeadlineExceeded) {
			close(release)
			t.Fatalf("load(waitCtx) err = %v, want DeadlineExceeded", err)
		}

		close(release)
		<-started
		pts, err := loader.load(t.Context(), f)
		if err != nil || len(pts) != 1 || pts[0].WeekStart != weekNov23 {
			t.Fatalf("post-release load = (%+v, %v), want 1 point", pts, err)
		}
	})

	t.Run("cards panel omits slow sparklines before deadline instead of discarding cards", func(t *testing.T) {
		s := &Store{
			Pool:     new(pgxpool.Pool),
			CacheTTL: time.Minute,
			Now:      func() time.Time { return refNow },
		}
		// Pre-populate targets cache so ResolveTargets does not touch s.Pool.
		asOfKey := fmt.Sprintf("targets:%q:%s", "", utcDate(refNow).Format("2006-01-02"))
		if _, err := cachedQueryNoBulkhead(t.Context(), s, asOfKey, func(context.Context) (map[string]TargetSpec, error) {
			return DefaultTargets(), nil
		}); err != nil {
			t.Fatalf("seed targets cache: %v", err)
		}

		releaseWeekly := make(chan struct{})
		defer close(releaseWeekly)
		loader := newSharedWeeklyTrend(t.Context(), time.Second, func(wCtx context.Context, _ FilterParams) ([]WeeklyTrendPoint, error) {
			select {
			case <-releaseWeekly:
			case <-wCtx.Done():
				return nil, wCtx.Err()
			}
			return []WeeklyTrendPoint{{WeekStart: weekNov23}}, nil
		})

		q := &fakeWindowAggQuerier{}
		prFn := func(context.Context, FilterParams, time.Time, time.Time, time.Time) (int, int, error) {
			return 0, 0, nil
		}
		panel := RunPanel(t.Context(), 50*time.Millisecond, func(pCtx context.Context) (OverviewCardsPanel, error) {
			return s.computeOverviewCardsWith(pCtx, q, prFn, f, refNow, loader)
		})
		if panel.Error != nil || panel.Data == nil {
			t.Fatalf("cards panel degraded unexpectedly: data=%v err=%+v", panel.Data, panel.Error)
		}
		if len(panel.Data.Cards) != 5 {
			t.Fatalf("cards len = %d, want 5", len(panel.Data.Cards))
		}
		for _, c := range panel.Data.Cards {
			if len(c.Sparkline) != 0 {
				t.Fatalf("expected omitted sparkline on slow weekly trend, got len=%d on %s", len(c.Sparkline), c.Metric)
			}
		}
	})
}
