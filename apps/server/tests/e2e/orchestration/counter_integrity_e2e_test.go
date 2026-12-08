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
		beginRunBody(units, map[string]any{"lease_timeout_ms": 300})), http.StatusCreated)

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
	time.Sleep(500 * time.Millisecond) // every A lease is now overdue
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
