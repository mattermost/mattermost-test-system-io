//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestMigration000040_UpDownAndNoConcurrentOrTestCasesIndex(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	upSQL := testenv.ReadMigration(t, "000040_kpi_e2e_lanes.up.sql")
	downSQL := testenv.ReadMigration(t, "000040_kpi_e2e_lanes.down.sql")
	if strings.Contains(strings.ToUpper(upSQL), "CONCURRENTLY") ||
		strings.Contains(strings.ToUpper(downSQL), "CONCURRENTLY") {
		t.Fatal("000040 migration must not contain CREATE/DROP INDEX CONCURRENTLY")
	}

	snapshotTableIndexes := func() []string {
		t.Helper()
		rows, qErr := env.Pool.Query(ctx, `
			SELECT tablename || '|' || indexname || '|' || indexdef
			  FROM pg_indexes
			 WHERE schemaname = 'public'
			   AND tablename IN ('test_cases', 'suites')
			 ORDER BY tablename, indexname
		`)
		if qErr != nil {
			t.Fatalf("query pg_indexes: %v", qErr)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var entry string
			if scanErr := rows.Scan(&entry); scanErr != nil {
				t.Fatalf("scan pg_indexes: %v", scanErr)
			}
			out = append(out, entry)
		}
		if rErr := rows.Err(); rErr != nil {
			t.Fatalf("rows pg_indexes: %v", rErr)
		}
		return out
	}

	// Verify all 21 default E2E lanes are seeded.
	var seededCount int
	if err := env.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM kpi_e2e_lanes WHERE enabled = true`).Scan(&seededCount); err != nil {
		t.Fatalf("count kpi_e2e_lanes: %v", err)
	}
	if seededCount != 21 {
		t.Fatalf("seeded kpi_e2e_lanes count = %d, want 21", seededCount)
	}

	assertObjects := func(wantPresent bool) {
		t.Helper()
		for _, obj := range []string{
			"public.kpi_e2e_lanes",
			"public.kpi_e2e_lanes_repo_lower_idx",
			"public.kpi_group_rollups_rerun_idx",
			"public.kpi_group_rollups_pr_red_idx",
			"public.kpi_group_signature_rollups_sig_date_idx",
		} {
			var reg *string
			if err := env.Pool.QueryRow(ctx, `SELECT to_regclass($1)`, obj).Scan(&reg); err != nil {
				t.Fatalf("to_regclass(%s): %v", obj, err)
			}
			if wantPresent && reg == nil {
				t.Fatalf("expected %s to exist", obj)
			}
			if !wantPresent && reg != nil {
				t.Fatalf("expected %s to be dropped, got %s", obj, *reg)
			}
		}
	}

	assertObjects(true)

	env.MustExec(t, downSQL)
	assertObjects(false)
	indexesBefore := snapshotTableIndexes()

	env.MustExec(t, upSQL)
	assertObjects(true)
	indexesAfter := snapshotTableIndexes()
	if !slices.Equal(indexesBefore, indexesAfter) {
		t.Fatalf("000040 changed test_cases/suites indexes:\nbefore=%v\nafter=%v", indexesBefore, indexesAfter)
	}
}

func insertFailureSig(t *testing.T, ctx context.Context, env *testenv.Env, fingerprint string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, first_seen_at)
		VALUES ($1, 2, 'Error', $2, now())
		RETURNING id
	`, fingerprint, "msg-"+fingerprint).Scan(&id); err != nil {
		t.Fatalf("insert failure_signature %s: %v", fingerprint, err)
	}
	return id
}

// seedRun inserts g with one report (named g.Name), suite "S" and case "t1"
// (with sigID unless uuid.Nil), then refreshes its rollups.
func seedRun(t *testing.T, ctx context.Context, env *testenv.Env, g testenv.GroupSeed, testID, sigID uuid.UUID, status string) {
	t.Helper()
	id := testenv.InsertGroup(t, env.Pool, g)
	s := testenv.InsertReportSuite(t, env.Pool, id, g.Name, "", "S")
	if sigID == uuid.Nil {
		testenv.InsertCase(t, env.Pool, s, testID, "t1", status, 0, "", 0)
	} else {
		testenv.InsertCaseWithSig(t, env.Pool, s, testID, sigID, "t1", status, 0, 0)
	}
	mustRefresh(t, ctx, env.Pool, id)
}

// TestKPI_PRFalseRedRuleMatrix pins the false-red attribution rules on store.QueryFalseRed.
func TestKPI_PRFalseRedRuleMatrix(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"settled attribution and summary fixtures", prFalseRedSettledAttributionAndSummary},
		{"rerun rules", prFalseRedRerunRules},
		{"test_stats_json green rerun and single platform", prFalseRedTestStatsJSONGreenRerunAndSinglePlatform},
	} {
		t.Run(tc.name, tc.run)
	}
}

