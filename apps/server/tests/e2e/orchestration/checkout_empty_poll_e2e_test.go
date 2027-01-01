//go:build e2e
// +build e2e

package orchestratione2e

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// TestCheckoutEmptyPollDoesNotWriteLeases is a regression test: an empty
// checkout (nothing pending) must not touch the leases table at all. Before
// the fix, AtomicCheckout unconditionally inserted a lease row and then
// deleted it again the moment dispatch found nothing — real write
// amplification (4 indexes touched twice) on every single empty poll, which
// happens on a fixed interval for a run's entire lifetime regardless of
// upload activity.
//
// Asserting on leases row *count* alone can't catch this: the buggy path's
// insert and delete happen in the same transaction, so the net row count is
// unchanged either way. Postgres's pg_stat_user_tables counters can't be
// used either: a backend that flushed stats less than 1s earlier defers its
// next flush by up to 10s (PGSTAT_IDLE_INTERVAL), so they are not readable
// in time. Instead a row trigger bumps one sequence per insert and one per
// delete. It runs inside the writing transaction, so the counts are exact
// once the HTTP call returns, and nextval is non-transactional, so a write
// that is later rolled back is still counted.
func TestCheckoutEmptyPollDoesNotWriteLeases(t *testing.T) {
	env, tok := startEnv(t)
	installLeasesWriteProbe(t, env)

	beginResp := postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody([]string{
			"tests/a.spec.ts",
			"tests/b.spec.ts",
		}, nil))
	expectStatus(t, beginResp, http.StatusCreated)

	// Worker A takes both units — pending drops to 0, run stays in_progress
	// (nothing has completed yet).
	checkA := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-A", 2))
	bodyA := expectStatus(t, checkA, http.StatusOK)
	if bodyA["queue_empty"].(bool) {
		t.Fatalf("worker A got queue_empty=true; expected both units")
	}
	if got := len(bodyA["units"].([]any)); got != 2 {
		t.Fatalf("worker A got %d units, want 2", got)
	}

	// Positive control: worker A's lease insert must register, or the probe
	// is not observing the leases table at all.
	insBefore, delBefore := leasesWriteCounters(t, env)
	if insBefore != 1 || delBefore != 0 {
		t.Fatalf("after worker A checkout: leases inserts=%d deletes=%d, want 1/0", insBefore, delBefore)
	}

	// Worker B polls an empty queue: everything is leased to A, nothing
	// pending, retest is off by default so there's no fallback path either.
	checkB := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-B", "job-B", 1))
	bodyB := expectStatus(t, checkB, http.StatusOK)
	if !bodyB["queue_empty"].(bool) {
		t.Fatalf("worker B got queue_empty=false; expected empty queue")
	}

	if ins, del := leasesWriteCounters(t, env); ins != insBefore || del != delBefore {
		t.Fatalf("empty poll wrote to leases: inserts %d->%d, deletes %d->%d (want both unchanged)",
			insBefore, ins, delBefore, del)
	}
}

// TestCheckoutEmptyPollStillDetectsActiveLease is a regression test for the
// empty fast path added alongside TestCheckoutEmptyPollDoesNotWriteLeases:
// that fast path skips insertLeaseTx, where an active lease used to be
// detected. A worker that leases the run's last unit (pending drops to 0) and
// calls checkout again without completing must get its lease back
// (resumed=true), not a silent queue_empty.
func TestCheckoutEmptyPollStillDetectsActiveLease(t *testing.T) {
	env, tok := startEnv(t)

	beginResp := postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody([]string{"tests/only.spec.ts"}, nil))
	expectStatus(t, beginResp, http.StatusCreated)

	// Worker A takes the only unit — pending drops to 0, run stays
	// in_progress, worker A's lease stays unreleased (no /complete call).
	first := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-active-empty-A", 1))
	firstBody := expectStatus(t, first, http.StatusOK)
	if len(firstBody["units"].([]any)) != 1 {
		t.Fatalf("first checkout: expected 1 unit")
	}

	// Same worker checks out again while still holding that lease, on a
	// queue that is now empty — must hit the active-lease path, not the
	// empty fast path.
	second := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-active-empty-A", 1))
	secondBody := expectStatus(t, second, http.StatusOK)
	if empty, _ := secondBody["queue_empty"].(bool); empty {
		t.Fatalf("second checkout: queue_empty = true, want the resumed lease; body=%v", secondBody)
	}
	if resumed, _ := secondBody["resumed"].(bool); !resumed {
		t.Fatalf("second checkout: resumed = %v, want true", secondBody["resumed"])
	}
	firstUnit := firstBody["units"].([]any)[0].(map[string]any)
	secondUnits := secondBody["units"].([]any)
	if len(secondUnits) != 1 || unitIDOf(t, secondUnits[0].(map[string]any)) != unitIDOf(t, firstUnit) {
		t.Fatalf("second checkout: units = %v, want %s", secondUnits, unitIDOf(t, firstUnit))
	}
}

