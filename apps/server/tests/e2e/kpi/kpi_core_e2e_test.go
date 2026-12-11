//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestMigration000038_UpDownAndNoConcurrentOrTestCasesIndex(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	down39SQL := testenv.ReadMigration(t, "000039_kpi_e2e_lanes.down.sql")
	up39SQL := testenv.ReadMigration(t, "000039_kpi_e2e_lanes.up.sql")
	upSQL := testenv.ReadMigration(t, "000038_kpi_rollups.up.sql")
	downSQL := testenv.ReadMigration(t, "000038_kpi_rollups.down.sql")
	if strings.Contains(strings.ToUpper(upSQL+downSQL), "CONCURRENTLY") {
		t.Fatal("000038 migration must not contain CREATE/DROP INDEX CONCURRENTLY")
	}

	// Verify zero indexes added to test_cases or suites by 000038.
	rows, err := env.Pool.Query(ctx, `
		SELECT tablename, indexname, indexdef
		  FROM pg_indexes
		 WHERE tablename IN ('test_cases', 'suites')
	`)
	if err != nil {
		t.Fatalf("query pg_indexes: %v", err)
	}
	for rows.Next() {
		var tbl, name, def string
		if err := rows.Scan(&tbl, &name, &def); err != nil {
			rows.Close()
			t.Fatalf("scan pg_indexes: %v", err)
		}
		if strings.Contains(name, "kpi") || strings.Contains(def, "test_id") || strings.Contains(def, "signature_id") {
			rows.Close()
			t.Fatalf("unexpected index on %s: %s (%s)", tbl, name, def)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate pg_indexes: %v", err)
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

	env.MustExec(t, down39SQL)
	env.MustExec(t, downSQL)
	assertRegclass(false)

	env.MustExec(t, upSQL)
	env.MustExec(t, up39SQL)
	assertRegclass(true)
}

func TestKPI_HandComputedSummaryAndFlakyFixtures(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC)

	curDay := today.AddDate(0, 0, -2)
	curDayPrevWeek := today.AddDate(0, 0, -9)
	priorDay := today.AddDate(0, 0, -35)

	// Seed tests across Playwright, Cypress, Detox (mobile).
	pwPass1 := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:pw-pass-1", "Login > pass 1")
	pwPass2 := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:pw-pass-2", "Login > pass 2")
	pwFlaky := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:pw-flaky", "Channel > flaky retry")
	pwFail := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:pw-fail", "Channel > always fail")
	pwSkip := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:pw-skip", "Channel > skipped")
	pwOnceFlaky := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:pw-once-flaky", "Search > single commit flaky")

	cyPass := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "cypress", "h:cy-pass", "Cypress > pass")
	cyFlaky := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "cypress", "h:cy-flaky", "Cypress > flaky single row")

	mobDetox := insertTest(t, ctx, env.Pool, "mattermost/mattermost-mobile", "detox", "h:mob-detox", "Mobile > login")
	desktopTest := insertTest(t, ctx, env.Pool, "mattermost/desktop", "playwright", "h:desk-pass", "Desktop > launch")

	// ---- KPI 1 Main Fixtures ----
	// 1. Current main Playwright orchestrated lane (attempt 1, has retried unit, completed green).
	// Tests: pwPass1 (pass), pwPass2 (pass), pwFlaky (failed+passed -> flaky), pwFail (fail), pwSkip (skipped -> excluded).
	// Attempt 1 tests run = 4, first_attempt_passed = 2.
	gMainPW := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "main-sha-1",
		RunID: "main-1", Attempt: "1", Stage: "main", CreatedAt: curDay,
		DurMs: int64Ptr(50000),
	}, 0, true)
	sMainPW := insertReportSuite(t, ctx, env.Pool, gMainPW, "e2e-pw-main", "", "Suite")
	insertCase(t, ctx, env.Pool, sMainPW, pwPass1, "pass 1", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMainPW, pwPass2, "pass 2", "passed", 0, "", 1)
	insertCase(t, ctx, env.Pool, sMainPW, pwFlaky, "flaky retry", "failed", 0, "", 2)
	insertCase(t, ctx, env.Pool, sMainPW, pwFlaky, "flaky retry", "passed", 1, "", 3)
	insertCase(t, ctx, env.Pool, sMainPW, pwFail, "always fail", "failed", 0, "", 4)
	insertCase(t, ctx, env.Pool, sMainPW, pwSkip, "skipped", "skipped", 0, "", 5)
	mustRefresh(t, ctx, env.Pool, gMainPW)

	// 2. Current main Playwright attempt 2 (must be IGNORED by KPI 1 primary & secondary!).
	gMainPWAtt2 := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "main-sha-1",
		RunID: "main-1", Attempt: "2", Stage: "main", CreatedAt: curDay,
		DurMs: int64Ptr(15000),
	}, 0, false)
	sMainPW2 := insertReportSuite(t, ctx, env.Pool, gMainPWAtt2, "e2e-pw-main", "", "Suite")
	insertCase(t, ctx, env.Pool, sMainPW2, pwPass1, "pass 1", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMainPW2, pwPass2, "pass 2", "passed", 0, "", 1)
	insertCase(t, ctx, env.Pool, sMainPW2, pwFail, "always fail", "passed", 0, "", 2)
	mustRefresh(t, ctx, env.Pool, gMainPWAtt2)

	// 3. Current main Cypress orchestrated lane (placed in prior UTC week within current 14d/30d windows).
	// Tests: cyPass (passed, retry 0 -> first_attempt_passed=true), cyFlaky (single row status='flaky', retry_count=1 -> NOT first_attempt_passed!).
	// Attempt 1 tests run = 2, first_attempt_passed = 1.
	gMainCY := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "cypress", Name: "e2e-cy-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "main-sha-2",
		RunID: "main-2", Attempt: "1", Stage: "main", CreatedAt: curDayPrevWeek,
		DurMs: int64Ptr(40000),
	}, 0, false)
	sMainCY := insertReportSuite(t, ctx, env.Pool, gMainCY, "e2e-cy-main", "", "Cypress")
	insertCase(t, ctx, env.Pool, sMainCY, cyPass, "cy pass", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMainCY, cyFlaky, "cy flaky", "flaky", 1, "", 1)
	mustRefresh(t, ctx, env.Pool, gMainCY)

	// 4. Current main Desktop upload-only lane (attempt 1, no orchestration -> excluded from strict lane pass rate).
	// Tests: desktopTest (passed, retry 0 -> first_attempt_passed=true).
	gMainDesk := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "desktop-main", Status: "completed",
		Repo: "mattermost/desktop", Branch: "main", Commit: "desk-sha-1",
		RunID: "desk-1", Attempt: "1", Stage: "main", CreatedAt: curDay,
	})
	sMainDesk := insertReportSuite(t, ctx, env.Pool, gMainDesk, "desktop-main", "", "Desktop")
	insertCase(t, ctx, env.Pool, sMainDesk, desktopTest, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMainDesk)

	// 5. Prior window main Playwright lane (1 passed, 1 failed -> 50% test rate, 0% lane rate).
	gPriorMain := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "prior-main-sha",
		RunID: "prior-main-1", Attempt: "1", Stage: "main", CreatedAt: priorDay,
	}, 1, true)
	sPriorMain := insertReportSuite(t, ctx, env.Pool, gPriorMain, "e2e-pw-main", "", "Suite")
	insertCase(t, ctx, env.Pool, sPriorMain, pwPass1, "pass 1", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sPriorMain, pwFail, "always fail", "failed", 0, "", 1)
	mustRefresh(t, ctx, env.Pool, gPriorMain)

	// ---- KPI 5 PR Duration Fixtures + KPI 3 Flaky Fixtures ----
	// PR durations in current window (4 completed orchestrated PR runs): 10000, 20000, 30000, 100000 ms.
	// Hand-computed: p50 = 25000.0, p90 = 79000.0.
	// Also test pwFlaky cross-shard mixed outcome on commit "pr-sha-2" (shard 1 pass, shard 2 fail).
	// Also test pwOnceFlaky single-commit mixed outcome (must be excluded from KPI 3).
	// Also test cyFlaky on a second commit ("pr-sha-3") -> cyFlaky now has 2 flaky commits!
	prNum1 := 101
	gPR1 := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-101", Commit: "pr-sha-1",
		RunID: "pr-1", Attempt: "1", PRNum: &prNum1, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(10000),
	}, 0, false)
	sPR1 := insertReportSuite(t, ctx, env.Pool, gPR1, "e2e-pr", "", "Suite")
	insertCase(t, ctx, env.Pool, sPR1, pwOnceFlaky, "once flaky", "failed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sPR1, pwOnceFlaky, "once flaky", "passed", 1, "", 1)
	mustRefresh(t, ctx, env.Pool, gPR1)

	prNum2 := 102
	gPR2 := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-102", Commit: "pr-sha-2",
		RunID: "pr-2", Attempt: "1", PRNum: &prNum2, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(20000),
	}, 0, false)
	sPR2a := insertReportSuite(t, ctx, env.Pool, gPR2, "shard-1", "", "Suite")
	insertCase(t, ctx, env.Pool, sPR2a, pwFlaky, "flaky retry", "passed", 0, "", 0)
	sPR2b := insertReportSuite(t, ctx, env.Pool, gPR2, "shard-2", "", "Suite")
	insertCase(t, ctx, env.Pool, sPR2b, pwFlaky, "flaky retry", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPR2)

	prNum3 := 103
	gPR3 := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "cypress", Name: "e2e-cy-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-103", Commit: "pr-sha-3",
		RunID: "pr-3", Attempt: "1", PRNum: &prNum3, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(30000),
	}, 0, false)
	sPR3 := insertReportSuite(t, ctx, env.Pool, gPR3, "e2e-cy-pr", "", "Cypress")
	insertCase(t, ctx, env.Pool, sPR3, cyFlaky, "cy flaky", "flaky", 1, "", 0)
	mustRefresh(t, ctx, env.Pool, gPR3)

	// 4th completed PR orchestrated run: two-platform mobile run (ios pass + android fail on same test_id & commit!).
	// Must contribute ONE sample (100000ms) to unfiltered p50/p90, and NEVER mark mobDetox as flaky!
	prNum4 := 104
	gPRMob1 := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: "mattermost/mattermost-mobile", Branch: "pr-104", Commit: "mob-sha-1",
		RunID: "mob-1", Attempt: "1", PRNum: &prNum4, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(100000),
	}, 0, false)
	sMob1IOS := insertReportSuite(t, ctx, env.Pool, gPRMob1, "detox-ios", "ios", "Mobile")
	insertCase(t, ctx, env.Pool, sMob1IOS, mobDetox, "login", "passed", 0, "", 0)
	sMob1And := insertReportSuite(t, ctx, env.Pool, gPRMob1, "detox-android", "android", "Mobile")
	insertCase(t, ctx, env.Pool, sMob1And, mobDetox, "login", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRMob1)

	// 2nd mobile commit with same platform split (ios pass, android fail) -> STILL NOT flaky!
	prNum5 := 105
	gPRMob2 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "detox-pr", Status: "in_progress", // in_progress -> excluded from KPI 5!
		Repo: "mattermost/mattermost-mobile", Branch: "pr-105", Commit: "mob-sha-2",
		RunID: "mob-2", Attempt: "1", PRNum: &prNum5, Stage: "pr", CreatedAt: curDay,
		DurMs: int64Ptr(999999),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: "mattermost/mattermost-mobile", Commit: "mob-sha-2", RunID: "mob-2",
		Name: "detox-pr", Attempt: "1", Status: "in_progress", StartedAt: curDay,
	})
	sMob2IOS := insertReportSuite(t, ctx, env.Pool, gPRMob2, "detox-ios", "ios", "Mobile")
	insertCase(t, ctx, env.Pool, sMob2IOS, mobDetox, "login", "passed", 0, "", 0)
	sMob2And := insertReportSuite(t, ctx, env.Pool, gPRMob2, "detox-android", "android", "Mobile")
	insertCase(t, ctx, env.Pool, sMob2And, mobDetox, "login", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRMob2)

	// Completed PR upload-only lane (total_duration_ms = NULL -> excluded from percentiles, listed in coverage).
	prNum6 := 106
	gPRUpload := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "desktop-pr-upload", Status: "completed",
		Repo: "mattermost/desktop", Branch: "pr-106", Commit: "desk-pr-1",
		RunID: "desk-pr-1", Attempt: "1", PRNum: &prNum6, Stage: "pr", CreatedAt: curDay,
	})
	sPRUpload := insertReportSuite(t, ctx, env.Pool, gPRUpload, "desktop-pr-upload", "", "Desktop")
	insertCase(t, ctx, env.Pool, sPRUpload, desktopTest, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRUpload)

	// Prior window PR duration sample (50000ms) for delta checks.
	prNumPrior := 99
	gPriorPR := insertGroupRun(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-99", Commit: "prior-pr-sha",
		RunID: "prior-pr-1", Attempt: "1", PRNum: &prNumPrior, Stage: "pr", CreatedAt: priorDay,
		DurMs: int64Ptr(50000),
	}, 0, false)
	mustRefresh(t, ctx, env.Pool, gPriorPR)

	// ---- Assert GET /api/v1/kpi/summary (anonymous public read) ----
	summary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=30d")

	// KPI 1:
	// Current attempt-1 main tests: e2e-pw-main (4 run, 2 first-attempt passed) + e2e-cy-main (2 run, 1 passed) + desktop-main (1 run, 1 passed)
	// Total = 7, Passed = 4 => 4/7 * 100 = 57.142857...
	// Prior: 2 run, 1 passed => 50.0. Delta = +7.142857...
	if summary.MainPassRate.TestLevel.TotalTests != 7 || summary.MainPassRate.TestLevel.FirstAttemptPassed != 4 {
		t.Fatalf("KPI 1 test counts = %d/%d, want 4/7",
			summary.MainPassRate.TestLevel.FirstAttemptPassed, summary.MainPassRate.TestLevel.TotalTests)
	}
	assertNearPtr(t, "KPI 1 test pass_rate", summary.MainPassRate.TestLevel.PassRate, 400.0/7.0, 1e-6)
	assertNearPtr(t, "KPI 1 prior_pass_rate", summary.MainPassRate.TestLevel.PriorPassRate, 50.0, 1e-6)
	assertNearPtr(t, "KPI 1 delta_pp", summary.MainPassRate.TestLevel.DeltaPP, 400.0/7.0-50.0, 1e-6)

	// KPI 1 Secondary (lane-level):
	// Standard: 3/3 = 100%. Strict (0 retried units, orchestrated only): 1/2 = 50%. Upload-only lanes = 1.
	if summary.MainPassRate.LaneLevel.PassedLanes != 3 || summary.MainPassRate.LaneLevel.TotalLanes != 3 {
		t.Fatalf("KPI 1 lane counts = %d/%d, want 3/3",
			summary.MainPassRate.LaneLevel.PassedLanes, summary.MainPassRate.LaneLevel.TotalLanes)
	}
	assertNearPtr(t, "KPI 1 lane pass_rate", summary.MainPassRate.LaneLevel.PassRate, 100.0, 1e-6)
	if summary.MainPassRate.LaneLevel.StrictPassedLanes != 1 || summary.MainPassRate.LaneLevel.StrictTotalLanes != 2 {
		t.Fatalf("KPI 1 strict lane counts = %d/%d, want 1/2",
			summary.MainPassRate.LaneLevel.StrictPassedLanes, summary.MainPassRate.LaneLevel.StrictTotalLanes)
	}
	assertNearPtr(t, "KPI 1 strict_pass_rate", summary.MainPassRate.LaneLevel.StrictPassRate, 50.0, 1e-6)
	if summary.MainPassRate.LaneCoverage.UploadOnlyLanes != 1 {
		t.Fatalf("KPI 1 upload_only_lanes = %d, want 1", summary.MainPassRate.LaneCoverage.UploadOnlyLanes)
	}

	// KPI 3:
	// pwFlaky (2 commits: main-sha-1, pr-sha-2) + cyFlaky (2 commits: main-sha-2, pr-sha-3) = 2 flaky tests (all in mattermost).
	// pwOnceFlaky (1 commit) excluded, mobDetox (ios pass vs android fail) excluded!
	if summary.FlakyTests.Count != 2 {
		t.Fatalf("KPI 3 flaky count = %d, want 2 (by_app=%+v)", summary.FlakyTests.Count, summary.FlakyTests.ByApp)
	}
	if len(summary.FlakyTests.ByApp) != 1 || summary.FlakyTests.ByApp[0].App != "mattermost" || summary.FlakyTests.ByApp[0].Count != 2 {
		t.Fatalf("KPI 3 by_app = %+v, want [{mattermost 2}]", summary.FlakyTests.ByApp)
	}

	// KPI 5:
	// Completed PR orchestrated durations: [10000, 20000, 30000, 100000] -> sample_count=4, p50=25000, p90=79000.
	// Prior: [50000] -> p50=50000, delta_p50=-25000.
	if summary.E2EDuration.SampleCount != 4 {
		t.Fatalf("KPI 5 sample_count = %d, want 4", summary.E2EDuration.SampleCount)
	}
	assertNearPtr(t, "KPI 5 p50_ms", summary.E2EDuration.P50Ms, 25000.0, 1e-6)
	assertNearPtr(t, "KPI 5 p90_ms", summary.E2EDuration.P90Ms, 79000.0, 1e-6)
	assertNearPtr(t, "KPI 5 delta_p50_ms", summary.E2EDuration.DeltaP50Ms, -25000.0, 1e-6)
	if summary.E2EDuration.LaneCoverage.UploadOnlyLanes != 1 ||
		len(summary.E2EDuration.LaneCoverage.UploadOnlyLaneNames) != 1 ||
		summary.E2EDuration.LaneCoverage.UploadOnlyLaneNames[0] != "desktop-pr-upload" {
		t.Fatalf("KPI 5 upload-only coverage = %+v", summary.E2EDuration.LaneCoverage)
	}

	utcWeekStart := func(ts time.Time) string {
		u := ts.UTC()
		d := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
		offset := (int(d.Weekday()) + 6) % 7
		return d.AddDate(0, 0, -offset).Format("2006-01-02")
	}
	weeklyByStart := make(map[string]kpi.WeeklyPoint, len(summary.WeeklySeries))
	for _, pt := range summary.WeeklySeries {
		weeklyByStart[pt.WeekStart] = pt
	}
	w1Key, w2Key := utcWeekStart(curDayPrevWeek), utcWeekStart(curDay)
	w1, ok := weeklyByStart[w1Key]
	if !ok {
		t.Fatalf("weekly_series missing prior current-window week %s (got=%+v)", w1Key, summary.WeeklySeries)
	}
	if w1.MainTestsTotal != 2 || w1.MainLanesTotal != 1 || w1.E2ESampleCount != 0 {
		t.Fatalf("weekly_series[%s] = %+v, want MainTestsTotal=2 MainLanesTotal=1 E2ESampleCount=0", w1Key, w1)
	}
	assertNearPtr(t, "weekly_series w1 main_test_pass_rate", w1.MainTestPassRate, 50.0, 1e-6)
	w2, ok := weeklyByStart[w2Key]
	if !ok {
		t.Fatalf("weekly_series missing latest current-window week %s (got=%+v)", w2Key, summary.WeeklySeries)
	}
	if w2.MainTestsTotal != 5 || w2.MainLanesTotal != 2 || w2.E2ESampleCount != 4 {
		t.Fatalf("weekly_series[%s] = %+v, want MainTestsTotal=5 MainLanesTotal=2 E2ESampleCount=4", w2Key, w2)
	}
	assertNearPtr(t, "weekly_series w2 main_test_pass_rate", w2.MainTestPassRate, 60.0, 1e-6)

	// ---- Assert platform slicing & mobile non-flaky behavior ----
	mobSummary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?app=mobile&window=30d")
	if mobSummary.E2EDuration.SampleCount != 1 {
		t.Fatalf("mobile e2e sample_count = %d, want 1 (must not double-count ios+android)", mobSummary.E2EDuration.SampleCount)
	}
	assertNearPtr(t, "mobile p50_ms", mobSummary.E2EDuration.P50Ms, 100000.0, 1e-6)
	if mobSummary.FlakyTests.Count != 0 {
		t.Fatalf("mobile flaky count = %d, want 0 (ios pass vs android fail is not flaky)", mobSummary.FlakyTests.Count)
	}
	iosSummary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?app=mobile&platform=ios&window=30d")
	if iosSummary.E2EDuration.SampleCount != 1 {
		t.Fatalf("mobile ios sample_count = %d, want 1", iosSummary.E2EDuration.SampleCount)
	}

	// ---- Assert GET /api/v1/kpi/flaky keyset pagination & sorting ----
	flakyP1 := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d&sort=name_asc&limit=1")
	if flakyP1.Summary.FlakyCount != 2 || flakyP1.Page.TotalCount != 2 || len(flakyP1.Page.Items) != 1 || flakyP1.Page.NextCursor == nil {
		t.Fatalf("flaky page 1 = %+v", flakyP1)
	}
	if flakyP1.Page.Items[0].TestID != pwFlaky.String() {
		t.Fatalf("page 1 sorted name_asc got %s, want %s (%s)", flakyP1.Page.Items[0].FullTitle, pwFlaky, flakyP1.Page.Items[0].TestID)
	}
	flakyP2 := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d&sort=name_asc&limit=1&cursor="+url.QueryEscape(*flakyP1.Page.NextCursor))
	if len(flakyP2.Page.Items) != 1 || flakyP2.Page.Items[0].TestID != cyFlaky.String() {
		t.Fatalf("page 2 sorted name_asc got %+v, want %s", flakyP2.Page.Items, cyFlaky)
	}
}