// Only a later green attempt of the same PR clears a red lane: by run id, or
// chronologically for legacy rows without one. One PR per rule.
func prFalseRedRerunRules(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	fixedNow := time.Now().UTC().Truncate(time.Second)
	store := &kpi.Store{
		Pool: env.Pool,
		Now:  func() time.Time { return fixedNow },
	}
	const repo = "mattermost/mattermost"
	t1 := testenv.InsertTest(t, env.Pool, repo, "playwright", "h:rerun-rules", "PR > rerun rules")
	t48h := fixedNow.Add(-48 * time.Hour)
	t30h := fixedNow.Add(-30 * time.Hour)
	t25h := fixedNow.Add(-25 * time.Hour)

	for _, r := range []struct {
		pr                     int
		commit, runID, attempt string
		at                     time.Time
		status                 string
	}{
		// An older green run (attempt 2) must not mark a later red run (attempt 1) as went_green_on_rerun.
		{401, "sha-401", "run-old-401", "2", t48h, "passed"},
		{401, "sha-401", "run-new-401", "1", t30h, "failed"},
		// Legacy rows without gh_run_id fall back chronologically: an older green is ignored.
		{402, "sha-402", "", "2", t48h, "passed"},
		{402, "sha-402", "", "1", t30h, "failed"},
		// Legacy rows without gh_run_id: a genuinely later green rerun matches.
		{403, "sha-403", "", "1", t30h, "failed"},
		{403, "sha-403", "", "2", t25h, "passed"},
		// A later green workflow run after an earlier red run matches chronologically.
		{404, "sha-404", "run-404-a", "2", t30h, "failed"},
		{404, "sha-404", "run-404-b", "1", t25h, "passed"},
		// A different PR passing on the same commit and lane must not clear PR #405.
		{405, "sha-shared", "run-405", "1", t30h, "failed"},
		{999, "sha-shared", "run-999", "1", t25h, "passed"},
		// A skipped-only rerun must not clear PR #406 or mark it false red.
		{406, "sha-406", "run-406", "1", t30h, "failed"},
		{406, "sha-406", "run-406", "2", t25h, "skipped"},
	} {
		sig := uuid.Nil
		if r.status == "failed" {
			sig = insertFailureSig(t, ctx, env, fmt.Sprintf("fp-rerun-rules-%d", r.pr))
		}
		seedRun(t, ctx, env, testenv.GroupSeed{
			Framework: "playwright", Name: "playwright-full", Status: "completed",
			Repo: repo, Branch: fmt.Sprintf("pr-%d", r.pr), Commit: r.commit, RunID: r.runID, Attempt: r.attempt,
			PRNum: &r.pr, Stage: "pr", CreatedAt: r.at,
		}, t1, sig, r.status)
	}

	res, err := store.QueryFalseRed(ctx, testKPIFilters(nil, fixedNow, true), "", "")
	if err != nil {
		t.Fatalf("QueryFalseRed: %v", err)
	}
	byPR := map[int]kpi.RedPRLaneRow{}
	for _, row := range res.FalseReds.Items {
		byPR[row.GHPRNumber] = row
	}
	for _, want := range []struct {
		pr                  int
		wentGreen, stillRed bool
		reason              string
	}{
		{401, false, true, kpi.ReasonOther},
		{402, false, true, kpi.ReasonOther},
		{403, true, false, kpi.ReasonWentGreenOnRerun},
		{404, true, false, kpi.ReasonWentGreenOnRerun},
		{405, false, true, ""},
		{406, false, true, ""},
	} {
		row, ok := byPR[want.pr]
		if !ok || row.WentGreenOnRerun != want.wentGreen || row.StillRed != want.stillRed || (want.reason != "" && row.Reason != want.reason) {
			t.Fatalf("PR #%d = %+v (present=%v), want went_green_on_rerun=%v still_red=%v reason=%q",
				want.pr, row, ok, want.wentGreen, want.stillRed, want.reason)
		}
	}
	if res.Hero.SettledRedLanes != 6 || res.Hero.SettledFalseRedLanes != 2 {
		t.Fatalf("counts = settled:%d falseRed:%d, want 6/2", res.Hero.SettledRedLanes, res.Hero.SettledFalseRedLanes)
	}
}

