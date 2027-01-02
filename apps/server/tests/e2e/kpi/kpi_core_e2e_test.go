//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestMigration000039_UpDownAndNoConcurrentOrTestCasesIndex(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	down40SQL := testenv.ReadMigration(t, "000040_kpi_e2e_lanes.down.sql")
	up40SQL := testenv.ReadMigration(t, "000040_kpi_e2e_lanes.up.sql")
	upSQL := testenv.ReadMigration(t, "000039_kpi_rollups.up.sql")
	downSQL := testenv.ReadMigration(t, "000039_kpi_rollups.down.sql")
	if strings.Contains(strings.ToUpper(upSQL+downSQL), "CONCURRENTLY") {
		t.Fatal("000039 migration must not contain CREATE/DROP INDEX CONCURRENTLY")
	}

	// 000039 must add no index to test_cases or suites: compare their index inventory without and with it.
	rawIndexes := func() []string {
		t.Helper()
		rows, err := env.Pool.Query(ctx, `
			SELECT indexdef FROM pg_indexes
			 WHERE tablename IN ('test_cases', 'suites')
			 ORDER BY indexdef
		`)
		if err != nil {
			t.Fatalf("query pg_indexes: %v", err)
		}
		defs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("collect pg_indexes: %v", err)
		}
		return defs
	}

	objects := []string{
		"public.kpi_test_results",
		"public.kpi_group_rollups",
		"public.kpi_group_signature_rollups",
		"public.kpi_daily_lane_metrics",
		"public.kpi_daily_signature_metrics",
		"public.kpi_test_commit_outcomes",
		"public.kpi_daily_test_executions",
	}

	assertRegclass := func(wantPresent bool) {
		t.Helper()
		for _, obj := range objects {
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

	assertRegclass(true)

	env.MustExec(t, down40SQL)
	env.MustExec(t, downSQL)
	assertRegclass(false)
	without := rawIndexes()

	env.MustExec(t, upSQL)
	env.MustExec(t, up40SQL)
	assertRegclass(true)
	if with := rawIndexes(); !slices.Equal(without, with) {
		t.Fatalf("000039 changed test_cases/suites indexes:\nwithout: %v\nwith:    %v", without, with)
	}
	for _, def := range rawIndexes() {
		for _, banned := range []string{"kpi", "test_id", "signature_id"} {
			if strings.Contains(def, banned) {
				t.Fatalf("test_cases/suites index must not reference %q: %s", banned, def)
			}
		}
	}

	tx, err := env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin explain tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatalf("disable seqscan: %v", err)
	}
	planRows, err := tx.Query(ctx, "EXPLAIN DELETE FROM kpi_test_commit_outcomes WHERE repository = 'r' AND commit_sha = 'c'")
	if err != nil {
		t.Fatalf("explain per-commit delete: %v", err)
	}
	plan, err := pgx.CollectRows(planRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect delete plan: %v", err)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "kpi_test_commit_outcomes_commit_idx") {
		t.Fatalf("per-commit delete does not use kpi_test_commit_outcomes_commit_idx:\n%s", strings.Join(plan, "\n"))
	}
}

// TestKPI_HandComputedOverviewAndFlakyFixtures pins hand-computed overview and flaky
// metrics on QueryOverview and QueryFlakyIndex, one isolated fixture per row.
func TestKPI_HandComputedOverviewAndFlakyFixtures(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"summary and flaky", handComputedSummaryAndFlakyFixtures},
		{"timed-out strict pass rate, 14d flaky coverage, per-app prior, first attempt skipped", timedOutStrictPassRate14dFlakyCoveragePerAppPriorAndFirstAttemptSkipped},
		{"out-of-window flaky, mixed lane, oldest sweep, for-share", summaryVersionOutOfWindowFlakyMixedLaneOldestSweepAndForShare},
		{"two-platform mobile flaky scope", twoPlatformMobileCase},
	} {
		t.Run(tc.name, tc.run)
	}
}

func handComputedSummaryAndFlakyFixtures(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC)

	curDay := today.AddDate(0, 0, -2)
	curDayPrevWeek := today.AddDate(0, 0, -9)
	priorDay := today.AddDate(0, 0, -35)

	// Seed tests across Playwright, Cypress, Detox (mobile).
	pwPass1 := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:pw-pass-1", "Login > pass 1")
	pwPass2 := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:pw-pass-2", "Login > pass 2")
	pwFlaky := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:pw-flaky", "Channel > flaky retry")
	pwFail := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:pw-fail", "Channel > always fail")
	pwSkip := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:pw-skip", "Channel > skipped")
	pwOnceFlaky := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:pw-once-flaky", "Search > single commit flaky")

	cyPass := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "cypress", "h:cy-pass", "Cypress > pass")
	cyFlaky := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "cypress", "h:cy-flaky", "Cypress > flaky single row")

	mobDetox := testenv.InsertTest(t, env.Pool, "mattermost/mattermost-mobile", "detox", "h:mob-detox", "Mobile > login")
	desktopTest := testenv.InsertTest(t, env.Pool, "mattermost/desktop", "playwright", "h:desk-pass", "Desktop > launch")

	// ---- KPI 1 Main Fixtures ----
	// 1. Current main Playwright orchestrated lane (attempt 1, has retried unit, completed green).
	// Tests: pwPass1 (pass), pwPass2 (pass), pwFlaky (failed+passed -> flaky), pwFail (fail), pwSkip (skipped -> excluded).
	// Attempt 1 tests run = 4, first_attempt_passed = 2.
	gMainPW := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "main-sha-1",
		RunID: "main-1", Attempt: "1", Stage: "main", CreatedAt: curDay,
		DurMs: int64Ptr(50000),
	}, 0, true)
	sMainPW := testenv.InsertReportSuite(t, env.Pool, gMainPW, "e2e-pw-main", "", "Suite")
	testenv.InsertCase(t, env.Pool, sMainPW, pwPass1, "pass 1", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMainPW, pwPass2, "pass 2", "passed", 0, "", 1)
	testenv.InsertCase(t, env.Pool, sMainPW, pwFlaky, "flaky retry", "failed", 0, "", 2)
	testenv.InsertCase(t, env.Pool, sMainPW, pwFlaky, "flaky retry", "passed", 1, "", 3)
	testenv.InsertCase(t, env.Pool, sMainPW, pwFail, "always fail", "failed", 0, "", 4)
	testenv.InsertCase(t, env.Pool, sMainPW, pwSkip, "skipped", "skipped", 0, "", 5)
	mustRefresh(t, ctx, env.Pool, gMainPW)

	// 2. Current main Playwright attempt 2 (must be IGNORED by KPI 1 primary & secondary!).
	gMainPWAtt2 := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "main-sha-1",
		RunID: "main-1", Attempt: "2", Stage: "main", CreatedAt: curDay,
		DurMs: int64Ptr(15000),
	}, 0, false)
	sMainPW2 := testenv.InsertReportSuite(t, env.Pool, gMainPWAtt2, "e2e-pw-main", "", "Suite")
	testenv.InsertCase(t, env.Pool, sMainPW2, pwPass1, "pass 1", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMainPW2, pwPass2, "pass 2", "passed", 0, "", 1)
	testenv.InsertCase(t, env.Pool, sMainPW2, pwFail, "always fail", "passed", 0, "", 2)
	mustRefresh(t, ctx, env.Pool, gMainPWAtt2)

	// 3. Current main Cypress orchestrated lane (placed in prior UTC week within current 14d/30d windows).
	// Tests: cyPass (passed, retry 0 -> first_attempt_passed=true), cyFlaky (single row status='flaky', retry_count=1 -> NOT first_attempt_passed!).
	// Attempt 1 tests run = 2, first_attempt_passed = 1.
	gMainCY := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "cypress", Name: "e2e-cy-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "main-sha-2",
		RunID: "main-2", Attempt: "1", Stage: "main", CreatedAt: curDayPrevWeek,
		DurMs: int64Ptr(40000),
	}, 0, false)
	sMainCY := testenv.InsertReportSuite(t, env.Pool, gMainCY, "e2e-cy-main", "", "Cypress")
	testenv.InsertCase(t, env.Pool, sMainCY, cyPass, "cy pass", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMainCY, cyFlaky, "cy flaky", "flaky", 1, "", 1)
	mustRefresh(t, ctx, env.Pool, gMainCY)

	// 4. Current main Desktop upload-only lane (attempt 1, no orchestration -> excluded from strict lane pass rate).
	// Tests: desktopTest (passed, retry 0 -> first_attempt_passed=true).
	gMainDesk := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "desktop-main", Status: "completed",
		Repo: "mattermost/desktop", Branch: "main", Commit: "desk-sha-1",
		RunID: "desk-1", Attempt: "1", Stage: "main", CreatedAt: curDay,
	})
	sMainDesk := testenv.InsertReportSuite(t, env.Pool, gMainDesk, "desktop-main", "", "Desktop")
	testenv.InsertCase(t, env.Pool, sMainDesk, desktopTest, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMainDesk)

	// 5. Prior window main Playwright lane (1 passed, 1 failed -> 50% test rate, 0% lane rate).
	gPriorMain := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "prior-main-sha",
		RunID: "prior-main-1", Attempt: "1", Stage: "main", CreatedAt: priorDay,
	}, 1, true)
	sPriorMain := testenv.InsertReportSuite(t, env.Pool, gPriorMain, "e2e-pw-main", "", "Suite")
	testenv.InsertCase(t, env.Pool, sPriorMain, pwPass1, "pass 1", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sPriorMain, pwFail, "always fail", "failed", 0, "", 1)
	mustRefresh(t, ctx, env.Pool, gPriorMain)

	// ---- KPI 5 PR Duration Fixtures + KPI 3 Flaky Fixtures ----
	// PR durations in current window (4 completed orchestrated PR runs): 10000, 20000, 30000, 100000 ms.
	// Hand-computed: p50 = 25000.0, p90 = 79000.0.
	// Also test pwFlaky cross-shard mixed outcome on commit "pr-sha-2" (shard 1 pass, shard 2 fail).
	// Also test pwOnceFlaky single-commit mixed outcome (must be excluded from KPI 3).
	// Also test cyFlaky on a second commit ("pr-sha-3") -> cyFlaky now has 2 flaky commits!
	prNum1 := 101
	gPR1 := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-101", Commit: "pr-sha-1",
		RunID: "pr-1", Attempt: "1", PRNum: &prNum1, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(10000),
	}, 0, false)
	sPR1 := testenv.InsertReportSuite(t, env.Pool, gPR1, "e2e-pr", "", "Suite")
	testenv.InsertCase(t, env.Pool, sPR1, pwOnceFlaky, "once flaky", "failed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sPR1, pwOnceFlaky, "once flaky", "passed", 1, "", 1)
	mustRefresh(t, ctx, env.Pool, gPR1)

	prNum2 := 102
	gPR2 := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-102", Commit: "pr-sha-2",
		RunID: "pr-2", Attempt: "1", PRNum: &prNum2, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(20000),
	}, 0, false)
	sPR2a := testenv.InsertReportSuite(t, env.Pool, gPR2, "shard-1", "", "Suite")
	testenv.InsertCase(t, env.Pool, sPR2a, pwFlaky, "flaky retry", "passed", 0, "", 0)
	sPR2b := testenv.InsertReportSuite(t, env.Pool, gPR2, "shard-2", "", "Suite")
	testenv.InsertCase(t, env.Pool, sPR2b, pwFlaky, "flaky retry", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPR2)

	prNum3 := 103
	gPR3 := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "cypress", Name: "e2e-cy-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-103", Commit: "pr-sha-3",
		RunID: "pr-3", Attempt: "1", PRNum: &prNum3, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(30000),
	}, 0, false)
	sPR3 := testenv.InsertReportSuite(t, env.Pool, gPR3, "e2e-cy-pr", "", "Cypress")
	testenv.InsertCase(t, env.Pool, sPR3, cyFlaky, "cy flaky", "flaky", 1, "", 0)
	mustRefresh(t, ctx, env.Pool, gPR3)

	// 4th completed PR orchestrated run: two-platform mobile run (ios pass + android fail on same test_id & commit!).
	// Must contribute ONE sample (100000ms) to unfiltered p50/p90, and NEVER mark mobDetox as flaky!
	prNum4 := 104
	gPRMob1 := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: "mattermost/mattermost-mobile", Branch: "pr-104", Commit: "mob-sha-1",
		RunID: "mob-1", Attempt: "1", PRNum: &prNum4, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(100000),
	}, 0, false)
	sMob1IOS := testenv.InsertReportSuite(t, env.Pool, gPRMob1, "detox-ios", "ios", "Mobile")
	testenv.InsertCase(t, env.Pool, sMob1IOS, mobDetox, "login", "passed", 0, "", 0)
	sMob1And := testenv.InsertReportSuite(t, env.Pool, gPRMob1, "detox-android", "android", "Mobile")
	testenv.InsertCase(t, env.Pool, sMob1And, mobDetox, "login", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRMob1)

	// 2nd mobile commit with same platform split (ios pass, android fail) -> STILL NOT flaky!
	prNum5 := 105
	gPRMob2 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "detox", Name: "detox-pr", Status: "in_progress", // in_progress -> excluded from KPI 5!
		Repo: "mattermost/mattermost-mobile", Branch: "pr-105", Commit: "mob-sha-2",
		RunID: "mob-2", Attempt: "1", PRNum: &prNum5, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(999999),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost-mobile", Commit: "mob-sha-2", RunID: "mob-2",
		Name: "detox-pr", Attempt: "1", Status: "in_progress", StartedAt: curDay,
	})
	sMob2IOS := testenv.InsertReportSuite(t, env.Pool, gPRMob2, "detox-ios", "ios", "Mobile")
	testenv.InsertCase(t, env.Pool, sMob2IOS, mobDetox, "login", "passed", 0, "", 0)
	sMob2And := testenv.InsertReportSuite(t, env.Pool, gPRMob2, "detox-android", "android", "Mobile")
	testenv.InsertCase(t, env.Pool, sMob2And, mobDetox, "login", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRMob2)

	// Completed PR upload-only lane (total_duration_ms = NULL -> excluded from percentiles, listed in coverage).
	prNum6 := 106
	gPRUpload := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "desktop-pr-upload", Status: "completed",
		Repo: "mattermost/desktop", Branch: "pr-106", Commit: "desk-pr-1",
		RunID: "desk-pr-1", Attempt: "1", PRNum: &prNum6, Stage: "pr", CreatedAt: curDay,
	})
	sPRUpload := testenv.InsertReportSuite(t, env.Pool, gPRUpload, "desktop-pr-upload", "", "Desktop")
	testenv.InsertCase(t, env.Pool, sPRUpload, desktopTest, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRUpload)

	// Prior window PR duration sample (50000ms) for delta checks.
	prNumPrior := 99
	gPriorPR := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-99", Commit: "prior-pr-sha",
		RunID: "prior-pr-1", Attempt: "1", PRNum: &prNumPrior, Stage: "pr", CreatedAt: priorDay,
		DurMs: int64Ptr(50000),
	}, 0, false)
	mustRefresh(t, ctx, env.Pool, gPriorPR)

	// ---- Assert kpi.Store.QueryOverview (anonymous public read) ----
	kpiStore := &kpi.Store{Pool: env.Pool}
	overview := queryOverview(t, kpiStore, "window=30d")

	// KPI 1:
	// Current attempt-1 main tests: e2e-pw-main (4 run, 2 first-attempt passed) + e2e-cy-main (2 run, 1 passed) + desktop-main (1 run, 1 passed)
	// Total = 7, Passed = 4 => 4/7 * 100 = 57.142857...
	// Prior: 2 run, 1 passed => 50.0.
	firstTry := overviewCard(t, overview, kpi.MetricFirstTryTestRate)
	if firstTry.SampleSize != 7 {
		t.Fatalf("KPI 1 test total = %d, want 7", firstTry.SampleSize)
	}
	assertNearPtr(t, "KPI 1 test pass_rate", firstTry.Value, 400.0/7.0, 1e-6)
	assertNearPtr(t, "KPI 1 prior_pass_rate", firstTry.PriorValue, 50.0, 1e-6)

	// KPI 1 Secondary (lane-level): Standard: 3/3 = 100%.
	mainPass := overviewCard(t, overview, kpi.MetricMainPassRate)
	if mainPass.SampleSize != 3 {
		t.Fatalf("KPI 1 lane total = %d, want 3", mainPass.SampleSize)
	}
	assertNearPtr(t, "KPI 1 lane pass_rate", mainPass.Value, 100.0, 1e-6)

	// KPI 3:
	// pwFlaky (2 commits: main-sha-1, pr-sha-2) + cyFlaky (2 commits: main-sha-2, pr-sha-3) = 2 flaky tests (all in mattermost).
	// pwOnceFlaky (1 commit) excluded, mobDetox (ios pass vs android fail) excluded!
	flakyAll := queryFlakyIndex(t, kpiStore, "window=30d")
	if flakyAll.Summary.FlakyCount != 2 {
		t.Fatalf("KPI 3 flaky count = %d, want 2 (by_app=%+v)", flakyAll.Summary.FlakyCount, flakyAll.ByApp)
	}
	if len(flakyAll.ByApp) != 1 || flakyAll.ByApp[0].App != "mattermost" || flakyAll.ByApp[0].Count != 2 {
		t.Fatalf("KPI 3 by_app = %+v, want [{mattermost 2}]", flakyAll.ByApp)
	}

	// KPI 5:
	// Completed PR orchestrated durations: [10000, 20000, 30000, 100000] -> sample_count=4, p50=25000.
	// Prior: [50000] -> p50=50000.
	runTime := overviewCard(t, overview, kpi.MetricPRRunTimeP50Ms)
	if runTime.SampleSize != 4 {
		t.Fatalf("KPI 5 sample_count = %d, want 4", runTime.SampleSize)
	}
	assertNearPtr(t, "KPI 5 p50_ms", runTime.Value, 25000.0, 1e-6)
	assertNearPtr(t, "KPI 5 prior_p50_ms", runTime.PriorValue, 50000.0, 1e-6)

	utcWeekStart := func(ts time.Time) string {
		u := ts.UTC()
		d := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
		offset := (int(d.Weekday()) + 6) % 7
		return d.AddDate(0, 0, -offset).Format("2006-01-02")
	}
	weekly := overviewWeekly(t, overview)
	weeklyByStart := make(map[string]kpi.WeeklyTrendPoint, len(weekly))
	for _, pt := range weekly {
		weeklyByStart[pt.WeekStart] = pt
	}
	w1Key, w2Key := utcWeekStart(curDayPrevWeek), utcWeekStart(curDay)
	w1, ok := weeklyByStart[w1Key]
	if !ok {
		t.Fatalf("weekly_trends missing prior current-window week %s (got=%+v)", w1Key, weekly)
	}
	if intOrNeg(w1.MainTestsTotal) != 2 || intOrNeg(w1.MainLanesTotal) != 1 || intOrNeg(w1.E2ESampleCount) > 0 {
		t.Fatalf("weekly_trends[%s] = %+v, want MainTestsTotal=2 MainLanesTotal=1 E2ESampleCount=0", w1Key, w1)
	}
	assertNearPtr(t, "weekly_trends w1 first_try_test_rate", w1.FirstTryTestRate, 50.0, 1e-6)
	w2, ok := weeklyByStart[w2Key]
	if !ok {
		t.Fatalf("weekly_trends missing latest current-window week %s (got=%+v)", w2Key, weekly)
	}
	if intOrNeg(w2.MainTestsTotal) != 5 || intOrNeg(w2.MainLanesTotal) != 2 || intOrNeg(w2.E2ESampleCount) != 4 {
		t.Fatalf("weekly_trends[%s] = %+v, want MainTestsTotal=5 MainLanesTotal=2 E2ESampleCount=4", w2Key, w2)
	}
	assertNearPtr(t, "weekly_trends w2 first_try_test_rate", w2.FirstTryTestRate, 60.0, 1e-6)

	// ---- Assert platform slicing & mobile non-flaky behavior ----
	mobRunTime := overviewCard(t, queryOverview(t, kpiStore, "app=mobile&window=30d"), kpi.MetricPRRunTimeP50Ms)
	if mobRunTime.SampleSize != 1 {
		t.Fatalf("mobile e2e sample_count = %d, want 1 (must not double-count ios+android)", mobRunTime.SampleSize)
	}
	assertNearPtr(t, "mobile p50_ms", mobRunTime.Value, 100000.0, 1e-6)
	if mobFlaky := queryFlakyIndex(t, kpiStore, "app=mobile&window=30d"); mobFlaky.Summary.FlakyCount != 0 {
		t.Fatalf("mobile flaky count = %d, want 0 (ios pass vs android fail is not flaky)", mobFlaky.Summary.FlakyCount)
	}
	iosRunTime := overviewCard(t, queryOverview(t, kpiStore, "app=mobile&platform=ios&window=30d"), kpi.MetricPRRunTimeP50Ms)
	if iosRunTime.SampleSize != 1 {
		t.Fatalf("mobile ios sample_count = %d, want 1", iosRunTime.SampleSize)
	}

	// ---- Assert kpi.Store.QueryFlakyIndex pagination & sorting ----
	flakyP1 := queryFlakyIndex(t, kpiStore, "window=14d&sort=name_asc&limit=1")
	if flakyP1.Summary.FlakyCount != 2 || flakyP1.Page.TotalCount != 2 || len(flakyP1.Page.Items) != 1 || !flakyP1.Page.HasNext {
		t.Fatalf("flaky page 1 = %+v", flakyP1)
	}
	if flakyP1.Page.Items[0].TestID != pwFlaky.String() {
		t.Fatalf("page 1 sorted name_asc got %s, want %s (%s)", flakyP1.Page.Items[0].FullTitle, pwFlaky, flakyP1.Page.Items[0].TestID)
	}
	flakyP2 := queryFlakyIndex(t, kpiStore, "window=14d&sort=name_asc&limit=1&page=2")
	if len(flakyP2.Page.Items) != 1 || flakyP2.Page.Items[0].TestID != cyFlaky.String() {
		t.Fatalf("page 2 sorted name_asc got %+v, want %s", flakyP2.Page.Items, cyFlaky)
	}
}