func TestKPI_IncrementalRefreshIdempotencyConcurrencySweepVerdictDeleteAndPrune(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	apiKey := env.IssueAPIKey(t, "kpi-lifecycle")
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
	if err := kpi.RefreshStaleGroupRollups(ctx, env.Pool, nil, 10); err != nil {
		t.Fatalf("RefreshStaleGroupRollups: %v", err)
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
	// Also confirm secret error_context is never exposed via /kpi/*.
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

	// 5. DELETE /api/v1/reports/{id} recomputes daily and commit rollups cleanly.
	if status := doReq(t, ctx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+gid.String(), apiKey, nil); status != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", status)
	}

	remDaily := countRows(t, ctx, env.Pool, "kpi_daily_lane_metrics")
	remCommit := countRows(t, ctx, env.Pool, "kpi_test_commit_outcomes")
	remExec := countRows(t, ctx, env.Pool, "kpi_daily_test_executions")
	if remDaily != 0 || remCommit != 0 || remExec != 0 {
		t.Fatalf("expected 0 remaining rollups after group delete, got daily=%d commit=%d exec=%d", remDaily, remCommit, remExec)
	}

	// Deleting a missing group returns 404.
	if status := doReq(t, ctx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+uuid.NewString(), apiKey, nil); status != http.StatusNotFound {
		t.Fatalf("delete missing status = %d, want 404", status)
	}
}

