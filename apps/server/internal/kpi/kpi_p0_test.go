package kpi

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
)

func TestErrorsigAndFrameLocation_StripsStrayClosingParen(t *testing.T) {
	sig := errorsig.Compute(errorsig.Input{
		ErrorMessage: "Error: boom\n    at interactive_dialog_plugin_helper.ts:224:78)",
	})
	if strings.HasSuffix(sig.TopFrame, ")") {
		t.Fatalf("sig.TopFrame = %q should not end with ')'", sig.TopFrame)
	}
	for _, frame := range []string{
		"Helper.open (/repo/e2e/interactive_dialog_plugin_helper.ts:224:78)",
		"at interactive_dialog_plugin_helper.ts:224:78)",
	} {
		short := ShortFrameLocation(frame)
		if short != "interactive_dialog_plugin_helper.ts" {
			t.Fatalf("ShortFrameLocation(%q) = %q, want interactive_dialog_plugin_helper.ts", frame, short)
		}
	}
}

func TestStripLastLogLinesAndCoreSignatureKey(t *testing.T) {
	a := "Timed out waiting for .react-select__option\nLast log lines:\n2026-12-01 worker-1 line 99"
	b := "Timed out waiting for .react-select__option\nLast log lines:\n2026-12-01 worker-2 different trace"

	cls := "TimeoutError"
	if got := SummarizeFailureMessage(a); strings.Contains(got, "Last log lines") {
		t.Fatalf("SummarizeFailureMessage leaked Last log lines: %q", got)
	}
	if CoreSignatureKey(&cls, a) != CoreSignatureKey(&cls, b) {
		t.Fatalf("CoreSignatureKey differed across Last log lines tails: %q vs %q",
			CoreSignatureKey(&cls, a), CoreSignatureKey(&cls, b))
	}
}

func TestExtractDomainTokensAndSharedRootCauses(t *testing.T) {
	tokens := ExtractDomainTokens(
		"matcher expectation properties error failed timeout expected received element waiting undefined AssertionError TimeoutError ElementNotFound customSelectOption InteractiveDialog",
		nil,
	)
	generic := map[string]bool{
		"matcher": true, "expectation": true, "properties": true, "error": true,
		"failed": true, "timeout": true, "expected": true, "received": true,
		"element": true, "waiting": true, "undefined": true,
		"assertionerror": true, "ssertionerror": true,
		"timeouterror": true, "imeouterror": true,
		"elementnotfound": true, "lementnotfound": true,
	}
	for _, tok := range tokens {
		if generic[tok] {
			t.Fatalf("generic token %q must be excluded from ExtractDomainTokens", tok)
		}
	}

	// Same single test hitting two patterns must NOT form a shared root cause cluster (>=2 distinct tests required).
	sameTestID := uuid.New()
	otherTestID := uuid.New()
	rows := []RecurringFailureRow{
		{
			SignatureID:       uuid.NewString(),
			NormalizedMessage: "react_select_menu missing option",
			affectedTestIDs:   []uuid.UUID{sameTestID},
			OccurrenceCount:   4,
			GroupCount:        2,
		},
		{
			SignatureID:       uuid.NewString(),
			NormalizedMessage: "react_select_menu overlay detached",
			affectedTestIDs:   []uuid.UUID{sameTestID},
			OccurrenceCount:   3,
			GroupCount:        2,
		},
		{
			SignatureID:       uuid.NewString(),
			NormalizedMessage: "websocket_reconnect closed early",
			affectedTestIDs:   []uuid.UUID{sameTestID},
			OccurrenceCount:   5,
			GroupCount:        3,
		},
		{
			SignatureID:       uuid.NewString(),
			NormalizedMessage: "websocket_reconnect ack timeout",
			affectedTestIDs:   []uuid.UUID{otherTestID},
			OccurrenceCount:   4,
			GroupCount:        2,
		},
		{
			SignatureID:       uuid.NewString(),
			NormalizedMessage: "websocket_reconnect frame dropped",
			affectedTestIDs:   []uuid.UUID{otherTestID},
			OccurrenceCount:   2,
			GroupCount:        1,
		},
		{
			SignatureID:       uuid.NewString(),
			NormalizedMessage: "websocket_reconnect retry exhausted",
			affectedTestIDs:   []uuid.UUID{otherTestID},
			OccurrenceCount:   2,
			GroupCount:        1,
		},
	}

	clusters := map[string]*tokenAccum{}
	for _, r := range rows {
		toks := ExtractDomainTokens(r.NormalizedMessage, nil)
		recordTokenClusters(clusters, toks, r)
	}
	groups := buildTopSharedRootCauses(clusters)
	for _, g := range groups {
		if g.Token == "react_select_menu" {
			t.Fatalf("react_select_menu should be excluded because DistinctTestCount < 2: %+v", g)
		}
		if len(g.MemberSignatures) > 3 {
			t.Fatalf("MemberSignatures exceeded cap of 3: len=%d", len(g.MemberSignatures))
		}
	}
	if len(groups) == 0 || groups[0].Token != "websocket_reconnect" || groups[0].DistinctTestCount < 2 {
		t.Fatalf("expected websocket_reconnect group with DistinctTestCount >= 2, got %+v", groups)
	}
}