func TestKPI_IncrementalRefreshIdempotencyConcurrencySweepVerdictDeleteAndPrune(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	apiKey := env.IssueAPIKey(t, "kpi-lifecycle")
	adminTok := adminSession(t, env)
	sigFP := strings.Repeat("a", 64)

	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'timeout waiting for selector', $3)
		RETURNING id
	`, sigFP, errorsig.AlgoVersion, now).Scan(&sigID); err != nil {
		t.Fatalf("insert signature: %v", err)
	}

	tPass := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:life-pass", "Life > pass")
	tFail := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:life-fail", "Life > fail")

	gid := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-life", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-777", Commit: "life-sha-1",
		RunID: "life-1", Attempt: "1", Stage: "pr", CreatedAt: now.Add(-1 * time.Hour),
		DurMs: int64Ptr(42000),
	}, 1, true)
	rid := testenv.InsertReport(t, env.Pool, gid, "e2e-life", "")
	sid := testenv.InsertSuite(t, env.Pool, rid, "Life")
	testenv.InsertCase(t, env.Pool, sid, tPass, "pass", "passed", 0, "", 0)
	testenv.InsertCaseWithSig(t, env.Pool, sid, tFail, sigID, "fail", "failed", 0, 1)

	assertDailyExecCounts := func(stage string) {
		t.Helper()
		for _, want := range []struct {
			testID uuid.UUID
			pass   int
			fail   int
		}{
			{testID: tPass, pass: 1, fail: 0},
			{testID: tFail, pass: 0, fail: 1},
		} {
			var passCnt, failCnt, runCnt int
			if err := env.Pool.QueryRow(ctx, `
				SELECT pass_count, fail_count, run_count
				  FROM kpi_daily_test_executions
				 WHERE test_id = $1 AND platform = ''
			`, want.testID).Scan(&passCnt, &failCnt, &runCnt); err != nil {
				t.Fatalf("%s query kpi_daily_test_executions(%s): %v", stage, want.testID, err)
			}
			if passCnt != want.pass || failCnt != want.fail || runCnt != 1 {
				t.Fatalf("%s kpi_daily_test_executions(%s) = pass=%d fail=%d run=%d, want %d/%d/1",
					stage, want.testID, passCnt, failCnt, runCnt, want.pass, want.fail)
			}
		}
	}

	// 1. Catch-up sweep (kpi_rollups_refreshed_at is NULL).
	if _, err := kpi.RefreshStaleGroupRollupsCount(ctx, env.Pool, nil, 10); err != nil {
		t.Fatalf("RefreshStaleGroupRollupsCount: %v", err)
	}
	var sweptSampleLen int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COALESCE(cardinality(duration_samples_ms), 0)
		  FROM kpi_daily_lane_metrics
		 WHERE repository = 'mattermost/mattermost' AND stage = 'pr' AND lane = 'e2e-life' AND is_all_platforms = true
	`).Scan(&sweptSampleLen); err != nil {
		t.Fatalf("query duration_samples_ms after sweep: %v", err)
	}
	if sweptSampleLen != 1 {
		t.Fatalf("after catch-up sweep: duration_samples_ms cardinality = %d, want 1", sweptSampleLen)
	}
	assertDailyExecCounts("after sweep")

	// 2. Idempotency + -race concurrent refresh stress test.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- kpi.RefreshGroupRollups(ctx, env.Pool, gid)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent RefreshGroupRollups failed: %v", err)
		}
	}

	var sampleLen int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COALESCE(cardinality(duration_samples_ms), 0)
		  FROM kpi_daily_lane_metrics
		 WHERE repository = 'mattermost/mattermost' AND stage = 'pr' AND lane = 'e2e-life' AND is_all_platforms = true
	`).Scan(&sampleLen); err != nil {
		t.Fatalf("query duration_samples_ms: %v", err)
	}
	if sampleLen != 1 {
		t.Fatalf("duration_samples_ms cardinality = %d, want 1 (idempotency violated)", sampleLen)
	}
	assertDailyExecCounts("after concurrent refreshes")

	// 3. POST /api/v1/verdicts triggers KPI rollup refresh (verdicts_total, triaged_test_occurrences).
	// Also confirm secret error_context is never stored in kpi_group_rollups / kpi_daily_lane_metrics.
	verdictBody, _ := json.Marshal(map[string]any{
		"repository":      "mattermost/mattermost",
		"report_group_id": gid.String(),
		"verdicts": []any{
			map[string]any{
				"test_id":      tFail.String(),
				"signature_id": sigID.String(),
				"label":        "infra",
				"error_context": map[string]any{
					"token": "ghp_secret_must_never_leak_via_kpi",
				},
			},
		},
	})
	if status := doReq(t, ctx, http.MethodPost, env.ServerURL+"/api/v1/verdicts", apiKey, verdictBody); status != http.StatusOK {
		t.Fatalf("post verdict status = %d, want 200", status)
	}

	var verdictsTotal, triagedOcc int
	if err := env.Pool.QueryRow(ctx, `
		SELECT verdicts_total, triaged_test_occurrences
		  FROM kpi_group_rollups
		 WHERE report_group_id = $1 AND is_all_platforms = true
	`, gid).Scan(&verdictsTotal, &triagedOcc); err != nil {
		t.Fatalf("query verdict rollup: %v", err)
	}
	if verdictsTotal != 1 || triagedOcc != 1 {
		t.Fatalf("after POST /verdicts: verdicts_total=%d triaged=%d, want 1/1", verdictsTotal, triagedOcc)
	}

	// 4. Simulate `tsioctl orchestration prune`: delete orchestration_runs and refresh again!
	// Snapshot must preserve has_orchestration, orch_status, is_red, has_retried_unit, total_duration_ms
	// even if report_groups.orchestration_json still holds a stale non-terminal status.
	if _, err := env.Pool.Exec(ctx, `
		UPDATE report_groups
		   SET orchestration_json = '{"status":"in_progress","counts":{"completed_fail":0,"abandoned":0}}'::jsonb
		 WHERE id = $1
	`, gid); err != nil {
		t.Fatalf("set stale orchestration_json: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, `DELETE FROM orchestration_runs WHERE repository = 'mattermost/mattermost'`); err != nil {
		t.Fatalf("delete orchestration_runs: %v", err)
	}
	if err := kpi.RefreshGroupRollups(ctx, env.Pool, gid); err != nil {
		t.Fatalf("RefreshGroupRollups after prune: %v", err)
	}
	var hasOrch, isRed, hasRetried bool
	var orchStatus *string
	var totalDur *int64
	if err := env.Pool.QueryRow(ctx, `
		SELECT has_orchestration, orch_status, is_red, has_retried_unit, total_duration_ms
		  FROM kpi_group_rollups
		 WHERE report_group_id = $1 AND is_all_platforms = true
	`, gid).Scan(&hasOrch, &orchStatus, &isRed, &hasRetried, &totalDur); err != nil {
		t.Fatalf("query post-prune kpi_group_rollups: %v", err)
	}
	if !hasOrch || orchStatus == nil || *orchStatus != "completed" || !isRed || !hasRetried || totalDur == nil || *totalDur != 42000 {
		t.Fatalf("prune survival failed: hasOrch=%v orchStatus=%v isRed=%v hasRetried=%v totalDur=%v",
			hasOrch, orchStatus, isRed, hasRetried, totalDur)
	}

	var rollupText string
	if err := env.Pool.QueryRow(ctx, `
		SELECT COALESCE((SELECT jsonb_agg(to_jsonb(r))::text FROM kpi_group_rollups r), '')
		    || COALESCE((SELECT jsonb_agg(to_jsonb(m))::text FROM kpi_daily_lane_metrics m), '')
	`).Scan(&rollupText); err != nil {
		t.Fatalf("query rollup text: %v", err)
	}
	if strings.Contains(rollupText, "ghp_secret_must_never_leak_via_kpi") || strings.Contains(rollupText, "error_context") {
		t.Fatal("KPI rollups leaked error_context")
	}
	var affectedProjects []string
	if err := env.Pool.QueryRow(ctx, "SELECT affected_test_projects FROM kpi_group_signature_rollups WHERE report_group_id = $1 AND signature_id = $2", gid, sigID).Scan(&affectedProjects); err != nil {
		t.Fatalf("query affected_test_projects: %v", err)
	}
	if len(affectedProjects) != 1 || affectedProjects[0] != tFail.String()+":" {
		t.Fatalf("affected_test_projects = %v, want [%s:]", affectedProjects, tFail)
	}
	var sampleCount int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COUNT(d.val)::integer
		  FROM kpi_daily_lane_metrics m
		 CROSS JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val)
		 WHERE m.stage = 'pr' AND m.is_all_platforms = true AND m.metric_date >= CURRENT_DATE - 29
	`).Scan(&sampleCount); err != nil {
		t.Fatalf("query post-prune duration samples: %v", err)
	}
	if sampleCount != 1 {
		t.Fatalf("post-prune sample_count = %d, want 1", sampleCount)
	}
	// Verify QueryOverview shows the 42000ms sample and never contains error_context.
	kpiStore := &kpi.Store{Pool: env.Pool}
	sum := queryOverview(t, kpiStore, "window=30d")
	rawSum := mustJSON(t, sum)
	if strings.Contains(rawSum, "ghp_secret_must_never_leak_via_kpi") || strings.Contains(rawSum, "error_context") {
		t.Fatal("KPI overview leaked error_context")
	}
	if runTime := overviewCard(t, sum, kpi.MetricPRRunTimeP50Ms); runTime.SampleSize != 1 {
		t.Fatalf("post-prune sample_count = %d, want 1", runTime.SampleSize)
	}

	// 5. DELETE /api/v1/reports/{id} recomputes daily and commit rollups cleanly.
	if status := doDelete(t, ctx, env.ServerURL+"/api/v1/reports/"+gid.String(), adminTok); status != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", status)
	}

	remDaily := countRows(t, ctx, env.Pool, "kpi_daily_lane_metrics")
	remCommit := countRows(t, ctx, env.Pool, "kpi_test_commit_outcomes")
	remExec := countRows(t, ctx, env.Pool, "kpi_daily_test_executions")
	if remDaily != 0 || remCommit != 0 || remExec != 0 {
		t.Fatalf("expected 0 remaining rollups after group delete, got daily=%d commit=%d exec=%d", remDaily, remCommit, remExec)
	}

	// Deleting a missing group returns 404.
	if status := doDelete(t, ctx, env.ServerURL+"/api/v1/reports/"+uuid.NewString(), adminTok); status != http.StatusNotFound {
		t.Fatalf("delete missing status = %d, want 404", status)
	}
}

