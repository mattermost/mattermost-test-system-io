package htmlpage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

func TestRenderRunDispatch(t *testing.T) {
	html, err := RenderRun(RunPage{
		Title: "cypress-full · Test System IO",
		Site:  SiteInfo{ServerVersion: "0.16.0", Environment: "test"},
		Breadcrumbs: []Crumb{
			{Label: "Reports", Href: "/reports"},
			{Label: "mattermost", Href: "/reports/mattermost"},
			{Label: "master", Href: "/reports/mattermost/master"},
			{Label: "1ac532c", Href: "/reports/mattermost/master/1ac532c"},
			{Label: "cypress-full"},
		},
		Identity: RunIdentity{
			Repository:   "mattermost/mattermost",
			CommitSHA:    "1ac532c0123456789abcdef0123456789abcdef0",
			ShortSHA:     "1ac532c",
			GHRunID:      "gh_run_1789010226023",
			Name:         "cypress-full",
			GHRunAttempt: "1",
			Branch:       "master",
			Framework:    "Cypress",
		},
		Mode:            "dispatch",
		HasTestStatus:   true,
		TestStatus:      "failed",
		TestStatusClass: "test-status-fail",
		ProgressStatus:  "completed",
		ProgressClass:   "progress-done",
		ProgressLabel:   "Completed",
		PassRate:        "90",
		PassRateClass:   "rate-fail",
		HasTests:        true,
		TestTotal:       10,
		TestPassed:      9,
		TestFailed:      1,
		DurationText:    "12m",
		TotalSpecs:      3,
		SpecsDone:       3,
		UnitTotalAll:    3,
		UnitPass:        2,
		UnitFail:        1,
		UnitPage:        1,
		UnitPages:       1,
		UnitShowStart:   1,
		UnitShowEnd:     3,
		Units: []RunUnitRow{
			{
				RowNum: 1, SpecPath: "e2e/specs/login.ts", Status: "passed", StatusIcon: "pass",
				StatusClass: "unit-pass", DurationText: "12s", DurationClass: "duration-ok",
				TestTotal: 5, TestPassed: 5,
				WorkerSlots: []WorkerSlot{{Label: "1", Class: "slot-pass", Title: "job-0"}},
			},
			{
				RowNum: 2, SpecPath: "e2e/specs/fail.ts", Status: "failed", StatusIcon: "fail",
				StatusClass: "unit-fail", DurationText: "3s", DurationClass: "duration-ok",
				TestTotal: 2, TestFailed: 1, TestPassed: 1,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		`cypress-full`,
		`gh_run_1789010226023`,
		`run-dispatch`,
		`e2e/specs/login.ts`,
		`unit-fail`,
		`3 specs`,
		`10 tests`,
		`90%`,
		`test-status-fail`,
		`github.com/mattermost/mattermost`,
		`git-chip-run`,
		`run-spec-header`,
		`run-filter-btn`,
		`data-orch-gh-run-id="gh_run_1789010226023"`,
		`breadcrumb`,
		`/reports/mattermost/master`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestRenderRunEmpty(t *testing.T) {
	html, err := RenderRun(RunPage{
		Title:       "missing · Test System IO",
		Site:        SiteInfo{},
		Mode:        "empty",
		ReportsHint: "No orchestration run found for this identity.",
		Breadcrumbs: []Crumb{{Label: "Reports", Href: "/reports"}, {Label: "x"}},
		Identity:    RunIdentity{Name: "missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	if !strings.Contains(s, "Nothing to combine yet") {
		t.Fatal("missing empty title")
	}
	if !strings.Contains(s, "No orchestration run found") {
		t.Fatal("missing hint")
	}
}

func TestDecodeBranchPathSegment(t *testing.T) {
	if got := decodeBranchPathSegment("feat~tsio"); got != "feat/tsio" {
		t.Fatalf("got %q", got)
	}
}

func TestWorkerSlotLabel(t *testing.T) {
	names := []string{"orch-worker-1", "orch-worker-2"}
	if got := workerSlotLabel("orch-worker-2", 99, names); got != 2 {
		t.Fatalf("shared suffix: got %d", got)
	}
	if got := workerSlotLabel("e2e-on-macos-26", 42, []string{"e2e-on-windows-2022"}); got != 42 {
		t.Fatalf("unrelated suffix: got %d", got)
	}
}

func TestPassRateDisplayRun(t *testing.T) {
	if got := passRateDisplay(9, 1, 0); got != "90" {
		t.Fatalf("got %q", got)
	}
	if got := passRateDisplay(10, 0, 0); got != "100" {
		t.Fatalf("got %q", got)
	}
	if got := passRateDisplay(8, 1, 1); got != "90" {
		t.Fatalf("passRateDisplay(8,1,1) = %q, want 90", got)
	}
	// Live prod Row 1 regression: 1483 passed, 0 failed, 2 flaky, 65 skipped -> "100" / rate-perfect.
	got := passRateDisplay(1483, 0, 2)
	if got != "100" || passRateColorClass(got) != "rate-perfect" {
		t.Fatalf("live prod Row 1 = (%q, %q), want (100, rate-perfect)", got, passRateColorClass(got))
	}
	if got := passRateDisplay(0, 0, 0); got != "" {
		t.Fatalf("all-skipped = %q, want empty", got)
	}
	for _, c := range [][3]int{{8, 1, 1}, {0, 0, 0}, {9, 1, 0}} {
		if got, want := passRateDisplayWithRule(c[0], c[1], c[2], teststatus.RuleLegacy), passRateDisplay(c[0], c[1], c[2]); got != want {
			t.Fatalf("legacy %v = %q, want main formula %q", c, got, want)
		}
	}
	if got := passRateDisplayWithRule(8, 1, 1, teststatus.RuleShared); got != "90" {
		t.Fatalf("shared passRateDisplayWithRule = %q, want 90", got)
	}
}

func TestApplyRunSummaryAndAggregateUnitTests_CanonicalRules(t *testing.T) {
	raw, err := json.Marshal([]orchTestCase{
		{FullTitle: "spec > pass", Title: "pass", Status: "passed"},
		{FullTitle: "spec > flaky", Title: "flaky", Status: "flaky"},
		{FullTitle: "spec > pend", Title: "pend", Status: "pending"},
		{FullTitle: "spec > unk", Title: "unk", Status: "unknown"},
		{FullTitle: "   ", Title: "empty", Status: "passed"},
		{FullTitle: "spec > nostatus", Title: "nostatus", Status: ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	unit := orchestration.UnitView{
		DispatchUnit: orchestration.DispatchUnit{State: orchestration.UnitStateCompletedFail},
		Attempts: []orchestration.AttemptView{
			{Attempt: orchestration.Attempt{TestCases: raw}},
		},
	}
	gotShared := aggregateUnitTests(unit, teststatus.RuleShared)
	if gotShared["spec > pass"] != statusPassed || gotShared["spec > flaky"] != statusFlaky ||
		gotShared["spec > pend"] != statusSkipped || gotShared["spec > unk"] != statusFailed || gotShared["spec > nostatus"] != statusSkipped || len(gotShared) != 5 {
		t.Fatalf("shared aggregateUnitTests = %v", gotShared)
	}

	gotLegacy := aggregateUnitTests(unit, teststatus.RuleLegacy)
	if gotLegacy["spec > pass"] != statusPassed || gotLegacy["spec > flaky"] != statusPassed ||
		gotLegacy["spec > pend"] != statusFailed || gotLegacy["spec > unk"] != statusFailed ||
		gotLegacy["   "] != statusPassed || gotLegacy["spec > nostatus"] != statusFailed || len(gotLegacy) != 6 {
		t.Fatalf("legacy aggregateUnitTests = %v", gotLegacy)
	}

	// Empty-spec failure (spec-did-not-run) has zero test cases but CompletedFail > 0.
	emptyFailSnap := &orchestration.RunWithUnits{
		Run: &orchestration.Run{
			Status: orchestration.RunStatusCompleted,
			Counts: orchestration.RunCounts{Total: 1, CompletedFail: 1},
		},
		Units: []orchestration.UnitView{
			{DispatchUnit: orchestration.DispatchUnit{State: orchestration.UnitStateCompletedFail}},
		},
	}
	sharedPage := RunPage{}
	applyRunSummary(&sharedPage, emptyFailSnap, teststatus.RuleShared)
	if sharedPage.TestStatus != statusFailed {
		t.Fatalf("shared empty-spec failed run TestStatus = %q, want failed", sharedPage.TestStatus)
	}
	legacyPage := RunPage{}
	applyRunSummary(&legacyPage, emptyFailSnap, teststatus.RuleLegacy)
	if legacyPage.TestStatus != statusPassed {
		t.Fatalf("legacy empty-spec failed run TestStatus = %q, want passed", legacyPage.TestStatus)
	}

	pendingAttempt := buildTestAttempt(testCaseEntry{tc: orchTestCase{Status: "pending"}}, 1, teststatus.RuleShared)
	if pendingAttempt.StatusIcon != statusSkipped {
		t.Fatalf("shared pending attempt icon = %q, want skipped", pendingAttempt.StatusIcon)
	}
	legacyPendingAttempt := buildTestAttempt(testCaseEntry{tc: orchTestCase{Status: "pending"}}, 1, teststatus.RuleLegacy)
	if legacyPendingAttempt.StatusIcon != iconFail {
		t.Fatalf("legacy pending attempt icon = %q, want fail", legacyPendingAttempt.StatusIcon)
	}
	unknownErr := "boom: worker sent unknown"
	for _, st := range []string{"pending", "unknown", ""} {
		got := buildTestAttempt(testCaseEntry{tc: orchTestCase{Status: st, ErrorMessage: &unknownErr}}, 1, teststatus.RuleLegacy)
		if got.StatusIcon != iconFail || got.ErrorText != unknownErr {
			t.Fatalf("legacy %q attempt = icon %q error %q, want fail icon with error details", st, got.StatusIcon, got.ErrorText)
		}
	}

	// Verify applyRunSummary pass rate excludes skipped under both legacy and shared rules.
	skippedRaw, err := json.Marshal([]orchTestCase{
		{FullTitle: "s > p", Title: "p", Status: "passed"},
		{FullTitle: "s > f", Title: "f", Status: "failed"},
		{FullTitle: "s > sk1", Title: "sk1", Status: "skipped"},
		{FullTitle: "s > sk2", Title: "sk2", Status: "skipped"},
	})
	if err != nil {
		t.Fatal(err)
	}
	skippedSnap := &orchestration.RunWithUnits{
		Run: &orchestration.Run{
			Status: orchestration.RunStatusCompleted,
			Counts: orchestration.RunCounts{Total: 1, CompletedFail: 1},
		},
		Units: []orchestration.UnitView{
			{
				DispatchUnit: orchestration.DispatchUnit{State: orchestration.UnitStateCompletedFail},
				Attempts:     []orchestration.AttemptView{{Attempt: orchestration.Attempt{TestCases: skippedRaw}}},
			},
		},
	}
	var legSum, shrSum RunPage
	applyRunSummary(&legSum, skippedSnap, teststatus.RuleLegacy)
	applyRunSummary(&shrSum, skippedSnap, teststatus.RuleShared)
	if legSum.PassRate != "50" || shrSum.PassRate != "50" {
		t.Fatalf("applyRunSummary PassRate legacy=%q shared=%q, want 50 / 50", legSum.PassRate, shrSum.PassRate)
	}
}
