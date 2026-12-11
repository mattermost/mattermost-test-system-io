package kpi

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

// A shared weekly query that outlives the overview request must keep the bulkhead
// token, otherwise the next request starts DB work while the previous worker still runs.
func TestSharedWeeklyTrend_HoldsBulkheadSlotUntilWorkerExits(t *testing.T) {
	s := &Store{MaxConcurrentQueries: 1, CacheDisabled: true}
	started := make(chan struct{})
	release := make(chan struct{})

	_, err := s.withBulkhead(t.Context(), func(ctx context.Context) (any, error) {
		loader := newSharedWeeklyTrend(ctx, time.Minute, func(context.Context, FilterParams) ([]WeeklyTrendPoint, error) {
			close(started)
			<-release
			return nil, nil
		})
		loader.slot, _ = ctx.Value(bulkheadSlotKey{store: s}).(*bulkheadSlot)

		waitCtx, cancel := context.WithCancel(ctx)
		go func() {
			<-started
			cancel()
		}()
		if _, err := loader.load(waitCtx, FilterParams{}); err == nil {
			t.Error("load returned without error after its wait context was canceled")
		}
		return nil, nil
	})
	if err != nil {
		t.Fatalf("withBulkhead: %v", err)
	}

	if got := len(s.getSem()); got != 1 {
		t.Fatalf("bulkhead tokens held after request returned = %d, want 1 while the shared worker is still running", got)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for len(s.getSem()) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("bulkhead token never released after the shared worker exited")
		}
		time.Sleep(5 * time.Millisecond)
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

func TestScanPRTriageVerdictRow_InvalidCostKeepsRowAndJSON(t *testing.T) {
	conf := 0.91
	created := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	rows := &triageMockRows{data: [][]any{{
		"v-1", "rg-1", "Run summary\nAI calls: 2 ($" + strings.Repeat("9", 305) + ")\nDone.",
		"mattermost/mattermost", 40217, "e2e-1", "abcdef1234567",
		"refs/pull/40217/head", "", "100", "1",
		"test title", "sig-1", "TimeoutError", "waiting for selector",
		"flaky", "ai", "flaky", &conf, "claude",
		"flaky on main", "https://triage.example/1", false, created,
	}}}
	if !rows.Next() {
		t.Fatal("expected row")
	}
	r, err := scanPRTriageVerdictRow(rows)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if !r.HasWorkflowSummary || r.AICostUSD != nil || r.Label != "flaky" {
		t.Fatalf("row = has_summary:%v cost:%v label:%q, want summary kept, cost omitted, verdict kept", r.HasWorkflowSummary, r.AICostUSD, r.Label)
	}
	if _, err := json.Marshal(r); err != nil {
		t.Fatalf("json.Marshal(row): %v", err)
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