func TestKPI_ConcurrentDeleteVsVerdictRefreshLeavesZeroOrphans(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	client := &http.Client{Timeout: 30 * time.Second}
	now := time.Now().UTC()
	apiKey := env.IssueAPIKey(t, "kpi-delete-race")
	adminTok := adminSession(t, env)

	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'delete race signature', $3)
		RETURNING id
	`, strings.Repeat("b", 64), errorsig.AlgoVersion, now).Scan(&sigID); err != nil {
		t.Fatalf("insert signature: %v", err)
	}

	tHeavy := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:race-heavy", "Race > heavy")

	// Deterministic pre-delete supersession (200 with superseded_id != nil) and post-delete 400 checks.
	detGID := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-det", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-det", Commit: "det-sha",
		RunID: "det-1", Attempt: "1", Stage: "pr", CreatedAt: now,
	})
	detSID := testenv.InsertReportSuite(t, env.Pool, detGID, "e2e-det", "", "Det")
	testenv.InsertCaseWithSig(t, env.Pool, detSID, tHeavy, sigID, "det", "failed", 0, 0)

	postVerdict := func(reqCtx context.Context, groupID uuid.UUID, label string) (*http.Response, []byte, error) {
		body, _ := json.Marshal(map[string]any{
			"repository":      "mattermost/mattermost",
			"report_group_id": groupID.String(),
			"verdicts": []any{
				map[string]any{
					"test_id":      tHeavy.String(),
					"signature_id": sigID.String(),
					"label":        label,
				},
			},
		})
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, env.ServerURL+"/api/v1/verdicts", bytes.NewReader(body))
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", apiKey)
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		return resp, raw, err
	}

	if resp, _, err := postVerdict(ctx, detGID, "initial"); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("deterministic seed verdict failed: err=%v resp=%v", err, resp)
	}
	supResp, supBody, err := postVerdict(ctx, detGID, "infra")
	if err != nil {
		t.Fatalf("deterministic supersede verdict: %v", err)
	}
	if supResp.StatusCode != http.StatusOK {
		t.Fatalf("deterministic supersede status = %d, want 200 (body=%s)", supResp.StatusCode, string(supBody))
	}
	var supParsed struct {
		Verdicts []struct {
			SupersededID *uuid.UUID `json:"superseded_id"`
		} `json:"verdicts"`
	}
	if err := json.Unmarshal(supBody, &supParsed); err != nil {
		t.Fatalf("unmarshal supersede response: %v", err)
	}
	if len(supParsed.Verdicts) != 1 || supParsed.Verdicts[0].SupersededID == nil {
		t.Fatalf("expected 1 superseded verdict with superseded_id != nil, got %s", string(supBody))
	}
	if status := doDelete(t, ctx, env.ServerURL+"/api/v1/reports/"+detGID.String(), adminTok); status != http.StatusNoContent {
		t.Fatalf("deterministic delete status = %d, want 204", status)
	}
	assertUnknownGroupBadRequest := func(raw []byte) error {
		var errEnv struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(raw, &errEnv); err != nil {
			return fmt.Errorf("decode 400 body %q: %w", string(raw), err)
		}
		if errEnv.Error != "BAD_REQUEST" || !strings.Contains(errEnv.Message, "unknown report_group_id") {
			return fmt.Errorf("unexpected 400 error=%q message=%q (want BAD_REQUEST + unknown report_group_id)", errEnv.Error, errEnv.Message)
		}
		return nil
	}

	afterDelResp, afterDelBody, err := postVerdict(ctx, detGID, "product-bug")
	if err != nil {
		t.Fatalf("post-delete verdict: %v", err)
	}
	if afterDelResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("post-delete verdict status = %d, want 400 (body=%s)", afterDelResp.StatusCode, string(afterDelBody))
	}
	if err := assertUnknownGroupBadRequest(afterDelBody); err != nil {
		t.Fatalf("post-delete verdict: %v", err)
	}

	const numGroups = 16
	gids := make([]uuid.UUID, 0, numGroups)
	for i := range numGroups {
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-race", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-race", Commit: fmt.Sprintf("race-sha-%d", i%4),
			RunID: fmt.Sprintf("race-%d", i), Attempt: "1", Stage: "pr", CreatedAt: now,
		})
		rid := testenv.InsertReport(t, env.Pool, gid, "e2e-race", "")
		sid := testenv.InsertSuite(t, env.Pool, rid, "Race")
		for j := range 100 {
			testenv.InsertCaseWithSig(t, env.Pool, sid, tHeavy, sigID, "heavy", "failed", 0, j)
		}

		// Pre-seed an active verdict so concurrent POST /api/v1/verdicts calls
		// execute the supersede path (FOR UPDATE + UPDATE verdicts + INSERT verdicts)
		// while racing DELETE /api/v1/reports/{id}.
		seedResp, _, err := postVerdict(ctx, gid, "initial")
		if err != nil {
			t.Fatalf("seed verdict %s: %v", gid, err)
		}
		if seedResp.StatusCode != http.StatusOK {
			t.Fatalf("seed verdict %s status = %d, want 200", gid, seedResp.StatusCode)
		}

		gids = append(gids, gid)
	}

	raceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	supersedeLabels := []string{"infra", "product-bug"}
	var wg sync.WaitGroup
	errCh := make(chan error, numGroups*4)
	for i, gid := range gids {
		for lIdx, label := range supersedeLabels {
			wg.Add(1)
			go func(idx, labelIdx int, groupID uuid.UUID, lbl string) {
				defer wg.Done()
				if (idx+labelIdx)%2 == 0 {
					time.Sleep(time.Duration((idx+labelIdx)%4) * time.Millisecond)
				}
				resp, body, err := postVerdict(raceCtx, groupID, lbl)
				if err != nil {
					errCh <- fmt.Errorf("post verdict %s (%s): %w", groupID, lbl, err)
					return
				}
				switch resp.StatusCode {
				case http.StatusOK:
				case http.StatusBadRequest:
					if err := assertUnknownGroupBadRequest(body); err != nil {
						errCh <- fmt.Errorf("post verdict %s (%s): %w", groupID, lbl, err)
					}
				default:
					errCh <- fmt.Errorf("post verdict %s (%s) status = %d (body=%s)", groupID, lbl, resp.StatusCode, string(body))
				}
			}(i, lIdx, gid, label)
		}

		wg.Add(2)
		go func(groupID uuid.UUID) {
			defer wg.Done()
			if err := kpi.RefreshGroupRollups(raceCtx, env.Pool, groupID); err != nil {
				errCh <- fmt.Errorf("refresh %s: %w", groupID, err)
			}
		}(gid)

		go func(idx int, groupID uuid.UUID) {
			defer wg.Done()
			if idx%2 == 1 {
				time.Sleep(time.Duration((idx%4)+1) * time.Millisecond)
			}
			req, _ := http.NewRequestWithContext(raceCtx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+groupID.String(), nil)
			req.AddCookie(&http.Cookie{Name: session.CookieName, Value: adminTok})
			resp, err := client.Do(req)
			if err != nil {
				errCh <- fmt.Errorf("delete %s: %w", groupID, err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				errCh <- fmt.Errorf("delete %s status = %d, want 204", groupID, resp.StatusCode)
			}
		}(i, gid)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	var execRows, execRuns int
	if err := env.Pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(run_count), 0) FROM kpi_daily_test_executions`).Scan(&execRows, &execRuns); err != nil {
		t.Fatalf("count kpi_daily_test_executions: %v", err)
	}
	laneRows := countRows(t, ctx, env.Pool, "kpi_daily_lane_metrics")
	commitRows := countRows(t, ctx, env.Pool, "kpi_test_commit_outcomes")
	groupRows := countRows(t, ctx, env.Pool, "kpi_group_rollups")
	sigRows := countRows(t, ctx, env.Pool, "kpi_daily_signature_metrics")
	groupSigRows := countRows(t, ctx, env.Pool, "kpi_group_signature_rollups")
	if execRows != 0 || execRuns != 0 || laneRows != 0 || commitRows != 0 || groupRows != 0 || sigRows != 0 || groupSigRows != 0 {
		t.Fatalf("leaked rollup rows after concurrent delete/refresh: execRows=%d execRuns=%d lane=%d commit=%d group=%d sig=%d groupSig=%d",
			execRows, execRuns, laneRows, commitRows, groupRows, sigRows, groupSigRows)
	}
}

