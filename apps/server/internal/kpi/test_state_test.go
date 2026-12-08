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

func TestClassifyTestStateWithWindowHistory_OngoingSliceNotFixed(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	curFrom14d, _, _, _ := WindowBounds(now, TrendWindowDays)
	olderFirstSeen := curFrom14d.Add(-25 * 24 * time.Hour)

	// 2 mixed commits 20-21 days ago inside a 30d window (0 in trailing 14d) with >= 5 clean runs
	// must NOT be classified as Fixed while the same slice is Ongoing in the selected window.
	state, flaky := classifyTestStateWithWindowHistory(0, 2, 10, 2, 5, olderFirstSeen, curFrom14d)
	if state != TestStateKnown || flaky {
		t.Fatalf("ongoing in selected 30d window got (%q, %v), want (%q, false)", state, flaky, TestStateKnown)
	}

	// Single mixed commit 20 days ago (below Ongoing threshold <2) with 0 in 14d and >= 5 clean runs is Fixed.
	state, flaky = classifyTestStateWithWindowHistory(0, 1, 10, 1, 5, olderFirstSeen, curFrom14d)
	if state != TestStateFixed || flaky {
		t.Fatalf("single older mixed commit got (%q, %v), want (%q, false)", state, flaky, TestStateFixed)
	}

	// 0 mixed commits in both 14d and selected window, historical > 0, runsAfter >= 5 is Fixed.
	state, flaky = classifyTestStateWithWindowHistory(0, 0, 10, 2, 5, olderFirstSeen, curFrom14d)
	if state != TestStateFixed || flaky {
		t.Fatalf("fully clean window got (%q, %v), want (%q, false)", state, flaky, TestStateFixed)
	}

	// >= 2 mixed commits in trailing 14d remains Flaky.
	state, flaky = classifyTestStateWithWindowHistory(2, 2, 10, 2, 5, olderFirstSeen, curFrom14d)
	if state != TestStateFlaky || !flaky {
		t.Fatalf("14d flaky got (%q, %v), want (%q, true)", state, flaky, TestStateFlaky)
	}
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
