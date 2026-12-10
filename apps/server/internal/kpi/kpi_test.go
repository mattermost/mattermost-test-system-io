package kpi

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseConfiguredE2ELanes(t *testing.T) {
	if got := parseConfiguredE2ELanes(nil); got != nil {
		t.Fatalf("expected nil for empty input, got %+v", got)
	}
	if got := parseConfiguredE2ELanes([]string{"  ", ""}); got != nil {
		t.Fatalf("expected nil for blank entries, got %+v", got)
	}
	got := parseConfiguredE2ELanes([]string{
		" mattermost/mattermost : playwright-full ",
		"Mattermost/Mattermost:playwright-full",
		"desktop-pr",
		"bad:",
	})
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].repo != "mattermost/mattermost" || got[0].lane != "playwright-full" {
		t.Fatalf("entry[0] = %+v", got[0])
	}
	if got[1].repo != "" || got[1].lane != "desktop-pr" {
		t.Fatalf("entry[1] = %+v", got[1])
	}

	// Overlapping repo-scoped + wildcard entries must prune the subsumed repo-scoped entries regardless of order.
	for _, tc := range []struct {
		name string
		raw  []string
	}{
		{
			name: "repo_before_wildcard",
			raw:  []string{"mattermost/mattermost:playwright-full", "playwright-full", "mattermost/desktop:desktop-pr"},
		},
		{
			name: "wildcard_before_repo",
			raw:  []string{"playwright-full", "mattermost/mattermost:playwright-full", "mattermost/desktop:desktop-pr"},
		},
		{
			name: "star_prefix_wildcard",
			raw:  []string{"mattermost/mattermost:playwright-full", "*:playwright-full", "mattermost/desktop:desktop-pr"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deduped := parseConfiguredE2ELanes(tc.raw)
			if len(deduped) != 2 {
				t.Fatalf("len = %d, want 2 (%+v)", len(deduped), deduped)
			}
			hasWildcardPW, hasDesktop := false, false
			for _, e := range deduped {
				if e.repo == "" && e.lane == "playwright-full" {
					hasWildcardPW = true
				}
				if e.repo == "mattermost/desktop" && e.lane == "desktop-pr" {
					hasDesktop = true
				}
			}
			if !hasWildcardPW || !hasDesktop {
				t.Fatalf("unexpected deduped entries: %+v", deduped)
			}
		})
	}
}

func TestResolveRepoApp(t *testing.T) {
	const mobileApp = "mobile"
	exact := map[string]string{"mattermost/mattermost-mobile": mobileApp, "mattermost/desktop": "desktop"}
	lower := map[string]string{"mattermost/mattermost-mobile": mobileApp, "mattermost/desktop": "desktop"}

	if got := resolveRepoApp("mattermost/mattermost-mobile", exact, lower); got != mobileApp {
		t.Fatalf("exact match = %q, want %s", got, mobileApp)
	}
	if got := resolveRepoApp("Mattermost/Mattermost-Mobile", exact, lower); got != mobileApp {
		t.Fatalf("case-insensitive match = %q, want %s", got, mobileApp)
	}
	if got := resolveRepoApp("mattermost/mattermost", exact, lower); got != "mattermost" {
		t.Fatalf("split_part fallback = %q, want mattermost", got)
	}
	if got := resolveRepoApp("custom-repo", exact, lower); got != "custom-repo" {
		t.Fatalf("bare repo fallback = %q, want custom-repo", got)
	}
}

func TestBuildRunURL(t *testing.T) {
	got := buildRunURL(
		"mattermost/mattermost",
		"refs/heads/feat/my-pr",
		"abcdef1234567890",
		"playwright-full",
		"",
		"987654",
		"2",
	)
	want := "/reports/mattermost/feat~my-pr/abcdef1/playwright-full?gh_run_id=987654&gh_run_attempt=2"
	if got != want {
		t.Fatalf("buildRunURL = %q, want %q", got, want)
	}
	if empty := buildRunURL("mattermost/mattermost", "", "abc", "lane", "", "1", "1"); empty != "/" {
		t.Fatalf("expected '/' fallback for empty branch, got %q", empty)
	}
}