// adminSession inserts an admin user with a live session and returns its token; API keys cannot delete reports.
func adminSession(t *testing.T, env *testenv.Env) string {
	t.Helper()
	var uid uuid.UUID
	if err := env.Pool.QueryRow(context.Background(),
		`INSERT INTO users (github_id, github_login, role) VALUES ($1, $2, 'admin') RETURNING id`,
		time.Now().UnixNano(), "kpi-admin-"+uuid.NewString()[:8]).Scan(&uid); err != nil {
		t.Fatalf("insert admin user: %v", err)
	}
	tok := session.TokenPrefix + uuid.NewString()
	sum := sha256.Sum256([]byte(tok))
	if _, err := env.Pool.Exec(context.Background(),
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`,
		hex.EncodeToString(sum[:]), uid); err != nil {
		t.Fatalf("insert admin session: %v", err)
	}
	return tok
}

func doDelete(t *testing.T, ctx context.Context, url, sessionTok string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
	if err != nil {
		t.Fatalf("new DELETE %s: %v", url, err)
	}
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: sessionTok})
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("DELETE %s: %v", url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func timedOutStrictPassRate14dFlakyCoveragePerAppPriorAndFirstAttemptSkipped(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	day1 := today.AddDate(0, 0, -1)
	day10 := today.AddDate(0, 0, -10)
	day9 := today.AddDate(0, 0, -9)
	day20 := today.AddDate(0, 0, -20)

	mmPass := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:reg-mm-pass", "Reg > mm pass")
	mmSkipPass := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:reg-mm-skip-pass", "Reg > mm skip+pass")
	mmFlaky := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:reg-mm-flaky", "Reg > mm flaky")
	deskFlaky := testenv.InsertTest(t, env.Pool, "mattermost/desktop", "playwright", "h:reg-desk-flaky", "Reg > desktop flaky")

	// 1. Main attempt-1 passing orchestrated lane + synthetic (retry=0 skipped, retry=1 passed) test.
	gMainOK := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-main-ok", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "reg-main-ok",
		RunID: "reg-main-1", Attempt: "1", Stage: "main", CreatedAt: day1,
		DurMs: int64Ptr(10000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "reg-main-ok", RunID: "reg-main-1",
		Name: "e2e-main-ok", Attempt: "1", Status: "completed", StartedAt: day1,
	})
	rOK := testenv.InsertReport(t, env.Pool, gMainOK, "e2e-main-ok", "")
	sOK := testenv.InsertSuite(t, env.Pool, rOK, "Suite")
	testenv.InsertCase(t, env.Pool, sOK, mmPass, "mm pass", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sOK, mmSkipPass, "mm skip+pass", "skipped", 0, "", 1)
	testenv.InsertCase(t, env.Pool, sOK, mmSkipPass, "mm skip+pass", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gMainOK)

	// Verify synthetic retry=0 skipped + retry=1 passed has verdict='passed' AND first_attempt_passed=false.
	var verdict string
	var firstAttemptPassed bool
	if err := env.Pool.QueryRow(ctx, `
		SELECT verdict, first_attempt_passed
		  FROM kpi_test_results
		 WHERE report_group_id = $1 AND test_id = $2
	`, gMainOK, mmSkipPass).Scan(&verdict, &firstAttemptPassed); err != nil {
		t.Fatalf("query kpi_test_results for skip+pass: %v", err)
	}
	if verdict != "passed" || firstAttemptPassed {
		t.Fatalf("skip+pass got verdict=%q first_attempt_passed=%v, want passed / false", verdict, firstAttemptPassed)
	}

	// 2. Main attempt-1 timed_out orchestrated lane (must count in strict_total_lanes as failure!).
	// Start as in_progress first, refresh, then transition orchestration_runs to timed_out to also
	// verify RefreshStaleGroupRollupsCount catches completed report_groups whose orchestration transitioned afterward.
	gMainTO := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-main-to", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "reg-main-to",
		RunID: "reg-main-2", Attempt: "1", Stage: "main", CreatedAt: day1,
	})
	orchTO := testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "reg-main-to", RunID: "reg-main-2",
		Name: "e2e-main-to", Attempt: "1", Status: "in_progress", StartedAt: day1,
	})
	mustRefresh(t, ctx, env.Pool, gMainTO)

	if _, err := env.Pool.Exec(ctx, `
		UPDATE orchestration_runs
		   SET status = 'timed_out',
		       abandoned_count = 1,
		       pending_count = 0,
		       terminal_at = now(),
		       updated_at = now() + interval '1 second'
		 WHERE id = $1
	`, orchTO); err != nil {
		t.Fatalf("update orchestration_runs to timed_out: %v", err)
	}
	if _, err := kpi.RefreshStaleGroupRollupsCount(ctx, env.Pool, nil, 10); err != nil {
		t.Fatalf("RefreshStaleGroupRollupsCount after orch timed_out: %v", err)
	}

	// 3. Mattermost prior-14d run (day20) + current flaky test across 2 commits (day1, day9).
	gMMPrior := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-mm-prior", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-p1", Commit: "mm-prior-sha",
		RunID: "mm-p1", Attempt: "1", Stage: "pr", CreatedAt: day20,
	})
	rMMPrior := testenv.InsertReport(t, env.Pool, gMMPrior, "e2e-mm-prior", "")
	sMMPrior := testenv.InsertSuite(t, env.Pool, rMMPrior, "Suite")
	testenv.InsertCase(t, env.Pool, sMMPrior, mmPass, "mm pass", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMMPrior)

	for idx, cday := range []time.Time{day1, day9} {
		gMMF := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-mm-flaky", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-f", Commit: fmt.Sprintf("mm-flaky-%d", idx),
			RunID: fmt.Sprintf("mm-f-%d", idx), Attempt: "1", Stage: "pr", CreatedAt: cday,
		})
		rMMF := testenv.InsertReport(t, env.Pool, gMMF, "e2e-mm-flaky", "")
		sMMF := testenv.InsertSuite(t, env.Pool, rMMF, "Suite")
		testenv.InsertCase(t, env.Pool, sMMF, mmFlaky, "mm flaky", "failed", 0, "", 0)
		testenv.InsertCase(t, env.Pool, sMMF, mmFlaky, "mm flaky", "passed", 1, "", 1)
		mustRefresh(t, ctx, env.Pool, gMMF)
	}

	// 4. Desktop flaky test across 2 commits 9-10 days ago (inside 14d, outside 7d) and ZERO runs in prior 14d!
	for idx, cday := range []time.Time{day10, day9} {
		gDeskF := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "desktop-10d-ago", Status: "completed",
			Repo: "mattermost/desktop", Branch: "pr-df", Commit: fmt.Sprintf("desk-flaky-%d", idx),
			RunID: fmt.Sprintf("desk-f-%d", idx), Attempt: "1", Stage: "pr", CreatedAt: cday,
		})
		rDeskF := testenv.InsertReport(t, env.Pool, gDeskF, "desktop-10d-ago", "")
		sDeskF := testenv.InsertSuite(t, env.Pool, rDeskF, "Desktop")
		testenv.InsertCase(t, env.Pool, sDeskF, deskFlaky, "desk flaky", "failed", 0, "", 0)
		testenv.InsertCase(t, env.Pool, sDeskF, deskFlaky, "desk flaky", "passed", 1, "", 1)
		mustRefresh(t, ctx, env.Pool, gDeskF)
	}

	kpiStore := &kpi.Store{Pool: env.Pool}
	overview := queryOverview(t, kpiStore, "window=7d")

	// Assert KPI 1 test-level (skip+pass excluded from first_attempt_passed -> 1/2 = 50%).
	firstTry := overviewCard(t, overview, kpi.MetricFirstTryTestRate)
	if firstTry.SampleSize != 2 {
		t.Fatalf("test_level total = %d, want 2", firstTry.SampleSize)
	}
	assertNearPtr(t, "test_level pass_rate", firstTry.Value, 50.0, 1e-6)

	// Assert timed_out orchestrated run counted in strict lanes -> 1/2 = 50%.
	mainPass := overviewCard(t, overview, kpi.MetricMainPassRate)
	if mainPass.SampleSize != 2 {
		t.Fatalf("lane_level total = %d, want 2", mainPass.SampleSize)
	}
	assertNearPtr(t, "lane_level pass_rate", mainPass.Value, 50.0, 1e-6)
	day1Key := day1.AddDate(0, 0, -((int(day1.Weekday()) + 6) % 7)).Format("2006-01-02")
	var day1Week *kpi.WeeklyTrendPoint
	for _, pt := range overviewWeekly(t, overview) {
		if pt.WeekStart == day1Key {
			day1Week = &pt
		}
	}
	if day1Week == nil {
		t.Fatalf("weekly_trends missing week %s", day1Key)
	}
	assertNearPtr(t, "strict_pass_rate", day1Week.MainStrictLanePassRate, 50.0, 1e-6)

	// Assert ?window=7d flaky honors 7d (omits 10d-old desktop-10d-ago),
	// while ?window=14d includes desktop-10d-ago.
	flaky7d := queryFlakyIndex(t, kpiStore, "window=7d")
	if flaky7d.WindowDays != 7 || flaky7d.Summary.FlakyCount != 0 {
		t.Fatalf("7d flaky = (window:%d count:%d), want (7, 0)", flaky7d.WindowDays, flaky7d.Summary.FlakyCount)
	}

	// Assert per-app prior_count / delta: mattermost has numeric prior_count=0 (delta=1), desktop has nil prior_count & nil delta!
	assertAppFlaky := func(endpoint string, byApp []kpi.AppFlakyCount) {
		t.Helper()
		m := map[string]kpi.AppFlakyCount{}
		for _, item := range byApp {
			m[item.App] = item
		}
		mm, ok := m["mattermost"]
		if !ok || mm.Count != 1 || mm.PriorCount == nil || *mm.PriorCount != 0 || mm.Delta == nil || *mm.Delta != 1 {
			t.Fatalf("%s mattermost by_app = %+v (exists=%v), want count=1 prior=0 delta=1", endpoint, mm, ok)
		}
		desk, ok := m["desktop"]
		if !ok || desk.Count != 1 || desk.PriorCount != nil || desk.Delta != nil {
			t.Fatalf("%s desktop by_app = %+v (exists=%v), want count=1 prior=nil delta=nil", endpoint, desk, ok)
		}
	}
	flaky := queryFlakyIndex(t, kpiStore, "window=14d")
	if flaky.WindowDays != 14 {
		t.Fatalf("14d flaky window_days = %d, want 14", flaky.WindowDays)
	}
	assertAppFlaky("QueryFlakyIndex window=14d", flaky.ByApp)
}

func summaryVersionOutOfWindowFlakyMixedLaneOldestSweepAndForShare(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	day1 := today.AddDate(0, 0, -1)
	day20 := today.AddDate(0, 0, -20)

	// 1. Out-of-window failure (day20) + in-window pass (day1) on the SAME commit (across 2 commits):
	// Must NOT be counted as flaky in window=14d, MUST be counted as flaky in window=30d.
	tSplit := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:split-flaky", "Split > cross-window")
	for i, sha := range []string{"split-sha-1", "split-sha-2"} {
		gOld := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-split", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-split", Commit: sha,
			RunID: fmt.Sprintf("split-old-%d", i), Attempt: "1", Stage: "pr", CreatedAt: day20,
		})
		rOld := testenv.InsertReport(t, env.Pool, gOld, "e2e-split", "")
		sOld := testenv.InsertSuite(t, env.Pool, rOld, "Split")
		testenv.InsertCase(t, env.Pool, sOld, tSplit, "cross-window", "failed", 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gOld)

		gNew := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-split", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-split", Commit: sha,
			RunID: fmt.Sprintf("split-new-%d", i), Attempt: "1", Stage: "pr", CreatedAt: day1,
		})
		rNew := testenv.InsertReport(t, env.Pool, gNew, "e2e-split", "")
		sNew := testenv.InsertSuite(t, env.Pool, rNew, "Split")
		testenv.InsertCase(t, env.Pool, sNew, tSplit, "cross-window", "passed", 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gNew)
	}
	kpiStore := &kpi.Store{Pool: env.Pool}
	flaky14 := queryFlakyIndex(t, kpiStore, "window=14d")
	if flaky14.Summary.FlakyCount != 0 {
		t.Fatalf("14d flaky count = %d, want 0 (out-of-window fail must not leak into 14d)", flaky14.Summary.FlakyCount)
	}
	flaky30 := queryFlakyIndex(t, kpiStore, "window=30d")
	if flaky30.Summary.FlakyCount != 1 {
		t.Fatalf("30d flaky count = %d, want 1", flaky30.Summary.FlakyCount)
	}

	// 2. Mixed lane (1 orchestrated + 1 upload-only run on the same lane):
	// UploadOnlyLanes must be 0 and UploadOnlyLaneNames must be empty.
	gMixOrch := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-mixed", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "mix-sha-1",
		RunID: "mix-1", Attempt: "1", Stage: "main", CreatedAt: day1, DurMs: int64Ptr(15000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "mix-sha-1", RunID: "mix-1",
		Name: "e2e-mixed", Attempt: "1", Status: "completed", StartedAt: day1,
	})
	mustRefresh(t, ctx, env.Pool, gMixOrch)

	gMixUp := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-mixed", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "mix-sha-2",
		RunID: "mix-2", Attempt: "1", Stage: "main", CreatedAt: day1,
	})
	mustRefresh(t, ctx, env.Pool, gMixUp)

	// 3. kpi_summary_version > kpi_rollups_version triggers RefreshStaleGroupRollupsCount even when
	// kpi_rollups_refreshed_at is already stamped ahead of updated_at.
	if _, err := env.Pool.Exec(ctx, `
		UPDATE report_groups
		   SET total_duration_ms = 25000,
		       kpi_summary_version = kpi_summary_version + 1,
		       kpi_rollups_refreshed_at = now() + interval '1 hour'
		 WHERE id = $1
	`, gMixOrch); err != nil {
		t.Fatalf("bump kpi_summary_version: %v", err)
	}
	if _, err := kpi.RefreshStaleGroupRollupsCount(ctx, env.Pool, nil, 10); err != nil {
		t.Fatalf("RefreshStaleGroupRollupsCount version catch-up: %v", err)
	}
	var gotDur *int64
	var sumVer, rollVer int64
	if err := env.Pool.QueryRow(ctx, `
		SELECT r.total_duration_ms, g.kpi_summary_version, g.kpi_rollups_version
		  FROM kpi_group_rollups r
		  JOIN report_groups g ON g.id = r.report_group_id
		 WHERE r.report_group_id = $1 AND r.is_all_platforms = true
	`, gMixOrch).Scan(&gotDur, &sumVer, &rollVer); err != nil {
		t.Fatalf("query version catch-up: %v", err)
	}
	if gotDur == nil || *gotDur != 25000 || rollVer < sumVer {
		t.Fatalf("version catch-up failed: dur=%v sumVer=%d rollVer=%d", gotDur, sumVer, rollVer)
	}

	// 4. Split newest+oldest stale sweep: with 4 stale groups and limit=2, both newest and oldest refresh.
	staleIDs := make([]uuid.UUID, 4)
	for i := range 4 {
		staleIDs[i] = testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-sweep", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "main", Commit: fmt.Sprintf("sweep-%d", i),
			RunID: fmt.Sprintf("sweep-%d", i), Attempt: "1", Stage: "main",
			CreatedAt: today.Add(time.Duration(i) * time.Minute),
		})
	}
	if _, err := kpi.RefreshStaleGroupRollupsCount(ctx, env.Pool, nil, 2); err != nil {
		t.Fatalf("RefreshStaleGroupRollupsCount split batch: %v", err)
	}
	var refreshedOldest, refreshedNewest *time.Time
	if err := env.Pool.QueryRow(ctx, `SELECT kpi_rollups_refreshed_at FROM report_groups WHERE id = $1`, staleIDs[0]).Scan(&refreshedOldest); err != nil {
		t.Fatalf("query oldest: %v", err)
	}
	if err := env.Pool.QueryRow(ctx, `SELECT kpi_rollups_refreshed_at FROM report_groups WHERE id = $1`, staleIDs[3]).Scan(&refreshedNewest); err != nil {
		t.Fatalf("query newest: %v", err)
	}
	if refreshedOldest == nil || refreshedNewest == nil {
		t.Fatalf("split batch starved oldest or missed newest: oldest=%v newest=%v", refreshedOldest, refreshedNewest)
	}

	// 5. FOR SHARE OF o blocks RefreshGroupRollups until concurrent orchestration_runs update commits.
	gOrch := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-share", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "share-sha",
		RunID: "share-1", Attempt: "1", Stage: "main", CreatedAt: day1,
	})
	orchID := testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "share-sha", RunID: "share-1",
		Name: "e2e-share", Attempt: "1", Status: "in_progress", StartedAt: day1,
	})

	tx, err := env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin orch writer tx: %v", err)
	}
	var writerPID int32
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&writerPID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("query writer pg_backend_pid: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE orchestration_runs
		   SET status = 'completed', pending_count = 0, completed_pass_count = 1,
		       terminal_at = clock_timestamp(), updated_at = clock_timestamp()
		 WHERE id = $1
	`, orchID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("update orch in tx: %v", err)
	}

	refreshCtx, cancelRefresh := context.WithTimeout(ctx, 15*time.Second)
	defer cancelRefresh()
	refreshDone := make(chan error, 1)
	go func() {
		refreshDone <- kpi.RefreshGroupRollups(refreshCtx, env.Pool, gOrch)
	}()

	waitCtx, cancelWait := context.WithTimeout(ctx, 5*time.Second)
	defer cancelWait()
	var blocked bool
	for waitCtx.Err() == nil {
		if err := env.Pool.QueryRow(waitCtx, `
			SELECT EXISTS (
				SELECT 1
				  FROM pg_stat_activity
				 WHERE datname = current_database()
				   AND pid <> $1
				   AND wait_event_type = 'Lock'
				   AND $1 = ANY(pg_blocking_pids(pid))
			)
		`, writerPID).Scan(&blocked); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("poll pg_stat_activity for lock wait: %v", err)
		}
		if blocked {
			break
		}
		select {
		case err := <-refreshDone:
			_ = tx.Rollback(ctx)
			t.Fatalf("RefreshGroupRollups did not block behind uncommitted orchestration_runs lock (err=%v)", err)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !blocked {
		_ = tx.Rollback(ctx)
		t.Fatalf("timed out waiting for RefreshGroupRollups to block on writer pid %d: %v", writerPID, waitCtx.Err())
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit orch writer tx: %v", err)
	}
	select {
	case err := <-refreshDone:
		if err != nil {
			t.Fatalf("RefreshGroupRollups after commit: %v", err)
		}
	case <-refreshCtx.Done():
		t.Fatalf("timed out waiting for RefreshGroupRollups after commit: %v", refreshCtx.Err())
	}
	var gotOrchStatus *string
	if err := env.Pool.QueryRow(ctx, `
		SELECT orch_status FROM kpi_group_rollups WHERE report_group_id = $1 AND is_all_platforms = true
	`, gOrch).Scan(&gotOrchStatus); err != nil {
		t.Fatalf("query orch_status: %v", err)
	}
	if gotOrchStatus == nil || *gotOrchStatus != "completed" {
		t.Fatalf("orch_status = %v, want 'completed'", gotOrchStatus)
	}
}

func TestKPI_RecurringFailuresStatesLineageTrendRateAndVerdictRedaction(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	apiKey := env.IssueAPIKey(t, "kpi-failures-e2e")

	// Tests for each signature scenario:
	// 1. Active + merged_into_id multi-hop lineage (sigOld1 -> sigOld2 -> sigCanon) + 14d vs prior 14d trend + verdict non-leakage.
	// 2. Quiet (>=500 runs in trailing 7d, 0 occurrences in trailing 7d).
	// 3. Not enough runs (<500 runs in trailing 7d, 0 occurrences in trailing 7d).
	// 4. Resurfaced (prior 7d >=500 runs with 0 occurrences, then recurred in trailing 7d) + empty prior 14d (null prior rate & delta).
	tActive := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:rf-active", "RF > active merged test")
	tQuiet := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:rf-quiet", "RF > quiet test")
	tLow := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:rf-low", "RF > low runs test")
	tResurf := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:rf-resurf", "RF > resurfaced test")

	// Seed initial report group for first_seen metadata on sigOld1.
	prFirst := 888
	gFirst := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-rf-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-888", Commit: "first-seen-sha",
		RunID: "rf-first-1", Attempt: "1", PRNum: &prFirst, Stage: "pr", CreatedAt: today.AddDate(0, 0, -20),
	})

	insertSig := func(fp, msg string, firstSeen time.Time, firstGroup *uuid.UUID, mergedInto *uuid.UUID) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (
				fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message,
				first_seen_at, first_seen_report_group_id, merged_into_id
			) VALUES ($1, $2, 'TimeoutError', $3, 'e2e/spec.ts:42 at https://user:s3cretpass@host/bundle.js:1:2', 'TimeoutError: '||$3, $4, $5, $6)
			RETURNING id
		`, fp, errorsig.AlgoVersion, msg, firstSeen, firstGroup, mergedInto).Scan(&id); err != nil {
			t.Fatalf("insert signature %s: %v", msg, err)
		}
		return id
	}

	// The canonical message carries credentials: stored error text must be redacted on read.
	sigCanon := insertSig(strings.Repeat("1", 64), "canonical selector timeout password=s3cretpw at https://u:hunter2@api.example.com/x?token=abc123", today.AddDate(0, 0, -10), nil, nil)
	sigOld2 := insertSig(strings.Repeat("2", 64), "old selector timeout v2", today.AddDate(0, 0, -18), nil, &sigCanon)
	sigOld1 := insertSig(strings.Repeat("3", 64), "old selector timeout v1", today.AddDate(0, 0, -20), &gFirst, &sigOld2)
	sigQuiet := insertSig(strings.Repeat("4", 64), "quiet network reset", today.AddDate(0, 0, -12), nil, nil)
	sigLow := insertSig(strings.Repeat("5", 64), "low runs error", today.AddDate(0, 0, -12), nil, nil)
	sigResurf := insertSig(strings.Repeat("6", 64), "resurfaced deadlock", today.AddDate(0, 0, -25), nil, nil)

	insertDailySig := func(dayOffset int, lane string, sigID uuid.UUID, occ int, testID uuid.UUID, prNums []int) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_signature_metrics (
				metric_date, repository, app, stage, lane, platform, signature_id,
				occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', $2, '', $3, $4, $4, 1, $5, $6, $7)
		`, d, lane, sigID, occ, []uuid.UUID{testID}, prNums, d.Add(time.Hour)); err != nil {
			t.Fatalf("insert daily sig metric (%d, %s): %v", dayOffset, lane, err)
		}
	}

	insertDailyExec := func(dayOffset int, lane string, testID uuid.UUID, runs, fails int) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id,
				run_count, pass_count, fail_count, flaky_count, skip_count
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', $2, '', $3, $4, $5, $6, 0, 0)
		`, d, lane, testID, runs, runs-fails, fails); err != nil {
			t.Fatalf("insert daily exec (%d, %s): %v", dayOffset, lane, err)
		}
	}

	// 1. Active + merged lineage (sigOld1 -> sigOld2 -> sigCanon on tActive):
	//    - Prior 14d (-20d): sigOld1 occ=2, tActive runs=200 => prior_rate_per_1k_14d = 10.0
	//    - Current 14d (-2d): sigOld1 occ=1 + sigCanon occ=3 (=4 total!), tActive runs=100 (must NOT double count!) => rate_per_1k_14d = 40.0, delta = +30.0
	//    - 30d window: total occ = 6, total runs = 300 => rate_per_1k = 20.0
	insertDailySig(-20, "e2e-rf-pr", sigOld1, 2, tActive, []int{888})
	insertDailyExec(-20, "e2e-rf-pr", tActive, 200, 2)
	insertDailySig(-2, "e2e-rf-pr", sigOld1, 1, tActive, []int{889})
	insertDailySig(-2, "e2e-rf-pr", sigCanon, 3, tActive, []int{890})
	insertDailyExec(-2, "e2e-rf-pr", tActive, 100, 4)

	// 2. Quiet (sigQuiet on tQuiet):
	//    - Seen -10d (occ=2, runs=100), 0 occ in trailing 7d, 500 runs in trailing 7d (-3d: 300, -1d: 200) -> Quiet (10d)
	insertDailySig(-10, "e2e-rf-pr", sigQuiet, 2, tQuiet, []int{891})
	insertDailyExec(-10, "e2e-rf-pr", tQuiet, 100, 2)
	insertDailyExec(-3, "e2e-rf-pr", tQuiet, 300, 0)
	insertDailyExec(-1, "e2e-rf-pr", tQuiet, 200, 0)

	// 3. Not enough runs (sigLow on tLow):
	//    - Seen -9d (occ=1, runs=50), 0 occ in trailing 7d, 499 runs in trailing 7d (-2d: 499) -> Not enough runs (9d)
	insertDailySig(-9, "e2e-rf-pr", sigLow, 1, tLow, []int{892})
	insertDailyExec(-9, "e2e-rf-pr", tLow, 50, 1)
	insertDailyExec(-2, "e2e-rf-pr", tLow, 499, 0)

	// 4. Resurfaced (sigResurf on tResurf):
	//    - Seen -12d (occ=1, runs=10), quiet -11d..-5d (7 days, 0 occ, 550 runs at -8d), recurred -1d (occ=1, runs=50)
	//    - Notice prior 14d (-27d..-14d) has ZERO runs for tResurf => prior_rate_per_1k_14d = nil, delta_rate_per_1k = nil!
	insertDailySig(-12, "e2e-rf-pr", sigResurf, 1, tResurf, []int{893})
	insertDailyExec(-12, "e2e-rf-pr", tResurf, 10, 1)
	insertDailyExec(-8, "e2e-rf-pr", tResurf, 550, 0)
	insertDailySig(-1, "e2e-rf-pr", sigResurf, 1, tResurf, []int{894})
	insertDailyExec(-1, "e2e-rf-pr", tResurf, 50, 1)

	// Attach a verdict to sigOld1 (with secret error_context) via POST /api/v1/verdicts.
	verdictBody, _ := json.Marshal(map[string]any{
		"repository": "mattermost/mattermost",
		"verdicts": []any{
			map[string]any{
				"test_id":      tActive.String(),
				"signature_id": sigOld1.String(),
				"label":        "flaky-infra",
				"decided_by":   "llm",
				"summary":      "Redis connection dropped; ping oncall@example.com password=s3cretsum",
				"rule":         "main-match password=s3cretrule",
				"model":        "claude-sonnet password=s3cretmodel",
				"triage_url":   "https://github.com/mattermost/mattermost/actions/runs/999",
				"error_context": map[string]any{
					"token": "ghp_super_secret_error_context_12345",
				},
			},
		},
	})
	vReq, _ := http.NewRequest(http.MethodPost, env.ServerURL+"/api/v1/verdicts", bytes.NewReader(verdictBody))
	vReq.Header.Set("Content-Type", "application/json")
	vReq.Header.Set("X-API-Key", apiKey)
	vResp, err := http.DefaultClient.Do(vReq)
	if err != nil {
		t.Fatalf("post verdict: %v", err)
	}
	vResp.Body.Close()
	if vResp.StatusCode != http.StatusOK {
		t.Fatalf("post verdict status = %d, want 200", vResp.StatusCode)
	}

	// ---- Assert kpi.Store.QueryFailuresIndex state=all&window=30d ----
	store := &kpi.Store{Pool: env.Pool}
	rawFailures := mustJSON(t, queryFailuresIndex(t, store, "state=all&window=30d&sort=occurrences_desc"))
	if strings.Contains(rawFailures, "ghp_super_secret_error_context_12345") || strings.Contains(rawFailures, "error_context") {
		t.Fatal("/kpi/failures leaked error_context")
	}
	var failResp kpi.FailuresIndexResponse
	if err := json.Unmarshal([]byte(rawFailures), &failResp); err != nil {
		t.Fatalf("unmarshal /kpi/failures: %v", err)
	}

	if failResp.Summary.TotalSignatures != 4 ||
		failResp.Summary.ActiveCount != 1 ||
		failResp.Summary.ResurfacedCount != 1 ||
		failResp.Summary.QuietCount != 1 ||
		failResp.Summary.NotEnoughRunsCount != 1 ||
		failResp.Summary.TotalOccurrences != 11 ||
		failResp.Summary.TriagedCount != 1 {
		t.Fatalf("unexpected failures summary: %+v", failResp.Summary)
	}

	bySig := map[string]kpi.RecurringFailureRow{}
	for _, row := range failResp.Page.Items {
		bySig[row.SignatureID] = row
		if row.State == "Fixed" {
			t.Fatalf("state must never be Fixed: %+v", row)
		}
	}

	activeRow, ok := bySig[sigCanon.String()]
	if !ok {
		t.Fatalf("canonical signature %s missing from /kpi/failures (keys=%v)", sigCanon, len(bySig))
	}
	if _, mergedPresent := bySig[sigOld1.String()]; mergedPresent {
		t.Fatal("merged alias sigOld1 must not appear as a separate row")
	}
	if activeRow.State != kpi.FailureStateActive || activeRow.QuietDays != nil {
		t.Fatalf("activeRow state = (%q, %v), want Active/nil", activeRow.State, activeRow.QuietDays)
	}
	if activeRow.OccurrenceCount != 6 || activeRow.AffectedTestCount != 1 || activeRow.AffectedTestRuns != 300 {
		t.Fatalf("activeRow counts = occ:%d tests:%d runs:%d, want 6/1/300",
			activeRow.OccurrenceCount, activeRow.AffectedTestCount, activeRow.AffectedTestRuns)
	}
	assertNearPtr(t, "active rate_per_1k (30d)", activeRow.RatePer1k, 20.0, 1e-6)
	assertNearPtr(t, "active rate_per_1k_14d", activeRow.RatePer1k14d, 40.0, 1e-6)
	assertNearPtr(t, "active prior_rate_per_1k_14d", activeRow.PriorRatePer1k14d, 10.0, 1e-6)
	assertNearPtr(t, "active delta_rate_per_1k", activeRow.DeltaRatePer1k, 30.0, 1e-6)
	if activeRow.LatestVerdictLabel == nil || *activeRow.LatestVerdictLabel != "flaky-infra" {
		t.Fatalf("activeRow latest_verdict_label = %v, want flaky-infra", activeRow.LatestVerdictLabel)
	}
	if len(activeRow.MergedSignatureIDs) != 2 {
		t.Fatalf("activeRow merged_signature_ids = %v, want 2 merged IDs", activeRow.MergedSignatureIDs)
	}

	quietRow, ok := bySig[sigQuiet.String()]
	if !ok || quietRow.State != kpi.FailureStateQuiet || quietRow.QuietDays == nil || *quietRow.QuietDays != 10 {
		t.Fatalf("quietRow = %+v, want Quiet (10d)", quietRow)
	}

	lowRow, ok := bySig[sigLow.String()]
	if !ok || lowRow.State != kpi.FailureStateNotEnoughRuns || lowRow.QuietDays == nil || *lowRow.QuietDays != 9 {
		t.Fatalf("lowRow = %+v, want Not enough runs (9d)", lowRow)
	}

	resurfRow, ok := bySig[sigResurf.String()]
	if !ok || resurfRow.State != kpi.FailureStateResurfaced || resurfRow.QuietDays != nil {
		t.Fatalf("resurfRow = %+v, want Resurfaced/nil", resurfRow)
	}
	if resurfRow.PriorRatePer1k14d != nil || resurfRow.DeltaRatePer1k != nil {
		t.Fatalf("resurfRow prior/delta = (%v, %v), want nil/nil due to 0 prior runs",
			resurfRow.PriorRatePer1k14d, resurfRow.DeltaRatePer1k)
	}

	// Verify Resurfaced persists under window=14d as well.
	fail14d := queryFailuresIndex(t, store, "window=14d")
	foundResurf14d := false
	for _, r := range fail14d.Page.Items {
		if r.SignatureID == sigResurf.String() {
			foundResurf14d = true
			if r.State != kpi.FailureStateResurfaced {
				t.Fatalf("under window=14d resurfRow state = %q, want Resurfaced", r.State)
			}
		}
	}
	if !foundResurf14d {
		t.Fatal("sigResurf missing under window=14d")
	}

	// ---- Assert store.QueryFailureDetail(oldMergedID) lineage + detail + redaction ----
	detail, err := store.QueryFailureDetail(ctx, sigOld1, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail: %v", err)
	}
	detailJSON, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	rawDetail := string(detailJSON)
	for _, secret := range []string{"s3cretpw", "hunter2", "abc123", "s3cretpass", "s3cretsum", "s3cretrule", "s3cretmodel", "oncall@example.com"} {
		if strings.Contains(rawDetail, secret) {
			t.Fatalf("failure detail leaked stored credential %q", secret)
		}
	}
	for _, secret := range []string{"s3cretpw", "hunter2", "abc123", "s3cretpass", "s3cretsum", "oncall@example.com"} {
		if strings.Contains(rawFailures, secret) {
			t.Fatalf("/kpi list leaked stored credential %q", secret)
		}
	}
	if strings.Contains(rawDetail, "ghp_super_secret_error_context_12345") || strings.Contains(rawDetail, "error_context") {
		t.Fatal("failure detail leaked error_context")
	}
	if detail.RequestedSignatureID != sigOld1.String() || detail.CanonicalSignatureID != sigCanon.String() {
		t.Fatalf("detail IDs = (%s -> %s), want (%s -> %s)",
			detail.RequestedSignatureID, detail.CanonicalSignatureID, sigOld1, sigCanon)
	}
	if detail.MergedIntoID == nil || *detail.MergedIntoID != sigOld2.String() {
		t.Fatalf("detail merged_into_id = %v, want %s", detail.MergedIntoID, sigOld2)
	}
	if detail.State != kpi.FailureStateActive || detail.OccurrenceCount != 6 || detail.AffectedTestRuns != 300 {
		t.Fatalf("detail metrics = state:%s occ:%d runs:%d", detail.State, detail.OccurrenceCount, detail.AffectedTestRuns)
	}
	if detail.FirstSeen.ReportGroupID == nil || *detail.FirstSeen.ReportGroupID != gFirst.String() ||
		detail.FirstSeen.CommitSHA == nil || *detail.FirstSeen.CommitSHA != "first-seen-sha" ||
		detail.FirstSeen.GHPRNumber == nil || *detail.FirstSeen.GHPRNumber != prFirst {
		t.Fatalf("detail first_seen = %+v", detail.FirstSeen)
	}
	if detail.LatestVerdict == nil || detail.LatestVerdict.Label != "flaky-infra" ||
		detail.LatestVerdict.Model == nil || *detail.LatestVerdict.Model != "claude-sonnet password=[REDACTED]" ||
		detail.LatestVerdict.TriageURL == nil || detail.LatestVerdict.Summary == nil {
		t.Fatalf("detail latest_verdict = %+v", detail.LatestVerdict)
	}
	if len(detail.DailySeries) != 30 {
		t.Fatalf("detail daily_series len = %d, want 30", len(detail.DailySeries))
	}
	if len(detail.AffectedTests) != 1 || detail.AffectedTests[0].TestID != tActive.String() {
		t.Fatalf("detail affected_tests = %+v", detail.AffectedTests)
	}
	if len(detail.AffectedRepos) != 1 || detail.AffectedRepos[0].Repository != "mattermost/mattermost" {
		t.Fatalf("detail affected_repos = %+v", detail.AffectedRepos)
	}

	if _, err := store.QueryFailureDetail(ctx, uuid.New(), failureFilters("30d", "", "", "")); !errors.Is(err, kpi.ErrNotFound) {
		t.Fatalf("unknown signature err = %v, want kpi.ErrNotFound", err)
	}
}

func TestKPI_RecurringFailuresCrossScopeFirstSeenAndLassoCycle(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	tCross := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:rf-cross", "RF > cross scope")
	tLasso := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:rf-lasso", "RF > lasso cycle")

	// 1. Cross-scope first_seen_at regression:
	//    sCross occurred on stage='main' at -25d (global first_seen_at = -25d).
	//    On stage='pr', tCross had 600 passing runs at -20d and sCross occurred for the
	//    very first time on stage='pr' at -1d.
	//    Querying ?stage=pr must classify sCross as Active (not Resurfaced) on both /failures and /failures/{id}.
	var sCross uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at
		) VALUES ($1, $2, 'TimeoutError', 'cross scope first seen', 'e2e/cross.spec.ts:10', 'TimeoutError: cross', $3)
		RETURNING id
	`, strings.Repeat("c", 64), errorsig.AlgoVersion, today.AddDate(0, 0, -25)).Scan(&sCross); err != nil {
		t.Fatalf("insert sCross: %v", err)
	}
	insertMetric := func(dayOffset int, stage, lane string, sigID uuid.UUID, occ int, testID uuid.UUID) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_signature_metrics (
				metric_date, repository, app, stage, lane, platform, signature_id,
				occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', $2, $3, '', $4, $5, $5, 1, $6, '{}'::integer[], $7)
		`, d, stage, lane, sigID, occ, []uuid.UUID{testID}, d.Add(time.Hour)); err != nil {
			t.Fatalf("insert metric (%d, %s, %s): %v", dayOffset, stage, lane, err)
		}
	}
	insertExec := func(dayOffset int, stage, lane string, testID uuid.UUID, runs, fails int) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id,
				run_count, pass_count, fail_count, flaky_count, skip_count
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', $2, $3, '', $4, $5, $6, $7, 0, 0)
		`, d, stage, lane, testID, runs, runs-fails, fails); err != nil {
			t.Fatalf("insert exec (%d, %s, %s): %v", dayOffset, stage, lane, err)
		}
	}

	insertMetric(-25, "main", "e2e-cross-main", sCross, 1, tCross)
	insertExec(-25, "main", "e2e-cross-main", tCross, 10, 1)
	insertExec(-20, "pr", "e2e-cross-pr", tCross, 600, 0)
	insertMetric(-1, "pr", "e2e-cross-pr", sCross, 1, tCross)
	insertExec(-1, "pr", "e2e-cross-pr", tCross, 10, 1)

	store := &kpi.Store{Pool: env.Pool}
	prDetail, err := store.QueryFailureDetail(ctx, sCross, failureFilters("30d", "mattermost/mattermost", "pr", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail stage=pr: %v", err)
	}
	prList := queryFailuresIndex(t, store, "repo=mattermost/mattermost&stage=pr&window=30d")
	if len(prList.Page.Items) != 1 || prList.Page.Items[0].SignatureID != sCross.String() {
		t.Fatalf("prList.Page.Items = %+v, want 1 row for %s", prList.Page.Items, sCross)
	}
	if prList.Page.Items[0].State != kpi.FailureStateActive {
		t.Fatalf("GET /kpi/failures?stage=pr state = %q, want %q", prList.Page.Items[0].State, kpi.FailureStateActive)
	}
	if prDetail.State != kpi.FailureStateActive {
		t.Fatalf("failure detail stage=pr state = %q, want %q", prDetail.State, kpi.FailureStateActive)
	}

	// Unscoped (global across main + pr): was seen at -25d on main, had 600 runs at -20d, recurred at -1d => Resurfaced.
	unscopedDetail, err := store.QueryFailureDetail(ctx, sCross, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail unscoped: %v", err)
	}
	if unscopedDetail.State != kpi.FailureStateResurfaced {
		t.Fatalf("unscoped failure detail state = %q, want %q", unscopedDetail.State, kpi.FailureStateResurfaced)
	}

	// 2. Lasso cycle canonicalization regression:
	//    L1 -> L2 -> L3 -> L2 with L1 < L2 < L3.
	//    Minimum UUID among cycle members {L2, L3} is L2 (not L1).
	l1 := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	l2 := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	l3 := uuid.MustParse("00000000-0000-4000-8000-000000000003")

	for _, sig := range []struct {
		id uuid.UUID
		fp string
	}{
		{l1, strings.Repeat("d", 64)},
		{l2, strings.Repeat("e", 64)},
		{l3, strings.Repeat("f", 64)},
	} {
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO failure_signatures (
				id, fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at
			) VALUES ($1, $2, $3, 'LassoError', 'lasso cycle error', 'e2e/lasso.spec.ts:1', 'LassoError', $4)
		`, sig.id, sig.fp, errorsig.AlgoVersion, today.AddDate(0, 0, -5)); err != nil {
			t.Fatalf("insert lasso sig %s: %v", sig.id, err)
		}
	}
	for _, edge := range []struct {
		from, to uuid.UUID
	}{
		{l1, l2},
		{l2, l3},
		{l3, l2},
	} {
		if _, err := env.Pool.Exec(ctx, `UPDATE failure_signatures SET merged_into_id = $1 WHERE id = $2`, edge.to, edge.from); err != nil {
			t.Fatalf("update merged_into_id %s->%s: %v", edge.from, edge.to, err)
		}
	}

	insertMetric(-1, "pr", "e2e-lasso", l1, 1, tLasso)
	insertMetric(-1, "pr", "e2e-lasso", l2, 2, tLasso)
	insertExec(-1, "pr", "e2e-lasso", tLasso, 100, 3)

	lassoList := queryFailuresIndex(t, store, "lane=e2e-lasso&window=30d")
	if lassoList.Summary.TotalSignatures != 1 || lassoList.Summary.TotalOccurrences != 3 || len(lassoList.Page.Items) != 1 {
		t.Fatalf("lassoList summary/len = (%+v, %d), want 1 sig / 3 occ", lassoList.Summary, len(lassoList.Page.Items))
	}
	if lassoList.Page.Items[0].SignatureID != l2.String() || lassoList.Page.Items[0].OccurrenceCount != 3 || lassoList.Page.Items[0].AffectedTestRuns != 100 {
		t.Fatalf("lassoList row = %+v, want sig=%s occ=3 runs=100", lassoList.Page.Items[0], l2)
	}

	for _, reqID := range []uuid.UUID{l1, l2, l3} {
		d, err := store.QueryFailureDetail(ctx, reqID, failureFilters("30d", "", "", "e2e-lasso"))
		if err != nil {
			t.Fatalf("QueryFailureDetail %s: %v", reqID, err)
		}
		if d.CanonicalSignatureID != l2.String() || d.OccurrenceCount != 3 || d.AffectedTestRuns != 100 {
			t.Fatalf("failure detail %s = canon:%s occ:%d runs:%d, want canon:%s occ:3 runs:100",
				reqID, d.CanonicalSignatureID, d.OccurrenceCount, d.AffectedTestRuns, l2)
		}
		if len(d.MergedSignatureIDs) != 2 || d.MergedSignatureIDs[0] != l1.String() || d.MergedSignatureIDs[1] != l3.String() {
			t.Fatalf("failure detail %s merged_signature_ids = %v, want [%s %s]", reqID, d.MergedSignatureIDs, l1, l3)
		}
	}
}

func TestKPI_TriageSummaryWeeklyCoverageAndTestState(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	apiKey := env.IssueAPIKey(t, "kpi-triage-e2e")

	tFlaky := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:ts-flaky", "TS > flaky")
	tNewRecent := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:ts-new-recent", "TS > new recent")
	tNewOneCommit := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:ts-new-one", "TS > new single commit")
	tKnown := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:ts-known", "TS > known")
	tMobile := testenv.InsertTest(t, env.Pool, "mattermost/mattermost-mobile", "detox", "h:ts-mob", "TS > mobile split")

	// Force older first_seen_at on tNewOneCommit and tKnown so tests.first_seen_at is >14d ago.
	if _, err := env.Pool.Exec(ctx, `
		UPDATE tests SET first_seen_at = $1 WHERE id IN ($2, $3, $4)
	`, today.AddDate(0, 0, -25), tNewOneCommit, tKnown, tMobile); err != nil {
		t.Fatalf("backdate tests.first_seen_at: %v", err)
	}

	var sigA, sigB uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'triage sig A', $3) RETURNING id
	`, strings.Repeat("c", 64), errorsig.AlgoVersion, today).Scan(&sigA); err != nil {
		t.Fatalf("insert sigA: %v", err)
	}
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'triage sig B', $3) RETURNING id
	`, strings.Repeat("d", 64), errorsig.AlgoVersion, today).Scan(&sigB); err != nil {
		t.Fatalf("insert sigB: %v", err)
	}

	// Seed base verdict on another group so reused_from_id can reference it.
	gSeedVerdict := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-seed", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-seed", Commit: "seed-sha",
		RunID: "seed-run", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -40),
	})
	var baseVerdictID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO verdicts (report_group_id, repository, test_id, signature_id, label, error_context)
		VALUES ($1, 'mattermost/mattermost', $2, $3, 'infra', '{"secret":"base_secret_never_leak"}'::jsonb)
		RETURNING id
	`, gSeedVerdict, tFlaky, sigA).Scan(&baseVerdictID); err != nil {
		t.Fatalf("insert base verdict: %v", err)
	}
	mustRefresh(t, ctx, env.Pool, gSeedVerdict)

	// ---- Current 30d runs for mattermost/mattermost ----
	// 1. Failed completed run (triaged): 2 failed test occurrences (tFlaky with sigA, tNewRecent with sigB).
	//    We attach 2 verdicts to gFail1: sigA (reused=true, label="infra") and sigB (reused=false, label="flaky-infra").
	//    -> 1 failed run (triaged), 2 failed test occ (2 triaged), 2 verdicts (1 reused).
	gFail1 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-1", Commit: "tr-sha-1",
		RunID: "tr-1", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -9),
	})
	rF1 := testenv.InsertReport(t, env.Pool, gFail1, "e2e-triage", "")
	sF1 := testenv.InsertSuite(t, env.Pool, rF1, "Suite")
	// tFlaky mixed on tr-sha-1 (failed + passed -> verdict='flaky', wait: failed_test_occurrences counts verdict='failed'!)
	// Keep tFlaky verdict='failed' here so failed_test_occurrences counts both tFlaky & tNewRecent, and make tFlaky flaky across 2 other commits!
	testenv.InsertCaseWithSig(t, env.Pool, sF1, tFlaky, sigA, "flaky test", "failed", 0, 0)
	testenv.InsertCaseWithSig(t, env.Pool, sF1, tNewRecent, sigB, "new recent", "failed", 0, 1)
	mustRefresh(t, ctx, env.Pool, gFail1)

	vBody, _ := json.Marshal(map[string]any{
		"repository":      "mattermost/mattermost",
		"report_group_id": gFail1.String(),
		"verdicts": []any{
			map[string]any{
				"test_id":        tFlaky.String(),
				"signature_id":   sigA.String(),
				"label":          "infra",
				"reused_from_id": baseVerdictID.String(),
				"error_context":  map[string]any{"token": "ghp_triage_secret_must_never_leak"},
			},
			map[string]any{
				"test_id":       tNewRecent.String(),
				"signature_id":  sigB.String(),
				"label":         "flaky-infra",
				"error_context": map[string]any{"password": "super_secret_password"},
			},
		},
	})
	vReq, _ := http.NewRequest(http.MethodPost, env.ServerURL+"/api/v1/verdicts", bytes.NewReader(vBody))
	vReq.Header.Set("Content-Type", "application/json")
	vReq.Header.Set("X-API-Key", apiKey)
	vResp, err := http.DefaultClient.Do(vReq)
	if err != nil {
		t.Fatalf("post verdicts: %v", err)
	}
	vResp.Body.Close()
	if vResp.StatusCode != http.StatusOK {
		t.Fatalf("post verdicts status = %d, want 200", vResp.StatusCode)
	}

	// 2. Failed completed run (untriaged) in same week: 2 failed test occurrences.
	gFail2 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-2", Commit: "tr-sha-2",
		RunID: "tr-2", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -1),
	})
	rF2 := testenv.InsertReport(t, env.Pool, gFail2, "e2e-triage", "")
	sF2 := testenv.InsertSuite(t, env.Pool, rF2, "Suite")
	testenv.InsertCaseWithSig(t, env.Pool, sF2, tNewRecent, sigA, "new recent", "failed", 0, 0)
	testenv.InsertCaseWithSig(t, env.Pool, sF2, tKnown, sigB, "known", "failed", 0, 1)
	mustRefresh(t, ctx, env.Pool, gFail2)

	// 3. Cleanly completed passing run (group_status='completed', orch_status='completed').
	gClean := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-3", Commit: "tr-sha-3",
		RunID: "tr-3", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -1),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "tr-sha-3", RunID: "tr-3",
		Name: "e2e-triage", Attempt: "1", Status: "completed", StartedAt: today.AddDate(0, 0, -1),
	})
	rClean := testenv.InsertReport(t, env.Pool, gClean, "e2e-triage", "")
	sClean := testenv.InsertSuite(t, env.Pool, rClean, "Suite")
	testenv.InsertCase(t, env.Pool, sClean, tKnown, "known", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gClean)

	// 4. Timed-out run whose report_group finalized as 'completed' (must count as timed_out, NOT completed; is_red=true).
	gTOCompleted := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-4", Commit: "tr-sha-4",
		RunID: "tr-4", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -1),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "tr-sha-4", RunID: "tr-4",
		Name: "e2e-triage", Attempt: "1", Status: "timed_out", StartedAt: today.AddDate(0, 0, -1),
	})
	mustRefresh(t, ctx, env.Pool, gTOCompleted)

	// 5. Timed-out run whose report_group is still 'in_progress' (must count as timed_out, NOT in_progress / dropped; is_red=true).
	gTOInProg := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "in_progress",
		Repo: "mattermost/mattermost", Branch: "pr-5", Commit: "tr-sha-5",
		RunID: "tr-5", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -1),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "tr-sha-5", RunID: "tr-5",
		Name: "e2e-triage", Attempt: "1", Status: "timed_out", StartedAt: today.AddDate(0, 0, -1),
	})
	mustRefresh(t, ctx, env.Pool, gTOInProg)

	// 6. Incomplete upload run (group_status='incomplete', no failed tests).
	gInc := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "incomplete",
		Repo: "mattermost/mattermost", Branch: "pr-6", Commit: "tr-sha-6",
		RunID: "tr-6", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -1),
	})
	mustRefresh(t, ctx, env.Pool, gInc)

	// 7. Truly in-progress run (group_status='in_progress', orch_status='in_progress').
	gInProg := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "in_progress",
		Repo: "mattermost/mattermost", Branch: "pr-7", Commit: "tr-sha-7",
		RunID: "tr-7", Attempt: "1", Stage: "pr", CreatedAt: today,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: "mattermost/mattermost", Commit: "tr-sha-7", RunID: "tr-7",
		Name: "e2e-triage", Attempt: "1", Status: "in_progress", StartedAt: today,
	})
	mustRefresh(t, ctx, env.Pool, gInProg)

	// Seed additional test executions/commits for /tests/{id}/state assertions:
	// - tFlaky: 2 mixed commits in trailing 14d (tr-flk-1, tr-flk-2) -> state="flaky"
	// - tNewOneCommit: 1 commit at -20d -> state="new" (total_commits <= 1)
	// - tKnown: commit at -20d + commit at -1d (gFail2) -> 2 commits, first_seen=-25d -> state="known"
	// - tMobile: 2 commits at -4d, -3d (inside the 14d window) with ios pass & android fail -> state="known", is_flaky=false!
	for idx := range 2 {
		gFlk := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-triage", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-flk", Commit: fmt.Sprintf("tr-flk-%d", idx),
			RunID: fmt.Sprintf("tr-flk-%d", idx), Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -3-idx),
		})
		rFlk := testenv.InsertReport(t, env.Pool, gFlk, "e2e-triage", "")
		sFlk := testenv.InsertSuite(t, env.Pool, rFlk, "Suite")
		testenv.InsertCase(t, env.Pool, sFlk, tFlaky, "flaky test", "failed", 0, "", 0)
		testenv.InsertCase(t, env.Pool, sFlk, tFlaky, "flaky test", "passed", 1, "", 1)
		mustRefresh(t, ctx, env.Pool, gFlk)
	}
	// Update tFlaky's latest verdict to be "flaky-infra" (higher created_at than POST /verdicts at now) with secret error_context.
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO verdicts (report_group_id, repository, test_id, signature_id, label, error_context, created_at)
		VALUES ($1, 'mattermost/mattermost', $2, $3, 'flaky-infra', '{"secret":"test_state_secret_never_leak"}'::jsonb, $4)
	`, gClean, tFlaky, sigA, now.Add(time.Minute)); err != nil {
		t.Fatalf("insert latest test verdict: %v", err)
	}

	gOld1 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-triage", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-old-1", Commit: "tr-old-sha-1",
		RunID: "tr-old-1", Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, -20),
	})
	rOld1 := testenv.InsertReport(t, env.Pool, gOld1, "e2e-triage", "")
	sOld1 := testenv.InsertSuite(t, env.Pool, rOld1, "Suite")
	testenv.InsertCase(t, env.Pool, sOld1, tNewOneCommit, "new one", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sOld1, tKnown, "known", "passed", 0, "", 1)
	mustRefresh(t, ctx, env.Pool, gOld1)

	for idx, dayOff := range []int{-4, -3} {
		gMob := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "detox", Name: "detox-pr", Status: "completed",
			Repo: "mattermost/mattermost-mobile", Branch: "pr-mob", Commit: fmt.Sprintf("tr-mob-%d", idx),
			RunID: fmt.Sprintf("tr-mob-%d", idx), Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, dayOff),
		})
		rIOS := testenv.InsertReport(t, env.Pool, gMob, "ios", "ios")
		sIOS := testenv.InsertSuite(t, env.Pool, rIOS, "Mobile")
		testenv.InsertCase(t, env.Pool, sIOS, tMobile, "mobile split", "passed", 0, "", 0)
		rAnd := testenv.InsertReport(t, env.Pool, gMob, "android", "android")
		sAnd := testenv.InsertSuite(t, env.Pool, rAnd, "Mobile")
		testenv.InsertCase(t, env.Pool, sAnd, tMobile, "mobile split", "failed", 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gMob)
	}

	// ---- Assert kpi.Store.QueryOverview app=mattermost&window=30d ----
	// Total runs in 30d for mattermost:
	// gFail1 (completed, red, triaged)
	// gFail2 (completed, red, untriaged)
	// gClean (completed, green)
	// gTOCompleted (completed+timed_out -> timed_out, red, untriaged)
	// gTOInProg (in_progress+timed_out -> timed_out, red, untriaged)
	// gInc (incomplete, green)
	// gInProg (in_progress, green)
	// gFlk[0], gFlk[1] (2 completed, green because verdict=flaky -> is_red=false)
	// gOld1 (completed, green)
	// Total = 10 runs:
	//   completed_runs = 5 (gFail1, gFail2, gClean, gFlk[0], gFlk[1], gOld1 -> wait: 6! Let's count: gFail1, gFail2, gClean, gFlk0, gFlk1, gOld1 = 6)
	//   timed_out_runs = 2 (gTOCompleted, gTOInProg)
	//   incomplete_runs = 1 (gInc)
	//   in_progress_runs = 1 (gInProg)
	//   total_runs = 10, denom = 10 - 1 = 9, completion_rate = 6 / 9 * 100 = 66.666667
	// Failed runs: gFail1, gFail2, gTOCompleted, gTOInProg = 4; triaged runs = 1 (gFail1) => run_coverage_rate = 25.0
	// Failed test occ: 2 (gFail1) + 2 (gFail2) = 4; triaged test occ = 2 (gFail1) => test_coverage_rate = 50.0
	// Verdicts: 2 total (on gFail1), 1 reused => verdict_reuse_rate = 50.0
	// Label mix: flaky-infra (1, 50%), infra (1, 50%), sorted alphabetically on tie.
	store := &kpi.Store{Pool: env.Pool}
	sum := queryOverview(t, store, "app=mattermost&window=30d")
	rawSum := mustJSON(t, sum)
	if strings.Contains(rawSum, "ghp_triage_secret_must_never_leak") ||
		strings.Contains(rawSum, "super_secret_password") ||
		strings.Contains(rawSum, "base_secret_never_leak") ||
		strings.Contains(rawSum, "error_context") {
		t.Fatal("QueryOverview leaked error_context")
	}
	if sum.TriageSummary.Data == nil {
		t.Fatalf("expected non-nil overview triage_summary: %+v", sum.TriageSummary.Error)
	}

	// Zero-denominator guards on empty filter slice.
	emptySum := queryOverview(t, store, "lane=nonexistent-lane&window=30d")
	if emptySum.TriageSummary.Data == nil {
		t.Fatal("expected non-nil triage struct even on empty slice")
	}
	if emptySum.TriageSummary.Data.ReuseRate != nil || emptySum.TriageSummary.Data.TotalVerdicts != 0 {
		t.Fatalf("expected nil reuse rate and zero verdicts on empty slice, got %+v", emptySum.TriageSummary.Data)
	}
	// ---- Assert store.QueryTestState ----
	testState := func(testID uuid.UUID, window string) kpi.TestStateResponse {
		t.Helper()
		st, err := store.QueryTestState(ctx, testID, failureFilters(window, "", "", ""))
		if err != nil {
			t.Fatalf("QueryTestState(%s, %s): %v", testID, window, err)
		}
		return st
	}
	stFlaky := testState(tFlaky, "14d")
	flakyJSON, err := json.Marshal(stFlaky)
	if err != nil {
		t.Fatalf("marshal flaky test state: %v", err)
	}
	rawFlakyState := string(flakyJSON)
	if strings.Contains(rawFlakyState, "test_state_secret_never_leak") ||
		strings.Contains(rawFlakyState, "ghp_triage_secret_must_never_leak") ||
		strings.Contains(rawFlakyState, "error_context") {
		t.Fatal("test state leaked error_context")
	}
	if stFlaky.State != kpi.TestStateFlaky || !stFlaky.IsFlaky || stFlaky.FlakyCommitCount14d != 2 {
		t.Fatalf("flaky test state = %+v, want state=flaky is_flaky=true flaky_commit_count_14d=2", stFlaky)
	}
	if stFlaky.App != "mattermost" || stFlaky.TotalCommits != 3 || stFlaky.TotalRuns != 3 {
		t.Fatalf("flaky test metadata = %+v, want app=mattermost commits=3 runs=3", stFlaky)
	}
	if stFlaky.LatestVerdictLabel == nil || *stFlaky.LatestVerdictLabel != "flaky-infra" {
		gotLbl := "<nil>"
		if stFlaky.LatestVerdictLabel != nil {
			gotLbl = *stFlaky.LatestVerdictLabel
		}
		t.Fatalf("flaky latest_verdict_label = %q, want flaky-infra", gotLbl)
	}

	stNewRecent := testState(tNewRecent, "14d")
	if stNewRecent.State != kpi.TestStateNew || stNewRecent.IsFlaky || stNewRecent.TotalCommits != 2 {
		t.Fatalf("new recent test state = %+v, want state=new is_flaky=false total_commits=2", stNewRecent)
	}

	stNewOne := testState(tNewOneCommit, "14d")
	if stNewOne.State != kpi.TestStateNew || stNewOne.IsFlaky || stNewOne.TotalCommits != 1 {
		t.Fatalf("new 1-commit test state = %+v, want state=new is_flaky=false total_commits=1", stNewOne)
	}

	stKnown := testState(tKnown, "7d")
	if stKnown.State != kpi.TestStateKnown || stKnown.IsFlaky || stKnown.TotalCommits != 3 || stKnown.TotalRuns != 3 {
		t.Fatalf("known test state = %+v, want state=known is_flaky=false total_commits=3 total_runs=3", stKnown)
	}

	stMob := testState(tMobile, "14d")
	if stMob.State != kpi.TestStateKnown || stMob.IsFlaky || stMob.FlakyCommitCount14d != 0 || stMob.App != "mobile" {
		t.Fatalf("mobile test state = %+v, want state=known is_flaky=false flaky_14d=0 app=mobile", stMob)
	}

	if _, err := store.QueryTestState(ctx, uuid.New(), failureFilters("14d", "", "", "")); !errors.Is(err, kpi.ErrNotFound) {
		t.Fatalf("unknown test err = %v, want kpi.ErrNotFound", err)
	}
	if _, sq := kpiQuery(t, store, "window=99d", kpiTestStateOpts); len(sq.Notices) == 0 {
		t.Fatal("window=99d expected fallback notices")
	}
	queryTestState(t, store, tKnown, "window=99d")
}

// TestKPI_TestStateHonoursWindow pins that ?window= drives the state window,
// capped at 14d: two mixed commits 10-11 days ago are flaky over 14d/30d/90d
// but fall outside a 7d window.
func TestKPI_TestStateHonoursWindow(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	tID := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:ts-window", "TS > window")
	if _, err := env.Pool.Exec(ctx, `UPDATE tests SET first_seen_at = $1 WHERE id = $2`, today.AddDate(0, 0, -25), tID); err != nil {
		t.Fatalf("backdate tests.first_seen_at: %v", err)
	}
	for idx, dayOff := range []int{-10, -11} {
		g := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-window", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-win", Commit: fmt.Sprintf("win-sha-%d", idx),
			RunID: fmt.Sprintf("win-%d", idx), Attempt: "1", Stage: "pr", CreatedAt: today.AddDate(0, 0, dayOff),
		})
		r := testenv.InsertReport(t, env.Pool, g, "e2e-window", "")
		s := testenv.InsertSuite(t, env.Pool, r, "Suite")
		testenv.InsertCase(t, env.Pool, s, tID, "window test", "failed", 0, "", 0)
		testenv.InsertCase(t, env.Pool, s, tID, "window test", "passed", 1, "", 1)
		mustRefresh(t, ctx, env.Pool, g)
	}

	for _, tc := range []struct {
		window    string
		wantState string
		wantFlaky int
	}{
		{"", kpi.TestStateFlaky, 2},
		{"7d", kpi.TestStateKnown, 0},
		{"14d", kpi.TestStateFlaky, 2},
		{"30d", kpi.TestStateFlaky, 2},
		{"90d", kpi.TestStateFlaky, 2},
	} {
		t.Run("window="+tc.window, func(t *testing.T) {
			st, err := (&kpi.Store{Pool: env.Pool}).QueryTestState(ctx, tID, failureFilters(tc.window, "", "", ""))
			if err != nil {
				t.Fatalf("QueryTestState: %v", err)
			}
			if st.State != tc.wantState || st.FlakyCommitCount14d != tc.wantFlaky || st.TotalCommits != 2 {
				t.Fatalf("state = %+v, want state=%s flaky_commit_count_14d=%d total_commits=2", st, tc.wantState, tc.wantFlaky)
			}
		})
	}

	// A commit that failed before the 14d boundary and passed inside it is not flaky in 14d.
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	tid := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:sec11647-state", "State > fail before window pass inside")
	for i, c := range []struct {
		status string
		day    time.Time
	}{
		{"failed", midnight.AddDate(0, 0, -20).Add(12 * time.Hour)},
		{"passed", midnight.AddDate(0, 0, -3).Add(12 * time.Hour)},
	} {
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: "sec11647-state-sha",
			RunID: fmt.Sprintf("sec11647-state-%d", i), Attempt: "1", Stage: "main", CreatedAt: c.day,
		})
		r := testenv.InsertReport(t, env.Pool, gid, "shard-1", "")
		s := testenv.InsertSuite(t, env.Pool, r, "State")
		testenv.InsertCase(t, env.Pool, s, tid, "fail before window pass inside", c.status, 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gid)
	}
	if st := queryTestState(t, &kpi.Store{Pool: env.Pool}, tid, ""); st.FlakyCommitCount14d != 0 || st.IsFlaky {
		t.Fatalf("state = %+v, want flaky_commit_count_14d=0 is_flaky=false (fail was before the 14d boundary)", st)
	}
}

func int64Ptr(v int64) *int64 { return &v }

func mustRefresh(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID) {
	t.Helper()
	if err := kpi.RefreshGroupRollups(ctx, pool, groupID); err != nil {
		t.Fatalf("RefreshGroupRollups(%s): %v", groupID, err)
	}
}

func countRows(t *testing.T, ctx context.Context, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// doReq sends an authenticated request and returns the status code; body may be nil.
func doReq(t *testing.T, ctx context.Context, method, url, apiKey string, body []byte) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new %s %s: %v", method, url, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-API-Key", apiKey)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func getRaw(t *testing.T, url string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new GET %s: %v", url, err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s body: %v", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d (body=%s)", url, resp.StatusCode, string(body))
	}
	return string(body)
}

var (
	kpiOverviewOpts = kpi.AllowlistOptions{
		DefaultWindow: kpi.Window30d,
		DefaultSort:   kpi.SortLaneAsc,
		AllowedSorts:  []string{kpi.SortLaneAsc, kpi.SortPassRateAsc, kpi.SortPassRateDesc, kpi.SortDurationDesc, kpi.SortDurationAsc},
	}
	kpiFailuresOpts = kpi.AllowlistOptions{
		DefaultWindow:  kpi.Window30d,
		DefaultSort:    kpi.SortOccurrencesDesc,
		AllowedSorts:   []string{kpi.SortCountDesc, kpi.SortOccurrencesDesc, kpi.SortRateDesc, kpi.SortTrendDesc, kpi.SortLastSeenDesc, kpi.SortNameAsc},
		WithPagination: true,
	}
	kpiFlakyOpts = kpi.AllowlistOptions{
		DefaultWindow:  kpi.Window14d,
		DefaultSort:    kpi.SortImpactDesc,
		AllowedSorts:   []string{kpi.SortImpactDesc, kpi.SortFlakeRateDesc, kpi.SortLastFlakyDesc, kpi.SortNameAsc, kpi.SortFlakyCommitsDesc, kpi.SortTotalRunsDesc},
		WithPagination: true,
	}
	kpiListOpts = kpi.AllowlistOptions{
		DefaultWindow:  kpi.Window30d,
		DefaultSort:    kpi.SortCreatedDesc,
		WithPagination: true,
	}
	kpiDetailOpts    = kpi.AllowlistOptions{DefaultWindow: kpi.Window30d}
	kpiTestStateOpts = kpi.AllowlistOptions{DefaultWindow: kpi.Window14d}
)

func failureFilters(window, repo, stage, lane string) kpi.FilterParams {
	return kpi.ParseKPIQuery(url.Values{
		"window": {window}, "repo": {repo}, "stage": {stage}, "lane": {lane},
	}, time.Now().UTC(), kpiDetailOpts).Filters
}

func kpiQuery(t *testing.T, store *kpi.Store, rawQuery string, opts kpi.AllowlistOptions) (url.Values, kpi.SanitizedQuery) {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatalf("parse query %q: %v", rawQuery, err)
	}
	return q, kpi.ParseKPIQuery(q, store.NowTime(), opts)
}

func mustKPI[T any](t *testing.T, label string, resp T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	return resp
}

func queryOverview(t *testing.T, store *kpi.Store, rawQuery string) kpi.OverviewResponse {
	t.Helper()
	q, sq := kpiQuery(t, store, rawQuery, kpiOverviewOpts)
	resp, err := store.QueryOverview(t.Context(), sq.Filters, q.Get("metric"))
	return mustKPI(t, "QueryOverview "+rawQuery, resp, err)
}

func queryFlakyIndex(t *testing.T, store *kpi.Store, rawQuery string) kpi.FlakyIndexResponse {
	t.Helper()
	q, sq := kpiQuery(t, store, rawQuery, kpiFlakyOpts)
	resp, err := store.QueryFlakyIndex(t.Context(), sq.Filters, q.Get("state"), q.Get("q"))
	return mustKPI(t, "QueryFlakyIndex "+rawQuery, resp, err)
}

func queryFailuresIndex(t *testing.T, store *kpi.Store, rawQuery string) kpi.FailuresIndexResponse {
	t.Helper()
	q, sq := kpiQuery(t, store, rawQuery, kpiFailuresOpts)
	resp, err := store.QueryFailuresIndex(t.Context(), sq.Filters, q.Get("state"), q.Get("error_type"), q.Get("token"), q.Get("q"))
	return mustKPI(t, "QueryFailuresIndex "+rawQuery, resp, err)
}

func queryFalseRed(t *testing.T, store *kpi.Store, rawQuery string) kpi.FalseRedResponse {
	t.Helper()
	q, sq := kpiQuery(t, store, rawQuery, kpiListOpts)
	resp, err := store.QueryFalseRed(t.Context(), sq.Filters, q.Get("cause"), sq.Cursor)
	return mustKPI(t, "QueryFalseRed "+rawQuery, resp, err)
}

func queryTriageIndex(t *testing.T, store *kpi.Store, rawQuery string) kpi.TriageIndexResponse {
	t.Helper()
	q, sq := kpiQuery(t, store, rawQuery, kpiListOpts)
	resp, err := store.QueryTriageIndex(t.Context(), sq.Filters, q.Get("verdict"))
	return mustKPI(t, "QueryTriageIndex "+rawQuery, resp, err)
}

func queryTriageGroup(t *testing.T, store *kpi.Store, groupID uuid.UUID) kpi.TriageGroupDetail {
	t.Helper()
	resp, err := store.QueryTriageSummaryByGroup(t.Context(), groupID)
	return mustKPI(t, "QueryTriageSummaryByGroup "+groupID.String(), resp, err)
}

func queryMetricDetail(t *testing.T, store *kpi.Store, slug, rawQuery string) kpi.MetricDetailResponse {
	t.Helper()
	_, sq := kpiQuery(t, store, rawQuery, kpiDetailOpts)
	resp, err := store.QueryMetricDetail(t.Context(), slug, sq.Filters)
	return mustKPI(t, "QueryMetricDetail "+slug+" "+rawQuery, resp, err)
}

func queryTestDetail(t *testing.T, store *kpi.Store, testID uuid.UUID, rawQuery string) kpi.TestDetailResponse {
	t.Helper()
	_, sq := kpiQuery(t, store, rawQuery, kpiDetailOpts)
	resp, err := store.QueryTestDetail(t.Context(), testID, sq.Filters)
	return mustKPI(t, "QueryTestDetail "+testID.String()+" "+rawQuery, resp, err)
}

func queryTestState(t *testing.T, store *kpi.Store, testID uuid.UUID, rawQuery string) kpi.TestStateResponse {
	t.Helper()
	_, sq := kpiQuery(t, store, rawQuery, kpiTestStateOpts)
	resp, err := store.QueryTestState(t.Context(), testID, sq.Filters)
	return mustKPI(t, "QueryTestState "+testID.String()+" "+rawQuery, resp, err)
}

func overviewCard(t *testing.T, ov kpi.OverviewResponse, metric string) kpi.OverviewKpiCard {
	t.Helper()
	if ov.Cards.Data == nil {
		t.Fatalf("overview cards panel missing: %+v", ov.Cards.Error)
	}
	for _, c := range ov.Cards.Data.Cards {
		if c.Metric == metric {
			return c
		}
	}
	t.Fatalf("overview card %s missing", metric)
	return kpi.OverviewKpiCard{}
}

func overviewWeekly(t *testing.T, ov kpi.OverviewResponse) []kpi.WeeklyTrendPoint {
	t.Helper()
	if ov.WeeklyTrends.Data == nil {
		t.Fatalf("overview weekly_trends panel missing: %+v", ov.WeeklyTrends.Error)
	}
	return ov.WeeklyTrends.Data.Overall
}

func intOrNeg(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func assertNearPtr(t *testing.T, label string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %.4f", label, want)
	}
	if math.IsNaN(*got) || math.Abs(*got-want) > tol {
		t.Fatalf("%s = %.6f, want %.6f (tol %.6f)", label, *got, want, tol)
	}
}

func TestKPI_RecurringFailureGroupCountsAreDistinctPerGroupAndTest(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'group count signature', $3)
		RETURNING id
	`, strings.Repeat("c", 64), errorsig.AlgoVersion, now.AddDate(0, 0, -3)).Scan(&sigID); err != nil {
		t.Fatalf("insert signature: %v", err)
	}
	const repo = "mattermost/mattermost-mobile"
	tA := testenv.InsertTest(t, env.Pool, repo, "detox", "h:gc-a", "GC > a")
	tB := testenv.InsertTest(t, env.Pool, repo, "detox", "h:gc-b", "GC > b")

	seed := func(runID string, age int, platforms map[string]uuid.UUID) {
		t.Helper()
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "detox", Name: "detox-pr", Status: "completed", Repo: repo,
			Branch: "pr-" + runID, Commit: "gc-sha-" + runID, RunID: runID, Attempt: "1",
			Stage: "pr", CreatedAt: now.AddDate(0, 0, -age),
		})
		for platform, testID := range platforms {
			rid := testenv.InsertReport(t, env.Pool, gid, "detox-"+platform, platform)
			sid := testenv.InsertSuite(t, env.Pool, rid, "GC")
			testenv.InsertCaseWithSig(t, env.Pool, sid, testID, sigID, "fail", "failed", 0, 0)
		}
		if err := kpi.RefreshGroupRollups(ctx, env.Pool, gid); err != nil {
			t.Fatalf("refresh rollups: %v", err)
		}
	}
	// G1: test A fails on both platforms. G2 (same day, later): test B fails on iOS only.
	seed("gc-1", 1, map[string]uuid.UUID{"ios": tA, "android": tA})
	seed("gc-2", 1, map[string]uuid.UUID{"ios": tB})

	kpiStore := &kpi.Store{Pool: env.Pool}
	detail, err := (&kpi.Store{Pool: env.Pool}).QueryFailureDetail(ctx, sigID, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail: %v", err)
	}
	if detail.GroupCount != 2 {
		t.Fatalf("detail group_count = %d, want 2 (one group per run, not per platform)", detail.GroupCount)
	}
	if detail.GroupCount7d != 2 {
		t.Fatalf("detail group_count_7d = %d, want 2 (one group per run, not per platform)", detail.GroupCount7d)
	}
	if len(detail.AffectedTests) != 2 {
		t.Fatalf("affected_tests = %+v, want 2", detail.AffectedTests)
	}
	lastSeen := map[string]time.Time{}
	for _, at := range detail.AffectedTests {
		if at.GroupCount != 1 {
			t.Fatalf("affected test %s group_count = %d, want 1", at.FullTitle, at.GroupCount)
		}
		lastSeen[at.TestID] = at.LastSeenAt
	}
	if !lastSeen[tA.String()].Before(lastSeen[tB.String()]) {
		t.Fatalf("affected test last_seen_at A=%s B=%s, want A before B (per-test, not signature-wide max)", lastSeen[tA.String()], lastSeen[tB.String()])
	}
	list := queryFailuresIndex(t, kpiStore, "window=30d")
	if len(list.Page.Items) != 1 || list.Page.Items[0].GroupCount != 2 {
		t.Fatalf("list failures = %+v, want 1 row with group_count 2", list.Page.Items)
	}
}

