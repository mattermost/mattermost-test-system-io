//go:build e2e
// +build e2e

package reportse2e

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// The status filter reads stored counts, so a TSIO_STATUS_RULE switch must refresh the
// summaries written under the other rule, without dropping those whose run was pruned.
func TestStatusRuleSwitch_RefreshesStoredCountsForStatusFilter(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	const repo = "rule-owner/rule-repo"
	at := time.Now().UTC().Add(-time.Hour)

	seed := func(runID string) (groupID, orchID uuid.UUID) {
		t.Helper()
		g := testenv.GroupSeed{
			Framework: "playwright", Name: "e2e", Status: "completed", Repo: repo, Branch: "main",
			Commit: "rule-sha-" + runID, RunID: runID, Attempt: "1", Stage: "main", CreatedAt: at,
		}
		groupID = testenv.InsertGroup(t, env.Pool, g)
		orchID = testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
			Repo: repo, Commit: g.Commit, RunID: runID, Name: g.Name, Attempt: "1", Status: "completed", StartedAt: at,
		})
		if _, err := env.Pool.Exec(ctx, `
			WITH unit AS (
				INSERT INTO dispatch_units (run_id, dispatch_seq, spec_path, state, lease_count, outcome_set_at)
				VALUES ($1, 0, 'a.spec.ts', 'completed_pass', 1, $2) RETURNING id
			), lease AS (
				INSERT INTO leases (run_id, gh_job_name, gh_job_id, unit_ids, deadline, released_at, release_reason, auth_oidc_subject)
				SELECT $1, 'job', '1', ARRAY[id], $2, $2, 'completed', 'test-oidc' FROM unit RETURNING id
			)
			INSERT INTO attempts (lease_id, dispatch_unit_id, run_id, spec_path, status, test_cases, reported_at)
			SELECT lease.id, unit.id, $1, 'a.spec.ts', 'passed', '[{"full_title":"a > b","status":"flaky"}]'::jsonb, $2
			  FROM lease, unit`, orchID, at); err != nil {
			t.Fatalf("insert attempt: %v", err)
		}
		if err := reports.RefreshGroupSummaryWithRule(ctx, env.Pool, groupID, teststatus.RuleLegacy); err != nil {
			t.Fatalf("refresh under legacy: %v", err)
		}
		return groupID, orchID
	}
	live, _ := seed("rule-live")
	pruned, prunedOrch := seed("rule-pruned")
	if _, err := env.Pool.Exec(ctx, "DELETE FROM orchestration_runs WHERE id = $1", prunedOrch); err != nil {
		t.Fatalf("prune orchestration run: %v", err)
	}

	for _, want := range []int{1, 0} {
		n, err := reports.RefreshStaleGroupSummariesCountWithRule(ctx, env.Pool, nil, 10, teststatus.RuleShared)
		if err != nil || n != want {
			t.Fatalf("refreshed %d summaries (err %v), want %d", n, err, want)
		}
	}

	page, err := reports.LoadHomePageDataWithRuleFiltered(ctx, env.Pool, 50, 0, repo, "",
		reports.RunFilterParams{Status: "flaky"}, teststatus.RuleShared)
	if err != nil {
		t.Fatalf("load flaky runs: %v", err)
	}
	if page.Total != 1 || len(page.Static) != 1 || page.Static[0].GroupID != live.String() || page.Static[0].Flaky != 1 {
		t.Fatalf("flaky runs = %+v, want only %s with 1 flaky test", page.Static, live)
	}
	var kept bool
	if err := env.Pool.QueryRow(ctx, "SELECT orchestration_json IS NOT NULL FROM report_groups WHERE id = $1", pruned).Scan(&kept); err != nil || !kept {
		t.Fatalf("pruned run summary kept = %v, err %v; want it untouched", kept, err)
	}
}
