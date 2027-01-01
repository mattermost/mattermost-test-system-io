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

func TestKPI_FlakyStateCountsFullPriorWindow(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	store := &kpi.Store{Pool: env.Pool}
	now := time.Now().UTC()
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	const otherLane = "playwright-other"
	tests := []struct {
		name      string
		query     string
		priorLane string
		priorDays []int
		want      string
	}{
		{"90d two prior flaky commits", "window=90d", secPWFullLane, []int{-100, -120}, kpi.FlakyStateOngoing},
		{"6m two prior flaky commits", "window=6m", secPWFullLane, []int{-200, -220}, kpi.FlakyStateOngoing},
		{"90d one prior flaky commit", "window=90d", secPWFullLane, []int{-100}, kpi.FlakyStateNew},
		{"90d no prior flaky commits", "window=90d", secPWFullLane, nil, kpi.FlakyStateNew},
		{"90d prior flaky commits before the prior window", "window=90d", secPWFullLane, []int{-200, -220}, kpi.FlakyStateNew},
		{"90d prior flaky commits in a filtered out lane", "window=90d&lane=" + secPWFullLane, otherLane, []int{-100, -120}, kpi.FlakyStateNew},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tid := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, fmt.Sprintf("h:prior-window-%d", i), tc.name)
			seed := func(day int, lane string) {
				t.Helper()
				sha := fmt.Sprintf("prior-window-%d-%d", i, -day)
				gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
					Framework: secPWFramework, Name: lane, Status: "completed",
					Repo: secMMRepo, Branch: "main", Commit: sha, RunID: sha, Attempt: "1",
					Stage: "main", CreatedAt: noon.AddDate(0, 0, day),
				})
				s := testenv.InsertReportSuite(t, env.Pool, gid, "shard-1", "", "Prior")
				testenv.InsertCase(t, env.Pool, s, tid, "prior", "failed", 0, "", 0)
				testenv.InsertCase(t, env.Pool, s, tid, "prior", "passed", 1, "", 1)
				mustRefresh(t, t.Context(), env.Pool, gid)
			}
			for _, day := range tc.priorDays {
				seed(day, tc.priorLane)
			}
			for _, day := range []int{-5, -3} {
				seed(day, secPWFullLane)
			}

			for _, row := range queryFlakyIndex(t, store, tc.query).Page.Items {
				if row.TestID != tid.String() {
					continue
				}
				if row.State != tc.want || row.FlakyCommitCount != 2 {
					t.Fatalf("state = %q with %d flaky commits, want %q with 2", row.State, row.FlakyCommitCount, tc.want)
				}
				return
			}
			t.Fatalf("test %s missing from flaky index %s", tid, tc.query)
		})
	}
}

