//go:build e2e
// +build e2e

package kpie2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// A later Firefox-only failure on the same commit, lane and platform must not become
// the Chromium row's last run.
func TestKPI_FlakyLastRunURLMatchesProject(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:flaky-project", "Flaky > project")

	type attempt struct{ project, status string }
	seed := func(sha, runID string, at time.Time, attempts []attempt) uuid.UUID {
		t.Helper()
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo,
			Branch: "main", Commit: sha, RunID: runID, Attempt: "1", Stage: "main", CreatedAt: at,
		})
		sid := testenv.InsertReportSuite(t, env.Pool, gid, "shard-1", "linux", "S")
		for i, a := range attempts {
			testenv.InsertCase(t, env.Pool, sid, testID, "t", a.status, i, a.project, i)
		}
		mustRefresh(t, t.Context(), env.Pool, gid)
		return gid
	}
	flaky := []attempt{{"chromium", "failed"}, {"chromium", "passed"}}
	seed("flaky-project-old", "fp-0", day.AddDate(0, 0, -3), flaky) // the flaky list needs two flaky commits
	chromiumRun := seed("flaky-project-sha", "fp-1", day.Add(time.Hour), flaky)
	seed("flaky-project-sha", "fp-2", day.Add(2*time.Hour), []attempt{{"chromium", "passed"}, {"firefox", "failed"}})

	items := queryFlakyIndex(t, &kpi.Store{Pool: env.Pool}, "window=14d").Page.Items
	if len(items) != 1 || items[0].Project == nil || *items[0].Project != "chromium" {
		t.Fatalf("flaky rows = %+v, want one chromium row", items)
	}
	if !strings.HasSuffix(items[0].LastRunURL, "gid="+chromiumRun.String()) {
		t.Fatalf("LastRunURL = %q, want the chromium run %s", items[0].LastRunURL, chromiumRun)
	}
}

// Platforms of one commit must not use up the run-history limit.
func TestKPI_TestDetailHistoryLimitCountsRunsNotPlatforms(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	now := time.Now().UTC()
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:history-limit", "History > limit")
	for i := range 30 {
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo,
			Branch: "main", Commit: fmt.Sprintf("%040x", i+1), RunID: fmt.Sprintf("hl-%d", i), Attempt: "1",
			Stage: "main", CreatedAt: now.Add(-time.Duration(i+1) * time.Hour),
		})
		for _, platform := range []string{"linux", "macos", "windows"} {
			sid := testenv.InsertReportSuite(t, env.Pool, gid, "shard-"+platform, platform, "S")
			testenv.InsertCase(t, env.Pool, sid, testID, "t", "passed", 0, "chromium", 0)
		}
		mustRefresh(t, t.Context(), env.Pool, gid)
	}
	if got := len(queryTestDetail(t, &kpi.Store{Pool: env.Pool}, testID, "window=30d").RunHistory); got != 30 {
		t.Fatalf("run_history = %d runs, want 30", got)
	}
}

// An orchestrated repository without a finished run has no duration yet, but it is orchestrated.
func TestKPI_RunTimeInProgressRepoIsNotUnorchestrated(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	pr := 7
	seed := func(repo, status string) testenv.GroupSeed {
		return testenv.GroupSeed{
			Framework: secPWFramework, Name: "e2e-pr", Status: status, Repo: repo, Branch: "feature",
			Commit: "run-time-sha", RunID: "rt-1", Attempt: "1", Stage: "pr", PRNum: &pr,
			CreatedAt: time.Now().UTC().Add(-time.Hour),
		}
	}
	mustRefresh(t, t.Context(), env.Pool, testenv.InsertGroupRun(t, env.Pool, seed(secMMRepo, "in_progress"), 0, false))
	mustRefresh(t, t.Context(), env.Pool, testenv.InsertGroup(t, env.Pool, seed(secMobRepo, "completed")))

	got := queryMetricDetail(t, &kpi.Store{Pool: env.Pool}, "run-time", "window=30d").Lanes.Data.UnorchestratedRepos
	if want := kpi.RepoDisplayName(secMobRepo); len(got) != 1 || got[0] != want {
		t.Fatalf("unorchestrated_repos = %v, want [%s]", got, want)
	}
}