func TestTriageCostParsingAndOppositeVerdictConflict(t *testing.T) {
	calls, cost, ok := parseTriageSummaryCost("Run summary\nAI calls: 2 ($0.0143)\nDone.")
	if !ok || calls != 2 || math.Abs(cost-0.0143) > 1e-6 {
		t.Fatalf("parseTriageSummaryCost = (%d, %v, %v), want (2, 0.0143, true)", calls, cost, ok)
	}

	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	cost1 := 0.0143
	cost2 := 0.0100
	rows := []PRTriageVerdictRow{
		{
			ID:            "v1",
			ReportGroupID: "g1",
			Repository:    "mattermost/mattermost",
			PRNumber:      40217,
			Lane:          "e2e-1",
			SignatureID:   "sig-a",
			ErrorClass:    "TimeoutError",
			ErrorMessage:  "waiting for selector foo\nLast log lines:\nworker 1",
			Label:         "flaky",
			Outcome:       triageOutcomeUnblocked,
			AICostUSD:     &cost1,
			aiCallsCount:  2,
			CreatedAt:     now,
		},
		{
			// Same ReportGroupID should not double-count cost!
			ID:            "v2",
			ReportGroupID: "g1",
			Repository:    "mattermost/mattermost",
			PRNumber:      40217,
			Lane:          "e2e-1",
			SignatureID:   "sig-other",
			Label:         "flaky",
			Outcome:       triageOutcomeUnblocked,
			AICostUSD:     &cost1,
			aiCallsCount:  2,
			CreatedAt:     now,
		},
		{
			// Different signature UUID & log tail, same core failure -> conflict!
			ID:            "v3",
			ReportGroupID: "g2",
			Repository:    "mattermost/mattermost",
			PRNumber:      40217,
			Lane:          "e2e-2",
			SignatureID:   "sig-b",
			ErrorClass:    "TimeoutError",
			ErrorMessage:  "waiting for selector foo\nLast log lines:\nworker 2",
			Label:         "real_bug",
			Outcome:       triageOutcomeBlocked,
			AICostUSD:     &cost2,
			aiCallsCount:  1,
			CreatedAt:     now,
		},
	}

	metas := BuildUTCMondayWeeks(now.AddDate(0, 0, -14), now, now)
	agg := aggregateTriageIndexRows(rows, metas)
	if agg.aiCallsCount != 3 || agg.totalAICostUSD == nil || math.Abs(*agg.totalAICostUSD-0.0243) > 1e-6 {
		t.Fatalf("AI cost agg = (calls=%d, cost=%v), want (3, 0.0243)", agg.aiCallsCount, agg.totalAICostUSD)
	}
	if len(agg.conflicts) != 1 {
		t.Fatalf("len(conflicts) = %d, want 1", len(agg.conflicts))
	}
	flagged, needsRev, confVerdicts, lowConf := filterAndFlagTriageRows(rows, agg.isConflictKey, TriageFilterAll)
	if !flagged[0].IsConflict || !flagged[2].IsConflict || flagged[1].IsConflict {
		t.Fatalf("unexpected IsConflict flags: %v, %v, %v", flagged[0].IsConflict, flagged[1].IsConflict, flagged[2].IsConflict)
	}
	if needsRev != 2 || confVerdicts != 2 || lowConf != 0 {
		t.Fatalf("triage breakdown = (needs=%d, conflictVerdicts=%d, lowConf=%d), want (2, 2, 0)", needsRev, confVerdicts, lowConf)
	}
}

