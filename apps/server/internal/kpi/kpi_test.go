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