func TestKPI_ConcurrentDeleteVsVerdictRefreshLeavesZeroOrphans(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	client := &http.Client{Timeout: 30 * time.Second}
	now := time.Now().UTC()
	apiKey := env.IssueAPIKey(t, "kpi-delete-race")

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
	if status := doReq(t, ctx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+detGID.String(), apiKey, nil); status != http.StatusNoContent {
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
			req.Header.Set("X-API-Key", apiKey)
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

func int64Ptr(v int64) *int64 { return &v }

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
	assertAppFlaky("/kpi/summary?window=14d", summary14d.FlakyTests.ByApp)

	flaky := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d")
	assertAppFlaky("/kpi/flaky?window=14d", flaky.ByApp)
}

func failureFilters(window, repo, stage, lane string) kpi.FilterParams {
	days, _ := kpi.WindowDays(window)
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	day1 := today.AddDate(0, 0, -1)
	day20 := today.AddDate(0, 0, -20)

	// 1. Out-of-window failure (day20) + in-window pass (day1) on the SAME commit (across 2 commits):
	// Must NOT be counted as flaky in window=14d, MUST be counted as flaky in window=30d.
	tSplit := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:split-flaky", "Split > cross-window")
	for i, sha := range []string{"split-sha-1", "split-sha-2"} {
		gOld := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "playwright", Name: "e2e-split", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-split", Commit: sha,
			RunID: fmt.Sprintf("split-old-%d", i), Attempt: "1", Stage: "pr", CreatedAt: day20,
		})
		rOld := insertReport(t, ctx, env.Pool, gOld, "e2e-split", "")
		sOld := insertSuite(t, ctx, env.Pool, rOld, "Split")
		insertCase(t, ctx, env.Pool, sOld, tSplit, "cross-window", "failed", 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gOld)

		gNew := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "playwright", Name: "e2e-split", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-split", Commit: sha,
			RunID: fmt.Sprintf("split-new-%d", i), Attempt: "1", Stage: "pr", CreatedAt: day1,
		})
		rNew := insertReport(t, ctx, env.Pool, gNew, "e2e-split", "")
		sNew := insertSuite(t, ctx, env.Pool, rNew, "Split")
		insertCase(t, ctx, env.Pool, sNew, tSplit, "cross-window", "passed", 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gNew)
	}

	flaky14 := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d")
	if flaky14.Summary.FlakyCount != 0 {
		t.Fatalf("14d flaky count = %d, want 0 (out-of-window fail must not leak into 14d)", flaky14.Summary.FlakyCount)
	}
	flaky30 := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=30d")
	if flaky30.Summary.FlakyCount != 1 {
		t.Fatalf("30d flaky count = %d, want 1", flaky30.Summary.FlakyCount)
	}

	// 2. Mixed lane (1 orchestrated + 1 upload-only run on the same lane):
	// UploadOnlyLanes must be 0 and UploadOnlyLaneNames must be empty.
	gMixOrch := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-mixed", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "mix-sha-1",
		RunID: "mix-1", Attempt: "1", Stage: "main", CreatedAt: day1, DurMs: int64Ptr(15000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: "mattermost/mattermost", Commit: "mix-sha-1", RunID: "mix-1",
		Name: "e2e-mixed", Attempt: "1", Status: "completed", StartedAt: day1,
	})
	mustRefresh(t, ctx, env.Pool, gMixOrch)

	gMixUp := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-mixed", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "main", Commit: "mix-sha-2",
		RunID: "mix-2", Attempt: "1", Stage: "main", CreatedAt: day1,
	})
	mustRefresh(t, ctx, env.Pool, gMixUp)

	sum := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=7d&lane=e2e-mixed")
	if sum.LaneCoverage.TotalLanes != 1 ||
		sum.LaneCoverage.OrchestratedLanes != 1 ||
		sum.LaneCoverage.TotalRuns != 2 ||
		sum.LaneCoverage.OrchestratedRuns != 1 ||
		sum.LaneCoverage.UploadOnlyRuns != 1 ||
		sum.LaneCoverage.UploadOnlyLanes != 0 ||
		len(sum.LaneCoverage.UploadOnlyLaneNames) != 0 {
		t.Fatalf("mixed lane coverage = %+v, want total_lanes=1 orchestrated_lanes=1 total_runs=2 orchestrated_runs=1 upload_only_runs=1 upload_only_lanes=0 and empty upload_only_lane_names", sum.LaneCoverage)
	}
}

