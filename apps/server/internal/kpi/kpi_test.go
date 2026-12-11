package kpi

import (
	"testing"
	"time"

	"github.com/google/uuid"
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
}

func TestParseFailuresParams_DefaultsAndSorts(t *testing.T) {
	now := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)

	params, err := ParseFailuresParams(url.Values{}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if params.Window != Window30d || params.WindowDays != 30 {
		t.Fatalf("window = %q (%d), want 30d (30)", params.Window, params.WindowDays)
	}
	if params.Sort != SortOccurrencesDesc {
		t.Fatalf("sort = %q, want %q", params.Sort, SortOccurrencesDesc)
	}

	for _, s := range []string{SortOccurrencesDesc, SortCountDesc, SortRateDesc, SortTrendDesc, SortLastSeenDesc, SortNameAsc} {
		p, err := ParseFailuresParams(url.Values{"sort": {s}}, now)
		if err != nil || p.Sort != s {
			t.Fatalf("sort %q failed: p=%+v err=%v", s, p, err)
		}
	}
	if _, err := ParseFailuresParams(url.Values{"sort": {SortFlakyCommitsDesc}}, now); err == nil {
		t.Fatal("expected flaky sort to fail validation on /failures")
	}
	if _, err := ParseFailureDetailParams(url.Values{"window": {"99d"}}, now); err == nil {
		t.Fatal("expected invalid window to fail validation on /failures/{id}")
	}
	// The detail operation declares no page/limit/sort, so list-only values must not reject it.
	if p, err := ParseFailureDetailParams(url.Values{"limit": {"101"}, "sort": {"bogus"}}, now); err != nil || p.Sort != SortOccurrencesDesc {
		t.Fatalf("detail parser must ignore list-only params and reset an unknown sort, got sort=%q err=%v", p.Sort, err)
	}
}

func TestComputeFailureState_AllFourStatesAndBoundaries(t *testing.T) {
	today := utcDayNum(time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC))

	for _, tc := range []struct {
		name      string
		hasOcc    bool
		firstSeen int64
		occ, runs map[int64]int
		wantState string
		wantQuiet int // 0 = nil quiet days
	}{
		{"Active_seen_in_7d_no_prior_quiet_gap", true, today - 2,
			map[int64]int{today - 2: 3}, map[int64]int{today - 2: 100, today - 1: 100}, FailureStateActive, 0},
		// Test ran 600 times before firstSeenDay, then signature appeared for the first time today.
		{"Active_brand_new_signature_with_prior_test_history", true, today,
			map[int64]int{today: 1}, map[int64]int{today - 10: 600, today: 20}, FailureStateActive, 0},
		{"Active_prior_gap_under_500_runs_is_not_resurfaced", true, today - 15,
			map[int64]int{today - 15: 1, today - 2: 1}, map[int64]int{today - 12: 499, today - 2: 50}, FailureStateActive, 0},
		{"Quiet_exact_500_runs_in_7d", true, today - 10,
			map[int64]int{today - 10: 2}, map[int64]int{today - 6: 250, today - 1: 250}, FailureStateQuiet, 10},
		{"Not_enough_runs_499_runs_in_7d", true, today - 8,
			map[int64]int{today - 8: 1}, map[int64]int{today - 3: 499}, FailureStateNotEnoughRuns, 8},
		{"Not_enough_runs_zero_occurrences_zero_runs", false, today,
			map[int64]int{}, map[int64]int{}, FailureStateNotEnoughRuns, 0},
		{"Resurfaced_after_prior_7d_quiet_period", true, today - 20,
			map[int64]int{today - 20: 1, today - 3: 2}, map[int64]int{today - 18: 250, today - 15: 250, today - 3: 50}, FailureStateResurfaced, 0},
		// Occurred -10d, quiet -9d..-3d (7 days, 500 runs), recurred -2d.
		{"Resurfaced_when_quiet_window_overlaps_trailing_7d", true, today - 10,
			map[int64]int{today - 10: 1, today - 2: 1}, map[int64]int{today - 7: 300, today - 4: 200, today - 2: 20}, FailureStateResurfaced, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, qd := computeFailureState(today, tc.hasOcc, tc.firstSeen, tc.occ, tc.runs)
			if state != tc.wantState || (qd == nil) != (tc.wantQuiet == 0) || (qd != nil && *qd != tc.wantQuiet) {
				t.Fatalf("got (%q, %v), want (%q, %d)", state, qd, tc.wantState, tc.wantQuiet)
			}
		})
	}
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

func TestPaginateRecurringFailures_OverflowAndBounds(t *testing.T) {
	rows := []RecurringFailureRow{
		{SignatureID: "s1"},
		{SignatureID: "s2"},
		{SignatureID: "s3"},
	}

	if got := paginateRecurringFailures(rows, 1, 2); len(got) != 2 || got[0].SignatureID != "s1" || got[1].SignatureID != "s2" {
		t.Fatalf("page=1 limit=2 got %+v", got)
	}
	if got := paginateRecurringFailures(rows, 2, 2); len(got) != 1 || got[0].SignatureID != "s3" {
		t.Fatalf("page=2 limit=2 got %+v", got)
	}
	if got := paginateRecurringFailures(rows, 3, 2); got == nil || len(got) != 0 {
		t.Fatalf("page=3 limit=2 got %+v, want non-nil empty slice", got)
	}
	// Overflow boundary: (page-1)*limit would wrap negative in signed arithmetic without safePageOffset.
	if got := paginateRecurringFailures(rows, math.MaxInt, 50); got == nil || len(got) != 0 {
		t.Fatalf("overflow page=MaxInt limit=50 got %+v, want non-nil empty slice", got)
	}
}
