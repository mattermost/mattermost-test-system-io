package kpi

import (
	"fmt"
	"math"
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

func TestScanPRTriageVerdictRow_ReadsTextTriageSummaryColumn(t *testing.T) {
	conf := 0.91
	created := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	rows := &triageMockRows{
		data: [][]any{
			{
				"v-1", "rg-1", "Run summary\nAI calls: 2 ($0.0143)\nDone.",
				"mattermost/mattermost", 40217, "e2e-1", "abcdef1234567",
				"refs/pull/40217/head", "", "100", "1",
				"test title", "sig-1", "TimeoutError", "waiting for selector",
				"flaky", "ai", "flaky", &conf, "claude",
				"flaky on main", "https://triage.example/1", false, created,
			},
			{
				"v-2", "rg-2", "",
				"mattermost/mattermost", 40218, "e2e-1", "abcdef1234567",
				"refs/pull/40218/head", "", "101", "1",
				"test title 2", "sig-2", "Error", "boom",
				"kept_red", "ai", "adjudicator_blame", (*float64)(nil), "claude",
				"pr regression", "https://triage.example/2", true, created,
			},
		},
	}

	if !rows.Next() {
		t.Fatal("expected row 1")
	}
	r1, err := scanPRTriageVerdictRow(rows)
	if err != nil {
		t.Fatalf("scan row 1: %v", err)
	}
	if !r1.HasWorkflowSummary || r1.AICostUSD == nil || math.Abs(*r1.AICostUSD-0.0143) > 1e-6 || r1.aiCallsCount != 2 {
		t.Fatalf("row 1 summary/cost = (has=%v cost=%v calls=%d)", r1.HasWorkflowSummary, r1.AICostUSD, r1.aiCallsCount)
	}

	if !rows.Next() {
		t.Fatal("expected row 2")
	}
	r2, err := scanPRTriageVerdictRow(rows)
	if err != nil {
		t.Fatalf("scan row 2: %v", err)
	}
	if r2.HasWorkflowSummary || r2.AICostUSD != nil || !r2.Reused || r2.Outcome != triageOutcomeBlocked {
		t.Fatalf("row 2 = %+v", r2)
	}
}
