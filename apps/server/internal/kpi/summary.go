package kpi

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func appendPlatformScope(b *sqlFilterBuilder, alias string, platform string) string {
	if platform == "" {
		return " AND " + alias + ".is_all_platforms = true"
	}
	ph := b.add(platform)
	return fmt.Sprintf(" AND %s.is_all_platforms = false AND %s.platform = %s", alias, alias, ph)
}

func (s *Store) queryE2EDurationByRepo(ctx context.Context, q dbQuerier, f FilterParams) (map[string]DurationRepoRow, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.stage = 'pr' AND m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, false))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	rows, err := q.Query(ctx, `
		SELECT m.repository,
		       PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY d.val) AS p50_ms,
		       PERCENTILE_CONT(0.9) WITHIN GROUP (ORDER BY d.val) AS p90_ms,
		       COUNT(d.val)::integer AS sample_count
		  FROM kpi_daily_lane_metrics m
		 JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val) ON d.val > 0
		 WHERE `+where.String()+`
		 GROUP BY m.repository
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("query e2e duration by_repo: %w", err)
	}
	defer rows.Close()

	out := map[string]DurationRepoRow{}
	for rows.Next() {
		var repo string
		var r DurationRepoRow
		if err := rows.Scan(&repo, &r.P50Ms, &r.P90Ms, &r.SampleCount); err != nil {
			return nil, fmt.Errorf("scan e2e duration by_repo: %w", err)
		}
		if repo != "" && r.SampleCount > 0 {
			out[repo] = r
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type weeklyMainBucket struct {
	firstPass, testsRun     int
	lanesPass, lanesTotal   int
	strictPass, strictTotal int
}

type weeklyDurationBucket struct {
	p50Ms, p90Ms *float64
	sampleCount  int
}

type weeklyPRFalseRedBucket struct {
	falseRed   int
	settledRed int
}

const pgWeekStartExpr = "(%s.metric_date - (EXTRACT(ISODOW FROM %s.metric_date)::int - 1))"

func (s *Store) queryWeeklyMainPassRatesQ(ctx context.Context, q dbQuerier, f FilterParams) (map[string]weeklyMainBucket, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.stage = 'main' AND m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	wkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "m", "m")
	rows, err := q.Query(ctx, `
		SELECT
			`+wkExpr+` AS wk,
			COALESCE(SUM(m.attempt1_first_attempt_passed_count), 0)::integer,
			COALESCE(SUM(m.attempt1_tests_run), 0)::integer,
			COALESCE(SUM(m.attempt1_lanes_passed), 0)::integer,
			COALESCE(SUM(m.attempt1_lanes_total), 0)::integer,
			COALESCE(SUM(m.attempt1_lanes_strict_pass), 0)::integer,
			COALESCE(SUM(m.attempt1_lanes_strict_elig), 0)::integer
		  FROM kpi_daily_lane_metrics m
		 WHERE `+where.String()+`
		 GROUP BY 1
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly main pass rate: %w", err)
	}
	defer rows.Close()

	out := map[string]weeklyMainBucket{}
	for rows.Next() {
		var wk string
		var val weeklyMainBucket
		if err := rows.Scan(&wk, &val.firstPass, &val.testsRun, &val.lanesPass, &val.lanesTotal, &val.strictPass, &val.strictTotal); err != nil {
			return nil, fmt.Errorf("scan weekly main pass rate: %w", err)
		}
		out[wk] = val
	}
	return out, rows.Err()
}

func (s *Store) queryWeeklyE2EDurationQ(ctx context.Context, q dbQuerier, f FilterParams) (map[string]weeklyDurationBucket, error) {
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	var where strings.Builder
	fmt.Fprintf(&where, "m.stage = 'pr' AND m.metric_date >= %s AND m.metric_date <= %s", fromPH, toPH)
	where.WriteString(b.appendCommonFilters("m", f, true))
	where.WriteString(appendPlatformScope(b, "m", f.Platform))

	wkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "m", "m")
	rows, err := q.Query(ctx, `
		SELECT
			`+wkExpr+` AS wk,
			PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY d.val),
			PERCENTILE_CONT(0.9) WITHIN GROUP (ORDER BY d.val),
			COUNT(d.val)::integer
		  FROM kpi_daily_lane_metrics m
		 JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val) ON d.val > 0
		 WHERE `+where.String()+`
		 GROUP BY 1
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly e2e duration: %w", err)
	}
	defer rows.Close()

	out := map[string]weeklyDurationBucket{}
	for rows.Next() {
		var wk string
		var val weeklyDurationBucket
		if err := rows.Scan(&wk, &val.p50Ms, &val.p90Ms, &val.sampleCount); err != nil {
			return nil, fmt.Errorf("scan weekly e2e duration: %w", err)
		}
		out[wk] = val
	}
	return out, rows.Err()
}

func (s *Store) queryWeeklyPRFalseRedRatesQ(
	ctx context.Context,
	q dbQuerier,
	f FilterParams,
	settledCutoff time.Time,
) (map[string]weeklyPRFalseRedBucket, error) {
	if metricStageExcluded(f, "pr") {
		return map[string]weeklyPRFalseRedBucket{}, nil
	}
	override := parseConfiguredE2ELanes(s.E2ELanes)
	b := &sqlFilterBuilder{}
	fromPH := b.add(f.CurFromDate)
	toPH := b.add(f.CurToDate)
	cutoffPH := b.add(settledCutoff)

	var where strings.Builder
	fmt.Fprintf(&where, "gr.gh_pr_number IS NOT NULL AND gr.gh_pr_number > 0 AND gr.is_red = true AND gr.metric_date >= %s AND gr.metric_date <= %s AND gr.group_created_at < %s", fromPH, toPH, cutoffPH)
	where.WriteString(appendE2ELanesFilter(b, "gr", override))
	where.WriteString(b.appendCommonFilters("gr", f, false))
	where.WriteString(appendPlatformScope(b, "gr", f.Platform))

	wkExpr := fmt.Sprintf("to_char("+pgWeekStartExpr+", 'YYYY-MM-DD')", "gr", "gr")
	rows, err := q.Query(ctx, `
		SELECT
			`+wkExpr+` AS wk,
			COUNT(*) FILTER (WHERE `+rerunGreenExpr("gr")+`)::integer,
			COUNT(*)::integer
		  FROM kpi_group_rollups gr
		 WHERE `+where.String()+`
		 GROUP BY 1
	`, b.args...)
	if err != nil {
		return nil, fmt.Errorf("weekly pr false-red rate: %w", err)
	}
	defer rows.Close()

	out := map[string]weeklyPRFalseRedBucket{}
	for rows.Next() {
		var wk string
		var val weeklyPRFalseRedBucket
		if err := rows.Scan(&wk, &val.falseRed, &val.settledRed); err != nil {
			return nil, fmt.Errorf("scan weekly pr false-red rate: %w", err)
		}
		out[wk] = val
	}
	return out, rows.Err()
}

func truncateToUTCWeekMonday(d time.Time) time.Time {
	d = d.UTC()
	u := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	offset := (int(u.Weekday()) + 6) % 7 // Monday = 0, Sunday = 6
	return u.AddDate(0, 0, -offset)
}

func pctPtr(num, denom int) *float64 {
	if denom <= 0 {
		return nil
	}
	v := float64(num) * 100.0 / float64(denom)
	return &v
}

func diffFloatPtr(cur, prior *float64) *float64 {
	if cur == nil || prior == nil {
		return nil
	}
	d := *cur - *prior
	return &d
}
