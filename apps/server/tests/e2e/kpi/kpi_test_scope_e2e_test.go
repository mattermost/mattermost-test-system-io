//go:build e2e
// +build e2e

package kpie2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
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

// Passing reruns of the commit that flaked count toward Fixed: the last failure is the boundary.
func TestKPI_FixedCountsPassesOnTheFlakyCommit(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	today := time.Now().UTC().Truncate(24 * time.Hour)
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:fixed-same-commit", "Fixed > same commit")
	seed := func(runID string, at time.Time, statuses ...string) {
		t.Helper()
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo,
			Branch: "main", Commit: "fixed-same-sha", RunID: runID, Attempt: "1", Stage: "main", CreatedAt: at,
		})
		sid := testenv.InsertReportSuite(t, env.Pool, gid, "shard-1", "linux", "S")
		for i, st := range statuses {
			testenv.InsertCase(t, env.Pool, sid, testID, "t", st, i, "chromium", i)
		}
		mustRefresh(t, t.Context(), env.Pool, gid)
	}
	flakyAt := today.AddDate(0, 0, -20).Add(time.Hour)
	seed("fsc-flaky", flakyAt, "failed", "passed")
	for i := range 6 {
		seed(fmt.Sprintf("fsc-%d", i), today.AddDate(0, 0, -1-i).Add(time.Hour), "passed")
	}

	store := &kpi.Store{Pool: env.Pool}
	items := queryFlakyIndex(t, store, "window=14d&state=fixed").Page.Items
	if len(items) != 1 || items[0].RunsAfterLastFlaky != 6 || !items[0].LastFlakyAt.Before(flakyAt.AddDate(0, 0, 1)) {
		t.Fatalf("fixed rows = %+v, want one with 6 runs after the failure on %s", items, flakyAt)
	}
	if got := queryTestState(t, store, testID, "window=14d").State; got != kpi.TestStateFixed {
		t.Fatalf("test state = %q, want %q", got, kpi.TestStateFixed)
	}
	if got := queryTestDetail(t, store, testID, "window=30d").Summary.LastFlakyAt; got == nil || !got.Before(flakyAt.AddDate(0, 0, 1)) {
		t.Fatalf("last_flaky_at = %v, want the failure on %s", got, flakyAt)
	}
}

// A commit that fails one day and passes two days later must not report its first flake after its last.
func TestKPI_FirstFlakyIsNotAfterLastFlaky(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	today := time.Now().UTC().Truncate(24 * time.Hour)
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:flaky-order", "Flaky > order")
	for i, status := range []string{"failed", "passed"} {
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo, Branch: "main",
			Commit: "flaky-order-sha", RunID: fmt.Sprintf("fo-%d", i), Attempt: "1", Stage: "main",
			CreatedAt: today.AddDate(0, 0, -5+2*i).Add(time.Hour),
		})
		sid := testenv.InsertReportSuite(t, env.Pool, gid, "shard-1", "linux", "S")
		testenv.InsertCase(t, env.Pool, sid, testID, "t", status, 0, "chromium", 0)
		mustRefresh(t, t.Context(), env.Pool, gid)
	}
	sum := queryTestDetail(t, &kpi.Store{Pool: env.Pool}, testID, "window=30d").Summary
	if sum.FirstFlakyAt == nil || sum.LastFlakyAt == nil || sum.FirstFlakyAt.After(*sum.LastFlakyAt) {
		t.Fatalf("first_flaky_at = %v, last_flaky_at = %v, want first <= last", sum.FirstFlakyAt, sum.LastFlakyAt)
	}
}

// Signatures that only share a message link to separate failure pages, so they stay separate rows.
func TestKPI_TopReasonsKeepUnmergedSignaturesApart(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:reasons-apart", "Reasons > apart")
	want := map[string]bool{}
	for i, fp := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		var sig uuid.UUID
		if err := env.Pool.QueryRow(t.Context(), `
			INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at)
			VALUES ($1, $2, 'TimeoutError', 'same message', $3, 'same message', now() - interval '2 days')
			RETURNING id`, fp, errorsig.AlgoVersion, fmt.Sprintf("spec-%d.ts:1", i)).Scan(&sig); err != nil {
			t.Fatalf("insert signature: %v", err)
		}
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo, Branch: "main",
			Commit: fmt.Sprintf("reasons-apart-%d", i), RunID: fmt.Sprintf("ra-%d", i), Attempt: "1", Stage: "main",
			CreatedAt: time.Now().UTC().Add(-time.Duration(i+1) * time.Hour),
		})
		sid := testenv.InsertReportSuite(t, env.Pool, gid, "shard-1", "linux", "S")
		testenv.InsertCaseWithSig(t, env.Pool, sid, testID, sig, "t", "failed", 0, 0)
		mustRefresh(t, t.Context(), env.Pool, gid)
		want["/kpi/failures/"+sig.String()] = true
	}

	reasons := queryMetricDetail(t, &kpi.Store{Pool: env.Pool}, "main-pass", "window=30d").TopReasons.Data
	if reasons == nil || len(*reasons) != 2 {
		t.Fatalf("top_reasons = %+v, want one row per signature", reasons)
	}
	for _, r := range *reasons {
		if r.GroupCount != 1 || !want[r.Href] {
			t.Fatalf("reason = %+v, want 1 run and its own link", r)
		}
		delete(want, r.Href)
	}
}

