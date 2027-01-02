package kpi

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestAggregateTriageIndexRows_UnifiedMetricDateBasisAndConflictFlags(t *testing.T) {
	// Window ends on Sunday 2026-11-29; verdict was created on Monday 2026-11-30 for the Sunday run.
	from := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	metas := BuildUTCMondayWeeks(from, to, to)
	if len(metas) != 1 || metas[0].WeekKey != "2026-11-23" {
		t.Fatalf("unexpected metas: %+v", metas)
	}

	highConf := 0.95
	rows := []PRTriageVerdictRow{
		{
			ID:           "v1",
			Repository:   "mattermost/mattermost",
			PRNumber:     40217,
			SignatureID:  "sig-1",
			ErrorClass:   "TimeoutError",
			ErrorMessage: "waiting for selector foo",
			Outcome:      triageOutcomeUnblocked,
			Confidence:   &highConf,
			CreatedAt:    time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC), // Monday after Sunday window
			metricDate:   to,                                            // Sunday run metric_date
		},
		{
			ID:           "v2",
			Repository:   "mattermost/mattermost",
			PRNumber:     40217,
			SignatureID:  "sig-1",
			ErrorClass:   "TimeoutError",
			ErrorMessage: "waiting for selector foo",
			Outcome:      triageOutcomeBlocked,
			Confidence:   &highConf,
			CreatedAt:    time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC),
			metricDate:   to,
		},
	}

	agg := aggregateTriageIndexRows(rows, metas)
	if len(agg.weeklyOut) != 1 || agg.weeklyOut[0].Total != 2 || agg.weeklyOut[0].Unblocked != 1 || agg.weeklyOut[0].Blocked != 1 {
		t.Fatalf("weeklyOut = %+v, want total=2 (unblocked=1, blocked=1) in 2026-11-23", agg.weeklyOut)
	}

	if len(agg.conflicts) != 1 {
		t.Fatalf("len(conflicts) = %d, want 1", len(agg.conflicts))
	}
	c := agg.conflicts[0]
	for _, r := range append(append([]PRTriageVerdictRow{}, c.Unblocked...), c.Blocked...) {
		if !r.IsConflict || !r.NeedsReview {
			t.Fatalf("conflict verdict %s missing flags: IsConflict=%v NeedsReview=%v", r.ID, r.IsConflict, r.NeedsReview)
		}
	}
}

type triageMockRows struct {
	data [][]any
	idx  int
}

func (r *triageMockRows) Close()                                       {}
func (r *triageMockRows) Err() error                                   { return nil }
func (r *triageMockRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *triageMockRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *triageMockRows) Values() ([]any, error)                       { return nil, nil }
func (r *triageMockRows) RawValues() [][]byte                          { return nil }
func (r *triageMockRows) Conn() *pgx.Conn                              { return nil }
func (r *triageMockRows) Next() bool {
	if r.idx >= len(r.data) {
		return false
	}
	r.idx++
	return true
}
func (r *triageMockRows) Scan(dest ...any) error {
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
		case *bool:
			*d = val.(bool)
		case *time.Time:
			*d = val.(time.Time)
		default:
			return fmt.Errorf("unsupported triage scan type %T", dest[i])
		}
	}
	return nil
}

