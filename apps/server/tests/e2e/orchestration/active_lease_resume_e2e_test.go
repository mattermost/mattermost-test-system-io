//go:build e2e
// +build e2e

package orchestratione2e

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// TestCheckoutWhileActiveLeaseResumesLease asserts that a worker checking out
// while it still holds an unreleased lease gets that same lease back
// (resumed=true) instead of a new one, e.g. after its first checkout response
// was lost to a gateway timeout, and the resume records run activity. After
// completion, the next checkout succeeds.
func TestCheckoutWhileActiveLeaseResumesLease(t *testing.T) {
	// Reaper off: the aged activity below must not time the run out.
	env, tok := startEnv(t, testenv.WithReaperDisabled())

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

	// Age the run's activity so the resume's bump is visible.
	runID := runUUID(t, env, identity(nil))
	if _, err := env.Pool.Exec(context.Background(),
		`UPDATE orchestration_runs SET last_activity_at = now() - interval '1 hour' WHERE id = $1`, runID); err != nil {
		t.Fatalf("age run activity: %v", err)
	}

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
	var idle time.Duration
	if err := env.Pool.QueryRow(context.Background(),
		`SELECT now() - last_activity_at FROM orchestration_runs WHERE id = $1`, runID).Scan(&idle); err != nil {
		t.Fatalf("read run activity: %v", err)
	}
	if idle > time.Minute {
		t.Fatalf("resume did not record run activity: idle for %s", idle)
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

// TestCheckoutDoesNotResumeOverdueLease asserts an overdue lease is never
// handed back, even while another transaction (a concurrent expiry) holds it
// so this checkout's own lazy expiry skips it.
func TestCheckoutDoesNotResumeOverdueLease(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())

	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody([]string{"tests/a.spec.ts", "tests/b.spec.ts"}, map[string]any{
			"lease_timeout_ms": 300,
		})), http.StatusCreated)
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-overdue-A", 1)), http.StatusOK)
	time.Sleep(500 * time.Millisecond)

	ctx := context.Background()
	tx, err := env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		SELECT id FROM leases WHERE gh_job_id = 'job-overdue-A' AND released_at IS NULL FOR UPDATE
	`); err != nil {
		t.Fatalf("lock lease: %v", err)
	}

	resp := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-overdue-A", 1))
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("checkout with overdue lease: status = %d, want 409; body=%s",
			resp.StatusCode, readBodyString(resp))
	}
	if code := errorCode(t, resp); code != "WORKER_HAS_ACTIVE_LEASE" {
		t.Fatalf("error code = %q, want WORKER_HAS_ACTIVE_LEASE", code)
	}
}

// TestTouchRunActivityReportsTerminalRun covers a run that times out between
// a resume's lease read and its activity bump: the bump must report the run
// as no longer in progress so the handler answers RUN_NOT_IN_PROGRESS.
func TestTouchRunActivityReportsTerminalRun(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody([]string{"tests/a.spec.ts"}, nil)), http.StatusCreated)
	runID := runUUID(t, env, identity(nil))
	store := &orchestration.Store{Pool: env.Pool}
	ctx := context.Background()

	if touched, err := store.TouchRunActivity(ctx, runID); err != nil || !touched {
		t.Fatalf("in-progress run: touched=%v err=%v, want true", touched, err)
	}
	if _, err := env.Pool.Exec(ctx, `
		UPDATE orchestration_runs
		   SET status = 'timed_out', terminal_at = now(), pending_count = 0, abandoned_count = total_units
		 WHERE id = $1
	`, runID); err != nil {
		t.Fatalf("time out run: %v", err)
	}
	if touched, err := store.TouchRunActivity(ctx, runID); err != nil || touched {
		t.Fatalf("timed-out run: touched=%v err=%v, want false", touched, err)
	}
}

// TestResumedCheckoutReportsFreshCounts asserts a resumed checkout's counts
// include a lease the same request expired: B's overdue lease is reclaimed by
// A's checkout, so A's resume must report pending=1 leased=1, not the
// pre-expiry pending=0 leased=2.
func TestResumedCheckoutReportsFreshCounts(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody([]string{"tests/a.spec.ts", "tests/b.spec.ts"}, nil)), http.StatusCreated)
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("shard-A", "job-fresh-A", 1)), http.StatusOK)
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("shard-B", "job-fresh-B", 1)), http.StatusOK)
	if _, err := env.Pool.Exec(context.Background(), `
		UPDATE leases SET deadline = now() - interval '1 second'
		 WHERE gh_job_id = 'job-fresh-B' AND released_at IS NULL
	`); err != nil {
		t.Fatalf("expire B lease: %v", err)
	}

	body := expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("shard-A", "job-fresh-A", 1)), http.StatusOK)
	if resumed, _ := body["resumed"].(bool); !resumed {
		t.Fatalf("resumed = %v, want true", body["resumed"])
	}
	if c := counts(t, body); c["pending"] != 1 || c["leased"] != 1 {
		t.Fatalf("resume counts = %s, want pending=1 leased=1", fmtCounts(c))
	}
}