func prFalseRedSettledAttributionAndSummary(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	// Disable cypress-full to verify disabled lanes are excluded alongside unconfigured lanes.
	if _, err := env.Pool.Exec(ctx, `
		UPDATE kpi_e2e_lanes SET enabled = false
		 WHERE repository = 'mattermost/mattermost' AND lane = 'cypress-full'
	`); err != nil {
		t.Fatalf("disable cypress-full: %v", err)
	}

	fixedNow := time.Now().UTC().Truncate(time.Second)
	store := &kpi.Store{
		Pool: env.Pool,
		Now:  func() time.Time { return fixedNow },
	}

	// 0. Empty DB / zero-settled-red division guard.
	emptyResp, err := store.QueryFalseRed(ctx, testKPIFilters(nil, fixedNow, true), "", "")
	if err != nil {
		t.Fatalf("empty QueryFalseRed: %v", err)
	}
	if emptyResp.Hero.FalseRedRate != nil || emptyResp.Hero.PriorFalseRedRate != nil {
		t.Fatalf("expected nil rates on empty DB, got cur=%v prior=%v",
			emptyResp.Hero.FalseRedRate, emptyResp.Hero.PriorFalseRedRate)
	}

	// Seed tests & failure signatures.
	mmRepo := "mattermost/mattermost"
	mobRepo := "mattermost/mattermost-mobile"
	deskRepo := "mattermost/desktop"

	t1 := testenv.InsertTest(t, env.Pool, mmRepo, "playwright", "h:pr-t1", "PR > t1")
	tFlaky := testenv.InsertTest(t, env.Pool, mmRepo, "playwright", "h:pr-flaky", "PR > flaky")
	tMob := testenv.InsertTest(t, env.Pool, mobRepo, "detox", "h:mob-t1", "Mob > t1")

	sigMain := insertFailureSig(t, ctx, env, "fp-main-outage")
	sig3PRs := insertFailureSig(t, ctx, env, "fp-3prs-outage")
	sig2PRs := insertFailureSig(t, ctx, env, "fp-2prs-only")
	sigUnique := insertFailureSig(t, ctx, env, "fp-unique")
	sigUnique108 := insertFailureSig(t, ctx, env, "fp-unique-108")
	sigUnique109 := insertFailureSig(t, ctx, env, "fp-unique-109")
	sigUnique201 := insertFailureSig(t, ctx, env, "fp-unique-201")
	sigUnique500 := insertFailureSig(t, ctx, env, "fp-unique-500")
	sigUnique501 := insertFailureSig(t, ctx, env, "fp-unique-501")
	sigOldMain := insertFailureSig(t, ctx, env, "fp-old-main")

	prPtr := func(n int) *int { return &n }

	// Anchor timestamps relative to fixedNow.
	t48h := fixedNow.Add(-48 * time.Hour)
	t47h := fixedNow.Add(-47 * time.Hour)
	t30h := fixedNow.Add(-30 * time.Hour)
	t25h := fixedNow.Add(-25 * time.Hour)
	t24hExact := fixedNow.Add(-24 * time.Hour)
	t23h := fixedNow.Add(-23 * time.Hour)
	tPrior35d := fixedNow.AddDate(0, 0, -35)

	// ---- Prior window (35d ago) ----
	// 2 settled red lanes: 1 went green on rerun (50% prior_false_red_rate).
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-90", Commit: "sha-prior-1", RunID: "run-p1", Attempt: "1",
		PRNum: prPtr(90), Stage: "pr", CreatedAt: tPrior35d,
	}, t1, sigUnique, "failed")

	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-90", Commit: "sha-prior-1", RunID: "run-p1", Attempt: "2",
		PRNum: prPtr(90), Stage: "pr", CreatedAt: tPrior35d.Add(time.Hour),
	}, t1, uuid.Nil, "passed")

	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-91", Commit: "sha-prior-2", RunID: "run-p2", Attempt: "1",
		PRNum: prPtr(91), Stage: "pr", CreatedAt: tPrior35d,
	}, t1, sigUnique, "failed")

	// ---- Main failures for 24h & >24h checks ----
	// sigMain failed on main 45h ago (within 24h of t48h and t30h, wait: 48-45=3h, 45-30=15h -> within 24h of BOTH t48h and t30h!).
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "main", Commit: "sha-main-1", RunID: "run-main-1", Attempt: "1",
		PRNum: nil, Stage: "main", CreatedAt: fixedNow.Add(-45 * time.Hour),
	}, t1, sigMain, "failed")

	// sigOldMain failed on main 100h ago (outside ±24h of t30h).
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "main", Commit: "sha-main-old", RunID: "run-main-old", Attempt: "1",
		PRNum: nil, Stage: "main", CreatedAt: fixedNow.Add(-100 * time.Hour),
	}, t1, sigOldMain, "failed")

	// ---- Excluded lanes (unconfigured + disabled) ----
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "unit-tests", Status: "completed",
		Repo: mmRepo, Branch: "pr-500", Commit: "sha-unconf", RunID: "run-unconf", Attempt: "1",
		PRNum: prPtr(500), Stage: "pr", CreatedAt: t30h,
	}, t1, sigUnique500, "failed")

	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "cypress", Name: "cypress-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-501", Commit: "sha-dis", RunID: "run-dis", Attempt: "1",
		PRNum: prPtr(501), Stage: "pr", CreatedAt: t30h,
	}, t1, sigUnique501, "failed")

	// ---- Current window Settled Red PR E2E Lanes (10 settled total) ----

	// [1] PR #101 (t48h): numeric attempt '2' red, later attempt '10' green, AND sigMain on main -> priority MUST pick went_green_on_rerun!
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "refs/heads/feat/pr-101", Commit: "sha-101", RunID: "run-101", Attempt: "2",
		PRNum: prPtr(101), Stage: "pr", CreatedAt: t48h,
	}, t1, sigMain, "failed")

	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "refs/heads/feat/pr-101", Commit: "sha-101", RunID: "run-101", Attempt: "10",
		PRNum: prPtr(101), Stage: "pr", CreatedAt: t47h,
	}, t1, uuid.Nil, "passed")

	// [2] PR #102 (t48h): orchestrated completed_fail_count > 0 with status='incomplete' (red!), no rerun, sigMain on main -> failing_elsewhere.
	gPR102 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "incomplete",
		Repo: mmRepo, Branch: "pr-102", Commit: "sha-102", RunID: "run-102", Attempt: "1",
		PRNum: prPtr(102), Stage: "pr", CreatedAt: t48h,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: mmRepo, Commit: "sha-102", RunID: "run-102", Name: "playwright-full",
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: t48h,
	})
	r102 := testenv.InsertReport(t, env.Pool, gPR102, "playwright-full", "")
	s102 := testenv.InsertSuite(t, env.Pool, r102, "S")
	testenv.InsertCaseWithSig(t, env.Pool, s102, t1, sigMain, "t1", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPR102)

	// [3] PR #103 (t30h): sig3PRs failed on 3 other PRs (#104, #105, #106) within 24h (with reports.created_at = now()!).
	// Also test new-commit fix exclusion: PR #103 later pushed sha-103-new which went green -> went_green_on_rerun MUST be false, still_red MUST be false!
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-103", Commit: "sha-103-old", RunID: "run-103", Attempt: "1",
		PRNum: prPtr(103), Stage: "pr", CreatedAt: t30h,
	}, t1, sig3PRs, "failed")

	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-103", Commit: "sha-103-new", RunID: "run-103-new", Attempt: "1",
		PRNum: prPtr(103), Stage: "pr", CreatedAt: t25h,
	}, t1, uuid.Nil, "passed")

	// [4], [5], [6] PRs #104, #105, #106 (t30h): also have sig3PRs (reports.created_at defaults to now(), proving group_created_at 24h index works!).
	for _, prNum := range []int{104, 105, 106} {
		seedRun(t, ctx, env, testenv.GroupSeed{
			Framework: "playwright", Name: "playwright-full", Status: "completed",
			Repo: mmRepo, Branch: "pr-x", Commit: "sha-x-" + uuid.NewString()[:6], RunID: "run-x-" + uuid.NewString()[:6], Attempt: "1",
			PRNum: prPtr(prNum), Stage: "pr", CreatedAt: t30h,
		}, t1, sig3PRs, "failed")
	}

	// [7] PR #107 (t30h): orchestrated timed_out with 0 test_cases (0 signatures) -> MUST NOT vacuously match failing_elsewhere -> reason = "other"!
	gPR107 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full-fips", Status: "incomplete",
		Repo: mmRepo, Branch: "pr-107", Commit: "sha-107", RunID: "run-107", Attempt: "1",
		PRNum: prPtr(107), Stage: "pr", CreatedAt: t30h,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: mmRepo, Commit: "sha-107", RunID: "run-107", Name: "playwright-full-fips",
		Attempt: "1", Status: "timed_out", FailCount: 0, StartedAt: t30h,
	})
	mustRefresh(t, ctx, env.Pool, gPR107)

	// [8] PR #108 (t30h): 2 failed signatures (sigMain + sigUnique108) -> NOT all failing elsewhere -> reason = "other", failing_on_main = true.
	gPR108 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-108", Commit: "sha-108", RunID: "run-108", Attempt: "1",
		PRNum: prPtr(108), Stage: "pr", CreatedAt: t30h,
	})
	r108 := testenv.InsertReport(t, env.Pool, gPR108, "playwright-full", "")
	s108 := testenv.InsertSuite(t, env.Pool, r108, "S")
	testenv.InsertCaseWithSig(t, env.Pool, s108, t1, sigMain, "t1", "failed", 0, 0)
	testenv.InsertCaseWithSig(t, env.Pool, s108, tFlaky, sigUnique108, "t2", "failed", 0, 1)
	mustRefresh(t, ctx, env.Pool, gPR108)

	// [9] PR #109 (t30h): sigMain occurred ONLY on a recovered flaky retry attempt (failed retry 0 + passed retry 1),
	// while t1 failed with sigUnique109 -> has_failed_test=false for sigMain -> reason = "other", failing_on_main = false!
	gPR109 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-109", Commit: "sha-109", RunID: "run-109", Attempt: "1",
		PRNum: prPtr(109), Stage: "pr", CreatedAt: t30h,
	})
	r109 := testenv.InsertReport(t, env.Pool, gPR109, "playwright-full", "")
	s109 := testenv.InsertSuite(t, env.Pool, r109, "S")
	testenv.InsertCaseWithSig(t, env.Pool, s109, tFlaky, sigMain, "flaky", "failed", 0, 0)
	testenv.InsertCase(t, env.Pool, s109, tFlaky, "flaky", "passed", 1, "", 1)
	testenv.InsertCaseWithSig(t, env.Pool, s109, t1, sigUnique109, "t1", "failed", 0, 2)
	mustRefresh(t, ctx, env.Pool, gPR109)

	// [10] PR #110 (t25h): upload-only desktop-pr with test_stats_json.failed = 2 -> red!
	// Also seed an upload-only desktop-pr with status='incomplete' and test_stats_json.failed = 0 -> NOT red!
	var gDeskRed uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, test_stats_json, created_at, updated_at, last_upload_at
		) VALUES ('playwright', 'desktop-pr', 'completed', $1, 'pr-110', 'sha-110', 'run-110', '1', 110, 'pr',
		          '{"total":10,"failed":2}'::jsonb, $2, $2, $2)
		RETURNING id
	`, deskRepo, t25h).Scan(&gDeskRed); err != nil {
		t.Fatalf("insert desktop red: %v", err)
	}
	mustRefresh(t, ctx, env.Pool, gDeskRed)

	var gDeskGreenIncomplete uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, test_stats_json, created_at, updated_at, last_upload_at
		) VALUES ('playwright', 'desktop-pr', 'incomplete', $1, 'pr-111', 'sha-111', 'run-111', '1', 111, 'pr',
		          '{"total":10,"failed":0}'::jsonb, $2, $2, $2)
		RETURNING id
	`, deskRepo, t25h).Scan(&gDeskGreenIncomplete); err != nil {
		t.Fatalf("insert desktop incomplete green: %v", err)
	}
	mustRefresh(t, ctx, env.Pool, gDeskGreenIncomplete)

	// [11] PR #112 (t30h): sigOldMain failed on main 100h ago (>24h) -> reason = "other".
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-112", Commit: "sha-112", RunID: "run-112", Attempt: "1",
		PRNum: prPtr(112), Stage: "pr", CreatedAt: t30h,
	}, t1, sigOldMain, "failed")

	// [12] PR #113 (t30h): sig2PRs failed on 2 other PRs (#114, #115) -> 2 < 3 -> reason = "other"!
	for _, prNum := range []int{113, 114, 115} {
		seedRun(t, ctx, env, testenv.GroupSeed{
			Framework: "playwright", Name: "playwright-full", Status: "completed",
			Repo: mmRepo, Branch: "pr-2p", Commit: "sha-2p-" + uuid.NewString()[:6], RunID: "run-2p-" + uuid.NewString()[:6], Attempt: "1",
			PRNum: prPtr(prNum), Stage: "pr", CreatedAt: t30h,
		}, t1, sig2PRs, "failed")
	}

	// ---- Unsettled Red PR E2E Lanes (<= 24h) ----
	// [U1] PR #201 at exact boundary fixedNow - 24h -> MUST be unsettled (settled=false).
	seedRun(t, ctx, env, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-201", Commit: "sha-201", RunID: "run-201", Attempt: "1",
		PRNum: prPtr(201), Stage: "pr", CreatedAt: t24hExact,
	}, t1, sigUnique201, "failed")

	// [U2] PR #202 at fixedNow - 23h -> unsettled multi-platform mobile-detox-pr (ios failed, android passed).
	gMob := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "detox", Name: "mobile-detox-pr", Status: "completed",
		Repo: mobRepo, Branch: "pr-202", Commit: "sha-202", RunID: "run-202", Attempt: "1",
		PRNum: prPtr(202), Stage: "pr", CreatedAt: t23h,
	})
	rMobIOS := testenv.InsertReport(t, env.Pool, gMob, "mobile-detox-pr-ios", "ios")
	sMobIOS := testenv.InsertSuite(t, env.Pool, rMobIOS, "S")
	testenv.InsertCase(t, env.Pool, sMobIOS, tMob, "mob", "failed", 0, "", 0)
	rMobAnd := testenv.InsertReport(t, env.Pool, gMob, "mobile-detox-pr-android", "android")
	sMobAnd := testenv.InsertSuite(t, env.Pool, rMobAnd, "S")
	testenv.InsertCase(t, env.Pool, sMobAnd, tMob, "mob", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMob)

	// Let's tally settled red PR E2E lanes:
	// PR #101 -> went_green_on_rerun (1)
	// PR #102 -> failing_elsewhere (sigMain)
	// PR #103, #104, #105, #106 -> failing_elsewhere (sig3PRs on 3 distinct other PRs each) (total failing_elsewhere = 5)
	// PR #107 (timed_out, 0 sigs) -> other
	// PR #108 (sigMain + sigUnique) -> other
	// PR #109 (flaky sigMain + failed sigUnique) -> other
	// PR #110 (desktop-pr upload-only) -> other
	// PR #112 (sigOldMain >24h) -> other
	// PR #113, #114, #115 (sig2PRs, only 2 other PRs each) -> other
	// Settled total = 1 (rerun) + 5 (failing_elsewhere) + 8 (other) = 14 settled red lanes!
	// Unsettled total = 2 (PR #201 at exact 24h + PR #202 at 23h).
	// False-red rate = 1 / 14 * 100 = 7.142857...%
	// Prior rate = 1 / 2 * 100 = 50.0%

	f30 := testKPIFilters(nil, fixedNow, true)
	res, err := store.QueryFalseRed(ctx, f30, "", "")
	if err != nil {
		t.Fatalf("QueryFalseRed: %v", err)
	}

	if !res.IsLowerBound || res.RateQualifier != "at least" || res.SettledAfterHours != 24 {
		t.Fatalf("qualifier mismatch: lower=%v qual=%q hours=%d", res.IsLowerBound, res.RateQualifier, res.SettledAfterHours)
	}
	if res.Hero.SettledRedLanes != 14 || res.Hero.SettledFalseRedLanes != 1 || res.Hero.UnsettledRedLanes != 2 {
		t.Fatalf("counts = settled:%d falseRed:%d unsettled:%d, want 14/1/2",
			res.Hero.SettledRedLanes, res.Hero.SettledFalseRedLanes, res.Hero.UnsettledRedLanes)
	}
	if res.ReasonMix.WentGreenOnRerun != 1 || res.ReasonMix.FailingElsewhere != 5 || res.ReasonMix.Other != 8 || res.ReasonMix.Total != 14 {
		t.Fatalf("reason_mix = %+v, want 1/5/8/14", res.ReasonMix)
	}
	wantRate := 100.0 / 14.0
	assertNearPtr(t, "false_red_rate", res.Hero.FalseRedRate, wantRate, 1e-6)
	assertNearPtr(t, "prior_false_red_rate", res.Hero.PriorFalseRedRate, 50.0, 1e-6)

	// Index settled rows by PR number for detailed per-row verification.
	byPR := map[int]kpi.RedPRLaneRow{}
	for _, row := range res.FalseReds.Items {
		byPR[row.GHPRNumber] = row
	}
	if _, excluded := byPR[500]; excluded {
		t.Fatal("unconfigured lane 'unit-tests' was not excluded")
	}
	if _, excluded := byPR[501]; excluded {
		t.Fatal("disabled lane 'cypress-full' was not excluded")
	}
	if _, excluded := byPR[111]; excluded {
		t.Fatal("upload-only incomplete with failed=0 was falsely treated as red")
	}

	assertRow := func(pr int, settled, stillRed, rerun, onMain bool, otherPRs int, reason string) {
		t.Helper()
		r, ok := byPR[pr]
		if !ok {
			t.Fatalf("missing PR #%d in response lanes", pr)
		}
		if r.Settled != settled || r.StillRed != stillRed || r.WentGreenOnRerun != rerun || r.FailingOnMain != onMain || r.OtherPRsCount != otherPRs || r.Reason != reason {
			t.Fatalf("PR #%d = {settled:%v stillRed:%v rerun:%v onMain:%v otherPRs:%d reason:%q}, want {%v %v %v %v %d %q}",
				pr, r.Settled, r.StillRed, r.WentGreenOnRerun, r.FailingOnMain, r.OtherPRsCount, r.Reason,
				settled, stillRed, rerun, onMain, otherPRs, reason)
		}
	}
	assertRow(101, true, false, true, true, 2, kpi.ReasonWentGreenOnRerun)
	assertRow(102, true, true, false, true, 2, kpi.ReasonFailingElsewhere)
	assertRow(103, true, false, false, false, 3, kpi.ReasonFailingElsewhere)
	assertRow(107, true, true, false, false, 0, kpi.ReasonOther)
	assertRow(108, true, true, false, true, 2, kpi.ReasonOther)
	assertRow(109, true, true, false, false, 0, kpi.ReasonOther)
	assertRow(110, true, true, false, false, 0, kpi.ReasonOther)
	assertRow(112, true, true, false, false, 0, kpi.ReasonOther)
	assertRow(113, true, true, false, false, 2, kpi.ReasonOther)

	if wantURL := "/reports/mattermost/feat~pr-101/sha-101/playwright-full?gh_run_id=run-101&gh_run_attempt=2&run_attempt=2"; byPR[101].RunURL != wantURL {
		t.Fatalf("PR #101 run_url = %q, want %q", byPR[101].RunURL, wantURL)
	}

	// Platform slicing: ?platform=ios includes PR #202 (unsettled); ?platform=android returns 0 rows.
	fIOS := testKPIFilters(map[string][]string{"platform": {"ios"}}, fixedNow, true)
	resIOS, err := store.QueryFalseRed(ctx, fIOS, "", "")
	if err != nil {
		t.Fatalf("QueryFalseRed(ios): %v", err)
	}
	if resIOS.Hero.UnsettledRedLanes != 1 || resIOS.Hero.SettledRedLanes != 0 || resIOS.FalseReds.TotalCount != 0 {
		t.Fatalf("ios filter got unsettled=%d settled=%d rows=%d, want PR #202 only (1/0/0)",
			resIOS.Hero.UnsettledRedLanes, resIOS.Hero.SettledRedLanes, resIOS.FalseReds.TotalCount)
	}
	fAnd := testKPIFilters(map[string][]string{"platform": {"android"}}, fixedNow, true)
	resAnd, err := store.QueryFalseRed(ctx, fAnd, "", "")
	if err != nil {
		t.Fatalf("QueryFalseRed(android): %v", err)
	}
	if resAnd.FalseReds.TotalCount != 0 || resAnd.Hero.UnsettledRedLanes != 0 || resAnd.Hero.FalseRedRate != nil {
		t.Fatalf("android filter got rows=%d unsettled=%d rate=%v, want 0/0/nil", resAnd.FalseReds.TotalCount, resAnd.Hero.UnsettledRedLanes, resAnd.Hero.FalseRedRate)
	}

	// TSIO_KPI_E2E_LANES override test: restrict to desktop-pr only.
	overrideStore := &kpi.Store{
		Pool:     env.Pool,
		Now:      func() time.Time { return fixedNow },
		E2ELanes: []string{"mattermost/desktop:desktop-pr"},
	}
	resOverride, err := overrideStore.QueryFalseRed(ctx, f30, "", "")
	if err != nil {
		t.Fatalf("override QueryFalseRed: %v", err)
	}
	if resOverride.FalseReds.TotalCount != 1 || len(resOverride.FalseReds.Items) != 1 || resOverride.FalseReds.Items[0].GHPRNumber != 110 {
		t.Fatalf("override got total=%d lanes=%+v, want PR #110 only", resOverride.FalseReds.TotalCount, resOverride.FalseReds.Items)
	}

	// Regression test (Defect 1 & 2): overlapping repo-scoped + wildcard TSIO_KPI_E2E_LANES
	// must NEVER duplicate rows and must match QueryOverview.
	overlapStore := &kpi.Store{
		Pool:     env.Pool,
		Now:      func() time.Time { return fixedNow },
		E2ELanes: []string{"mattermost/mattermost:playwright-full", "playwright-full", "mattermost/desktop:desktop-pr"},
	}
	resOverlap, err := overlapStore.QueryFalseRed(ctx, f30, "", "")
	if err != nil {
		t.Fatalf("overlap QueryFalseRed: %v", err)
	}
	seenGroupIDs := map[string]int{}
	stillRedCount := 0
	for _, row := range resOverlap.FalseReds.Items {
		seenGroupIDs[row.ReportGroupID]++
		if seenGroupIDs[row.ReportGroupID] > 1 {
			t.Fatalf("duplicate report_group_id %s in overlap Lanes", row.ReportGroupID)
		}
		if row.StillRed {
			stillRedCount++
		}
	}
	if resOverlap.FalseReds.TotalCount != 13 || len(resOverlap.FalseReds.Items) != 13 {
		t.Fatalf("overlap total=%d len=%d, want 13/13 (12 settled playwright-full + 1 desktop-pr)",
			resOverlap.FalseReds.TotalCount, len(resOverlap.FalseReds.Items))
	}
	if resOverlap.Hero.SettledRedLanes != 13 || resOverlap.Hero.SettledFalseRedLanes != 1 || resOverlap.Hero.UnsettledRedLanes != 1 || resOverlap.Hero.StillRedLanes != stillRedCount+resOverlap.Hero.UnsettledRedLanes {
		t.Fatalf("overlap counts = settled:%d falseRed:%d unsettled:%d stillRed:%d (want 13/1/1/%d)",
			resOverlap.Hero.SettledRedLanes, resOverlap.Hero.SettledFalseRedLanes, resOverlap.Hero.UnsettledRedLanes, resOverlap.Hero.StillRedLanes, stillRedCount+1)
	}
	assertNearPtr(t, "overlap false_red_rate", resOverlap.Hero.FalseRedRate, 100.0/13.0, 1e-6)

	overlapOv := queryOverview(t, overlapStore, "window=30d")
	overlapCard := overviewCard(t, overlapOv, kpi.MetricPRFalseRedRate)
	if overlapCard.SampleSize != resOverlap.Hero.SettledRedLanes {
		t.Fatalf("overlap QueryOverview mismatch: card sample=%d false-red settled=%d", overlapCard.SampleSize, resOverlap.Hero.SettledRedLanes)
	}
	assertNearPtr(t, "overlap overview false_red_rate", overlapCard.Value, 100.0/13.0, 1e-6)

	// Zero author names in the false-red JSON.
	if rawRes := mustJSON(t, res); strings.Contains(strings.ToLower(rawRes), "author") {
		t.Fatalf("unexpected author field in QueryFalseRed JSON: %s", rawRes)
	}

	// Overview integration via Store (deterministic fixedNow).
	overview := queryOverview(t, store, "window=30d")
	falseRedCard := overviewCard(t, overview, kpi.MetricPRFalseRedRate)
	if falseRedCard.SampleSize != 14 {
		t.Fatalf("overview false-red settled sample = %d, want 14", falseRedCard.SampleSize)
	}
	assertNearPtr(t, "overview false_red_rate", falseRedCard.Value, wantRate, 1e-6)
	assertNearPtr(t, "overview prior_false_red_rate", falseRedCard.PriorValue, 50.0, 1e-6)
	weekMonday := func(ts time.Time) string {
		d := ts.UTC()
		offset := (int(d.Weekday()) + 6) % 7
		mon := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -offset)
		return mon.Format("2006-01-02")
	}
	type weekCounts struct{ settled, falseRed int }
	expectedWeeks := map[string]weekCounts{}
	addWeek := func(ts time.Time, settled, falseRed int) {
		wk := weekMonday(ts)
		c := expectedWeeks[wk]
		c.settled += settled
		c.falseRed += falseRed
		expectedWeeks[wk] = c
	}
	addWeek(t48h, 2, 1)  // PR #101 (false red), PR #102 (still red)
	addWeek(t30h, 11, 0) // PRs #103..#109, #112..#115
	addWeek(t25h, 1, 0)  // PR #110

	matchedWeeks := 0
	for _, wp := range overviewWeekly(t, overview) {
		exp, ok := expectedWeeks[wp.WeekStart]
		if !ok || exp.settled == 0 {
			continue
		}
		matchedWeeks++
		wantWeekRate := float64(exp.falseRed) * 100.0 / float64(exp.settled)
		assertNearPtr(t, "weekly pr_false_red_rate "+wp.WeekStart, wp.PRFalseRedRate, wantWeekRate, 1e-6)
	}
	if matchedWeeks != len(expectedWeeks) {
		t.Fatalf("matched %d weekly_trends entries, want %d", matchedWeeks, len(expectedWeeks))
	}
}