func TestScanPRTriageVerdictRow(t *testing.T) {
	conf := 0.91
	created := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		data  []any
		check func(*testing.T, PRTriageVerdictRow)
	}{
		{"text summary carries cost", []any{
			"v-1", "rg-1", "Run summary\nAI calls: 2 ($0.0143)\nDone.",
			"mattermost/mattermost", 40217, "e2e-1", "abcdef1234567",
			"refs/pull/40217/head", "", "100", "1",
			"test title", "sig-1", "TimeoutError", "waiting for selector",
			"flaky", "ai", "flaky", &conf, "claude",
			"flaky on main", "https://triage.example/1", false, created,
		}, func(t *testing.T, r PRTriageVerdictRow) {
			if !r.HasWorkflowSummary || r.AICostUSD == nil || math.Abs(*r.AICostUSD-0.0143) > 1e-6 || r.aiCallsCount != 2 {
				t.Fatalf("summary/cost = (has=%v cost=%v calls=%d)", r.HasWorkflowSummary, r.AICostUSD, r.aiCallsCount)
			}
		}},
		{"empty summary on reused blocked verdict", []any{
			"v-2", "rg-2", "",
			"mattermost/mattermost", 40218, "e2e-1", "abcdef1234567",
			"refs/pull/40218/head", "", "101", "1",
			"test title 2", "sig-2", "Error", "boom",
			"kept_red", "ai", "adjudicator_blame", (*float64)(nil), "claude",
			"pr regression", "https://triage.example/2", true, created,
		}, func(t *testing.T, r PRTriageVerdictRow) {
			if r.HasWorkflowSummary || r.AICostUSD != nil || !r.Reused || r.Outcome != triageOutcomeBlocked {
				t.Fatalf("row = %+v", r)
			}
		}},
		{"invalid cost keeps row and JSON", []any{
			"v-1", "rg-1", "Run summary\nAI calls: 2 ($" + strings.Repeat("9", 305) + ")\nDone.",
			"mattermost/mattermost", 40217, "e2e-1", "abcdef1234567",
			"refs/pull/40217/head", "", "100", "1",
			"test title", "sig-1", "TimeoutError", "waiting for selector",
			"flaky", "ai", "flaky", &conf, "claude",
			"flaky on main", "https://triage.example/1", false, created,
		}, func(t *testing.T, r PRTriageVerdictRow) {
			if !r.HasWorkflowSummary || r.AICostUSD != nil || r.Label != "flaky" {
				t.Fatalf("row = has_summary:%v cost:%v label:%q, want summary kept, cost omitted, verdict kept", r.HasWorkflowSummary, r.AICostUSD, r.Label)
			}
			if _, err := json.Marshal(r); err != nil {
				t.Fatalf("json.Marshal(row): %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := &triageMockRows{data: [][]any{tc.data}}
			if !rows.Next() {
				t.Fatal("expected row")
			}
			r, err := scanPRTriageVerdictRow(rows)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			tc.check(t, r)
		})
	}
}

func TestParseTriageSummaryCost_RejectsOutOfRangeAmounts(t *testing.T) {
	tests := []struct {
		name      string
		summary   string
		wantOK    bool
		wantCalls int
		wantCost  float64
	}{
		{"valid four decimals", "AI calls: 2 ($0.0143)", true, 2, 0.0143},
		{"rounds to four decimals", "AI calls: 1 ($0.123456)", true, 1, 0.1235},
		{"305 digit amount", "AI calls: 2 ($" + strings.Repeat("9", 305) + ")", false, 0, 0},
		{"above the cap", "AI calls: 2 ($1000000001)", false, 0, 0},
		{"call count above the cap", "AI calls: 1000001 ($1)", false, 0, 0},
		{"call count at the cap", "AI calls: 1000000 ($1)", true, 1000000, 1},
		{"call count that overflows", "AI calls: 99999999999999999999 ($1)", false, 0, 0},
		{"no cost line", "nothing here", false, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls, cost, ok := parseTriageSummaryCost(tc.summary)
			if ok != tc.wantOK || calls != tc.wantCalls || math.Abs(cost-tc.wantCost) > 1e-9 {
				t.Fatalf("parseTriageSummaryCost = (%d, %v, %v), want (%d, %v, %v)", calls, cost, ok, tc.wantCalls, tc.wantCost, tc.wantOK)
			}
		})
	}
}

func TestAggregateTriageIndexRows_CallCountsNeverWrap(t *testing.T) {
	cost := 1.0
	row := func(id string) PRTriageVerdictRow {
		return PRTriageVerdictRow{ID: id, ReportGroupID: id, Repository: "r", PRNumber: 1, AICostUSD: &cost, aiCallsCount: maxTriageAICalls}
	}
	rows := make([]PRTriageVerdictRow, 0, 3000)
	for i := range 3000 {
		rows = append(rows, row(fmt.Sprint("g", i)))
	}
	if got := aggregateTriageIndexRows(rows, nil).aiCallsCount; got != 3000*maxTriageAICalls {
		t.Fatalf("aiCallsCount = %d, want %d", got, 3000*maxTriageAICalls)
	}
}

func TestAggregateTriageIndexRows_OverflowingCostTotalIsOmitted(t *testing.T) {
	huge := math.MaxFloat64
	rows := []PRTriageVerdictRow{
		{ID: "a", ReportGroupID: "g1", Repository: "r", PRNumber: 1, AICostUSD: &huge, aiCallsCount: 1},
		{ID: "b", ReportGroupID: "g2", Repository: "r", PRNumber: 1, AICostUSD: &huge, aiCallsCount: 1},
	}
	agg := aggregateTriageIndexRows(rows, nil)
	if agg.totalAICostUSD != nil {
		t.Fatalf("totalAICostUSD = %v, want nil for an overflowing sum", *agg.totalAICostUSD)
	}
	if _, err := json.Marshal(agg.totalAICostUSD); err != nil {
		t.Fatalf("json.Marshal(total): %v", err)
	}
}