func TestComputeGroupFlags_SinglePlatformStatsFallback(t *testing.T) {
	flags := computeGroupFlags(
		orchState{HasOrchestration: false},
		testStatsJSONPayload{Total: 10, Failed: 2},
		sliceCounts{},
		1,
		false, true, true,
	)
	if !flags.IsRed {
		t.Fatal("expected single-platform test_stats_json-only fallback to set IsRed=true")
	}

	// V1: orchestrated run with failed test cases and no retried units must be marked red/not attempt1-passed.
	completedStatus := statusCompleted
	orchFailed := computeGroupFlags(
		orchState{HasOrchestration: true, OrchStatus: &completedStatus, FailCount: 0, HasRetriedUnit: false},
		testStatsJSONPayload{Total: 103, Failed: 3},
		sliceCounts{TestsTotal: 103, TestsPassed: 100, TestsFailed: 3},
		1,
		true, true, true,
	)
	if !orchFailed.IsRed || orchFailed.IsAttempt1Passed {
		t.Fatalf("orchestrated unretried run with failed tests = %+v, want IsRed=true IsAttempt1Passed=false", orchFailed)
	}

	// Orchestrated run where a retried unit resolved the failure remains green.
	orchRetriedGreen := computeGroupFlags(
		orchState{HasOrchestration: true, OrchStatus: &completedStatus, FailCount: 0, HasRetriedUnit: true},
		testStatsJSONPayload{Total: 103, Failed: 3},
		sliceCounts{TestsTotal: 103, TestsPassed: 100, TestsFailed: 3},
		1,
		true, true, true,
	)
	if orchRetriedGreen.IsRed || !orchRetriedGreen.IsAttempt1Passed {
		t.Fatalf("orchestrated retried-green run = %+v, want IsRed=false IsAttempt1Passed=true", orchRetriedGreen)
	}
}

func TestParseFailureDetailParamsIgnoresListOnlyParams(t *testing.T) {
	now := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	// The detail operation declares no page/limit/sort, so list-only values must not reject it.
	if p, err := ParseFailureDetailParams(url.Values{"limit": {"101"}, "sort": {"bogus"}}, now); err != nil || p.Sort != SortOccurrencesDesc {
		t.Fatalf("detail parser must ignore list-only params and reset an unknown sort, got sort=%q err=%v", p.Sort, err)
	}
}

func TestComputeFailureState_AllFourStatesAndBoundaries(t *testing.T) {
	today := utcDayNum(time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC))

	t.Run("Active_seen_in_7d_no_prior_quiet_gap", func(t *testing.T) {
		occ := map[int64]int{today - 2: 3}
		runs := map[int64]int{today - 2: 100, today - 1: 100}
		state, qd := computeFailureState(today, true, today-2, occ, runs)
		if state != FailureStateActive || qd != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", state, qd, FailureStateActive)
		}
	})

	t.Run("Active_brand_new_signature_with_prior_test_history", func(t *testing.T) {
		// Test ran 600 times before firstSeenDay, then signature appeared for the first time today.
		occ := map[int64]int{today: 1}
		runs := map[int64]int{today - 10: 600, today: 20}
		state, qd := computeFailureState(today, true, today, occ, runs)
		if state != FailureStateActive || qd != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", state, qd, FailureStateActive)
		}
	})

	t.Run("Active_prior_gap_under_500_runs_is_not_resurfaced", func(t *testing.T) {
		occ := map[int64]int{today - 15: 1, today - 2: 1}
		runs := map[int64]int{today - 12: 499, today - 2: 50}
		state, qd := computeFailureState(today, true, today-15, occ, runs)
		if state != FailureStateActive || qd != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", state, qd, FailureStateActive)
		}
	})

	t.Run("Quiet_exact_500_runs_in_7d", func(t *testing.T) {
		occ := map[int64]int{today - 10: 2}
		runs := map[int64]int{today - 6: 250, today - 1: 250}
		state, qd := computeFailureState(today, true, today-10, occ, runs)
		if state != FailureStateQuiet || qd == nil || *qd != 10 {
			t.Fatalf("got (%q, %v), want (%q, 10)", state, qd, FailureStateQuiet)
		}
	})

	t.Run("Not_enough_runs_499_runs_in_7d", func(t *testing.T) {
		occ := map[int64]int{today - 8: 1}
		runs := map[int64]int{today - 3: 499}
		state, qd := computeFailureState(today, true, today-8, occ, runs)
		if state != FailureStateNotEnoughRuns || qd == nil || *qd != 8 {
			t.Fatalf("got (%q, %v), want (%q, 8)", state, qd, FailureStateNotEnoughRuns)
		}
	})

	t.Run("Not_enough_runs_zero_occurrences_zero_runs", func(t *testing.T) {
		state, qd := computeFailureState(today, false, today, map[int64]int{}, map[int64]int{})
		if state != FailureStateNotEnoughRuns || qd != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", state, qd, FailureStateNotEnoughRuns)
		}
	})

	t.Run("Resurfaced_after_prior_7d_quiet_period", func(t *testing.T) {
		occ := map[int64]int{today - 20: 1, today - 3: 2}
		runs := map[int64]int{today - 18: 250, today - 15: 250, today - 3: 50}
		state, qd := computeFailureState(today, true, today-20, occ, runs)
		if state != FailureStateResurfaced || qd != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", state, qd, FailureStateResurfaced)
		}
	})

	t.Run("Resurfaced_when_quiet_window_overlaps_trailing_7d", func(t *testing.T) {
		// Occurred -10d, quiet -9d..-3d (7 days, 500 runs), recurred -2d.
		occ := map[int64]int{today - 10: 1, today - 2: 1}
		runs := map[int64]int{today - 7: 300, today - 4: 200, today - 2: 20}
		state, qd := computeFailureState(today, true, today-10, occ, runs)
		if state != FailureStateResurfaced || qd != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", state, qd, FailureStateResurfaced)
		}
	})
}