func assertNearPtr(t *testing.T, label string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %.4f", label, want)
	}
	if math.Abs(*got-want) > tol {
		t.Fatalf("%s = %.6f, want %.6f (tol %.6f)", label, *got, want, tol)
	}
}

func mustRefresh(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID) {
	t.Helper()
	if err := kpi.RefreshGroupRollups(ctx, pool, groupID); err != nil {
		t.Fatalf("RefreshGroupRollups(%s): %v", groupID, err)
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
				"model":        "claude-sonnet",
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

	// ---- Assert /api/v1/kpi/failures?state=all&window=30d ----
	rawFailures := getRaw(t, env.ServerURL+"/api/v1/kpi/failures?state=all&window=30d&sort=occurrences_desc")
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
	detailJSON, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}

	// Verify Resurfaced persists under window=14d as well.
	fail14d := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=14d")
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

	// ---- Assert GET /api/v1/kpi/failures/{oldMergedID} lineage + detail + redaction ----
	rawDetail := getRaw(t, env.ServerURL+"/api/v1/kpi/failures/"+sigOld1.String()+"?window=30d")
	for label, body := range map[string]string{
		"list":   rawFailures,
		"detail": rawDetail,
	} {
		for _, secret := range []string{"s3cretpw", "hunter2", "abc123", "s3cretpass", "s3cretsum", "oncall@example.com"} {
			if strings.Contains(body, secret) {
				t.Fatalf("/kpi %s leaked stored credential %q", label, secret)
			}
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
		detail.LatestVerdict.Model == nil || *detail.LatestVerdict.Model != "claude-sonnet" ||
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

	// ---- Assert 400 and 404 on /kpi/failures/{id} ----
	badResp, err := http.Get(env.ServerURL + "/api/v1/kpi/failures/invalid-uuid") //nolint:gosec
	if err != nil {
		t.Fatalf("GET invalid uuid: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid uuid status = %d, want 400", badResp.StatusCode)
	}

	notFoundResp, err := http.Get(env.ServerURL + "/api/v1/kpi/failures/" + uuid.NewString()) //nolint:gosec
	if err != nil {
		t.Fatalf("GET unknown uuid: %v", err)
	}
	notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown uuid status = %d, want 404", notFoundResp.StatusCode)
	}

	// ---- Assert KPISummaryResponse.recurring_failures & weekly_series[].recurring_failures_count ----
	summary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=30d")
	if summary.RecurringFailures == nil ||
		summary.RecurringFailures.TotalSignatures != failResp.Summary.TotalSignatures ||
		summary.RecurringFailures.ActiveCount != failResp.Summary.ActiveCount ||
		summary.RecurringFailures.ResurfacedCount != failResp.Summary.ResurfacedCount ||
		summary.RecurringFailures.QuietCount != failResp.Summary.QuietCount ||
		summary.RecurringFailures.NotEnoughRunsCount != failResp.Summary.NotEnoughRunsCount ||
		summary.RecurringFailures.TotalOccurrences != failResp.Summary.TotalOccurrences ||
		summary.RecurringFailures.TriagedCount != failResp.Summary.TriagedCount {
		t.Fatalf("summary.recurring_failures = %+v, want %+v", summary.RecurringFailures, failResp.Summary)
	}
	mondayOf := func(dayOffset int) string {
		d := today.AddDate(0, 0, dayOffset)
		u := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
		offset := (int(u.Weekday()) + 6) % 7 // Monday = 0, Sunday = 6
		return u.AddDate(0, 0, -offset).Format("2006-01-02")
	}
	wantWeeklyCanon := map[string]map[uuid.UUID]struct{}{}
	for _, seed := range []struct {
		dayOffset int
		canonID   uuid.UUID
	}{
		{-20, sigCanon},
		{-12, sigResurf},
		{-10, sigQuiet},
		{-9, sigLow},
		{-2, sigCanon},
		{-1, sigResurf},
	} {
		wk := mondayOf(seed.dayOffset)
		if wantWeeklyCanon[wk] == nil {
			wantWeeklyCanon[wk] = map[uuid.UUID]struct{}{}
		}
		wantWeeklyCanon[wk][seed.canonID] = struct{}{}
	}
	hasEmptyWeek := false
	hasNonZeroWeek := false
	for _, wp := range summary.WeeklySeries {
		if wp.RecurringFailuresCount == nil {
			t.Fatalf("weekly_series[%s].recurring_failures_count is nil", wp.WeekStart)
		}
		want := len(wantWeeklyCanon[wp.WeekStart])
		if *wp.RecurringFailuresCount != want {
			t.Fatalf("weekly_series[%s].recurring_failures_count = %d, want %d", wp.WeekStart, *wp.RecurringFailuresCount, want)
		}
		if want == 0 {
			hasEmptyWeek = true
		} else {
			hasNonZeroWeek = true
		}
	}
	if !hasEmptyWeek || !hasNonZeroWeek {
		t.Fatalf("expected both an empty week and a non-zero week in weekly_series: %+v", summary.WeeklySeries)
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

	prList := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?repo=mattermost/mattermost&stage=pr&window=30d")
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

	lassoList := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?lane=e2e-lasso&window=30d")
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

	detail, err := (&kpi.Store{Pool: env.Pool}).QueryFailureDetail(ctx, sigID, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail: %v", err)
	}
	if detail.GroupCount != 2 {
		t.Fatalf("detail group_count = %d, want 2 (one group per run, not per platform)", detail.GroupCount)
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

	// ---- Assert store.QueryTestState ----
	store := &kpi.Store{Pool: env.Pool}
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

	// 400 and 404 checks + permissive query param fallback.
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/v1/tests/not-a-uuid/state", http.StatusBadRequest},
		{"/api/v1/tests/" + uuid.NewString() + "/state", http.StatusNotFound},
		{"/api/v1/tests/" + tKnown.String() + "/state?window=99d", http.StatusOK},
	} {
		resp, gerr := http.Get(env.ServerURL + tc.path) //nolint:gosec
		if gerr != nil {
			t.Fatalf("GET %s: %v", tc.path, gerr)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("GET %s status = %d, want %d (body=%s)", tc.path, resp.StatusCode, tc.want, string(body))
		}
		if tc.want == http.StatusOK {
			var st kpi.TestStateResponse
			if err := json.Unmarshal(body, &st); err != nil {
				t.Fatalf("unmarshal permissive state: %v", err)
			}
			if len(st.Notices) == 0 {
				t.Fatalf("GET %s expected fallback notices", tc.path)
			}
		}
	}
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
}

// ---- test helpers ----

type groupSeed struct {
	Framework string
	Name      string
	Status    string
	Repo      string
	Branch    string
	Commit    string
	RunID     string
	Attempt   string
	PRNum     *int
	Stage     string
	CreatedAt time.Time
	DurMs     *int64
}

type orchSeed struct {
	Repo           string
	Commit         string
	RunID          string
	Name           string
	Attempt        string
	Status         string
	FailCount      int
	HasRetriedUnit bool
	StartedAt      time.Time
}

func int64Ptr(v int64) *int64 { return &v }

func insertTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo, framework, testKey, fullTitle string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tests (repository, framework, test_key, file, full_title)
		VALUES ($1, $2, $3, 'e2e/test.spec.ts', $4)
		RETURNING id
	`, repo, framework, testKey, fullTitle).Scan(&id); err != nil {
		t.Fatalf("insert test %s: %v", testKey, err)
	}
	return id
}

func insertGroup(t *testing.T, ctx context.Context, pool *pgxpool.Pool, s groupSeed) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, total_duration_ms, created_at, updated_at, last_upload_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12, $12)
		RETURNING id
	`, s.Framework, s.Name, s.Status, s.Repo, s.Branch, s.Commit, s.RunID, s.Attempt,
		s.PRNum, s.Stage, s.DurMs, s.CreatedAt).Scan(&id); err != nil {
		t.Fatalf("insert report_group %s/%s: %v", s.Name, s.Commit, err)
	}
	return id
}

