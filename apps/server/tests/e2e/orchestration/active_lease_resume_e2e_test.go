//go:build e2e
// +build e2e

package orchestratione2e

import (
	"net/http"
	"testing"
)

// TestCheckoutWhileActiveLeaseResumesLease asserts that a worker checking out
// while it still holds an unreleased lease gets that same lease back
// (resumed=true) instead of a new one, e.g. after its first checkout response
// was lost to a gateway timeout. After completion, the next checkout succeeds.
func TestCheckoutWhileActiveLeaseResumesLease(t *testing.T) {
	env, tok := startEnv(t)

	units := []string{
		"tests/a.spec.ts",
		"tests/b.spec.ts",
	}
	beginResp := postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, nil))
	expectStatus(t, beginResp, http.StatusCreated)

	// --- First checkout: 200, one unit. ---
	first := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-active-A", 1))
	firstBody := expectStatus(t, first, http.StatusOK)
	if len(firstBody["units"].([]any)) != 1 {
		t.Fatalf("first checkout: expected 1 unit")
	}
	firstUnit := firstBody["units"].([]any)[0].(map[string]any)
	firstSeq := dispatchSeqOf(t, firstUnit)

	// --- Second checkout WITHOUT complete: 200, the same lease resumed. ---
	second := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-active-A", 1))
	secondBody := expectStatus(t, second, http.StatusOK)
	if resumed, _ := secondBody["resumed"].(bool); !resumed {
		t.Fatalf("second checkout: resumed = %v, want true", secondBody["resumed"])
	}
	secondUnits := secondBody["units"].([]any)
	if len(secondUnits) != 1 || unitIDOf(t, secondUnits[0].(map[string]any)) != unitIDOf(t, firstUnit) {
		t.Fatalf("second checkout: units = %v, want the first lease's unit %s", secondUnits, unitIDOf(t, firstUnit))
	}
	if secondBody["deadline"] != firstBody["deadline"] {
		t.Fatalf("second checkout: deadline = %v, want %v", secondBody["deadline"], firstBody["deadline"])
	}
	stat := expectStatus(t, getJSON(t, env, tok, statusURL(identity(nil))), http.StatusOK)
	if c := counts(t, stat); c["leased"] != 1 || c["pending"] != 1 {
		t.Fatalf("counts after resume = %s, want leased=1 pending=1", fmtCounts(c))
	}

	// --- Complete the leased unit: 200, accepted, one state change. ---
	completeResp := postJSON(t, env, tok, "/api/v1/orchestration/complete",
		completeBody("playwright-shard-A", "job-active-A", passResults([]string{units[firstSeq]})))
	resBody := expectStatus(t, completeResp, http.StatusOK)
	if !resBody["accepted"].(bool) {
		t.Fatalf("complete: accepted=false")
	}
	if len(resBody["unit_states_changed"].([]any)) != 1 {
		t.Fatalf("complete: unit_states_changed = %d, want 1",
			len(resBody["unit_states_changed"].([]any)))
	}

	// --- Now checkout again: 200, the next unit. ---
	third := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-active-A", 1))
	thirdBody := expectStatus(t, third, http.StatusOK)
	thirdUnits := thirdBody["units"].([]any)
	if len(thirdUnits) != 1 {
		t.Fatalf("third checkout: expected 1 unit, got %d", len(thirdUnits))
	}
	if dispatchSeqOf(t, thirdUnits[0].(map[string]any)) == firstSeq {
		t.Fatalf("third checkout returned the SAME unit seq=%d", firstSeq)
	}
}