func TestRatePer1kZeroDenominatorGuards(t *testing.T) {
	if got := ratePer1kPtr(5, 0); got != nil {
		t.Fatalf("ratePer1kPtr(5, 0) = %v, want nil", *got)
	}
	if got := ratePer1kPtr(0, 500); got == nil || *got != 0.0 {
		t.Fatalf("ratePer1kPtr(0, 500) = %v, want 0.0", got)
	}
	if got := ratePer1kPtr(5, 250); got == nil || *got != 20.0 {
		t.Fatalf("ratePer1kPtr(5, 250) = %v, want 20.0", got)
	}
	ten := 10.0
	if got := diffFloatPtr(&ten, nil); got != nil {
		t.Fatalf("diffFloatPtr(10, nil) = %v, want nil", *got)
	}
	if got := diffFloatPtr(nil, &ten); got != nil {
		t.Fatalf("diffFloatPtr(nil, 10) = %v, want nil", *got)
	}
}

func TestAggregateGroupSlices_Attempt1AndPlatforms(t *testing.T) {
	t1 := uuid.New()
	t2 := uuid.New()
	t3 := uuid.New()
	sig1 := uuid.New()
	sig2 := uuid.New()

	results := []testResultRow{
		{TestID: t1, Platform: "ios", Verdict: "passed", FirstAttemptPassed: true},
		{TestID: t2, Platform: "ios", Verdict: "flaky", FirstAttemptPassed: false, SignatureIDs: []uuid.UUID{sig1}},
		{TestID: t2, Platform: "android", Verdict: "failed", FirstAttemptPassed: false, SignatureIDs: []uuid.UUID{sig2}},
		{TestID: t3, Platform: "android", Verdict: "skipped", FirstAttemptPassed: false},
	}
	verdicts := []verdictRow{
		{SignatureID: &sig2, Label: "infra", IsReused: true},
	}

	all, perPlat := aggregateGroupSlices(results, []string{"android", "ios"}, verdicts, "1")
	if all.TestsTotal != 4 || all.TestsPassed != 1 || all.TestsFlaky != 1 || all.TestsFailed != 1 || all.TestsSkipped != 1 {
		t.Fatalf("unexpected all counts: %+v", all)
	}
	if all.Attempt1TestsRun != 3 || all.Attempt1FirstAttempt != 1 {
		t.Fatalf("attempt1 counts = run:%d pass:%d, want 3/1", all.Attempt1TestsRun, all.Attempt1FirstAttempt)
	}
	if all.FailedTestOccurrences != 1 || all.TriagedTestOccurrences != 1 {
		t.Fatalf("triage occurrences = %d/%d, want 1/1", all.TriagedTestOccurrences, all.FailedTestOccurrences)
	}
	if perPlat["ios"].TestsPassed != 1 || perPlat["ios"].TestsFlaky != 1 || perPlat["ios"].TestsFailed != 0 {
		t.Fatalf("unexpected ios slice: %+v", perPlat["ios"])
	}
	if perPlat["android"].TestsFailed != 1 || perPlat["android"].TestsSkipped != 1 || perPlat["android"].Attempt1TestsRun != 1 {
		t.Fatalf("unexpected android slice: %+v", perPlat["android"])
	}

	// Attempt 2 must never contribute to attempt1 test counts.
	allAtt2, _ := aggregateGroupSlices(results, []string{"android", "ios"}, verdicts, "2")
	if allAtt2.Attempt1TestsRun != 0 || allAtt2.Attempt1FirstAttempt != 0 {
		t.Fatalf("expected 0 attempt1 counts for gh_run_attempt=2, got %+v", allAtt2)
	}
}