// insertGroupRun inserts a group and its orchestration run (same repo/commit/run/name/attempt/status; started at the group's created_at).
func insertGroupRun(t *testing.T, ctx context.Context, pool *pgxpool.Pool, g groupSeed, failCount int, hasRetriedUnit bool) uuid.UUID {
	t.Helper()
	id := insertGroup(t, ctx, pool, g)
	insertOrchRun(t, ctx, pool, orchSeed{
		Repo: g.Repo, Commit: g.Commit, RunID: g.RunID, Name: g.Name, Attempt: g.Attempt,
		Status: g.Status, FailCount: failCount, HasRetriedUnit: hasRetriedUnit, StartedAt: g.CreatedAt,
	})
	return id
}

func insertOrchRun(t *testing.T, ctx context.Context, pool *pgxpool.Pool, s orchSeed) uuid.UUID {
	t.Helper()
	var runID uuid.UUID
	var terminalAt *time.Time
	if s.Status != "in_progress" {
		ts := s.StartedAt.Add(time.Minute)
		terminalAt = &ts
	}
	passCount := 1
	if s.FailCount > 0 {
		passCount = 0
	}
	totalUnits := passCount + s.FailCount
	pendingCount := 0
	if s.Status == "in_progress" {
		pendingCount = 1
		passCount = 0
		totalUnits = 1 + s.FailCount
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO orchestration_runs (
			repository, commit_sha, gh_run_id, name, gh_run_attempt, framework,
			lease_timeout_ms, idle_timeout_ms, status,
			pending_count, completed_pass_count, completed_fail_count, total_units,
			dispatch_units_hash, started_at, last_activity_at, terminal_at, owner_oidc_subject
		) VALUES (
			$1, $2, $3, $4, $5, 'playwright',
			60000, 60000, $6,
			$7, $8, $9, $10,
			'\xdeadbeef'::bytea, $11, $11, $12, 'test-oidc'
		)
		RETURNING id
	`, s.Repo, s.Commit, s.RunID, s.Name, s.Attempt, s.Status,
		pendingCount, passCount, s.FailCount, totalUnits, s.StartedAt, terminalAt).Scan(&runID); err != nil {
		t.Fatalf("insert orchestration_run %s: %v", s.Name, err)
	}
	if s.HasRetriedUnit {
		if _, err := pool.Exec(ctx, `
			INSERT INTO dispatch_units (run_id, dispatch_seq, spec_path, state, lease_count, fail_count, outcome_set_at)
			VALUES ($1, 0, 'e2e/retried.spec.ts', 'completed_pass', 2, 1, $2)
		`, runID, s.StartedAt.Add(time.Minute)); err != nil {
			t.Fatalf("insert retried dispatch_unit: %v", err)
		}
	}
	return runID
}

func insertReport(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID, name, platform string) uuid.UUID {
	t.Helper()
	var plat *string
	if platform != "" {
		plat = &platform
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO reports (report_group_id, name, status, platform)
		VALUES ($1, $2, 'complete', $3)
		RETURNING id
	`, groupID, name, plat).Scan(&id); err != nil {
		t.Fatalf("insert report: %v", err)
	}
	return id
}

