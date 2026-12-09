//go:build e2e
// +build e2e

package kpie2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// The headline rate must divide by runs of tests that hit the signature in the
// selected window, not by every test that ever hit it in the history lookback.
func TestKPI_RecurringFailureWindowRateUsesWindowAffectedTests(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	tWindow := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:wr-window", "WR > hit in window")
	tHistory := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:wr-history", "WR > hit 35d ago only")

	var sig uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at)
		VALUES ($1, $2, 'TimeoutError', 'window rate timeout', 'e2e/spec.ts:1', 'TimeoutError: window rate timeout', $3)
		RETURNING id
	`, strings.Repeat("7", 64), errorsig.AlgoVersion, today.AddDate(0, 0, -35)).Scan(&sig); err != nil {
		t.Fatalf("insert signature: %v", err)
	}

	sigDay := func(dayOffset int, testID uuid.UUID) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_signature_metrics (
				metric_date, repository, app, stage, lane, platform, signature_id,
				occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', 'e2e-wr', '', $2, 1, 1, 1, $3, '{}', $4)
		`, d, sig, []uuid.UUID{testID}, d.Add(time.Hour)); err != nil {
			t.Fatalf("insert daily sig metric (%d): %v", dayOffset, err)
		}
	}
	execDay := func(dayOffset int, testID uuid.UUID, runs, fails int) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id,
				run_count, pass_count, fail_count, flaky_count, skip_count
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', 'e2e-wr', '', $2, $3, $4, $5, 0, 0)
		`, today.AddDate(0, 0, dayOffset), testID, runs, runs-fails, fails); err != nil {
			t.Fatalf("insert daily exec (%d): %v", dayOffset, err)
		}
	}

	// tWindow: one occurrence in one run inside the 7d window.
	sigDay(-2, tWindow)
	execDay(-2, tWindow, 1, 1)
	// tHistory: hit 35d ago (history only), then 999 passing runs inside the window.
	sigDay(-35, tHistory)
	execDay(-35, tHistory, 1, 1)
	execDay(-3, tHistory, 999, 0)

	list := getJSON[kpi.FailuresResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=7d")
	if len(list.Failures) != 1 || list.Failures[0].SignatureID != sig.String() {
		t.Fatalf("list rows = %+v, want only %s", list.Failures, sig)
	}
	row := list.Failures[0]
	if row.OccurrenceCount != 1 || row.AffectedTestCount != 1 || row.AffectedTestRuns != 1 || row.AffectedRuns7d != 1000 || row.AffectedRuns14d != 1000 {
		t.Fatalf("list row = occ:%d tests:%d runs:%d runs7d:%d runs14d:%d, want 1/1/1/1000/1000",
			row.OccurrenceCount, row.AffectedTestCount, row.AffectedTestRuns, row.AffectedRuns7d, row.AffectedRuns14d)
	}
	assertNearPtr(t, "list rate_per_1k (7d)", row.RatePer1k, 1000.0, 1e-6)

	var detail kpi.FailureDetailResponse
	if err := json.Unmarshal([]byte(getRaw(t, env.ServerURL+"/api/v1/kpi/failures/"+sig.String()+"?window=7d")), &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if detail.OccurrenceCount != 1 || detail.AffectedTestCount != 1 || detail.AffectedTestRuns != 1 || detail.AffectedRuns7d != 1000 || detail.AffectedRuns14d != 1000 {
		t.Fatalf("detail = occ:%d tests:%d runs:%d runs7d:%d runs14d:%d, want 1/1/1/1000/1000",
			detail.OccurrenceCount, detail.AffectedTestCount, detail.AffectedTestRuns, detail.AffectedRuns7d, detail.AffectedRuns14d)
	}
	assertNearPtr(t, "detail rate_per_1k (7d)", detail.RatePer1k, 1000.0, 1e-6)
	seriesRuns := 0
	for _, p := range detail.DailySeries {
		seriesRuns += p.AffectedTestRuns
		if p.Date == today.AddDate(0, 0, -2).Format("2006-01-02") {
			assertNearPtr(t, "daily rate_per_1k (-2d)", p.RatePer1k, 1000.0, 1e-6)
		}
	}
	if seriesRuns != detail.AffectedTestRuns {
		t.Fatalf("daily_series runs sum = %d, want headline %d", seriesRuns, detail.AffectedTestRuns)
	}
	if len(detail.AffectedTests) != 1 || detail.AffectedTests[0].TestID != tWindow.String() {
		t.Fatalf("affected_tests = %+v, want only window test %s", detail.AffectedTests, tWindow)
	}
}

// A 33-link signature merge chain (exceeding the former 32-hop limit) must still resolve
// to the true canonical root across /failures, /failures/{id}, and /summary.
func TestKPI_RecurringFailuresDeepMergeChain32And33Links(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	testID := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:deep-chain", "RF > deep merge chain")

	const chainLinks = 33
	nodes := make([]uuid.UUID, chainLinks+1)
	for i := len(nodes) - 1; i >= 0; i-- {
		var mergedInto *uuid.UUID
		if i < len(nodes)-1 {
			mergedInto = &nodes[i+1]
		}
		fp := fmt.Sprintf("%064x", i+1)
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (
				fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at, merged_into_id
			) VALUES ($1, $2, 'ChainError', 'deep chain error', 'e2e/chain.spec.ts:1', 'ChainError', $3, $4)
			RETURNING id
		`, fp, errorsig.AlgoVersion, today.AddDate(0, 0, -5), mergedInto).Scan(&nodes[i]); err != nil {
			t.Fatalf("insert chain node %d: %v", i, err)
		}
	}

	root := nodes[chainLinks]
	hop33 := nodes[0]
	hop32 := nodes[1]

	d := today.AddDate(0, 0, -1)
	for _, seed := range []struct {
		sigID uuid.UUID
		occ   int
	}{
		{hop33, 1},
		{hop32, 2},
	} {
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_signature_metrics (
				metric_date, repository, app, stage, lane, platform, signature_id,
				occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', 'e2e-deep-chain', '', $2, $3, $3, 1, $4, '{}'::integer[], $5)
		`, d, seed.sigID, seed.occ, []uuid.UUID{testID}, d.Add(time.Hour)); err != nil {
			t.Fatalf("insert metric for %s: %v", seed.sigID, err)
		}
	}
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO kpi_daily_test_executions (
			metric_date, repository, app, stage, lane, platform, test_id,
			run_count, pass_count, fail_count, flaky_count, skip_count
		) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', 'e2e-deep-chain', '', $2, 100, 97, 3, 0, 0)
	`, d, testID); err != nil {
		t.Fatalf("insert daily exec: %v", err)
	}

	list := getJSON[kpi.FailuresResponse](t, env.ServerURL+"/api/v1/kpi/failures?lane=e2e-deep-chain&window=30d")
	if list.Summary.TotalSignatures != 1 || list.Summary.TotalOccurrences != 3 || len(list.Failures) != 1 {
		t.Fatalf("list summary/len = (%+v, %d), want 1 sig / 3 occ", list.Summary, len(list.Failures))
	}
	if list.Failures[0].SignatureID != root.String() || list.Failures[0].OccurrenceCount != 3 || len(list.Failures[0].MergedSignatureIDs) != chainLinks {
		t.Fatalf("list row = sig:%s occ:%d merged:%d, want sig:%s occ:3 merged:%d",
			list.Failures[0].SignatureID, list.Failures[0].OccurrenceCount, len(list.Failures[0].MergedSignatureIDs), root, chainLinks)
	}

	for _, tc := range []struct {
		name  string
		sigID uuid.UUID
	}{
		{"33_links", hop33},
		{"32_links", hop32},
	} {
		detail := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+tc.sigID.String()+"?lane=e2e-deep-chain&window=30d")
		if detail.CanonicalSignatureID != root.String() || detail.OccurrenceCount != 3 || len(detail.MergedSignatureIDs) != chainLinks {
			t.Fatalf("%s detail = canon:%s occ:%d merged:%d, want canon:%s occ:3 merged:%d",
				tc.name, detail.CanonicalSignatureID, detail.OccurrenceCount, len(detail.MergedSignatureIDs), root, chainLinks)
		}
	}

	summary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?lane=e2e-deep-chain&window=30d")
	if summary.RecurringFailures == nil || summary.RecurringFailures.TotalSignatures != 1 || summary.RecurringFailures.TotalOccurrences != 3 {
		t.Fatalf("summary.RecurringFailures = %+v, want total_sig=1 total_occ=3", summary.RecurringFailures)
	}
	weeklyCountSum := 0
	for _, wp := range summary.WeeklySeries {
		if wp.RecurringFailuresCount != nil {
			weeklyCountSum += *wp.RecurringFailuresCount
		}
	}
	if weeklyCountSum != 1 {
		t.Fatalf("weekly recurring_failures_count sum = %d, want 1", weeklyCountSum)
	}
}