func TestTruncateToUTCWeekMonday(t *testing.T) {
	// 2026-11-26 is Thursday -> Monday is 2026-11-23.
	thursday := time.Date(2026, 11, 26, 18, 0, 0, 0, time.UTC)
	got := truncateToUTCWeekMonday(thursday)
	want := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("truncateToUTCWeekMonday(%s) = %s, want %s", thursday, got, want)
	}

	// Sunday 2026-11-29 -> Monday 2026-11-23.
	sunday := time.Date(2026, 11, 29, 23, 59, 0, 0, time.UTC)
	got = truncateToUTCWeekMonday(sunday)
	if !got.Equal(want) {
		t.Fatalf("truncateToUTCWeekMonday(%s) = %s, want %s", sunday, got, want)
	}
}

func TestTestExecKeyNetZeroDeltaWithoutApp(t *testing.T) {
	day := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	tid := uuid.New()
	raw := []byte(`{"` + tid.String() + `":{"run":2,"pass":1,"fail":1,"flaky":0,"skip":0}}`)

	deltas := map[testExecKey]testExecDelta{}
	if err := addTestCountsJSON(deltas, day, "mattermost/mattermost", "", "main", "e2e", "", raw, -1); err != nil {
		t.Fatalf("addTestCountsJSON(-1): %v", err)
	}

	k := testExecKey{
		MetricDate: day,
		Repository: "mattermost/mattermost",
		Stage:      "main",
		Lane:       "e2e",
		Platform:   "",
		TestID:     tid,
	}
	cur := deltas[k]
	cur.App = "mattermost"
	cur.Run += 2
	cur.Pass++
	cur.Fail++
	deltas[k] = cur

	if len(deltas) != 1 {
		t.Fatalf("expected 1 coalesced delta key, got %d", len(deltas))
	}
	got := deltas[k]
	if got.Run != 0 || got.Pass != 0 || got.Fail != 0 || got.Flaky != 0 || got.Skip != 0 {
		t.Fatalf("expected net-zero delta, got %+v", got)
	}
}

func TestHasScopeFilters(t *testing.T) {
	if hasScopeFilters(FilterParams{Window: Window30d, Sort: SortOccurrencesDesc, Page: 1, Limit: 50}) {
		t.Fatal("expected hasScopeFilters=false when only window/sort/pagination are set")
	}
	for _, tc := range []struct {
		name string
		f    FilterParams
	}{
		{"app", FilterParams{App: "mattermost"}},
		{"repo", FilterParams{Repo: "mattermost/mattermost"}},
		{"stage", FilterParams{Stage: "pr"}},
		{"lane", FilterParams{Lane: "e2e-pr"}},
		{"platform", FilterParams{Platform: "ios"}},
	} {
		if !hasScopeFilters(tc.f) {
			t.Fatalf("expected hasScopeFilters=true for %s", tc.name)
		}
	}
}

func TestComputeWindowRates_ScopedFirstSeenBoundPreventsCrossScopeBleed(t *testing.T) {
	today := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	todayDay := utcDayNum(today)
	curFromDay := todayDay - 29

	// First occurrence in the scoped query was at today-1, even though the test had
	// 600 passing runs in that scope at today-20. With firstSeenBoundDay = today-1 (scoped),
	// state must be Active, not Resurfaced.
	acc := newSigAccum(nil)
	acc.addMetricRow(dailySigMetricRow{
		MetricDate:      today.AddDate(0, 0, -1),
		OccurrenceCount: 1,
		RawAttemptCount: 1,
		GroupCount:      1,
		LastSeenAt:      today.AddDate(0, 0, -1),
	}, curFromDay, todayDay)

	runsByDay := map[int64]int{
		todayDay - 20: 600,
		todayDay - 1:  10,
	}

	scopedBound := todayDay - 1
	scopedRates := computeWindowRates(acc, runsByDay, runsByDay, curFromDay, todayDay, &scopedBound)
	if scopedRates.state != FailureStateActive {
		t.Fatalf("scoped state = %q, want %q", scopedRates.state, FailureStateActive)
	}

	// Conversely, if the scoped occurrence history shows an occurrence >365d ago (before historyFrom),
	// and there were >=500 quiet runs in [-365d..-2d], state must be Resurfaced.
	oldBound := todayDay - 400
	resurfRates := computeWindowRates(acc, runsByDay, runsByDay, curFromDay, todayDay, &oldBound)
	if resurfRates.state != FailureStateResurfaced {
		t.Fatalf("pre-history scoped state = %q, want %q", resurfRates.state, FailureStateResurfaced)
	}
}