func TestFailuresInvariants_7dLE30d_Rounding_NewRisingSubsetActive(t *testing.T) {
	today := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	todayDay := utcDayNum(today)
	curFromDay := todayDay - 29

	t1 := uuid.New()
	info := &canonicalSigInfo{
		ID:          uuid.New(),
		FirstSeenAt: today.AddDate(0, 0, -3),
	}
	acc := newSigAccum(info)
	acc.addMetricRow(dailySigMetricRow{
		MetricDate:      today.AddDate(0, 0, -1),
		OccurrenceCount: 7,
		RawAttemptCount: 7,
		GroupCount:      4,
		LastSeenAt:      today.AddDate(0, 0, -1),
		AffectedTestIDs: []uuid.UUID{t1},
	}, curFromDay, todayDay)

	runsByDay := map[int64]int{
		todayDay - 1: 9,
	}
	rates := computeWindowRates(acc, runsByDay, runsByDay, curFromDay, todayDay, nil)
	// Groups come from distinct group rollups: gA recurs on two days, gC is outside the 7d sub-window.
	gA, gB, gC := uuid.New(), uuid.New(), uuid.New()
	byDay := map[int64]map[uuid.UUID]struct{}{
		todayDay - 1:  {gA: {}, gB: {}},
		todayDay - 2:  {gA: {}},
		todayDay - 20: {gC: {}},
	}
	acc.windowGroups = 3
	acc.group7d = distinctGroups7d(byDay, curFromDay, todayDay)
	if acc.group7d != 2 {
		t.Fatalf("group7d=%d, want 2 distinct groups", acc.group7d)
	}
	if acc.group7d > acc.windowGroups {
		t.Fatalf("group7d=%d > windowGroups=%d", acc.group7d, acc.windowGroups)
	}
	if rates.affectedRuns7d > rates.affectedRunsWin {
		t.Fatalf("affectedRuns7d=%d > affectedRunsWin=%d", rates.affectedRuns7d, rates.affectedRunsWin)
	}
	if pct := affectedRunPctPtr(acc.windowOcc, rates.affectedRunsWin); pct != nil {
		formatted := fmt.Sprintf("%v", *pct)
		if strings.Contains(formatted, ".") && len(strings.SplitN(formatted, ".", 2)[1]) > 1 {
			t.Fatalf("affectedRunPct not rounded to 1dp: %q", formatted)
		}
	}
	if r1k := ratePer1kPtr(acc.windowOcc, rates.affectedRunsWin); r1k != nil {
		formatted := fmt.Sprintf("%v", *r1k)
		if strings.Contains(formatted, ".") && len(strings.SplitN(formatted, ".", 2)[1]) > 1 {
			t.Fatalf("ratePer1k not rounded to 1dp: %q", formatted)
		}
	}

	// Dormant signature with high prior 14d rate must never be "rising".
	if got := computeFailureTrendDirection(todayDay-5, todayDay-13, 0, 10, floatPtr(-50), false); got == "rising" {
		t.Fatalf("dormant signature marked rising")
	}

	// recordSummaryState keeps Quiet signatures out of ActiveCount.
	var sum RecurringFailuresSummary
	recordSummaryState(&sum, 3, FailureStateQuiet, false)
	if sum.ActiveCount != 0 {
		t.Fatalf("quiet incremented ActiveCount: %+v", sum)
	}
}

func TestFlakyRatioParityInvariant(t *testing.T) {
	cases := []struct {
		flaky   int
		commits int
	}{
		{4, 20},
		{6, 6},
		{2, 20},
		{2, 7},
	}
	for _, tc := range cases {
		rate := pctPtr(tc.flaky, tc.commits)
		if rate == nil {
			t.Fatalf("pctPtr(%d, %d) returned nil", tc.flaky, tc.commits)
		}
		recomputed := math.Round(float64(tc.flaky)/float64(tc.commits)*1000) / 10
		if math.Abs(*rate-recomputed) > 0.05 {
			t.Fatalf("flaky=%d commits=%d: rate=%v vs recomputed=%v", tc.flaky, tc.commits, *rate, recomputed)
		}
	}
}
