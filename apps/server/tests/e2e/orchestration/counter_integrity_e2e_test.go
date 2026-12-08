//go:build e2e
// +build e2e

package orchestratione2e

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// TestConcurrentCompleteCountsOnce fires the same /complete several times at
// once, as a worker's retry does while its first request is still in flight
// behind a gateway timeout. The unit must be counted exactly once.
func TestConcurrentCompleteCountsOnce(t *testing.T) {
	env, tok := startEnv(t)

	units := []string{"tests/only.spec.ts"}
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, nil)), http.StatusCreated)
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-dup-A", 1)), http.StatusOK)

	const callers = 8
	var wg sync.WaitGroup
	statuses := make([]int, callers)
	for i := range callers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp := postJSON(t, env, tok, "/api/v1/orchestration/complete",
				completeBody("playwright-shard-A", "job-dup-A", passResults(units)))
			statuses[i] = resp.StatusCode
			_ = resp.Body.Close()
		}(i)
	}
	wg.Wait()
	for i, s := range statuses {
		if s != http.StatusOK {
			t.Fatalf("complete #%d: status = %d, want 200", i, s)
		}
	}

	stat := expectStatus(t, getJSON(t, env, tok, statusURL(identity(nil))), http.StatusOK)
	c := counts(t, stat)
	if c["completed_pass"] != 1 || c["leased"] != 0 || c["pending"] != 0 {
		t.Fatalf("counts = %s, want completed_pass=1 only", fmtCounts(c))
	}
	if stat["status"] != "completed" {
		t.Fatalf("status = %v, want completed", stat["status"])
	}
}

// TestLateAndCurrentCompleteCountOnce races a late /complete from a worker
// whose lease expired against the /complete from the worker that re-leased
// the same unit. Only the current lease may finalize the unit; the unit must
// be counted once.
func TestLateAndCurrentCompleteCountOnce(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())

	const n = 10
	units := make([]string, n)
	for i := range units {
		units[i] = fmt.Sprintf("tests/race-%d.spec.ts", i)
	}
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, map[string]any{"lease_timeout_ms": 60000})), http.StatusCreated)

	checkout := func(job string) string {
		body := expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/checkout",
			checkoutBody("shard-"+job, job, 1)), http.StatusOK)
		got := body["units"].([]any)
		if len(got) != 1 {
			t.Fatalf("checkout %s: %d units, want 1", job, len(got))
		}
		return got[0].(map[string]any)["spec_path"].(string)
	}
	specA := make([]string, n)
	for i := range n {
		specA[i] = checkout(fmt.Sprintf("job-A%d", i))
	}
	// Make every A lease overdue without depending on timing.
	if _, err := env.Pool.Exec(context.Background(), `
		UPDATE leases SET deadline = now() - interval '1 second'
		 WHERE gh_job_id LIKE 'job-A%' AND released_at IS NULL
	`); err != nil {
		t.Fatalf("expire A leases: %v", err)
	}
	specB := make([]string, n)
	for i := range n {
		specB[i] = checkout(fmt.Sprintf("job-B%d", i)) // lazy expiry hands A's units to B
	}

	var wg sync.WaitGroup
	complete := func(job, spec string) {
		defer wg.Done()
		resp := postJSON(t, env, tok, "/api/v1/orchestration/complete",
			completeBody("shard-"+job, job, passResults([]string{spec})))
		_ = resp.Body.Close()
	}
	for i := range n {
		wg.Add(2)
		go complete(fmt.Sprintf("job-A%d", i), specA[i])
		go complete(fmt.Sprintf("job-B%d", i), specB[i])
	}
	wg.Wait()

	stat := expectStatus(t, getJSON(t, env, tok, statusURL(identity(nil))), http.StatusOK)
	c := counts(t, stat)
	if c["completed_pass"] != n || c["leased"] != 0 || c["pending"] != 0 {
		t.Fatalf("counts = %s, want completed_pass=%d only", fmtCounts(c), n)
	}
}

// TestRunTimeoutClosesRunWithDriftedCounters asserts the reaper still times
// out a run whose materialized counters drifted from its units (left by an
// earlier double count): it recomputes them instead of failing the
// orchestration_runs_counts_ck check on every tick.
func TestRunTimeoutClosesRunWithDriftedCounters(t *testing.T) {
	env, tok := startEnv(t)

	units := []string{"tests/d-0.spec.ts", "tests/d-1.spec.ts", "tests/d-2.spec.ts"}
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, map[string]any{
			"idle_timeout_ms":  1000,
			"lease_timeout_ms": 60000,
		})), http.StatusCreated)

	runID := runUUID(t, env, identity(nil))
	// Drift that still satisfies the check: one completion counted twice,
	// leased pushed below zero.
	if _, err := env.Pool.Exec(context.Background(), `
		UPDATE orchestration_runs
		   SET completed_pass_count = completed_pass_count + 1,
		       leased_count = leased_count - 1
		 WHERE id = $1
	`, runID); err != nil {
		t.Fatalf("drift counters: %v", err)
	}

	pollUntil(t, 5*time.Second, 100*time.Millisecond, "run to time out", func() bool {
		stat := getJSON(t, env, tok, statusURL(identity(nil)))
		if stat.StatusCode != http.StatusOK {
			return false
		}
		return decodeJSON(t, stat)["status"] == "timed_out"
	})

	stat := expectStatus(t, getJSON(t, env, tok, statusURL(identity(nil))), http.StatusOK)
	c := counts(t, stat)
	if c["completed_pass"] != 0 || c["leased"] != 0 || c["pending"] != 0 || c["abandoned"] != 3 {
		t.Fatalf("counts = %s, want abandoned=3 only (recomputed from units)", fmtCounts(c))
	}
}

// TestCheckoutRacingRunTimeoutRollsBack holds a run timeout's row lock open
// while a checkout runs. Once the timeout commits, the checkout must roll back
// (409 RUN_NOT_IN_PROGRESS) instead of applying its counter deltas to the
// terminal run.
func TestCheckoutRacingRunTimeoutRollsBack(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())

	units := []string{"tests/t-0.spec.ts", "tests/t-1.spec.ts"}
	expectStatus(t, postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody(units, nil)), http.StatusCreated)
	runID := runUUID(t, env, identity(nil))

	ctx := context.Background()
	tx, err := env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Only the run row: a retest checkout's completed_fail units aren't among
	// those a timeout locks, so it reaches this UPDATE concurrently.
	if _, err := tx.Exec(ctx, `
		UPDATE orchestration_runs
		   SET status = 'timed_out', terminal_at = now(),
		       pending_count = 0, abandoned_count = total_units
		 WHERE id = $1
	`, runID); err != nil {
		t.Fatalf("time out run in tx: %v", err)
	}

	status := make(chan int, 1)
	go func() {
		resp := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
			checkoutBody("shard-race", "job-race", 1))
		status <- resp.StatusCode
		_ = resp.Body.Close()
	}()
	pollUntil(t, 5*time.Second, 50*time.Millisecond, "checkout to wait on the run's lock", func() bool {
		var waiting int
		_ = env.Pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()
		`).Scan(&waiting)
		return waiting > 0
	})
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit timeout: %v", err)
	}

	if got := <-status; got != http.StatusConflict {
		t.Fatalf("checkout: status = %d, want 409", got)
	}
	stat := expectStatus(t, getJSON(t, env, tok, statusURL(identity(nil))), http.StatusOK)
	c := counts(t, stat)
	if c["leased"] != 0 || c["pending"] != 0 || c["abandoned"] != 2 {
		t.Fatalf("counts = %s, want abandoned=2 only", fmtCounts(c))
	}
}
