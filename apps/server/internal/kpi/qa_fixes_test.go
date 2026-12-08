package kpi

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestQAFixes_E1_SharedRootCauseStopwordsAndDedup(t *testing.T) {
	// Generic Mattermost AppError JSON keys must never appear as domain tokens.
	msg := `Error: apiSetupChannelAttributeField: {"id":"api.property_field.exists.app_error","message":"already exists","detailed_error":"","request_id":"abc","status_code":400,"is_oauth":false}`
	tokens := ExtractDomainTokens(msg, nil)
	for _, bad := range []string{"detailed_error", "request_id", "status_code", "app_error", "is_oauth"} {
		if containsToken(tokens, bad) {
			t.Fatalf("boilerplate token %q should have been filtered; got %v", bad, tokens)
		}
	}
	if !containsToken(tokens, "apisetupchannelattributefield") {
		t.Fatalf("expected domain token apisetupchannelattributefield in %v", tokens)
	}

	// Duplicate/subsumed signature sets must be deduplicated into distinct root causes.
	t1, t2, t3, t4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	clusters := map[string]*tokenAccum{
		"alpha_token": {
			occ:        30,
			sigIDs:     map[string]struct{}{"s1": {}, "s2": {}, "s3": {}},
			testIDs:    map[uuid.UUID]struct{}{t1: {}, t2: {}},
			summaryOcc: map[string]int{"alpha error": 30},
		},
		"beta_same_set": {
			occ:        30,
			sigIDs:     map[string]struct{}{"s1": {}, "s2": {}, "s3": {}},
			testIDs:    map[uuid.UUID]struct{}{t1: {}, t2: {}},
			summaryOcc: map[string]int{"alpha error": 30},
		},
		"gamma_subset": {
			occ:        20,
			sigIDs:     map[string]struct{}{"s1": {}, "s2": {}},
			testIDs:    map[uuid.UUID]struct{}{t1: {}, t2: {}},
			summaryOcc: map[string]int{"alpha error": 20},
		},
		"distinct_cluster": {
			occ:        15,
			sigIDs:     map[string]struct{}{"s4": {}, "s5": {}},
			testIDs:    map[uuid.UUID]struct{}{t3: {}, t4: {}},
			summaryOcc: map[string]int{"distinct error": 15},
		},
	}
	got := buildTopSharedRootCauses(clusters)
	if len(got) != 2 {
		t.Fatalf("len(sharedRootCauses) = %d, want 2 (got %+v)", len(got), got)
	}
	if got[0].SignatureCount != 3 || got[1].Token != "distinct_cluster" {
		t.Fatalf("unexpected deduped clusters: %+v", got)
	}
}

func TestQAFixes_E4_And_F1_DisplayPrecisionDirectionAndNoUnknown(t *testing.T) {
	// 96.3899% vs 96.4413% both render as "96.4%" -> must be Steady & OnTrack (never Worsening/AtRisk).
	cur := 96.38989169675091
	prior := 96.44128113879003
	if got := DirectionLabelWithSamples(MetricFirstTryTestRate, &cur, 1000, &prior, 1000); got != "Steady" {
		t.Fatalf("DirectionLabelWithSamples(96.39 vs 96.44) = %q, want Steady", got)
	}
	target := TargetSpec{Metric: MetricFirstTryTestRate, Threshold: 95.0, Direction: DirectionGTE, Unit: UnitPercent}
	grade := GradeWithCounts(MetricFirstTryTestRate, &cur, target, 964, 1000, 1000, &prior, 1000, 0, "")
	if grade.Status != GradeOnTrack {
		t.Fatalf("GradeWithCounts(96.39 vs 96.44, target 95) = %s, want on_track", grade.Status)
	}

	// F1: Low sample or nil must return "" instead of "unknown".
	if got := DirectionLabelWithSamples(MetricMainPassRate, &cur, 2, &prior, 10); got != "" {
		t.Fatalf("DirectionLabelWithSamples(low cur) = %q, want empty", got)
	}
	if got := DirectionLabelWithSamples(MetricMainPassRate, nil, 0, nil, 0); got != "" {
		t.Fatalf("DirectionLabelWithSamples(nil) = %q, want empty", got)
	}
}

func TestQAFixes_E5_FlakyStateWindowCappedToRequestedWindow(t *testing.T) {
	if got := flakyStateWindowDays(7); got != 7 {
		t.Fatalf("flakyStateWindowDays(7) = %d, want 7", got)
	}
	if got := flakyStateWindowDays(14); got != 14 {
		t.Fatalf("flakyStateWindowDays(14) = %d, want 14", got)
	}
	if got := flakyStateWindowDays(30); got != 14 {
		t.Fatalf("flakyStateWindowDays(30) = %d, want 14", got)
	}
	if got := flakyStateWindowDays(0); got != 14 {
		t.Fatalf("flakyStateWindowDays(0) = %d, want 14", got)
	}
}

