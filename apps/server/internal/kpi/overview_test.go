package kpi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
			{repoDesktop, "2026-10-26", 3, 10, 10, 3, 3, 3, 3},
			{repoMattermost, "2026-10-26", 4, 20, 20, 4, 4, 4, 4},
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

	// Week 1 (2026-10-26): active with 0% flaky rate (0/2 tests).
	w1 := desktop.Series[0]
	if !w1.HasActivity || w1.FlakyTestRate == nil || *w1.FlakyTestRate != 0.0 {
		t.Fatalf("w1 = %+v, want HasActivity=true and FlakyTestRate=0.0", w1)
	}

	// Gap week (2026-11-02): must remain inactive with nil flaky_test_rate.
	gap := desktop.Series[1]
	if gap.WeekStart != "2026-11-02" {
		t.Fatalf("gap WeekStart = %q, want 2026-11-02", gap.WeekStart)
	}
	if gap.HasActivity {
		t.Fatalf("gap week HasActivity = true, want false (%+v)", gap)
	}
	if gap.FlakyTestRate != nil || gap.FlakyTestCount != nil || gap.FlakyTestsTotal != nil {
		t.Fatalf("gap week metrics must be nil, got rate=%v count=%v total=%v",
			gap.FlakyTestRate, gap.FlakyTestCount, gap.FlakyTestsTotal)
	}

	// Week 3 (2026-11-09): commit-outcome-only week stays active with 25% flaky rate (1/4 tests).
	w3 := desktop.Series[2]
	if !w3.HasActivity || w3.FlakyTestRate == nil || *w3.FlakyTestRate != 25.0 {
		t.Fatalf("w3 = %+v, want HasActivity=true and FlakyTestRate=25.0", w3)
	}
}
