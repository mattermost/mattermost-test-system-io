//go:build e2e
// +build e2e

package kpiredesign

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func httpGetBody(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec // test server URL
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body %s: %v", url, err)
	}
	return resp.StatusCode, string(raw)
}

func TestKpiRedesignFixtures(t *testing.T) {
	ctx := context.Background()
	refNow := time.Date(2026, 11, 30, 9, 42, 0, 0, time.UTC)

	t.Run("EmptyDB", func(t *testing.T) {
		env := testenv.Start(t, testenv.WithReaperDisabled())
		manifest, err := SeedEmpty(ctx, env.Pool)
		if err != nil {
			t.Fatalf("SeedEmpty: %v", err)
		}
		if manifest.GroupCount != 0 {
			t.Fatalf("expected 0 groups, got %d", manifest.GroupCount)
		}
		for _, ep := range []string{
			"/api/v1/kpi/summary?window=30d",
			"/api/v1/kpi/flaky?window=30d",
			"/api/v1/kpi/prs/red?window=30d",
			"/api/v1/kpi/failures?window=30d",
		} {
			code, _ := httpGetBody(t, env.ServerURL+ep)
			if code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d", ep, code)
			}
		}

		// Verify 000040_kpi_targets seeded metrics & effective_from match E2E constants.
		if manifest.HasKpiTargets {
			rows, err := env.Pool.Query(ctx, `SELECT metric, effective_from::text FROM kpi_targets WHERE repository = ''`)
			if err != nil {
				t.Fatalf("query kpi_targets: %v", err)
			}
			defer rows.Close()
			got := map[string]string{}
			for rows.Next() {
				var metric, eff string
				if err := rows.Scan(&metric, &eff); err != nil {
					t.Fatalf("scan kpi_targets: %v", err)
				}
				got[metric] = eff
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("kpi_targets rows err: %v", err)
			}
			for _, metric := range []string{
				"main_pass_rate",
				"first_try_test_rate",
				"pr_false_red_rate",
				"flaky_test_rate",
				"pr_run_time_p50_ms",
			} {
				if got[metric] != "2026-01-01" {
					t.Fatalf("kpi_targets[%s] effective_from = %q, want 2026-01-01", metric, got[metric])
				}
			}
		}
	})

	t.Run("SingleRun", func(t *testing.T) {
		env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithKPINow(func() time.Time { return refNow }))
		manifest, err := SeedSingleRun(ctx, env.Pool, refNow)
		if err != nil {
			t.Fatalf("SeedSingleRun: %v", err)
		}
		if manifest.GroupCount != 1 || manifest.RefreshGroupCount != 1 {
			t.Fatalf("unexpected single-run manifest counts: %+v", manifest)
		}

		var rollupCount int
		if err := env.Pool.QueryRow(ctx, `SELECT count(*) FROM kpi_group_rollups WHERE is_all_platforms`).Scan(&rollupCount); err != nil {
			t.Fatalf("count rollups: %v", err)
		}
		if rollupCount != 1 {
			t.Fatalf("expected 1 group rollup, got %d", rollupCount)
		}

		for _, ep := range []string{
			"/api/v1/kpi/summary?window=30d",
			"/api/v1/kpi/failures?window=30d",
		} {
			code, _ := httpGetBody(t, env.ServerURL+ep)
			if code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d", ep, code)
			}
		}
	})

	t.Run("Seeded90DayMultiRepo", func(t *testing.T) {
		env := testenv.Start(t, testenv.WithReaperDisabled(), testenv.WithKPINow(func() time.Time { return refNow }))
		manifest, err := Seed90DayMultiRepo(ctx, env.Pool, refNow)
		if err != nil {
			t.Fatalf("Seed90DayMultiRepo: %v", err)
		}
		if manifest.GroupCount < 50 {
			t.Fatalf("expected >= 50 groups in 90d fixture, got %d", manifest.GroupCount)
		}

		// Verify orchestrated vs unorchestrated repo split in kpi_group_rollups
		var webOrch, mobileOrch, desktopOrch int
		if err := env.Pool.QueryRow(ctx, `
			SELECT
				count(*) FILTER (WHERE repository = $1 AND has_orchestration),
				count(*) FILTER (WHERE repository = $2 AND has_orchestration),
				count(*) FILTER (WHERE repository = $3 AND has_orchestration)
			FROM kpi_group_rollups
			WHERE is_all_platforms
		`, RepoWebServer, RepoMobile, RepoDesktop).Scan(&webOrch, &mobileOrch, &desktopOrch); err != nil {
			t.Fatalf("query orchestration split: %v", err)
		}
		if webOrch == 0 {
			t.Fatalf("expected orchestrated rollups for %s", RepoWebServer)
		}
		if mobileOrch != 0 || desktopOrch != 0 {
			t.Fatalf("expected unorchestrated rollups for mobile/desktop, got mobile=%d desktop=%d", mobileOrch, desktopOrch)
		}

		// Verify empty UTC Monday gap week has 0 rows in kpi_daily_lane_metrics
		gapStart, err := time.Parse("2006-01-02", manifest.GapWeekStart)
		if err != nil {
			t.Fatalf("parse GapWeekStart %q: %v", manifest.GapWeekStart, err)
		}
		var gapRows int
		if err := env.Pool.QueryRow(ctx, `
			SELECT count(*) FROM kpi_daily_lane_metrics
			WHERE metric_date >= $1 AND metric_date < $2
		`, gapStart.Format("2006-01-02"), gapStart.AddDate(0, 0, 7).Format("2006-01-02")).Scan(&gapRows); err != nil {
			t.Fatalf("query gap week rows: %v", err)
		}
		if gapRows != 0 {
			t.Fatalf("expected 0 rows in empty UTC Monday gap week %s, got %d", manifest.GapWeekStart, gapRows)
		}

		// Verify platform-split test is NOT marked mixed/flaky across platforms
		var mixedCount int
		if err := env.Pool.QueryRow(ctx, `
			SELECT count(*) FROM kpi_test_commit_outcomes
			WHERE test_id = $1 AND is_mixed
		`, manifest.TestIDs["mobile_platform_split"]).Scan(&mixedCount); err != nil {
			t.Fatalf("query platform split mixedCount: %v", err)
		}
		if mixedCount != 0 {
			t.Fatalf("expected mobile_platform_split not to be mixed/flaky, got %d", mixedCount)
		}

		// Verify GET /api/v1/kpi/overview?window=90d enforces empty gap week null semantics
		// across both overall and every by_repo series (including flaky_test_rate == nil).
		ovEp := "/api/v1/kpi/overview?window=90d"
		ovCode, ovRaw := httpGetBody(t, env.ServerURL+ovEp)
		if ovCode != http.StatusOK {
			t.Fatalf("GET %s: expected 200, got %d (%s)", ovEp, ovCode, ovRaw)
		}
		if strings.Contains(ovRaw, manifest.SentinelSecret) {
			t.Fatalf("GET %s leaked error_context sentinel marker!", ovEp)
		}
		var ovResp kpi.OverviewResponse
		if err := json.Unmarshal([]byte(ovRaw), &ovResp); err != nil {
			t.Fatalf("unmarshal %s: %v", ovEp, err)
		}
		if ovResp.WeeklyTrends.Data == nil {
			t.Fatalf("GET %s: expected non-nil weekly_trends.data, err=%+v", ovEp, ovResp.WeeklyTrends.Error)
		}
		var foundOverallGap bool
		for _, pt := range ovResp.WeeklyTrends.Data.Overall {
			if pt.WeekStart != manifest.GapWeekStart {
				continue
			}
			foundOverallGap = true
			if pt.HasActivity || pt.MainPassRate != nil || pt.FlakyTestRate != nil || pt.FlakyTestCount != nil || pt.FlakyTestsTotal != nil {
				t.Fatalf("overall gap week %s expected inactive with nil metrics, got %+v", manifest.GapWeekStart, pt)
			}
		}
		if !foundOverallGap {
			t.Fatalf("overall weekly_trends missing gap week %s", manifest.GapWeekStart)
		}
		if len(ovResp.WeeklyTrends.Data.ByRepo) == 0 {
			t.Fatalf("expected non-empty weekly_trends.by_repo in 90d fixture")
		}
		for _, repoSeries := range ovResp.WeeklyTrends.Data.ByRepo {
			var foundRepoGap bool
			for _, pt := range repoSeries.Series {
				if pt.WeekStart != manifest.GapWeekStart {
					continue
				}
				foundRepoGap = true
				if pt.HasActivity || pt.MainPassRate != nil || pt.FlakyTestRate != nil || pt.FlakyTestCount != nil || pt.FlakyTestsTotal != nil {
					t.Fatalf("by_repo[%s] gap week %s expected HasActivity=false and nil rates, got %+v", repoSeries.Repository, manifest.GapWeekStart, pt)
				}
			}
			if !foundRepoGap {
				t.Fatalf("by_repo[%s] missing gap week %s", repoSeries.Repository, manifest.GapWeekStart)
			}
		}

		// Verify all current KPI endpoints return 200 and zero secret leakage
		endpoints := []string{
			"/api/v1/kpi/summary?window=90d",
			"/api/v1/kpi/flaky?window=90d",
			"/api/v1/kpi/prs/red?window=90d",
			"/api/v1/kpi/failures?window=90d",
			"/api/v1/kpi/failures/" + manifest.SignatureIDs["interactive_dialog_1"].String() + "?window=90d",
			"/api/v1/kpi/tests/" + manifest.TestIDs["flaky_ongoing"].String() + "?window=30d",
			"/api/v1/tests/" + manifest.TestIDs["flaky_ongoing"].String() + "/state?window=90d",
		}
		for _, ep := range endpoints {
			code, body := httpGetBody(t, env.ServerURL+ep)
			if code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d (%s)", ep, code, body)
			}
			if strings.Contains(body, manifest.SentinelSecret) {
				t.Fatalf("GET %s leaked error_context sentinel marker!", ep)
			}
		}

		// Verify /api/v1/kpi/flaky pagination (> 25 items, keyset page 2, non-empty new/ongoing/fixed)
		for _, win := range []string{"14d", "90d"} {
			ep1 := "/api/v1/kpi/flaky?window=" + win
			code, raw1 := httpGetBody(t, env.ServerURL+ep1)
			if code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d (%s)", ep1, code, raw1)
			}
			var page1 kpi.FlakyIndexResponse
			if err := json.Unmarshal([]byte(raw1), &page1); err != nil {
				t.Fatalf("unmarshal %s: %v", ep1, err)
			}
			if page1.Page.TotalCount < 30 {
				t.Fatalf("%s: expected TotalCount >= 30 (> 25), got %d", ep1, page1.Page.TotalCount)
			}
			if len(page1.Page.Items) != 25 {
				t.Fatalf("%s: expected 25 items on page 1, got %d", ep1, len(page1.Page.Items))
			}
			if !page1.Page.HasNext || page1.Page.NextCursor == nil || *page1.Page.NextCursor == "" {
				t.Fatalf("%s: expected HasNext=true and non-empty NextCursor, got has_next=%v cursor=%v",
					ep1, page1.Page.HasNext, page1.Page.NextCursor)
			}
			if page1.Summary.NewCount < 1 || page1.Summary.OngoingCount < 1 || page1.Summary.FixedCount < 1 {
				t.Fatalf("%s: expected new/ongoing/fixed counts >= 1, got new=%d ongoing=%d fixed=%d",
					ep1, page1.Summary.NewCount, page1.Summary.OngoingCount, page1.Summary.FixedCount)
			}

			ep2 := ep1 + "&limit=25&cursor=" + url.QueryEscape(*page1.Page.NextCursor)
			code2, raw2 := httpGetBody(t, env.ServerURL+ep2)
			if code2 != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d (%s)", ep2, code2, raw2)
			}
			var page2 kpi.FlakyIndexResponse
			if err := json.Unmarshal([]byte(raw2), &page2); err != nil {
				t.Fatalf("unmarshal %s: %v", ep2, err)
			}
			if len(page2.Page.Items) < 5 {
				t.Fatalf("%s: expected >= 5 items on page 2, got %d", ep2, len(page2.Page.Items))
			}
			seenIDs := make(map[string]struct{}, len(page1.Page.Items))
			for _, it := range page1.Page.Items {
				seenIDs[it.TestID] = struct{}{}
			}
			for _, it := range page2.Page.Items {
				if _, dup := seenIDs[it.TestID]; dup {
					t.Fatalf("%s: duplicate TestID %s across pages 1 and 2", ep2, it.TestID)
				}
			}
		}

		// Verify /api/v1/kpi/tests/{id} returns >= 30 run history entries for flaky_ongoing
		testEp := "/api/v1/kpi/tests/" + manifest.TestIDs["flaky_ongoing"].String()
		codeT, rawT := httpGetBody(t, env.ServerURL+testEp)
		if codeT != http.StatusOK {
			t.Fatalf("GET %s: expected 200, got %d (%s)", testEp, codeT, rawT)
		}
		var detail kpi.TestDetailResponse
		if err := json.Unmarshal([]byte(rawT), &detail); err != nil {
			t.Fatalf("unmarshal %s: %v", testEp, err)
		}
		if len(detail.RunHistory) < 30 || len(detail.RecentRuns) < 30 {
			t.Fatalf("GET %s: expected >= 30 run_history and recent_runs, got run_history=%d recent_runs=%d",
				testEp, len(detail.RunHistory), len(detail.RecentRuns))
		}

		// Verify /api/v1/kpi/failures surfaces the 2-signature interactive_dialog shared_root_causes cluster
		failEp := "/api/v1/kpi/failures?window=90d"
		codeF, rawF := httpGetBody(t, env.ServerURL+failEp)
		if codeF != http.StatusOK {
			t.Fatalf("GET %s: expected 200, got %d (%s)", failEp, codeF, rawF)
		}
		var failIdx kpi.FailuresIndexResponse
		if err := json.Unmarshal([]byte(rawF), &failIdx); err != nil {
			t.Fatalf("unmarshal %s: %v", failEp, err)
		}
		var hasDialogCluster bool
		for _, grp := range failIdx.SharedRootCauses {
			if grp.Token == "interactive_dialog" && grp.SignatureCount >= 2 {
				hasDialogCluster = true
				break
			}
		}
		if !hasDialogCluster {
			t.Fatalf("expected interactive_dialog shared_root_causes cluster with >=2 signatures, got %+v", failIdx.SharedRootCauses)
		}

		// Verify unknown repo fallback display_name + cross-repo platforms, unsettled <24h exclusion,
		// test fixed state across windows, and PR #10402 pr_specific attribution.
		store := &kpi.Store{Pool: env.Pool, Now: func() time.Time { return refNow }}
		sq30, _ := kpi.ParseKPIEndpointQuery("window=30d", refNow, kpi.AllowlistOptions{DefaultWindow: kpi.Window30d})
		unknownRepoResp, err := store.QueryRepoDetail(ctx, "invalid/repo", sq30.Filters)
		if err != nil {
			t.Fatalf("QueryRepoDetail(invalid/repo): %v", err)
		}
		if unknownRepoResp.Header.Data == nil || unknownRepoResp.Header.Data.DisplayName != "All repositories" {
			t.Fatalf("expected DisplayName = %q, got %+v", "All repositories", unknownRepoResp.Header.Data)
		}
		if len(unknownRepoResp.Header.Data.AvailablePlatforms) == 0 {
			t.Fatalf("expected cross-repo AvailablePlatforms on unknown repo fallback, got %v", unknownRepoResp.Header.Data.AvailablePlatforms)
		}

		falseRedResp, err := store.QueryFalseRed(ctx, sq30.Filters, "", "")
		if err != nil {
			t.Fatalf("QueryFalseRed: %v", err)
		}
		for _, item := range falseRedResp.FalseReds.Items {
			if !item.Settled || item.GHPRNumber == manifest.PRNumbers["unsettled_red"] {
				t.Fatalf("expected unsettled <24h PR #%d to be excluded from false_reds.items, got %+v",
					manifest.PRNumbers["unsettled_red"], item)
			}
		}

		for _, win := range []string{"30d", "7d"} {
			sqWin, _ := kpi.ParseKPIEndpointQuery("window="+win, refNow, kpi.AllowlistOptions{DefaultWindow: kpi.Window30d})
			fixedDetail, err := store.QueryTestDetail(ctx, manifest.TestIDs["flaky_fixed"], sqWin.Filters)
			if err != nil {
				t.Fatalf("QueryTestDetail(flaky_fixed, %s): %v", win, err)
			}
			if fixedDetail.State != kpi.TestStateFixed || fixedDetail.IsFlaky {
				t.Fatalf("window=%s flaky_fixed state=(%q, %v), want (fixed, false)", win, fixedDetail.State, fixedDetail.IsFlaky)
			}
		}

		prSpecCode, prSpecRaw := httpGetBody(t, env.ServerURL+"/api/v1/reports/grouped?repository="+url.QueryEscape(RepoMobile)+"&event=pr&status=failed&cause=pr_specific")
		if prSpecCode != http.StatusOK {
			t.Fatalf("GET /api/v1/reports/grouped pr_specific status=%d body=%s", prSpecCode, prSpecRaw)
		}
		if !strings.Contains(prSpecRaw, `"gh_pr_number":10402`) {
			t.Fatalf("expected PR #10402 in pr_specific grouped reports, got %s", prSpecRaw)
		}
	})
}