func TestQAFixes_E9_And_E10_ErrorChipsRespectStateAndClampedRate(t *testing.T) {
	rows := []RecurringFailureRow{
		{SignatureID: "a1", State: FailureStateActive, Category: "UI Timeout", CategoryClass: FailureCatTimeout, TrendDirection: trendRising},
		{SignatureID: "a2", State: FailureStateActive, Category: "API Error", CategoryClass: FailureCatAPI, TrendDirection: trendSteady},
		{SignatureID: "d1", State: FailureStateNotEnoughRuns, Category: "UI Timeout", CategoryClass: FailureCatTimeout, TrendDirection: trendSteady},
		{SignatureID: "d2", State: FailureStateQuiet, Category: "Infra", CategoryClass: FailureCatInfra, TrendDirection: trendFalling},
	}

	sum := FailuresIndexSummary{TotalSignatures: 4, ActiveCount: 2, DormantCount: 2}
	chips, _, filtered := classifyAndClusterFailures(rows, &sum, FailuresTabActive, "UI Timeout", "", "")
	totalChipCount := 0
	for _, ch := range chips {
		totalChipCount += ch.Count
	}
	if totalChipCount != 2 {
		t.Fatalf("Active state error_type_chips sum = %d, want 2 (chips=%+v)", totalChipCount, chips)
	}
	if len(filtered) != 1 || filtered[0].SignatureID != "a1" {
		t.Fatalf("filtered rows = %+v, want [a1]", filtered)
	}
	if sum.RisingCount != 1 {
		t.Fatalf("RisingCount = %d, want 1", sum.RisingCount)
	}

	// E10: Clamping
	if pct := affectedRunPctPtr(15, 10); pct == nil || *pct != 100.0 {
		t.Fatalf("affectedRunPctPtr(15, 10) = %v, want 100.0", pct)
	}
	if r1k := ratePer1kPtr(15, 10); r1k == nil || *r1k != 1000.0 {
		t.Fatalf("ratePer1kPtr(15, 10) = %v, want 1000.0", r1k)
	}
	if pct := affectedRunPctPtr(5, 0); pct != nil {
		t.Fatalf("affectedRunPctPtr(5, 0) = %v, want nil", *pct)
	}
}

func TestQAFixes_E11_DistinguishDetoxToExistVsNotToExist(t *testing.T) {
	_, _, s1 := ClassifyAndSummarizeFailure(nil, `Test Failed: Timed out while waiting for expectation: TOEXIST WITH MATCHER(id == "interactive_dialog.screen") TIMEOUT(<dur>)`)
	_, _, s2 := ClassifyAndSummarizeFailure(nil, `Test Failed: Timed out while waiting for expectation: NOT TOEXIST WITH MATCHER(id == "interactive_dialog.screen") TIMEOUT(<dur>)`)
	if s1 == s2 {
		t.Fatalf("TOEXIST and NOT TOEXIST collapsed to identical summary %q", s1)
	}
	if s1 != "Timed out waiting for interactive_dialog.screen" {
		t.Fatalf("TOEXIST summary = %q", s1)
	}
	if s2 != "Timed out waiting for interactive_dialog.screen to disappear" {
		t.Fatalf("NOT TOEXIST summary = %q", s2)
	}
}

func TestQAFixes_E12_And_F7_FractionCommaAndAtLimit(t *testing.T) {
	if got := FormatFractionText(31, 1243, "tested"); got != "2.5% (31 of 1,243 tested)" {
		t.Fatalf("FormatFractionText = %q, want '2.5%% (31 of 1,243 tested)'", got)
	}
	targets := DefaultTargets()
	// Flaky 1 of 99 (1.0% <= 1.5%): floor(0.015 * 99) = 1 -> at limit (not "0 tests below limit")
	flakyAtLimit := GradeWithCounts(MetricFlakyTestRate, floatPtr(1.01), targets[MetricFlakyTestRate], 1, 99, 99, nil, 0, 0, "")
	if flakyAtLimit.GapText != gradeGapWithinTargetAtLimit {
		t.Fatalf("flaky at-limit GapText = %q, want %q", flakyAtLimit.GapText, gradeGapWithinTargetAtLimit)
	}
}