func TestBuildTriageSummary_MetricsAndZeroDenominators(t *testing.T) {
	t.Run("zero_denominators_return_nil_and_empty_label_mix", func(t *testing.T) {
		got := buildTriageSummary(dailyTriageAgg{}, timedOutSplit{}, map[string]int{})
		if got.RunCoverageRate != nil || got.TestCoverageRate != nil || got.VerdictReuseRate != nil || got.RunCompletion.CompletionRate != nil {
			t.Fatalf("expected all nil rates for zero denominators, got %+v", got)
		}
		if got.LabelMix == nil || len(got.LabelMix) != 0 {
			t.Fatalf("expected non-nil empty LabelMix, got %#v", got.LabelMix)
		}
	})

	t.Run("timed_out_partition_avoids_double_count_and_drop", func(t *testing.T) {
		// Suppose 5 total runs:
		// - 2 completed (1 orch=completed, 1 orch=timed_out)
		// - 1 incomplete (orch=null)
		// - 2 in_progress (1 orch=in_progress, 1 orch=timed_out)
		// So dl totals: total=5, completed=2, incomplete=1, in_progress=2
		// timedOutSplit: total=2, completed=1, incomplete=0, in_progress=1
		// Disjoint: completed=1, incomplete=1, in_progress=1, timed_out=2 (sum = 5!)
		// completion_rate = 1 / (5 - 1) * 100 = 25.0%
		agg := dailyTriageAgg{
			totalRuns:              5,
			completedRuns:          2,
			incompleteRuns:         1,
			inProgressRuns:         2,
			failedRunsCount:        4,
			triagedRunsCount:       3,
			failedTestOccurrences:  10,
			triagedTestOccurrences: 5,
			verdictsTotal:          4,
			verdictsReused:         1,
		}
		to := timedOutSplit{
			total:      2,
			completed:  1,
			incomplete: 0,
			inProgress: 1,
		}
		labels := map[string]int{
			"product-bug": 1,
			"infra":       2,
			"flaky-infra": 1,
		}
		got := buildTriageSummary(agg, to, labels)
		if got.RunCoverageRate == nil || *got.RunCoverageRate != 75.0 {
			t.Fatalf("RunCoverageRate = %v, want 75.0", got.RunCoverageRate)
		}
		if got.TestCoverageRate == nil || *got.TestCoverageRate != 50.0 {
			t.Fatalf("TestCoverageRate = %v, want 50.0", got.TestCoverageRate)
		}
		if got.VerdictReuseRate == nil || *got.VerdictReuseRate != 25.0 {
			t.Fatalf("VerdictReuseRate = %v, want 25.0", got.VerdictReuseRate)
		}
		rc := got.RunCompletion
		if rc.TotalRuns != 5 || rc.CompletedRuns != 1 || rc.IncompleteRuns != 1 || rc.InProgressRuns != 1 || rc.TimedOutRuns != 2 {
			t.Fatalf("unexpected RunCompletion counts: %+v", rc)
		}
		if rc.CompletionRate == nil || *rc.CompletionRate != 25.0 {
			t.Fatalf("CompletionRate = %v, want 25.0", rc.CompletionRate)
		}
		if len(got.LabelMix) != 3 {
			t.Fatalf("LabelMix len = %d, want 3", len(got.LabelMix))
		}
		// Sorted by count DESC, label ASC: infra (2, 50%), flaky-infra (1, 25%), product-bug (1, 25%)
		if got.LabelMix[0].Label != "infra" || got.LabelMix[0].Count != 2 || got.LabelMix[0].Share != 50.0 {
			t.Fatalf("LabelMix[0] = %+v, want infra/2/50", got.LabelMix[0])
		}
		if got.LabelMix[1].Label != "flaky-infra" || got.LabelMix[2].Label != "product-bug" {
			t.Fatalf("LabelMix tie-break order = %+v", got.LabelMix)
		}
	})
}

