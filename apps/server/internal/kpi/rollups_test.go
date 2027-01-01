package kpi

import "testing"

func TestComputeGroupFlags_PreservedResultKeepsUnretriedFailuresRed(t *testing.T) {
	completed := statusCompleted
	for _, tc := range []struct {
		name          string
		preservedRed  bool
		retried       bool
		stats         testStatsJSONPayload
		counts        sliceCounts
		wantRed       bool
		wantA1Pass    bool
		wantA1StrictP bool
	}{
		{"preserved green with unretried failures turns red", false, false, testStatsJSONPayload{}, sliceCounts{TestsTotal: 10, TestsPassed: 7, TestsFailed: 3}, true, false, false},
		{"preserved green with unretried stats-only failures turns red", false, false, testStatsJSONPayload{Total: 10, Failed: 3}, sliceCounts{}, true, false, false},
		{"preserved green with a retried unit stays green", false, true, testStatsJSONPayload{}, sliceCounts{TestsTotal: 10, TestsPassed: 7, TestsFailed: 3}, false, true, false},
		{"preserved green without failures stays green", false, false, testStatsJSONPayload{}, sliceCounts{TestsTotal: 10, TestsPassed: 10}, false, true, true},
		{"preserved red without failures stays red", true, false, testStatsJSONPayload{}, sliceCounts{TestsTotal: 10, TestsPassed: 10}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := computeGroupFlags(
				orchState{HasOrchestration: true, OrchStatus: &completed, HasRetriedUnit: tc.retried, PreservedIsRed: &tc.preservedRed},
				tc.stats, tc.counts, 1, true, true, true,
			)
			want := groupFlags{IsRed: tc.wantRed, IsAttempt1Passed: tc.wantA1Pass, IsAttempt1StrictPassed: tc.wantA1StrictP}
			if got != want {
				t.Fatalf("computeGroupFlags = %+v, want %+v", got, want)
			}
		})
	}
}