func TestQAFixes_V3_And_V5_RootCauseAndSearchFiltering(t *testing.T) {
	frame := "runAction (<repo>/detox/e2e/test/products/channels/tool_calls_in_channels.e2e.ts:44:12)"
	tokens := ExtractDomainTokens("TypeError: Cannot read properties of undefined (reading 'id') on channel_list.category.display_name", &frame)
	for _, bad := range []string{"display_name", "tool_calls_in_channels.e2e", "tool_calls_in_channels"} {
		if containsToken(tokens, bad) {
			t.Fatalf("unexpected generic/filename token %q in %v", bad, tokens)
		}
	}

	// V3: member summary must contain the cluster token.
	t1, t2, t3 := uuid.New(), uuid.New(), uuid.New()
	clusters := map[string]*tokenAccum{}
	rowMatch := RecurringFailureRow{
		SignatureID:       "s-match",
		NormalizedMessage: "Error: interactive_dialog missing field",
		ShortSummary:      "Error: interactive_dialog missing field",
		affectedTestIDs:   []uuid.UUID{t1},
		OccurrenceCount:   3,
	}
	rowMatch2 := RecurringFailureRow{
		SignatureID:       "s-match-2",
		NormalizedMessage: "Error: interactive_dialog submit failed",
		ShortSummary:      "Error: interactive_dialog submit failed",
		affectedTestIDs:   []uuid.UUID{t3},
		OccurrenceCount:   2,
	}
	rowMismatch := RecurringFailureRow{
		SignatureID:       "s-mismatch",
		NormalizedMessage: "Error: unrelated summary tail interactive_dialog",
		ShortSummary:      "TypeError: Cannot read properties of undefined",
		affectedTestIDs:   []uuid.UUID{t2},
		OccurrenceCount:   3,
	}
	recordTokenClusters(clusters, []string{"interactive_dialog"}, rowMatch)
	recordTokenClusters(clusters, []string{"interactive_dialog"}, rowMismatch)
	if len(buildTopSharedRootCauses(clusters)) != 0 {
		t.Fatalf("expected cluster with mismatched summary to be excluded")
	}
	recordTokenClusters(clusters, []string{"interactive_dialog"}, rowMatch2)
	gotCauses := buildTopSharedRootCauses(clusters)
	if len(gotCauses) != 1 || gotCauses[0].Token != "interactive_dialog" ||
		!reflect.DeepEqual(gotCauses[0].SignatureIDs, []string{"s-match", "s-match-2"}) ||
		gotCauses[0].DistinctTestCount != 2 || gotCauses[0].TotalOccurrences != 5 {
		t.Fatalf("positive control cluster mismatch (rowMismatch must be excluded): %+v", gotCauses)
	}

	// V5: normalized search text matches rendered summaries and excludes unrelated text.
	if !strings.Contains(normalizeSearchText("UI Timeout Timed out waiting for interactive_dialog.screen"), normalizeSearchText("interactive_dialog")) {
		t.Fatal("expected normalized summary to match interactive_dialog")
	}
	if strings.Contains(normalizeSearchText("Failure Detox exited <num> before writing jest-results.json"), normalizeSearchText("interactive_dialog")) {
		t.Fatal("unrelated Detox crash summary must not match interactive_dialog")
	}
}

func TestSharedRootCauseSummariesDeterministic(t *testing.T) {
	t1, t2, t3, t4 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rHigh := RecurringFailureRow{
		SignatureID:       "s-high",
		State:             FailureStateActive,
		Category:          "Failure",
		NormalizedMessage: "apiCreatePost failed: upstream connection refused",
		ShortSummary:      "apiCreatePost failed: upstream connection refused",
		affectedTestIDs:   []uuid.UUID{t1},
		OccurrenceCount:   12,
	}
	rTieB := RecurringFailureRow{
		SignatureID:       "s-tie-b",
		State:             FailureStateActive,
		Category:          "Failure",
		NormalizedMessage: "apiCreatePost failed: zebra timeout",
		ShortSummary:      "apiCreatePost failed: zebra timeout",
		affectedTestIDs:   []uuid.UUID{t2},
		OccurrenceCount:   5,
	}
	rTieA := RecurringFailureRow{
		SignatureID:       "s-tie-a",
		State:             FailureStateActive,
		Category:          "Failure",
		NormalizedMessage: "apiCreatePost failed: alpha reset",
		ShortSummary:      "apiCreatePost failed: alpha reset",
		affectedTestIDs:   []uuid.UUID{t3},
		OccurrenceCount:   5,
	}
	rLow := RecurringFailureRow{
		SignatureID:       "s-low",
		State:             FailureStateActive,
		Category:          "Failure",
		NormalizedMessage: "apiCreatePost failed: lowest error",
		ShortSummary:      "apiCreatePost failed: lowest error",
		affectedTestIDs:   []uuid.UUID{t4},
		OccurrenceCount:   1,
	}

	var sumA, sumB FailuresIndexSummary
	_, causesA, _ := classifyAndClusterFailures([]RecurringFailureRow{rLow, rTieB, rHigh, rTieA}, &sumA, FailuresTabActive, "", "", "")
	_, causesB, _ := classifyAndClusterFailures([]RecurringFailureRow{rTieA, rHigh, rLow, rTieB}, &sumB, FailuresTabActive, "", "", "")

	if len(causesA) != 1 || len(causesB) != 1 {
		t.Fatalf("expected 1 cluster in both runs, got %d and %d", len(causesA), len(causesB))
	}
	want := []string{
		"apiCreatePost failed: upstream connection refused",
		"apiCreatePost failed: alpha reset",
		"apiCreatePost failed: zebra timeout",
	}
	if !reflect.DeepEqual(causesA[0].MemberSignatures, want) {
		t.Fatalf("causesA MemberSignatures = %v, want %v", causesA[0].MemberSignatures, want)
	}
	if !reflect.DeepEqual(causesB[0].MemberSignatures, want) {
		t.Fatalf("causesB MemberSignatures = %v, want %v", causesB[0].MemberSignatures, want)
	}
	if causesA[0].SampleSummary != want[0] || causesB[0].SampleSummary != want[0] {
		t.Fatalf("SampleSummary mismatch: %q vs %q, want %q", causesA[0].SampleSummary, causesB[0].SampleSummary, want[0])
	}
}