// TestCheckoutFastPathAccountsForReclaimedUnits is a regression test for the
// `run.Counts.Pending + reclaimed` arithmetic in the empty-queue fast path.
// The other tests in this file only exercise reclaimed == 0 (nothing expires
// during the call). TestLeaseTimeoutReclaim exercises reclaimed > 0, but
// begins with two units, so run.Counts.Pending is already 1 by itself
// before any reclaim — that test would still pass even if the "+ reclaimed"
// term were silently dropped from the fast path.
//
// This test begins with exactly ONE unit, so after worker A leases it,
// run.Counts.Pending reads 0 on its own — the reclaimed addend is the only
// thing that can make the queue read non-empty. Worker A's lease then
// expires; worker B's checkout must reclaim and dispatch that unit. A
// regression that reverted the gate to checking run.Counts.Pending alone
// would instead return queue_empty: true here.
//
// Runs with the background reaper disabled: it ticks every 500ms in tests
// and would otherwise independently reclaim worker A's lease on its own,
// racing ahead of (and masking a regression in) the inline lazy-expiration
// path inside AtomicCheckout that this test targets.
func TestCheckoutFastPathAccountsForReclaimedUnits(t *testing.T) {
	env, tok := startEnv(t, testenv.WithReaperDisabled())

	beginResp := postJSON(t, env, tok, "/api/v1/orchestration/begin",
		beginRunBody([]string{"tests/reclaim-only.spec.ts"}, map[string]any{
			"lease_timeout_ms": 300, // 300ms
		}))
	expectStatus(t, beginResp, http.StatusCreated)

	// Worker A takes the only unit — pending drops to 0 even before any
	// reclaim is in play.
	checkA := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-A", "job-reclaim-A", 1))
	bodyA := expectStatus(t, checkA, http.StatusOK)
	if len(bodyA["units"].([]any)) != 1 {
		t.Fatalf("worker A: expected 1 unit")
	}

	// Wait past the deadline so worker B's checkout lazily reclaims it. The
	// reaper is disabled, so nothing else can do this reclaim first.
	time.Sleep(500 * time.Millisecond)

	checkB := postJSON(t, env, tok, "/api/v1/orchestration/checkout",
		checkoutBody("playwright-shard-B", "job-reclaim-B", 1))
	bodyB := expectStatus(t, checkB, http.StatusOK)
	if bodyB["queue_empty"].(bool) {
		t.Fatalf("worker B got queue_empty=true; the fast path should have " +
			"accounted for the unit reclaimed from worker A's expired lease")
	}
	if got := len(bodyB["units"].([]any)); got != 1 {
		t.Fatalf("worker B got %d units, want 1 (the reclaimed unit)", got)
	}
}

// installLeasesWriteProbe adds the per-row insert/delete counters read by
// leasesWriteCounters.
func installLeasesWriteProbe(t *testing.T, env *testenv.Env) {
	t.Helper()
	_, err := env.Pool.Exec(context.Background(), `
		CREATE SEQUENCE leases_ins_probe;
		CREATE SEQUENCE leases_del_probe;
		CREATE FUNCTION leases_write_probe() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF TG_OP = 'INSERT' THEN
				PERFORM nextval('leases_ins_probe');
			ELSE
				PERFORM nextval('leases_del_probe');
			END IF;
			RETURN NULL;
		END $$;
		CREATE TRIGGER leases_write_probe AFTER INSERT OR DELETE ON leases
			FOR EACH ROW EXECUTE FUNCTION leases_write_probe();
	`)
	if err != nil {
		t.Fatalf("install leases write probe: %v", err)
	}
}

func leasesWriteCounters(t *testing.T, env *testenv.Env) (inserts, deletes int64) {
	t.Helper()
	err := env.Pool.QueryRow(context.Background(), `
		SELECT (SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM leases_ins_probe),
		       (SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM leases_del_probe)
	`).Scan(&inserts, &deletes)
	if err != nil {
		t.Fatalf("read leases write counters: %v", err)
	}
	return inserts, deletes
}