func TestClassifyTestState(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	curFrom14d, _, _, _ := WindowBounds(now, TrendWindowDays) // 2026-11-13 00:00:00 UTC

	// Flaky takes precedence even if newly seen.
	state, flaky := classifyTestState(2, 2, now.Add(-24*time.Hour), curFrom14d)
	if state != TestStateFlaky || !flaky {
		t.Fatalf("got (%q, %v), want (flaky, true)", state, flaky)
	}

	// New: within trailing 14d (exact boundary curFrom14d inclusive) even with >= 2 commits.
	state, flaky = classifyTestState(1, 3, curFrom14d, curFrom14d)
	if state != TestStateNew || flaky {
		t.Fatalf("boundary inclusive got (%q, %v), want (new, false)", state, flaky)
	}

	// New: older than 14d, but <= 1 commit.
	state, flaky = classifyTestState(0, 1, curFrom14d.Add(-24*time.Hour), curFrom14d)
	if state != TestStateNew || flaky {
		t.Fatalf("single commit got (%q, %v), want (new, false)", state, flaky)
	}

	// Known: older than 14d AND >= 2 commits AND < 2 flaky commits.
	state, flaky = classifyTestState(1, 2, curFrom14d.Add(-time.Second), curFrom14d)
	if state != TestStateKnown || flaky {
		t.Fatalf("known got (%q, %v), want (known, false)", state, flaky)
	}
}

func TestClassifyTestStateWithHistory(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	curFrom14d, _, _, _ := WindowBounds(now, TrendWindowDays)

	// Fixed: 0 flaky commits in trailing 14d, historical flakiness > 0, and >= 5 runs after last_flaky_date.
	state, flaky := classifyTestStateWithWindowHistory(0, 0, 8, 1, 5, curFrom14d.Add(-10*24*time.Hour), curFrom14d)
	if state != TestStateFixed || flaky {
		t.Fatalf("fixed got (%q, %v), want (fixed, false)", state, flaky)
	}

	// Not enough runs after last flaky (< 5) falls back to known when older than 14d and >= 2 commits.
	state, flaky = classifyTestStateWithWindowHistory(0, 0, 4, 1, 4, curFrom14d.Add(-10*24*time.Hour), curFrom14d)
	if state != TestStateKnown || flaky {
		t.Fatalf("under-threshold runs got (%q, %v), want (known, false)", state, flaky)
	}

	// 1 flaky commit in trailing 14d is not fixed even with >= 5 runs.
	state, flaky = classifyTestStateWithWindowHistory(1, 1, 8, 1, 10, curFrom14d.Add(-10*24*time.Hour), curFrom14d)
	if state != TestStateKnown || flaky {
		t.Fatalf("1 recent flaky commit got (%q, %v), want (known, false)", state, flaky)
	}

	// >= 2 flaky commits in trailing 14d stays flaky even with >= 5 runs.
	state, flaky = classifyTestStateWithWindowHistory(2, 2, 8, 2, 10, curFrom14d.Add(-10*24*time.Hour), curFrom14d)
	if state != TestStateFlaky || !flaky {
		t.Fatalf("flaky got (%q, %v), want (flaky, true)", state, flaky)
	}

	// Blank status attempts are skipped (never failed/flaky) in buildTestDetailRunPoint.
	pt, affected := buildTestDetailRunPoint(
		testGroupMeta{id: uuid.New(), createdAt: now},
		[]testAttemptRec{{status: "passed", retry: 0}, {status: "  ", retry: 1}},
		"",
	)
	if pt.Outcome != testOutcomePassed || affected {
		t.Fatalf("blank retry status misclassified: affected=%v pt=%+v", affected, pt)
	}
	if ptBlank, affBlank := buildTestDetailRunPoint(
		testGroupMeta{id: uuid.New(), createdAt: now},
		[]testAttemptRec{{status: "   ", retry: 0}},
		"",
	); ptBlank.Outcome != testOutcomeSkipped || affBlank {
		t.Fatalf("blank-only attempt misclassified: affected=%v pt=%+v", affBlank, ptBlank)
	}

	// RepoDisplayName("") remains safe empty string for non-header callers.
	if got := RepoDisplayName(""); got != "" {
		t.Fatalf("RepoDisplayName(\"\") = %q, want \"\"", got)
	}
}

func TestPaginationOverflowValidation(t *testing.T) {
	// Defense-in-depth: store query methods reject overflowing/invalid pagination even if called directly.
	store := &Store{Pool: new(pgxpool.Pool)}
	for _, bad := range []FilterParams{
		{Page: 999999999999999999, Limit: 50},
		{Page: 0, Limit: 50},
		{Page: 1, Limit: 0},
	} {
		if _, err := store.QueryPRsRed(t.Context(), bad); !errors.Is(err, ErrValidation) {
			t.Fatalf("QueryPRsRed(%+v): err = %v, want ErrValidation", bad, err)
		}
	}
}