func TestAggregateTriageIndexRows_ConflictKeySeparatesSourceFiles(t *testing.T) {
	const msg = "waiting for selector foo"
	for _, tc := range []struct {
		name          string
		frameA        string
		frameB        string
		msgA          string
		msgB          string
		wantConflicts int
	}{
		{"different source files", "specs/a.spec.ts:10:2", "specs/b.spec.ts:10:2", msg, msg, 0},
		{"different files behind the same callee", "Object.<anonymous> (<repo>/specs/a.spec.ts:10:2)", "Object.<anonymous> (<repo>/specs/b.spec.ts:10:2)", msg, msg, 0},
		{"same file on another line", "specs/a.spec.ts:10:2", "specs/a.spec.ts:99:1", msg, msg, 1},
		{"same file written with callee and repo prefix", "async specs/a.spec.ts:10:2", "Object.<anonymous> (<repo>/specs/a.spec.ts:12:2)", msg, msg, 1},
		{"same file with different log tails", "specs/a.spec.ts:10:2", "specs/a.spec.ts:10:2", msg + "\nLast log lines:\nworker 1", msg + "\nLast log lines:\nworker 2", 1},
		{"no frames falls back to the message", "", "", msg, msg, 1},
		{"spaced bare file names", "login smoke test.spec.ts:10:2", "signup smoke test.spec.ts:10:2", msg, msg, 0},
		{"spaced file names behind a callee", "fn (login smoke test.spec.ts:10:2)", "fn (signup smoke test.spec.ts:10:2)", msg, msg, 0},
		{"spaced file names under the repo", "<repo>/specs/login smoke test.spec.ts:10:2", "<repo>/specs/signup smoke test.spec.ts:10:2", msg, msg, 0},
		{"spaced file names under the repo behind a callee", "Object.<anonymous> (<repo>/specs/login smoke test.spec.ts:10:2)", "Object.<anonymous> (<repo>/specs/signup smoke test.spec.ts:10:2)", msg, msg, 0},
		{"parenthesised file names", "<repo>/specs/login (1).spec.ts:10:2", "<repo>/specs/signup (1).spec.ts:10:2", msg, msg, 0},
		{"parenthesised file names behind a callee", "fn (specs/login (1).spec.ts:10:2)", "fn (specs/signup (1).spec.ts:10:2)", msg, msg, 0},
		{"parenthesised root directory behind a callee", "fn (C:/Program Files (x86)/App/a (1).spec.ts:10:2)", "fn (C:/Program Files (x86)/App/b (1).spec.ts:10:2)", msg, msg, 0},
		{"same spaced file on another line", "<repo>/specs/login smoke test.spec.ts:10:2", "<repo>/specs/login smoke test.spec.ts:99", msg, msg, 1},
		{"same spaced file with and without a callee", "<repo>/specs/login smoke (1).spec.ts:10:2", "Object.<anonymous> (<repo>/specs/login smoke (1).spec.ts:12:2)", msg, msg, 1},
		{"same file behind different unspaced callees", "com.foo.Bar.baz(Bar.java:10)", "com.foo.Bar.qux(Bar.java:12)", msg, msg, 1},
		{"different files behind the same unspaced callee", "com.foo.run(Bar.java:10)", "com.foo.run(Baz.java:10)", msg, msg, 0},
		{"same file behind an unparenthesised callee", "myFunc <repo>/specs/a.spec.ts:10:2", "myFunc (<repo>/specs/a.spec.ts:12:2)", msg, msg, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []PRTriageVerdictRow{
				{ID: "v1", Repository: repoMattermost, PRNumber: 1, SignatureID: "sig-a", ErrorMessage: tc.msgA, topFrame: tc.frameA, Outcome: triageOutcomeUnblocked},
				{ID: "v2", Repository: repoMattermost, PRNumber: 1, SignatureID: "sig-b", ErrorMessage: tc.msgB, topFrame: tc.frameB, Outcome: triageOutcomeBlocked},
			}
			agg := aggregateTriageIndexRows(rows, nil)
			if len(agg.conflicts) != tc.wantConflicts {
				t.Fatalf("len(conflicts) = %d, want %d", len(agg.conflicts), tc.wantConflicts)
			}
			if _, _, flagged, _ := filterAndFlagTriageRows(rows, agg.isConflictKey, TriageFilterAll); flagged != 2*tc.wantConflicts {
				t.Fatalf("conflict verdicts = %d, want %d", flagged, 2*tc.wantConflicts)
			}
		})
	}
}
