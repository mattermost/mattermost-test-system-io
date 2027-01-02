package kpi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type testStateMockRow struct {
	vals []any
}

func (r testStateMockRow) Scan(dest ...any) error {
	if len(dest) != len(r.vals) {
		return fmt.Errorf("scan dest len %d != vals len %d", len(dest), len(r.vals))
	}
	for i, val := range r.vals {
		*(dest[i].(*int)) = val.(int)
	}
	return nil
}

type testStateMockQuerier struct {
	lastSQL  string
	lastArgs []any
	rowVals  []any
}

func (q *testStateMockQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}

func (q *testStateMockQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.lastSQL = sql
	q.lastArgs = append([]any(nil), args...)
	return testStateMockRow{vals: q.rowVals}
}

func TestQueryTestFlakyHistoryQ_SelectedWindowGuard(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	curFrom14d, curTo, _, _ := WindowBounds(now, TrendWindowDays)
	win30From, _, _, _ := WindowBounds(now, 30)
	fixedLookbackFrom := curTo.AddDate(0, 0, -90)

	q := &testStateMockQuerier{
		rowVals: []any{0, 2, 2, 0},
	}
	f := FilterParams{
		Window:      Window30d,
		WindowDays:  30,
		CurFromDate: win30From,
		CurToDate:   curTo,
	}
	c14, cWin, hist, after, err := queryTestFlakyHistoryQ(
		t.Context(), q, uuid.New(), f, fixedLookbackFrom, curFrom14d, win30From, curTo,
	)
	if err != nil {
		t.Fatalf("queryTestFlakyHistoryQ: %v", err)
	}
	if c14 != 0 || cWin != 2 || hist != 2 || after != 0 {
		t.Fatalf("got (%d, %d, %d, %d), want (0, 2, 2, 0)", c14, cWin, hist, after)
	}
	for _, wantSQL := range []string{
		"is_mixed_win",
		"flaky_commits_win",
		"ps.flaky_commits_14d = 0",
		"ps.flaky_commits_win < 2",
	} {
		if !strings.Contains(q.lastSQL, wantSQL) {
			t.Fatalf("SQL missing %q:\n%s", wantSQL, q.lastSQL)
		}
	}
	if len(q.lastArgs) < 5 {
		t.Fatalf("expected >= 5 args, got %v", q.lastArgs)
	}
	if !q.lastArgs[3].(time.Time).Equal(curFrom14d) || !q.lastArgs[4].(time.Time).Equal(win30From) {
		t.Fatalf("window args = (%v, %v), want (14d=%v, 30d=%v)", q.lastArgs[3], q.lastArgs[4], curFrom14d, win30From)
	}
}