func TestWindowBoundsAndZeroDenominatorGuards(t *testing.T) {
	now := time.Date(2026, 11, 26, 23, 59, 59, 0, time.UTC)

	for _, tc := range []struct {
		window string
		days   int
	}{
		{Window7d, 7},
		{Window14d, 14},
		{Window30d, 30},
		{Window90d, 90},
	} {
		t.Run("window_"+tc.window, func(t *testing.T) {
			gotDays, ok := WindowDays(tc.window)
			if !ok || gotDays != tc.days {
				t.Fatalf("WindowDays(%q) = (%d, %v), want (%d, true)", tc.window, gotDays, ok, tc.days)
			}
			curFrom, curTo, priorFrom, priorTo := WindowBounds(now, tc.days)
			curSpan := int(curTo.Sub(curFrom).Hours()/24) + 1
			priorSpan := int(priorTo.Sub(priorFrom).Hours()/24) + 1
			if curSpan != tc.days || priorSpan != tc.days {
				t.Fatalf("%s spans = (%d, %d), want (%d, %d)", tc.window, curSpan, priorSpan, tc.days, tc.days)
			}
			if !priorTo.AddDate(0, 0, 1).Equal(curFrom) {
				t.Fatalf("%s priorTo+1d (%s) != curFrom (%s)", tc.window, priorTo.AddDate(0, 0, 1), curFrom)
			}
		})
	}

	if got := pctPtr(0, 0); got != nil {
		t.Fatalf("pctPtr(0, 0) = %v, want nil", *got)
	}
	if got := pctPtr(5, 0); got != nil {
		t.Fatalf("pctPtr(5, 0) = %v, want nil", *got)
	}
	if got := pctPtr(1, -2); got != nil {
		t.Fatalf("pctPtr(1, -2) = %v, want nil", *got)
	}
	if got := pctPtr(3, 4); got == nil || *got != 75.0 {
		t.Fatalf("pctPtr(3, 4) = %v, want 75.0", got)
	}

	// All-in-progress runs yield completion denominator = 0 -> CompletionRate must be nil.
	allInProg := buildTriageSummary(dailyTriageAgg{
		totalRuns:      4,
		inProgressRuns: 4,
	}, timedOutSplit{}, map[string]int{})
	if allInProg.RunCompletion.CompletionRate != nil {
		t.Fatalf("expected nil completion rate when all runs are in_progress, got %v", *allInProg.RunCompletion.CompletionRate)
	}
	if allInProg.RunCoverageRate != nil || allInProg.TestCoverageRate != nil || allInProg.VerdictReuseRate != nil {
		t.Fatalf("expected nil triage rates on zero denominators, got %+v", allInProg)
	}
}

func TestNilPoolAndStoreGuards(t *testing.T) {
	ctx := t.Context()
	p := FilterParams{Window: Window30d, WindowDays: 30, Page: 1, Limit: 50}
	for _, store := range []*Store{nil, {}} {
		if _, err := store.QueryOverview(ctx, p, ""); err == nil {
			t.Fatal("QueryOverview with nil store/pool should fail")
		}
		if _, err := store.QueryMetricDetail(ctx, "main-pass", p); err == nil {
			t.Fatal("QueryMetricDetail with nil store/pool should fail")
		}
		if _, err := store.QueryRepoDetail(ctx, "mattermost/mattermost", p); err == nil {
			t.Fatal("QueryRepoDetail with nil store/pool should fail")
		}
		if _, err := store.QuerySummary(ctx, p); err == nil {
			t.Fatal("QuerySummary with nil store/pool should fail")
		}
		if _, err := store.QueryFlakyIndex(ctx, p, FlakyStateAll, "", ""); err == nil {
			t.Fatal("QueryFlakyIndex with nil store/pool should fail")
		}
		if _, err := store.QueryPRsRed(ctx, p); err == nil {
			t.Fatal("QueryPRsRed with nil store/pool should fail")
		}
		if _, err := store.QueryFalseRed(ctx, p, "", ""); err == nil {
			t.Fatal("QueryFalseRed with nil store/pool should fail")
		}
		if _, err := store.QueryFailuresIndex(ctx, p, FailuresTabAll, "", "", "", ""); err == nil {
			t.Fatal("QueryFailuresIndex with nil store/pool should fail")
		}
		if _, err := store.QueryTriageIndex(ctx, p, TriageFilterAll, ""); err == nil {
			t.Fatal("QueryTriageIndex with nil store/pool should fail")
		}
		if _, err := store.QueryFailureDetail(ctx, uuid.New(), p); err == nil {
			t.Fatal("QueryFailureDetail with nil store/pool should fail")
		}
		if _, err := store.QueryTestDetail(ctx, uuid.New(), p); err == nil {
			t.Fatal("QueryTestDetail with nil store/pool should fail")
		}
		if _, err := store.QueryTestState(ctx, uuid.New(), p); err == nil {
			t.Fatal("QueryTestState with nil store/pool should fail")
		}
	}
}