func TestKPI_TestDetailCountsAffectedRunsAcrossWindow(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	store := &kpi.Store{Pool: env.Pool}
	now := time.Now().UTC().Truncate(time.Second)
	tid := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:window-affected", "Detail > window affected")
	otherTID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:window-other", "Detail > other test")
	sigCommon := testenv.InsertSignature(t, env.Pool, strings.Repeat("a", 64), 2, nil)
	sigOldest := testenv.InsertSignature(t, env.Pool, strings.Repeat("b", 64), 2, nil)

	const failedGroups = 65
	seed := func(n int, sha string, age time.Duration, sig uuid.UUID, platforms []string, statuses ...string) {
		t.Helper()
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: sha, RunID: fmt.Sprintf("window-affected-%d", n), Attempt: "1",
			Stage: "main", CreatedAt: now.Add(-age),
		})
		for _, plat := range platforms {
			s := testenv.InsertReportSuite(t, env.Pool, gid, "shard-"+plat, plat, "Detail")
			for i, status := range statuses {
				if status == "failed" {
					testenv.InsertCaseWithSig(t, env.Pool, s, tid, sig, "window affected", status, i, i)
				} else {
					testenv.InsertCase(t, env.Pool, s, tid, "window affected", status, i, "", i)
				}
			}
			testenv.InsertCaseWithSig(t, env.Pool, s, otherTID, sigOldest, "other test", "failed", 0, len(statuses))
		}
		mustRefresh(t, t.Context(), env.Pool, gid)
	}
	sha := func(n int) string { return fmt.Sprintf("window-affected-sha-%d", n) }
	linux := []string{"linux"}
	for i := range failedGroups {
		sig, platforms := sigCommon, linux
		if i == 0 {
			platforms = []string{"linux", "macos"}
		}
		if i == failedGroups-1 {
			sig = sigOldest
		}
		seed(i, sha(i), time.Duration(24+2*i)*time.Hour, sig, platforms, "failed")
	}
	seed(100, sha(100), 23*time.Hour, sigCommon, linux, "passed")
	seed(101, sha(101), 22*time.Hour, sigCommon, linux, "failed", "passed")
	seed(102, sha(1), 60*24*time.Hour, sigOldest, linux, "failed")

	tests := []struct {
		name         string
		query        string
		wantAffected int
		wantTotal    int
		wantRecent   int
		wantSigs     map[string]int
	}{
		{"all platforms", "window=30d", failedGroups + 2, failedGroups + 3, 30, map[string]int{sigCommon.String(): failedGroups + 1, sigOldest.String(): 1}},
		{"one platform", "window=30d&platform=macos", 1, 1, 1, map[string]int{sigCommon.String(): 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			td := queryTestDetail(t, store, tid, tc.query)
			if td.Summary.RunsAffected != tc.wantAffected || td.Summary.TotalRuns != tc.wantTotal {
				t.Errorf("runs affected/total = %d/%d, want %d/%d", td.Summary.RunsAffected, td.Summary.TotalRuns, tc.wantAffected, tc.wantTotal)
			}
			if len(td.RecentRuns) != tc.wantRecent || len(td.RunHistory) != tc.wantRecent {
				t.Errorf("recent runs/history = %d/%d, want %d each", len(td.RecentRuns), len(td.RunHistory), tc.wantRecent)
			}
			got := map[string]int{}
			for _, g := range td.HowItFails {
				got[g.SignatureID] = g.OccurrenceCount
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.wantSigs) {
				t.Errorf("signature counts = %v, want %v", got, tc.wantSigs)
			}
		})
	}
}

func TestKPI_TestDetailCountsAffectedRunsInTotalRunsUnit(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	store := &kpi.Store{Pool: env.Pool}
	createdAt := time.Now().UTC().Add(-24 * time.Hour)

	tests := []struct {
		name         string
		groups       int
		platforms    []string
		projects     []string
		statuses     []string
		query        string
		wantAffected int
		wantTotal    int
	}{
		{"failed on two platforms", 10, []string{"linux", "macos"}, []string{"chrome"}, []string{"failed"}, "window=30d", 20, 20},
		{"failed on two platforms, one selected", 10, []string{"linux", "macos"}, []string{"chrome"}, []string{"failed"}, "window=30d&platform=macos", 10, 10},
		{"flaky in two projects", 1, []string{"linux"}, []string{"chrome", "firefox"}, []string{"failed", "passed"}, "window=30d", 2, 2},
		{"passed on two platforms", 1, []string{"linux", "macos"}, []string{"chrome"}, []string{"passed"}, "window=30d", 0, 2},
		{"skipped", 1, []string{"linux"}, []string{"chrome"}, []string{"skipped"}, "window=30d", 0, 0},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tid := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, fmt.Sprintf("h:affected-unit-%d", i), tc.name)
			for g := range tc.groups {
				id := fmt.Sprintf("affected-unit-%d-%d", i, g)
				gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
					Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
					Repo: secMMRepo, Branch: "main", Commit: id, RunID: id, Attempt: "1",
					Stage: "main", CreatedAt: createdAt,
				})
				for _, plat := range tc.platforms {
					s := testenv.InsertReportSuite(t, env.Pool, gid, "shard-"+plat, plat, "Detail")
					for p, project := range tc.projects {
						for retry, status := range tc.statuses {
							testenv.InsertCase(t, env.Pool, s, tid, "affected unit", status, retry, project, p*len(tc.statuses)+retry)
						}
					}
				}
				mustRefresh(t, t.Context(), env.Pool, gid)
			}

			td := queryTestDetail(t, store, tid, tc.query)
			if td.Summary.RunsAffected != tc.wantAffected || td.Summary.TotalRuns != tc.wantTotal {
				t.Errorf("runs affected/total = %d/%d, want %d/%d", td.Summary.RunsAffected, td.Summary.TotalRuns, tc.wantAffected, tc.wantTotal)
			}
		})
	}
}
