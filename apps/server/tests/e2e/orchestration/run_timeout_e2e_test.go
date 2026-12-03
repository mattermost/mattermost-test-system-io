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

// TestRunLevelTimeout asserts the reaper-driven run-timeout transition: a run
// that sees no checkout / complete activity within its idle window flips to
// `timed_out`, all units become `abandoned`, and subsequent /checkout and
// /complete calls bounce with the documented error codes.
func TestRunLevelTimeout(t *testing.T) {
	env, tok := startEnv(t)

	// 5 dispatch units, each a single spec. Idle timeout 1 s — with no
	// checkout activity at all, last_activity_at stays at started_at and
	// the reaper marks the run timed_out one window later.
	units := []string{
		"tests/u-0.spec.ts",
		"tests/u-1.spec.ts",
		"tests/u-2.spec.ts",
		"tests/u-3.spec.ts",
		"tests/u-4.spec.ts",
	}
	beginResp := postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, map[string]any{
			"idle_timeout_ms":  1000,
			"lease_timeout_ms": 60000,
		}))
	expectStatus(t, beginResp, http.StatusCreated)

	// Wait for the reaper (500 ms tick) to mark the run timed_out. Poll for up
	// to 5 s — robust against varying CI latency.
	pollUntil(t, 5*time.Second, 100*time.Millisecond, "run to time out", func() bool {
		stat := getJSON(t, env, tok, statusURL(identity(nil)))
		if stat.StatusCode != http.StatusOK {
			return false
		}
		body := decodeJSON(t, stat)
		return body["status"] == "timed_out"
	})

	// /status snapshot: timed_out, terminal_at set, all 5 abandoned.
	stat := getJSON(t, env, tok, statusURL(identity(nil)))
	body := expectStatus(t, stat, http.StatusOK)
	if body["status"] != "timed_out" {
		t.Fatalf("status = %v, want timed_out", body["status"])
	}
	if body["terminal_at"] == nil {
		t.Fatalf("terminal_at = nil; expected timestamp")
	}
	c := counts(t, body)
	if c["pending"] != 0 || c["leased"] != 0 ||
		c["completed_pass"] != 0 || c["completed_fail"] != 0 ||
		c["completed_skipped"] != 0 || c["abandoned"] != 5 {
		t.Fatalf("counts = %s, want abandoned=5 only", fmtCounts(c))
	}

	// /checkout returns 409 RUN_NOT_IN_PROGRESS now.
	checkResp := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-X", "job-x", 1))
	if checkResp.StatusCode != http.StatusConflict {
		t.Fatalf("checkout after timeout: status = %d, want 409; body=%s",
			checkResp.StatusCode, readBodyString(checkResp))
	}
	if code := errorCode(t, checkResp); code != "RUN_NOT_IN_PROGRESS" {
		t.Fatalf("checkout error code = %q, want RUN_NOT_IN_PROGRESS", code)
	}

	// /complete from a worker that never had a lease → 404.
	completeResp := postJSON(t, env, tok, "/api/v1/orchestration/complete",
		completeBody("playwright-shard-X", "job-x", passResults([]string{units[0]})))
	if completeResp.StatusCode != http.StatusNotFound {
		t.Fatalf("complete with no lease: status = %d, want 404; body=%s",
			completeResp.StatusCode, readBodyString(completeResp))
	}
}