func TestFailureHistoryStart_CoversFullClassifierWindow(t *testing.T) {
	to := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	from14d := to.AddDate(0, 0, -13)
	got := failureHistoryStart(FilterParams{
		WindowDays:  14,
		CurFromDate: from14d,
		CurToDate:   to,
	})
	want := to.AddDate(0, 0, -failureHistoryMaxDays)
	if !got.Equal(want) {
		t.Fatalf("failureHistoryStart(14d) = %s, want %s (365d classifier history)", got, want)
	}
}

func TestAggregateGroupSlices_PairScopedVerdict(t *testing.T) {
	t1, t2 := uuid.New(), uuid.New()
	s1, s2 := uuid.New(), uuid.New()
	results := []testResultRow{
		{TestID: t1, Verdict: "failed", SignatureIDs: []uuid.UUID{s1}},     // matches (t1, s1) -> triaged
		{TestID: t1, Verdict: "failed", SignatureIDs: []uuid.UUID{s1, s2}}, // matches (t1, s1) -> triaged
		{TestID: t1, Verdict: "failed", SignatureIDs: []uuid.UUID{s2}},     // same test, diff sig -> untriaged
		{TestID: t2, Verdict: "failed", SignatureIDs: []uuid.UUID{s1}},     // diff test, same sig -> untriaged
	}
	all, perPlat := aggregateGroupSlices(results, []string{""}, []verdictRow{{TestID: &t1, SignatureID: &s1}}, "1")
	if all.FailedTestOccurrences != 4 || all.TriagedTestOccurrences != 2 {
		t.Fatalf("all = %d failed / %d triaged, want 4 failed / 2 triaged", all.FailedTestOccurrences, all.TriagedTestOccurrences)
	}
	if p := perPlat[""]; p.TriagedTestOccurrences != 2 {
		t.Fatalf("perPlat triaged = %d, want 2", p.TriagedTestOccurrences)
	}
}

func TestComputeWindowRates_AffectedRuns7dUsesAllHistoryTests(t *testing.T) {
	today := time.Date(2026, 4, 15, 0, 0, 0, 0, time.UTC)
	todayDay := utcDayNum(today)
	curFromDay := utcDayNum(today.AddDate(0, 0, -6))

	acc := newSigAccum(nil)
	acc.addMetricRow(dailySigMetricRow{
		MetricDate:      today.AddDate(0, 0, -10),
		OccurrenceCount: 1,
		RawAttemptCount: 1,
		GroupCount:      1,
		LastSeenAt:      today.AddDate(0, 0, -10),
	}, curFromDay, todayDay)

	runsByDay := map[int64]int{
		todayDay - 2: 550,
	}
	winRunsByDay := map[int64]int{}

	rates := computeWindowRates(acc, runsByDay, winRunsByDay, curFromDay, todayDay, nil)
	if rates.state != FailureStateQuiet {
		t.Fatalf("state = %q, want Quiet", rates.state)
	}
	if rates.affectedRuns7d != 550 || rates.affectedRunsWin != 0 {
		t.Fatalf("affectedRuns7d=%d affectedRunsWin=%d, want 550 and 0", rates.affectedRuns7d, rates.affectedRunsWin)
	}
}

func TestScanPRTriageVerdictRow_RedactsErrorMessage(t *testing.T) {
	created := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	mr := &mockRows{
		data: [][]any{{
			"v1", "rg1", "",
			"mattermost/mattermost", 42, "pw-pr", "deadbeef",
			"main", "", "100", "1",
			"Login test", "sig1", "Error", "request failed password=supersecretvalue",
			"flaky", "ai", "rule1", (*float64)(nil), "gpt",
			"summary token=ghp_1234567890abcdef1234567890abcdef", "https://example.com/triage", false, created,
		}},
	}
	if !mr.Next() {
		t.Fatal("expected row")
	}
	row, err := scanPRTriageVerdictRow(mr)
	if err != nil {
		t.Fatalf("scanPRTriageVerdictRow: %v", err)
	}
	if strings.Contains(row.ErrorMessage, "supersecretvalue") {
		t.Fatalf("ErrorMessage leaked secret: %q", row.ErrorMessage)
	}
	if strings.Contains(row.Summary, "ghp_1234567890abcdef") {
		t.Fatalf("Summary leaked secret: %q", row.Summary)
	}
	if !strings.Contains(row.ErrorMessage, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in ErrorMessage, got %q", row.ErrorMessage)
	}
}