func TestKPI_UploadOnlyPRLaneHTTPFlowToPRFalseRed(t *testing.T) {
	env := testenv.Start(t, testenv.WithStore(testenv.NewFakeStore()), testenv.WithReaperDisabled())
	ctx := t.Context()
	apiKey := env.IssueAPIKey(t, "kpi-upload-only")

	const failingPlaywrightJSON = `{
  "suites": [
    {
      "title": "desktop.spec.ts",
      "file": "desktop.spec.ts",
      "specs": [
        {
          "title": "opens window",
          "tests": [
            {
              "projectName": "electron",
              "status": "unexpected",
              "results": [
                {
                  "status": "failed",
                  "duration": 150,
                  "retry": 0,
                  "startTime": "2026-11-26T00:00:00.000Z",
                  "errors": [{"message": "Expected true", "stack": "Error: Expected true\n    at desktop.spec.ts:10:5"}]
                }
              ]
            }
          ]
        }
      ]
    }
  ]
}`

	postJSON := func(path string, payload any) []byte {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s: %v", path, err)
		}
		req, err := http.NewRequest(http.MethodPost, env.ServerURL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("new req %s: %v", path, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", apiKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %s status=%d body=%s", path, resp.StatusCode, body)
		}
		return body
	}

	beginBody := postJSON("/api/v1/reports/begin", map[string]any{
		"repository":             "mattermost/desktop",
		"commit":                 "abcdef1234567890",
		"gh_run_id":              "run-upload-301",
		"gh_run_attempt":         "1",
		"gh_pr_number":           301,
		"framework":              "playwright",
		"name":                   "desktop-pr",
		"branch":                 "pr-301",
		"total_reports_expected": 1,
	})
	var beginResp struct {
		ReportID string `json:"report_id"`
	}
	if err := json.Unmarshal(beginBody, &beginResp); err != nil {
		t.Fatalf("decode begin: %v", err)
	}

	regBody := postJSON("/api/v1/reports/register", map[string]any{
		"repository":     "mattermost/desktop",
		"commit":         "abcdef1234567890",
		"gh_run_id":      "run-upload-301",
		"gh_run_attempt": "1",
		"gh_pr_number":   301,
		"framework":      "playwright",
		"name":           "desktop-pr",
		"branch":         "pr-301",
		"gh_job_id":      "job-301",
		"gh_job_name":    "desktop-pr",
		"json_files": []any{
			map[string]any{"path": "results.json", "size": len(failingPlaywrightJSON)},
		},
		"screenshots": []any{},
	})
	var regResp struct {
		ReportID string `json:"report_id"`
		UploadID string `json:"upload_id"`
	}
	if err := json.Unmarshal(regBody, &regResp); err != nil {
		t.Fatalf("decode register: %v", err)
	}

	buf := &bytes.Buffer{}
	mw := multipart.NewWriter(buf)
	part, err := mw.CreateFormFile("files", "results.json")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write([]byte(failingPlaywrightJSON)); err != nil {
		t.Fatalf("write json: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	uploadURL := fmt.Sprintf("%s/api/v1/reports/upload/%s/%s/json", env.ServerURL, regResp.ReportID, regResp.UploadID)
	upReq, err := http.NewRequest(http.MethodPost, uploadURL, buf)
	if err != nil {
		t.Fatalf("new upload req: %v", err)
	}
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("X-API-Key", apiKey)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatalf("do upload: %v", err)
	}
	upBody, _ := io.ReadAll(upResp.Body)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", upResp.StatusCode, upBody)
	}

	// Background extraction & auto-finalize triggers kpi.RefreshGroupRollupsBestEffort.
	deadline := time.Now().Add(10 * time.Second)
	var isRed bool
	var refreshed bool
	for time.Now().Before(deadline) {
		err := env.Pool.QueryRow(ctx, `
			SELECT is_red
			  FROM kpi_group_rollups
			 WHERE report_group_id = $1 AND is_all_platforms = true
		`, beginResp.ReportID).Scan(&isRed)
		if err == nil && isRed {
			refreshed = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !refreshed {
		t.Fatalf("timed out waiting for kpi_group_rollups.is_red=true for group %s", beginResp.ReportID)
	}

	res := queryFalseRed(t, &kpi.Store{Pool: env.Pool}, "repo=mattermost/desktop")
	if res.Hero.UnsettledRedLanes != 1 || res.Hero.SettledRedLanes != 0 || res.FalseReds.TotalCount != 0 {
		t.Fatalf("got unsettled=%d settled=%d rows=%d, want 1/0/0", res.Hero.UnsettledRedLanes, res.Hero.SettledRedLanes, res.FalseReds.TotalCount)
	}
}

// The runs beside a test's false reds count only what the request selects: its lane, platform and app.
func TestKPI_FalseRedTestRunsFollowTheFilters(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	const repo = "mattermost/mattermost"
	testID := testenv.InsertTest(t, env.Pool, repo, "playwright", "h:fr-filters", "FR > filters")
	sig := insertFailureSig(t, ctx, env, "fp-fr-filters")
	pr := 601
	at := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	seed := func(lane string, h int, attempt, status string, sigID uuid.UUID) {
		seedRun(t, ctx, env, testenv.GroupSeed{
			Framework: "playwright", Name: lane, Status: "completed", Repo: repo, Branch: "pr-601", Commit: "sha-601",
			RunID: "run-601-" + lane + "-" + attempt, Attempt: attempt, PRNum: &pr, Stage: "pr", CreatedAt: at(h),
		}, testID, sigID, status)
	}
	seed("lane-a", 40, "1", "failed", sig) // red, then green again: a false red of lane-a
	seed("lane-a", 30, "2", "passed", uuid.Nil)
	for i := range 4 { // the same test in another lane, never red
		seed("lane-b", 20-i, fmt.Sprint(i+1), "passed", uuid.Nil)
	}
	store := &kpi.Store{Pool: env.Pool, Now: func() time.Time { return now }, E2ELanes: []string{"lane-a", "lane-b"}}
	runs := func(raw string) int {
		t.Helper()
		q, _ := url.ParseQuery(raw)
		res, err := store.QueryFalseRed(ctx, testKPIFilters(q, now, true), "", "")
		if err != nil {
			t.Fatalf("QueryFalseRed %q: %v", raw, err)
		}
		if len(res.TestsBehindFalseReds) != 1 {
			t.Fatalf("%q: tests behind false reds = %+v, want one", raw, res.TestsBehindFalseReds)
		}
		return res.TestsBehindFalseReds[0].RunsCount
	}
	if got := runs(""); got != 6 {
		t.Errorf("unfiltered runs = %d, want 6", got)
	}
	if got := runs("lane=lane-a"); got != 2 {
		t.Errorf("lane-a runs = %d, want 2: the other lane's runs are not this test's false-red runs", got)
	}
}

func testKPIFilters(q url.Values, now time.Time, withPagination bool) kpi.FilterParams {
	return kpi.ParseKPIQuery(q, now, kpi.AllowlistOptions{
		DefaultWindow:  kpi.Window30d,
		DefaultSort:    kpi.SortCreatedDesc,
		WithPagination: withPagination,
	}).Filters
}

func window30dForTest() string { return kpi.Window30d }

func prFalseRedTestStatsJSONGreenRerunAndSinglePlatform(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	fixedNow := time.Now().UTC().Truncate(time.Second)
	store := &kpi.Store{
		Pool: env.Pool,
		Now:  func() time.Time { return fixedNow },
	}
	deskRepo := "mattermost/desktop"
	t30h := fixedNow.Add(-30 * time.Hour)
	t25h := fixedNow.Add(-25 * time.Hour)

	var gRed, gGreenRerun uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, platform, test_stats_json, created_at, updated_at, last_upload_at
		) VALUES ('playwright', 'desktop-pr', 'completed', $1, 'pr-407', 'sha-stats', 'run-407', '1', 407, 'pr',
		          'windows', '{"total":10,"failed":2}'::jsonb, $2, $2, $2)
		RETURNING id
	`, deskRepo, t30h).Scan(&gRed); err != nil {
		t.Fatalf("insert test_stats_json red: %v", err)
	}
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, platform, test_stats_json, created_at, updated_at, last_upload_at
		) VALUES ('playwright', 'desktop-pr', 'completed', $1, 'pr-407', 'sha-stats', 'run-407', '2', 407, 'pr',
		          'windows', '{"total":10,"failed":0}'::jsonb, $2, $2, $2)
		RETURNING id
	`, deskRepo, t25h).Scan(&gGreenRerun); err != nil {
		t.Fatalf("insert test_stats_json green rerun: %v", err)
	}
	mustRefresh(t, ctx, env.Pool, gRed)
	mustRefresh(t, ctx, env.Pool, gGreenRerun)

	for _, platform := range []string{"", "windows"} {
		params := testKPIFilters(url.Values{
			"window":   {kpi.Window30d},
			"platform": {platform},
		}, fixedNow, true)
		res, err := store.QueryFalseRed(ctx, params, "", "")
		if err != nil {
			t.Fatalf("QueryFalseRed(platform=%q): %v", platform, err)
		}
		if res.Hero.SettledRedLanes != 1 || res.Hero.SettledFalseRedLanes != 1 || res.Hero.StillRedLanes != 0 {
			t.Fatalf("platform=%q counts = settled:%d falseRed:%d stillRed:%d, want 1/1/0",
				platform, res.Hero.SettledRedLanes, res.Hero.SettledFalseRedLanes, res.Hero.StillRedLanes)
		}
		lanes := res.FalseReds.Items
		if len(lanes) != 1 || !lanes[0].WentGreenOnRerun || lanes[0].StillRed || lanes[0].Reason != "went_green_on_rerun" {
			t.Fatalf("platform=%q lane = %+v, want went_green_on_rerun & !still_red", platform, lanes)
		}
	}
}