// A verdict on the canonical signature labels a failure seen only under a merged signature.
func TestKPI_VerdictLabelCoversMergedSignatureFamily(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:verdict-family", "Verdict > family")
	canon := testenv.InsertSignature(t, env.Pool, strings.Repeat("c", 64), errorsig.AlgoVersion, nil)
	merged := testenv.InsertSignature(t, env.Pool, strings.Repeat("d", 64), errorsig.AlgoVersion, &canon)
	gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo, Branch: "main",
		Commit: "verdict-family-sha", RunID: "vf-1", Attempt: "1", Stage: "main", CreatedAt: time.Now().UTC().Add(-time.Hour),
	})
	sid := testenv.InsertReportSuite(t, env.Pool, gid, "shard-1", "linux", "S")
	testenv.InsertCaseWithSig(t, env.Pool, sid, testID, merged, "t", "failed", 0, 0)
	mustRefresh(t, t.Context(), env.Pool, gid)
	if _, err := env.Pool.Exec(t.Context(), `
		INSERT INTO verdicts (repository, signature_id, label) VALUES ($1, $2, 'infra')`, secMMRepo, canon); err != nil {
		t.Fatalf("insert verdict: %v", err)
	}

	store := &kpi.Store{Pool: env.Pool}
	fails := queryTestDetail(t, store, testID, "window=30d").HowItFails
	if len(fails) != 1 || fails[0].OccurrenceCount != 1 || fails[0].LatestVerdictLabel == nil || *fails[0].LatestVerdictLabel != "infra" {
		t.Fatalf("how_it_fails = %+v, want one occurrence labelled infra", fails)
	}
	rows := queryFailuresIndex(t, store, "window=30d").Page.Items
	if len(rows) != 1 || rows[0].LatestVerdictLabel == nil || *rows[0].LatestVerdictLabel != "infra" {
		t.Fatalf("failures index = %+v, want one row labelled infra", rows)
	}
}

// Filter options that failed to load must not stay cached after the database recovers.
func TestKPI_FailedFilterOptionsAreNotCached(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-main", Status: "completed", Repo: secMMRepo, Branch: "main",
		Commit: "options-sha", RunID: "opt-1", Attempt: "1", Stage: "main", CreatedAt: time.Now().UTC().Add(-time.Hour),
	})
	mustRefresh(t, t.Context(), env.Pool, gid)
	exec := func(sql string) {
		t.Helper()
		if _, err := env.Pool.Exec(context.WithoutCancel(t.Context()), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	store := &kpi.Store{Pool: env.Pool, CacheTTL: time.Hour}
	pages := map[string]func() kpi.FilterOptions{
		"overview":  func() kpi.FilterOptions { return queryOverview(t, store, "window=30d").FilterOptions },
		"flaky":     func() kpi.FilterOptions { return queryFlakyIndex(t, store, "window=30d").FilterOptions },
		"failures":  func() kpi.FilterOptions { return queryFailuresIndex(t, store, "window=30d").FilterOptions },
		"false-red": func() kpi.FilterOptions { return queryFalseRed(t, store, "window=30d").FilterOptions },
		"triage":    func() kpi.FilterOptions { return queryTriageIndex(t, store, "window=30d").FilterOptions },
		"main-pass": func() kpi.FilterOptions { return queryMetricDetail(t, store, "main-pass", "window=30d").FilterOptions },
	}
	exec(`ALTER TABLE apps RENAME TO apps_gone`)
	for name, load := range pages {
		if got := load(); len(got.Repos) != 0 {
			t.Errorf("%s: repos = %v while the options query fails, want none", name, got.Repos)
		}
	}
	exec(`ALTER TABLE apps_gone RENAME TO apps`)
	for name, load := range pages {
		if got := load(); len(got.Repos) != 1 {
			t.Errorf("%s: repos = %v after recovery, want the seeded repository", name, got.Repos)
		}
	}
}