// TestMarkRunTimedOutHealsDriftedCounters seeds a pre-existing drifted
// orchestration_runs row (counts sum != total_units and retest_eligible_count > 0)
// and verifies MarkRunTimedOut succeeds cleanly, satisfies
// orchestration_runs_counts_ck, zeros retest_eligible_count, and matches the
// actual dispatch_units state counts.
func TestMarkRunTimedOutHealsDriftedCounters(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())

	units := []string{
		"tests/drift-0.spec.ts",
		"tests/drift-1.spec.ts",
		"tests/drift-2.spec.ts",
		"tests/drift-3.spec.ts",
	}
	beginResp := postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, map[string]any{
			"idle_timeout_ms":  1000,
			"lease_timeout_ms": 60000,
			"retest_on_fail":   true,
			"retest_budget":    2,
		}))
	expectStatus(t, beginResp, http.StatusCreated)

	// Worker A completes unit 0 (passed) and unit 1 (failed, retest-eligible).
	checkA := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-drift-a", 2))
	expectStatus(t, checkA, http.StatusOK)
	compA := postJSON(t, env, tok, "/api/v1/orchestration/complete",
		completeBody("playwright-shard-A", "job-drift-a", []map[string]any{
			{"spec_path": units[0], "status": "passed"},
			{"spec_path": units[1], "status": "failed"},
		}))
	expectStatus(t, compA, http.StatusOK)

	// Worker B leases unit 2 and leaves it active; unit 3 remains pending.
	checkB := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-B", "job-drift-b", 1))
	expectStatus(t, checkB, http.StatusOK)

	ctx := context.Background()
	runID := runUUID(t, env, identity(nil))

	// Simulate pre-existing counter drift where counts sum != total_units and
	// retest_eligible_count > 0, then re-attach orchestration_runs_counts_ck as
	// NOT VALID so any non-healing UPDATE fails the check constraint.
	if _, err := env.Pool.Exec(ctx, `
		ALTER TABLE orchestration_runs DROP CONSTRAINT orchestration_runs_counts_ck
	`); err != nil {
		t.Fatalf("drop counts constraint: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, `
		UPDATE orchestration_runs
		   SET pending_count = 0,
		       leased_count = 0,
		       completed_pass_count = 0,
		       completed_fail_count = 0,
		       completed_skipped_count = 0,
		       abandoned_count = 0,
		       retest_eligible_count = 3,
		       last_activity_at = now() - interval '10 seconds'
		 WHERE id = $1
	`, runID); err != nil {
		t.Fatalf("seed drifted row: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, `
		ALTER TABLE orchestration_runs
		  ADD CONSTRAINT orchestration_runs_counts_ck CHECK (
		      pending_count + leased_count + completed_pass_count + completed_fail_count
		          + completed_skipped_count + abandoned_count = total_units
		  ) NOT VALID
	`); err != nil {
		t.Fatalf("re-add NOT VALID counts constraint: %v", err)
	}

	store := &orchestration.Store{Pool: env.Pool}
	timedOut, err := store.MarkRunTimedOut(ctx, runID)
	if err != nil {
		t.Fatalf("MarkRunTimedOut: %v", err)
	}
	if !timedOut {
		t.Fatalf("MarkRunTimedOut returned false, want true")
	}

	if _, err := env.Pool.Exec(ctx, `
		ALTER TABLE orchestration_runs VALIDATE CONSTRAINT orchestration_runs_counts_ck
	`); err != nil {
		t.Fatalf("validate orchestration_runs_counts_ck after MarkRunTimedOut: %v", err)
	}

	var (
		status         string
		pending        int
		leased         int
		pass           int
		fail           int
		skipped        int
		abandoned      int
		retestEligible int
		total          int
	)
	if err := env.Pool.QueryRow(ctx, `
		SELECT status, pending_count, leased_count, completed_pass_count,
		       completed_fail_count, completed_skipped_count, abandoned_count,
		       retest_eligible_count, total_units
		  FROM orchestration_runs
		 WHERE id = $1
	`, runID).Scan(&status, &pending, &leased, &pass, &fail, &skipped, &abandoned, &retestEligible, &total); err != nil {
		t.Fatalf("query orchestration_runs: %v", err)
	}
	if status != orchestration.RunStatusTimedOut {
		t.Fatalf("status = %q, want %q", status, orchestration.RunStatusTimedOut)
	}
	if retestEligible != 0 {
		t.Fatalf("retest_eligible_count = %d, want 0", retestEligible)
	}

	var duPending, duLeased, duPass, duFail, duSkipped, duAbandoned int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE state = 'pending')::int,
		       COUNT(*) FILTER (WHERE state = 'leased')::int,
		       COUNT(*) FILTER (WHERE state = 'completed_pass')::int,
		       COUNT(*) FILTER (WHERE state = 'completed_fail')::int,
		       COUNT(*) FILTER (WHERE state = 'completed_skipped')::int,
		       COUNT(*) FILTER (WHERE state = 'abandoned')::int
		  FROM dispatch_units
		 WHERE run_id = $1
	`, runID).Scan(&duPending, &duLeased, &duPass, &duFail, &duSkipped, &duAbandoned); err != nil {
		t.Fatalf("query dispatch_units counts: %v", err)
	}
	if pending != duPending || leased != duLeased || pass != duPass ||
		fail != duFail || skipped != duSkipped || abandoned != duAbandoned {
		t.Fatalf("run counts (%d,%d,%d,%d,%d,%d) != dispatch_units counts (%d,%d,%d,%d,%d,%d)",
			pending, leased, pass, fail, skipped, abandoned,
			duPending, duLeased, duPass, duFail, duSkipped, duAbandoned)
	}
	if pending != 0 || leased != 0 || pass != 1 || fail != 1 || skipped != 0 || abandoned != 2 || total != 4 {
		t.Fatalf("unexpected final counts: pending=%d leased=%d pass=%d fail=%d skipped=%d abandoned=%d total=%d",
			pending, leased, pass, fail, skipped, abandoned, total)
	}
}
