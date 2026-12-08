package reports

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

func TestRunPageHref(t *testing.T) {
	got := runPageHref("/reports/repo-name/main/b111183/run", "demo-1", "1")
	want := "/reports/repo-name/main/b111183/run?gh_run_id=demo-1&gh_run_attempt=1"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if runPageHref("/reports/x?gh_run_id=old", "new", "2") != "/reports/x?gh_run_id=old" {
		t.Fatal("should not append when gh_run_id present")
	}
}

func TestPassRatePercent(t *testing.T) {
	if passRatePercent(&testStats{Passed: 9, Flaky: 1, Total: 10}, teststatus.RuleLegacy) != 100 {
		t.Fatal("expected 100%")
	}
	if got := passRatePercent(&testStats{Passed: 8, Flaky: 1, Failed: 1, Skipped: 5, Total: 15}, teststatus.RuleLegacy); got != 60 {
		t.Fatalf("legacy passRatePercent with skipped = %d, want 60", got)
	}
	if got := passRatePercent(&testStats{Skipped: 4, Total: 4}, teststatus.RuleLegacy); got != 0 {
		t.Fatalf("legacy passRatePercent all skipped = %d, want 0", got)
	}

	if passRatePercent(&testStats{Passed: 9, Flaky: 1, Total: 10}, teststatus.RuleShared) != 100 {
		t.Fatal("shared expected 100%")
	}
	if got := passRatePercent(&testStats{Passed: 8, Flaky: 1, Failed: 1, Skipped: 5, Total: 15}, teststatus.RuleShared); got != 90 {
		t.Fatalf("shared passRatePercent with skipped = %d, want 90", got)
	}
	if got := passRatePercent(&testStats{Skipped: 4, Total: 4}, teststatus.RuleShared); got != -1 {
		t.Fatalf("shared passRatePercent all skipped = %d, want -1", got)
	}
}

func TestParseProjectedTestStats(t *testing.T) {
	raw, err := json.Marshal(groupStats{
		TotalCases: 10,
		Passed:     8,
		Failed:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	stats := parseProjectedTestStats(raw)
	if stats == nil || stats.Total != 10 || stats.Failed != 2 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestGroupProjectionRowIsLive(t *testing.T) {
	live := groupProjectionRow{Orch: &orchestrationSummary{Status: "in_progress"}}
	if !live.isLiveHomeRun() {
		t.Fatal("expected live")
	}
	done := groupProjectionRow{Orch: &orchestrationSummary{Status: "completed"}, Status: "complete"}
	if done.isLiveHomeRun() {
		t.Fatal("expected static")
	}
}

func TestMergeOrchestrationTestsIntoStats(t *testing.T) {
	stats := groupStats{TotalCases: 0}
	merged := mergeOrchestrationTestsIntoStats(stats, &orchestrationSummary{
		Tests: &orchestrationTestCounts{Total: 10, Passed: 9, Failed: 1},
	})
	if merged.TotalCases != 10 || merged.Failed != 1 {
		t.Fatalf("merged=%+v", merged)
	}
	keep := mergeOrchestrationTestsIntoStats(groupStats{TotalCases: 5, Passed: 5}, &orchestrationSummary{
		Tests: &orchestrationTestCounts{Total: 10},
	})
	if keep.TotalCases != 5 {
		t.Fatal("shard stats should win")
	}
}

func TestRefreshStaleGroupSummariesNoPool(t *testing.T) {
	if err := RefreshStaleGroupSummaries(context.Background(), nil, nil, 10); err != nil {
		t.Fatal(err)
	}
}

// TestBackfillSummariesDev mutates a real DB; opt-in only.
func TestBackfillSummariesDev(t *testing.T) {
	if os.Getenv("TSIO_ALLOW_BACKFILL_TEST") != "1" {
		t.Skip("set TSIO_ALLOW_BACKFILL_TEST=1 to run this mutating test")
	}
	url := os.Getenv("TSIO_DATABASE_URL")
	if url == "" {
		t.Skip("TSIO_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Skip("database unavailable:", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Skip("database unavailable:", err)
	}
	for i := 0; i < 20; i++ {
		if err := RefreshStaleGroupSummaries(ctx, pool, nil, 100); err != nil {
			t.Fatal(err)
		}
		var remaining int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM report_groups
			 WHERE last_summary_at IS NULL OR test_stats_json IS NULL
		`).Scan(&remaining); err != nil {
			t.Fatal(err)
		}
		if remaining == 0 {
			return
		}
	}
	t.Fatal("stale summaries remain after backfill")
}

func TestToHomeStaticRun(t *testing.T) {
	rate := 80
	e := runEntry{
		ReportID:   "id",
		Repository: "org/repo-name",
		Name:       "run",
		Branch:     "main",
		ShortSHA:   "abc1234",
		Status:     "complete",
		CreatedAt:  "2026-01-01T00:00:00Z",
		URLPath:    "/reports/repo-name/main/abc1234/run",
		GHRunID:    "run-1",
		TestStats:  &testStats{Total: 5, Passed: 4, Failed: 1},
	}
	row := toHomeStaticRun(e, teststatus.RuleLegacy)
	if row.RepositoryName != "repo-name" || !row.HasFailed {
		t.Fatalf("row=%+v", row)
	}
	if row.PassRate == nil || *row.PassRate != rate {
		t.Fatalf("pass rate=%v want %d", row.PassRate, rate)
	}
}

func TestBuildHomeStaticRunsQueries_SelectsWholeRunsOnFilter(t *testing.T) {
	countSQL, listSQL, countArgs, listArgs := buildHomeStaticRunsQueries(
		25, 0, "mattermost/mattermost", "", RunFilterParams{Status: runStatusFailed},
	)
	if len(countArgs) != 1 || len(listArgs) != 3 {
		t.Fatalf("unexpected arg counts: count=%v list=%v", countArgs, listArgs)
	}
	if !strings.Contains(countSQL, "matched_runs") || !strings.Contains(countSQL, "HAVING BOOL_OR(") {
		t.Fatalf("expected run-level matched_runs HAVING in countSQL:\n%s", countSQL)
	}
	if !strings.Contains(listSQL, "JOIN paged p ON p.run_key = br.run_key") {
		t.Fatalf("expected listSQL to reload all base_runs groups for paged run_keys:\n%s", listSQL)
	}
	// base_runs itself must NOT filter by status before run grouping.
	baseSection := strings.Split(listSQL, "matched_runs AS")[0]
	if strings.Contains(baseSection, "is_red") || strings.Contains(baseSection, "failed_cases") {
		t.Fatalf("status predicate must not filter base_runs before grouping:\n%s", baseSection)
	}
}
