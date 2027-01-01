package htmlpage

import (
	"encoding/json"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// Mirrors the TypeScript buildSpecRows tests in
// apps/web/src/components/orchestration/__tests__/build_spec_rows.test.tsx —
// the Go SSR page's buildSpecRows has its own, independent implementation of
// the same effective-state derivation and needs the same hook-failure fix.

func passedTestCases(fullTitle string) json.RawMessage {
	return json.RawMessage(`[{"full_title":"` + fullTitle + `","status":"passed"}]`)
}

func failedTestCases(fullTitle string) json.RawMessage {
	return json.RawMessage(`[{"full_title":"` + fullTitle + `","status":"failed"}]`)
}

func unitWith(state string, attempts ...orchestration.AttemptView) orchestration.UnitView {
	return orchestration.UnitView{
		DispatchUnit: orchestration.DispatchUnit{
			SpecPath: "flows/checkout.yaml",
			State:    state,
		},
		Attempts: attempts,
	}
}

func TestBuildSpecRowsPassed(t *testing.T) {
	u := unitWith(orchestration.UnitStateCompletedPass, orchestration.AttemptView{
		Attempt: orchestration.Attempt{TestCases: passedTestCases("checkout flow")},
	})
	rows := buildSpecRows([]orchestration.UnitView{u}, nil, teststatus.RuleLegacy)
	if rows[0].Status != statusPassed || rows[0].StatusIcon != iconPass {
		t.Fatalf("got status=%q icon=%q, want passed/pass", rows[0].Status, rows[0].StatusIcon)
	}
}

func TestBuildSpecRowsFailed(t *testing.T) {
	u := unitWith(orchestration.UnitStateCompletedFail, orchestration.AttemptView{
		Attempt: orchestration.Attempt{TestCases: failedTestCases("checkout flow")},
	})
	rows := buildSpecRows([]orchestration.UnitView{u}, nil, teststatus.RuleLegacy)
	if rows[0].Status != statusFailed || rows[0].StatusIcon != iconFail {
		t.Fatalf("got status=%q icon=%q, want failed/fail", rows[0].Status, rows[0].StatusIcon)
	}
}

// TestBuildSpecRowsPostHookFailureOverridesPassedTestCase is the reported bug:
// a post-unit-command hook failure marks the unit completed_fail on the
// server without touching the test_cases JSON the hook can't see inside, so
// a passing Maestro flow whose config restore failed still carries a
// "passed" test case. The row must read failed, not passed.
func TestBuildSpecRowsPostHookFailureOverridesPassedTestCase(t *testing.T) {
	u := unitWith(orchestration.UnitStateCompletedFail, orchestration.AttemptView{
		Attempt: orchestration.Attempt{TestCases: passedTestCases("checkout flow")},
	})
	rows := buildSpecRows([]orchestration.UnitView{u}, nil, teststatus.RuleLegacy)
	if rows[0].Status != statusFailed || rows[0].StatusIcon != iconFail {
		t.Fatalf("got status=%q icon=%q, want failed/fail (hook failure must win over a passed test case)",
			rows[0].Status, rows[0].StatusIcon)
	}
}

func TestBuildSpecRowsFlakyAfterRetryStillPasses(t *testing.T) {
	u := unitWith(orchestration.UnitStateCompletedPass,
		orchestration.AttemptView{Attempt: orchestration.Attempt{TestCases: failedTestCases("checkout flow")}},
		orchestration.AttemptView{Attempt: orchestration.Attempt{TestCases: passedTestCases("checkout flow")}},
	)
	rows := buildSpecRows([]orchestration.UnitView{u}, nil, teststatus.RuleLegacy)
	if rows[0].Status != statusPassed || rows[0].StatusIcon != statusFlaky {
		t.Fatalf("got status=%q icon=%q, want passed/flaky", rows[0].Status, rows[0].StatusIcon)
	}
}

func TestBuildSpecRowsPendingPassesThrough(t *testing.T) {
	u := unitWith(orchestration.UnitStatePending)
	rows := buildSpecRows([]orchestration.UnitView{u}, nil, teststatus.RuleLegacy)
	if rows[0].StatusClass != clsUnitPending {
		t.Fatalf("got statusClass=%q, want %q", rows[0].StatusClass, clsUnitPending)
	}
}