func insertSuite(t *testing.T, ctx context.Context, pool *pgxpool.Pool, reportID uuid.UUID, title string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO suites (report_id, title, file, ordinal)
		VALUES ($1, $2, 'e2e/test.spec.ts', 0)
		RETURNING id
	`, reportID, title).Scan(&id); err != nil {
		t.Fatalf("insert suite: %v", err)
	}
	return id
}

func insertReportSuite(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID, name, platform, suiteTitle string) uuid.UUID {
	t.Helper()
	return insertSuite(t, ctx, pool, insertReport(t, ctx, pool, groupID, name, platform), suiteTitle)
}

func insertCase(t *testing.T, ctx context.Context, pool *pgxpool.Pool, suiteID, testID uuid.UUID, title, status string, retry int, project string, ordinal int) {
	t.Helper()
	var proj *string
	if project != "" {
		proj = &project
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, project, ordinal, test_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, suiteID, title, "Suite > "+title, status, retry, proj, ordinal, testID); err != nil {
		t.Fatalf("insert test_case %s: %v", title, err)
	}
}

func insertCaseWithSig(t *testing.T, ctx context.Context, pool *pgxpool.Pool, suiteID, testID, sigID uuid.UUID, title, status string, retry, ordinal int) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, ordinal, test_id, signature_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, suiteID, title, "Suite > "+title, status, retry, ordinal, testID, sigID); err != nil {
		t.Fatalf("insert test_case with sig %s: %v", title, err)
	}
}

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

func getJSON[T any](t *testing.T, url string) T {
	t.Helper()
	raw := getRaw(t, url)
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("unmarshal %s: %v\nbody=%s", url, err, raw)
	}
	return out
}

func assertNearPtr(t *testing.T, label string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %.4f", label, want)
	}
	if math.Abs(*got-want) > tol {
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
	tA := insertTest(t, ctx, env.Pool, repo, "detox", "h:gc-a", "GC > a")
	tB := insertTest(t, ctx, env.Pool, repo, "detox", "h:gc-b", "GC > b")

	seed := func(runID string, age int, platforms map[string]uuid.UUID) {
		t.Helper()
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "detox", Name: "detox-pr", Status: "completed", Repo: repo,
			Branch: "pr-" + runID, Commit: "gc-sha-" + runID, RunID: runID, Attempt: "1",
			Stage: "pr", CreatedAt: now.AddDate(0, 0, -age),
		})
		for platform, testID := range platforms {
			rid := insertReport(t, ctx, env.Pool, gid, "detox-"+platform, platform)
			sid := insertSuite(t, ctx, env.Pool, rid, "GC")
			insertCaseWithSig(t, ctx, env.Pool, sid, testID, sigID, "fail", "failed", 0, 0)
		}
		mustRefresh(t, ctx, env.Pool, gid)
	}
	// G1: test A fails on both platforms. G2 (same day, later): test B fails on iOS only.
	seed("gc-1", 1, map[string]uuid.UUID{"ios": tA, "android": tA})
	seed("gc-2", 1, map[string]uuid.UUID{"ios": tB})

	detail := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sigID.String()+"?window=30d&limit=101")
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
	list := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=30d")
	if len(list.Page.Items) != 1 || list.Page.Items[0].GroupCount != 2 {
		t.Fatalf("list failures = %+v, want 1 row with group_count 2", list.Page.Items)
	}
}