func TestKPI_RecurringFailureLastSeenIsPerTestWithinOneGroup(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	const repo = "mattermost/mattermost"
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)
	early, late := day.Add(10*time.Hour), day.Add(12*time.Hour)

	sigID := testenv.InsertSignature(t, env.Pool, strings.Repeat("d", 64), errorsig.AlgoVersion, nil)
	tA := testenv.InsertTest(t, env.Pool, repo, "playwright", "h:seen-a", "Seen > a")
	tB := testenv.InsertTest(t, env.Pool, repo, "playwright", "h:seen-b", "Seen > b")
	gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed", Repo: repo,
		Branch: "pr-1", Commit: "seen-sha", RunID: "seen-1", Attempt: "1", Stage: "pr", CreatedAt: day,
	})
	rid := testenv.InsertReport(t, env.Pool, gid, "shard-1", "linux")
	// Test A hits twice, latest first, so insertion order cannot pick the right time by luck.
	for _, hit := range []struct {
		testID uuid.UUID
		at     time.Time
	}{{tA, early}, {tA, early.Add(-time.Hour)}, {tB, late}} {
		sid := testenv.InsertSuite(t, env.Pool, rid, "Seen")
		if _, err := env.Pool.Exec(ctx, "UPDATE suites SET start_time = $2 WHERE id = $1", sid, hit.at); err != nil {
			t.Fatalf("set suite start_time: %v", err)
		}
		testenv.InsertCaseWithSig(t, env.Pool, sid, hit.testID, sigID, "fail", "failed", 0, 0)
	}
	if err := kpi.RefreshGroupRollups(ctx, env.Pool, gid); err != nil {
		t.Fatalf("refresh rollups: %v", err)
	}

	detail, err := (&kpi.Store{Pool: env.Pool}).QueryFailureDetail(ctx, sigID, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail: %v", err)
	}
	got := map[string]time.Time{}
	for _, at := range detail.AffectedTests {
		got[at.TestID] = at.LastSeenAt
	}
	if len(got) != 2 || !got[tA.String()].Equal(early) || !got[tB.String()].Equal(late) {
		t.Fatalf("affected test last_seen_at = %v, want A=%s B=%s", got, early, late)
	}
}
