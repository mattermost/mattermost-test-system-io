package htmlpage

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }
func strPtr(v string) *string     { return &v }

func TestRenderKPIOverview_PopulatedAndGuardrails(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	rate := 18.5
	priorRate := 21.0
	deltaPP := -2.5
	testRate := 94.2
	testDelta := 1.4
	laneRate := 88.0
	strictRate := 82.0
	p50 := 860000.0
	p90 := 1685000.0
	p50Delta := -45000.0
	flakyDelta := -2
	runCov := 75.0
	testCov := 80.0
	reuseRate := 50.0
	compRate := 90.0
	rate1k := 20.0
	delta1k := 5.0
	recCount := 3

	params, err := kpi.ParseFailuresParams(url.Values{
		"app":      {"mattermost"},
		"repo":     {"mattermost/mattermost"},
		"stage":    {"pr"},
		"lane":     {"e2e-pr"},
		"platform": {"linux"},
		"window":   {"14d"},
		"sort":     {kpi.SortRateDesc},
		"page":     {"2"},
	}, now)
	if err != nil {
		t.Fatalf("ParseFailuresParams: %v", err)
	}

	opts := kpi.FilterOptions{
		Repos:     []string{"mattermost/mattermost"},
		Lanes:     []string{"e2e-pr"},
		Platforms: []string{"linux"},
	}

	summary := kpi.SummaryResponse{
		Filters: params,
		LaneCoverage: kpi.LaneCoverage{
			TotalLanes:        2,
			OrchestratedLanes: 1,
			UploadOnlyLanes:   1,
			TotalRuns:         42,
			Notes:             []string{"Upload-only lanes lack lease retry history."},
		},
		MainPassRate: kpi.MainPassRate{
			TestLevel: kpi.TestLevelPassRate{
				PassRate:           &testRate,
				DeltaPP:            &testDelta,
				FirstAttemptPassed: 942,
				TotalTests:         1000,
			},
			LaneLevel: kpi.LaneLevelPassRate{
				PassRate:             &laneRate,
				PassedLanes:          22,
				TotalLanes:           25,
				StrictPassRate:       &strictRate,
				StrictPassedLanes:    20,
				StrictTotalLanes:     25,
				UploadOnlyLanesCount: 1,
			},
			LaneCoverage: kpi.LaneCoverage{TotalLanes: 2, OrchestratedLanes: 1, UploadOnlyLanes: 1, TotalRuns: 25},
		},
		PRFalseRed: &kpi.PRFalseRedSummary{
			IsLowerBound:         true,
			RateQualifier:        "at least",
			SettledAfterHours:    24,
			FalseRedRate:         &rate,
			PriorFalseRedRate:    &priorRate,
			DeltaPP:              &deltaPP,
			SettledRedLanes:      200,
			SettledFalseRedLanes: 37,
			PriorSettledRedLanes: 150,
			UnsettledRedLanes:    5,
		},
		FlakyTests: kpi.FlakySummary{
			WindowDays:      14,
			MinFlakyCommits: 2,
			Count:           7,
			Delta:           &flakyDelta,
			ByApp:           []kpi.AppFlakyCount{{App: "mattermost", Count: 5, Delta: intPtr(-1)}, {App: "mobile", Count: 2, Delta: intPtr(-1)}},
		},
		E2EDuration: kpi.E2EDurationSummary{
			P50Ms:        &p50,
			DeltaP50Ms:   &p50Delta,
			P90Ms:        &p90,
			SampleCount:  18,
			LaneCoverage: kpi.LaneCoverage{TotalLanes: 1, OrchestratedLanes: 1, TotalRuns: 18},
		},
		RecurringFailures: &kpi.RecurringFailuresSummary{
			TotalSignatures:    4,
			ActiveCount:        1,
			ResurfacedCount:    1,
			QuietCount:         1,
			NotEnoughRunsCount: 1,
			TotalOccurrences:   29,
			TriagedCount:       2,
		},
		Triage: &kpi.TriageSummary{
			RunCoverageRate:        &runCov,
			FailedRunsCount:        8,
			TriagedRunsCount:       6,
			TestCoverageRate:       &testCov,
			FailedTestOccurrences:  10,
			TriagedTestOccurrences: 8,
			VerdictReuseRate:       &reuseRate,
			VerdictsTotal:          6,
			VerdictsReused:         3,
			LabelMix:               []kpi.TriageLabelMix{{Label: "flaky-infra", Count: 4, Share: 66.7}, {Label: "product-bug", Count: 2, Share: 33.3}},
			RunCompletion: kpi.RunCompletionSummary{
				TotalRuns:      10,
				CompletedRuns:  8,
				IncompleteRuns: 1,
				TimedOutRuns:   1,
				CompletionRate: &compRate,
			},
			PRRunCompletion: &kpi.RunCompletionSummary{
				TotalRuns:      10,
				CompletedRuns:  8,
				IncompleteRuns: 1,
				TimedOutRuns:   1,
				CompletionRate: &compRate,
			},
		},
		WeeklySeries: []kpi.WeeklyPoint{
			{
				WeekStart:              "2026-11-16",
				MainTestPassRate:       &testRate,
				MainLanePassRate:       &laneRate,
				PRFalseRedRate:         &rate,
				FlakyTestCount:         7,
				RecurringFailuresCount: &recCount,
				E2EP50Ms:               &p50,
				TriageCoverageRate:     &runCov,
				MainTestsTotal:         500,
			},
		},
	}

	failures := kpi.FailuresResponse{
		Filters: params,
		Summary: *summary.RecurringFailures,
		Pagination: kpi.Pagination{
			Page:       2,
			Limit:      50,
			Total:      120,
			TotalPages: 3,
		},
		Failures: []kpi.RecurringFailureRow{
			{
				SignatureID:        "019a1234-5678-7abc-8def-0123456789ab",
				ErrorClass:         strPtr("TimeoutError"),
				NormalizedMessage:  "waiting for selector #btn",
				TopFrame:           strPtr("e2e/login.spec.ts:42"),
				State:              kpi.FailureStateQuiet,
				QuietDays:          intPtr(9),
				OccurrenceCount:    12,
				GroupCount:         5,
				AffectedTestCount:  2,
				AffectedTestRuns:   600,
				RatePer1k:          &rate1k,
				DeltaRatePer1k:     &delta1k,
				LastSeenAt:         now.Add(-9 * 24 * time.Hour),
				Repositories:       []string{"mattermost/mattermost"},
				LatestVerdictLabel: strPtr("flaky-infra"),
			},
			{
				SignatureID:       "019a1234-5678-7abc-8def-0123456789ac",
				NormalizedMessage: "network connection reset",
				State:             kpi.FailureStateResurfaced,
				OccurrenceCount:   4,
				GroupCount:        2,
				AffectedTestCount: 1,
				LastSeenAt:        now.Add(-2 * time.Hour),
			},
		},
	}

	page := BuildKPIOverviewPage(SiteInfo{ServerVersion: "0.16.0"}, opts, summary, failures, now)
	htmlBytes, err := RenderKPIOverview(page)
	if err != nil {
		t.Fatalf("RenderKPIOverview: %v", err)
	}
	s := string(htmlBytes)

	for _, want := range []string{
		`href="/reports"`,
		`href="/kpi`,
		`class="site-nav-link is-active">KPIs</a>`,
		`88.0%`,
		`94.2%`,
		`No CI retests`,
		`18.5%`,
		`Down 2.5 pts`,
		`Confirmed same-commit reruns turning green across settled (&gt;24h old) red PR runs (including failures resolved on a newer commit); lower bound.`,
		`Last 14d`,
		`Active (2)`,
		`All (4)`,
		`show=all`,
		`14m 20s`,
		`28m 5s`,
		`90.0%`,
		`1 timed out`,
		`Quiet (9d)`,
		`Resurfaced`,
		`Flaky tests`,
		`/kpi/failures/019a1234-5678-7abc-8def-0123456789ab?`,
		`app=mattermost`,
		`window=14d`,
		`sort=rate_desc`,
		`page=3`,
		`html.dark .kpi-card`,
		`@media (max-width: 639px)`,
		`@media (min-width: 640px) and (max-width: 1023px)`,
		`@media (min-width: 1024px)`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("RenderKPIOverview missing %q", want)
		}
	}
	if !strings.Contains(page.ShowAllHref, `show=all`) {
		t.Fatalf("ShowAllHref = %q, want show=all included", page.ShowAllHref)
	}

	for _, forbid := range []string{
		`id="connection-status"`,
		`[data-theme="dark"]`,
		`Fixed`,
		`error_context`,
		`No blended cross-repo averages`,
	} {
		if strings.Contains(s, forbid) {
			t.Fatalf("RenderKPIOverview must not contain %q", forbid)
		}
	}
	if strings.Contains(strings.ToLower(s), "blocked") {
		t.Fatal("RenderKPIOverview must not contain 'blocked'")
	}

	// Verify /kpi/prs and /kpi/flaky sub-tab links preserve filters cleanly.
	if !strings.Contains(s, `href="/kpi/prs?app=mattermost&amp;lane=e2e-pr&amp;platform=linux&amp;repo=mattermost%2Fmattermost&amp;stage=pr&amp;window=14d"`) {
		t.Fatalf("expected PR E2E sub-tab link to preserve filters without sort/page, got HTML snippet: %s", s)
	}
	if !strings.Contains(s, `href="/kpi/flaky?app=mattermost&amp;lane=e2e-pr&amp;platform=linux&amp;repo=mattermost%2Fmattermost&amp;stage=pr"`) {
		t.Fatalf("expected Flaky sub-tab link to preserve filters with 14d default omitted, got HTML snippet: %s", s)
	}
}

func TestRenderKPIOverview_EmptyAndZeroDenominators(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	params, err := kpi.ParseFailuresParams(url.Values{}, now)
	if err != nil {
		t.Fatal(err)
	}
	page := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{}, kpi.SummaryResponse{
		Filters: params,
		WeeklySeries: []kpi.WeeklyPoint{
			{WeekStart: "2026-11-16", RecurringFailuresCount: intPtr(0)},
		},
	}, kpi.FailuresResponse{Filters: params}, now)
	htmlBytes, err := RenderKPIOverview(page)
	if err != nil {
		t.Fatal(err)
	}
	s := string(htmlBytes)
	for _, want := range []string{
		`Repository Health Scorecard`,
		`No data`,
		`No test runs recorded in this time window.`,
		`No active failure patterns`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("empty KPI overview missing %q", want)
		}
	}
}

func TestRenderKPIPRs_PopulatedAndEmpty(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	params, err := kpi.ParsePRsRedParams(url.Values{
		"app":    {"mattermost"},
		"window": {"7d"},
		"sort":   {kpi.SortAgeDesc},
		"page":   {"1"},
	}, now)
	if err != nil {
		t.Fatalf("ParsePRsRedParams: %v", err)
	}

	input := kpi.PRRedResponse{
		Filters:              params,
		WindowDays:           7,
		SettledAfterHours:    24,
		IsLowerBound:         true,
		RateQualifier:        "at least",
		FalseRedRate:         floatPtr(22.5),
		DeltaPP:              floatPtr(3.1),
		SettledRedLanes:      40,
		SettledFalseRedLanes: 9,
		UnsettledRedLanes:    3,
		StillRedLanes:        4,
		ReasonMix: kpi.PRFalseRedReasonMix{
			WentGreenOnRerun: 5,
			FailingElsewhere: 4,
			Other:            31,
			Total:            40,
		},
		ConfiguredE2ELanes: []kpi.ConfiguredE2ELane{{Repository: "mattermost/mattermost", Lane: "e2e-rf-pr"}},
		LaneCoverage:       kpi.LaneCoverage{TotalLanes: 1, OrchestratedLanes: 1, TotalRuns: 43},
		Pagination:         kpi.Pagination{Page: 1, Limit: 50, Total: 2, TotalPages: 1},
		Lanes: []kpi.RedPRLaneRow{
			{
				ReportGroupID:        "rg-1",
				Repository:           "mattermost/mattermost",
				App:                  "mattermost",
				Lane:                 "e2e-rf-pr",
				GHPRNumber:           12345,
				CommitSHA:            "abcdef1234567",
				CreatedAt:            now.Add(-3 * time.Hour),
				AgeSeconds:           10800,
				Settled:              false,
				StillRed:             true,
				FailingOnMain:        true,
				OtherPRsCount:        4,
				FailedSignatureCount: 2,
				TestsFailed:          3,
				Reason:               kpi.ReasonFailingElsewhere,
				RunURL:               "/reports/mattermost/pr~12345/abcdef1/e2e-rf-pr",
			},
			{
				ReportGroupID:        "rg-2",
				Repository:           "mattermost/mattermost",
				App:                  "mattermost",
				Lane:                 "e2e-rf-pr",
				GHPRNumber:           12346,
				CommitSHA:            "fedcba9876543",
				CreatedAt:            now.Add(-30 * time.Hour),
				AgeSeconds:           108000,
				Settled:              true,
				StillRed:             false,
				WentGreenOnRerun:     true,
				FailedSignatureCount: 1,
				TestsFailed:          1,
				Reason:               kpi.ReasonWentGreenOnRerun,
				RunURL:               "/reports/mattermost/pr~12346/fedcba9/e2e-rf-pr",
			},
		},
	}

	page := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, input, now)
	htmlBytes, err := RenderKPIPRs(page)
	if err != nil {
		t.Fatalf("RenderKPIPRs: %v", err)
	}
	s := string(htmlBytes)

	for _, want := range []string{
		`PR E2E Reliability`,
		`22.5%`,
		`Confirmed same-commit reruns turning green across settled (&gt;24h old) red PR runs (including failures resolved on a newer commit); lower bound.`,
		`Flaky rerun`,
		`Shared / main issue`,
		`PR-specific`,
		`12.5%`,
		`10.0%`,
		`77.5%`,
		`E2E red`,
		`https://github.com/mattermost/mattermost/pull/12345`,
		`https://github.com/mattermost/mattermost/commit/abcdef1234567`,
		`/kpi?lane=e2e-rf-pr&amp;repo=mattermost%2Fmattermost&amp;window=7d`,
		`#12345`,
		`Failing on main &#43; 4 other PRs`,
		`3 tests · 2 errors`,
		`2 red PR runs total · 4 still red`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("RenderKPIPRs missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(s), "blocked") {
		t.Fatal("RenderKPIPRs must NEVER contain 'blocked'")
	}
	if strings.Contains(s, "Fixed") {
		t.Fatal("RenderKPIPRs must NEVER contain 'Fixed'")
	}

	// Empty state
	emptyPage := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{Filters: params, SettledAfterHours: 24}, now)
	emptyHTML, err := RenderKPIPRs(emptyPage)
	if err != nil {
		t.Fatal(err)
	}
	es := string(emptyHTML)
	if !strings.Contains(es, `N/A`) || !strings.Contains(es, `No settled red PR runs to classify`) || !strings.Contains(es, `No E2E red PR runs`) {
		t.Fatalf("empty PRs page missing expected empty states")
	}
}

func TestBuildKPIOverviewAndPRs_PRFalseRedZeroSettledAndUnsettledStates(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	ovParams, err := kpi.ParseFailuresParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	if err != nil {
		t.Fatal(err)
	}

	// Overview: zero settled red lanes + 3 unsettled (<24h) lanes -> "N/A" / "No data" + unsettled count.
	sumWithUnsettled := kpi.SummaryResponse{
		Filters: ovParams,
		PRFalseRed: &kpi.PRFalseRedSummary{
			IsLowerBound:      true,
			RateQualifier:     "at least",
			SettledAfterHours: 24,
			FalseRedRate:      nil,
			UnsettledRedLanes: 3,
		},
	}
	ovPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{}, sumWithUnsettled, kpi.FailuresResponse{Filters: ovParams}, now)
	ovHTML, err := RenderKPIOverview(ovPage)
	if err != nil {
		t.Fatalf("RenderKPIOverview unsettled: %v", err)
	}
	ovStr := string(ovHTML)
	for _, want := range []string{
		`N/A`,
		`No settled red PR runs`,
		`3 pending`,
		`3 pending red PR runs (&lt;24h old); settled runs include failures resolved on a newer commit.`,
	} {
		if !strings.Contains(ovStr, want) {
			t.Fatalf("unsettled overview missing %q", want)
		}
	}

	// Overview: zero settled and zero unsettled -> explicit no-settled message.
	sumEmptyPR := kpi.SummaryResponse{
		Filters: ovParams,
		PRFalseRed: &kpi.PRFalseRedSummary{
			IsLowerBound:      true,
			RateQualifier:     "at least",
			SettledAfterHours: 24,
			FalseRedRate:      nil,
		},
	}
	ovEmptyHTML, err := RenderKPIOverview(BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{}, sumEmptyPR, kpi.FailuresResponse{Filters: ovParams}, now))
	if err != nil {
		t.Fatalf("RenderKPIOverview zero PR: %v", err)
	}
	if !strings.Contains(string(ovEmptyHTML), `No settled red PR runs (&gt;24h old) in window.`) {
		t.Fatalf("zero-PR overview missing settled note")
	}

	// PR E2E page: nil FalseRedRate + unsettled "E2E red" row failing on 3 other PRs (without main) + 2 other PRs.
	prParams, err := kpi.ParsePRsRedParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	prResp := kpi.PRRedResponse{
		Filters:           prParams,
		WindowDays:        30,
		SettledAfterHours: 24,
		IsLowerBound:      true,
		RateQualifier:     "at least",
		FalseRedRate:      nil,
		UnsettledRedLanes: 2,
		StillRedLanes:     2,
		Pagination:        kpi.Pagination{Page: 1, Limit: 50, Total: 2, TotalPages: 1},
		Lanes: []kpi.RedPRLaneRow{
			{
				ReportGroupID:        "rg-3prs",
				Repository:           "mattermost/mattermost",
				App:                  "mattermost",
				Lane:                 "playwright-full",
				GHPRNumber:           701,
				CommitSHA:            "1234567890ab",
				CreatedAt:            now.Add(-2 * time.Hour),
				AgeSeconds:           7200,
				Settled:              false,
				StillRed:             true,
				FailingOnMain:        false,
				OtherPRsCount:        3,
				FailedSignatureCount: 1,
				TestsFailed:          2,
				Reason:               kpi.ReasonFailingElsewhere,
				RunURL:               "/reports/mattermost/pr-701/1234567/playwright-full",
			},
			{
				ReportGroupID:        "rg-2prs",
				Repository:           "mattermost/mattermost",
				App:                  "mattermost",
				Lane:                 "playwright-full",
				GHPRNumber:           702,
				CommitSHA:            "abcdef012345",
				CreatedAt:            now.Add(-4 * time.Hour),
				AgeSeconds:           14400,
				Settled:              false,
				StillRed:             true,
				FailingOnMain:        false,
				OtherPRsCount:        2,
				FailedSignatureCount: 1,
				TestsFailed:          1,
				Reason:               kpi.ReasonOther,
				RunURL:               "/reports/mattermost/pr-702/abcdef0/playwright-full",
			},
		},
	}
	prHTML, err := RenderKPIPRs(BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, prResp, now))
	if err != nil {
		t.Fatalf("RenderKPIPRs zero-settled: %v", err)
	}
	prStr := string(prHTML)
	for _, want := range []string{
		`N/A`,
		`No settled red PR runs · 2 pending`,
		`E2E red`,
		`Failing on 3 other PRs`,
		`Pending · seen on 2 other PRs`,
		`PR-specific`,
	} {
		if !strings.Contains(prStr, want) {
			t.Fatalf("PRs zero-settled missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(prStr), "blocked") {
		t.Fatal("PRs page must NEVER contain 'blocked'")
	}
}

func TestRenderKPIFailureDetail_XSSRedactionAndGuardrails(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	detail := kpi.FailureDetailResponse{
		Filters:              kpi.FilterParams{Window: kpi.Window30d},
		RequestedSignatureID: "019a1234-5678-7abc-8def-0123456789ab",
		CanonicalSignatureID: "019a1234-5678-7abc-8def-0123456789ab",
		Fingerprint:          "fp-abc123",
		AlgoVersion:          2,
		ErrorClass:           strPtr(`<script>alert("err")</script>`),
		NormalizedMessage:    `Timeout on <script>alert(1)</script>`,
		TopFrame:             strPtr(`spec.ts:10 <img src=x onerror=alert(1)>`),
		SampleMessage:        strPtr(`raw <script>alert(2)</script>`),
		State:                "Fixed", // Tampered input must NEVER render as "Fixed"
		OccurrenceCount:      9,
		RawAttemptCount:      11,
		GroupCount:           4,
		AffectedTestCount:    1,
		AffectedTestRuns:     300,
		RatePer1k:            floatPtr(30.0),
		Occurrences14d:       6,
		AffectedRuns14d:      150,
		RatePer1k14d:         floatPtr(40.0),
		PriorOccurrences14d:  3,
		PriorAffectedRuns14d: 300,
		PriorRatePer1k14d:    floatPtr(10.0),
		DeltaRatePer1k:       floatPtr(30.0),
		Occurrences7d:        4,
		AffectedRuns7d:       100,
		LastSeenAt:           &now,
		FirstSeen: kpi.FailureFirstSeen{
			FirstSeenAt: now.Add(-10 * 24 * time.Hour),
			Repository:  strPtr("mattermost/mattermost"),
			Lane:        strPtr("e2e-pr"),
			Branch:      strPtr("pr-999"),
			CommitSHA:   strPtr("deadbeef1234"),
			GHPRNumber:  intPtr(999),
		},
		LatestVerdict: &kpi.FailureVerdict{
			ID:         "v-1",
			Label:      "flaky-infra",
			DecidedBy:  strPtr("llm"),
			Rule:       strPtr("sig-match"),
			Confidence: floatPtr(0.92),
			Summary:    strPtr(`Intermittent <script>alert("xss")</script> timeout`),
			Model:      strPtr("claude-sonnet"),
			TriageURL:  strPtr(`javascript:alert(1)`), // Unsafe scheme must be stripped
			CreatedAt:  now.Add(-1 * time.Hour),
		},
		DailySeries: []kpi.FailureDailyPoint{
			{Date: "2026-11-25", OccurrenceCount: 5, RawAttemptCount: 6, GroupCount: 2, AffectedTestRuns: 100, RatePer1k: floatPtr(50.0)},
		},
		AffectedTests: []kpi.FailureAffectedTest{
			{TestID: "t-1", FullTitle: `Login <script>alert(3)</script>`, File: "e2e/login.ts", Repository: "mattermost/mattermost", Framework: "playwright", FailCount: 9, RunCount: 300, GroupCount: 4, LastSeenAt: now},
		},
		AffectedRepos: []kpi.FailureAffectedRepo{
			{Repository: "mattermost/mattermost", App: "mattermost", OccurrenceCount: 9, GroupCount: 4, AffectedRuns: 300, RatePer1k: floatPtr(30.0), Lanes: []string{"e2e-pr"}},
		},
		PRNumbers: []int{999, 1001},
	}

	page := BuildKPIFailureDetailPage(SiteInfo{}, detail, now)
	htmlBytes, err := RenderKPIFailureDetail(page)
	if err != nil {
		t.Fatalf("RenderKPIFailureDetail: %v", err)
	}
	s := string(htmlBytes)

	for _, forbid := range []string{
		`<script>alert`,
		`<img src=x`,
		`javascript:alert`,
		`Fixed`,
		`error_context`,
	} {
		if strings.Contains(s, forbid) {
			t.Fatalf("RenderKPIFailureDetail must not contain %q", forbid)
		}
	}
	if strings.Contains(strings.ToLower(s), "blocked") {
		t.Fatal("RenderKPIFailureDetail must not contain 'blocked'")
	}

	for _, want := range []string{
		`&lt;script&gt;alert(1)&lt;/script&gt;`,
		`30.0 / 1k`,
		`50.0 / 1k`,
		`PR #999`,
		`deadbee`,
		`Run verdict: flaky-infra`,
		`92%`,
		`Dormant`,
		`e2e/login.ts`,
		`#1001`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("RenderKPIFailureDetail missing %q", want)
		}
	}
}

func TestKPIViewModelsHaveNoAuthorOrErrorContextFields(t *testing.T) {
	forbidden := []string{"author", "committer", "errorcontext", "error_context"}
	var checkStruct func(t *testing.T, typ reflect.Type, path string)
	visited := map[reflect.Type]bool{}
	checkStruct = func(t *testing.T, typ reflect.Type, path string) {
		t.Helper()
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || visited[typ] {
			return
		}
		visited[typ] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			lower := strings.ToLower(f.Name)
			for _, bad := range forbidden {
				if strings.Contains(lower, bad) {
					t.Fatalf("forbidden field %s.%s matching %q", path, f.Name, bad)
				}
			}
			checkStruct(t, f.Type, path+"."+f.Name)
		}
	}
	checkStruct(t, reflect.TypeOf(KPIOverviewPage{}), "KPIOverviewPage")
	checkStruct(t, reflect.TypeOf(KPIPRsPage{}), "KPIPRsPage")
	checkStruct(t, reflect.TypeOf(KPIFlakyPage{}), "KPIFlakyPage")
	checkStruct(t, reflect.TypeOf(KPIFailureDetailPage{}), "KPIFailureDetailPage")
}

func TestKPIHandlers_ValidationAndNilStore(t *testing.T) {
	// Nil KPI store -> 503 across all 4 KPI handlers.
	hNil := &Handler{Logger: slog.New(slog.DiscardHandler)}
	for _, tc := range []struct {
		name string
		fn   http.HandlerFunc
		path string
	}{
		{"overview_nil", hNil.ServeKPIOverview, "/kpi"},
		{"prs_nil", hNil.ServeKPIPRs, "/kpi/prs"},
		{"flaky_nil", hNil.ServeKPIFlaky, "/kpi/flaky"},
		{"failure_nil", hNil.ServeKPIFailureDetail, "/kpi/failures/019a1234-5678-7abc-8def-0123456789ab"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		tc.fn(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: status = %d, want 503", tc.name, rec.Code)
		}
	}

	// Non-nil KPI store with nil pool still returns 503; let's test ParsePRsRedParams validation directly.
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	for _, bad := range []url.Values{
		{"window": {"5d"}},
		{"stage": {"unknown"}},
		{"sort": {"bad_sort"}},
		{"page": {"0"}},
		{"page": {"abc"}},
	} {
		if _, err := kpi.ParsePRsRedParams(bad, now); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}

	// Verify chi router mounts /kpi, /kpi/prs, /kpi/flaky, /kpi/failures/{id} when ServeKPI* wired.
	r := chi.NewRouter()
	h := &Handler{}
	r.Get("/kpi", h.ServeKPIOverview)
	r.Get("/kpi/prs", h.ServeKPIPRs)
	r.Get("/kpi/flaky", h.ServeKPIFlaky)
	r.Get("/kpi/failures/{id}", h.ServeKPIFailureDetail)
	for _, path := range []string{"/kpi", "/kpi/prs", "/kpi/flaky", "/kpi/failures/not-a-uuid"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s with nil store = %d, want 503", path, rec.Code)
		}
	}
}

func TestKPIPaginationOutOfRangeRecovery(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)

	t.Run("overview_page_gt_total_pages_with_multiple_pages", func(t *testing.T) {
		params, err := kpi.ParseFailuresParams(url.Values{
			"app":    {"mattermost"},
			"window": {"14d"},
			"sort":   {kpi.SortRateDesc},
			"page":   {"5"},
		}, now)
		if err != nil {
			t.Fatalf("ParseFailuresParams: %v", err)
		}

		page := BuildKPIOverviewPage(
			SiteInfo{},
			kpi.FilterOptions{},
			kpi.SummaryResponse{Filters: params},
			kpi.FailuresResponse{
				Filters: params,
				Pagination: kpi.Pagination{
					Page:       5,
					Limit:      50,
					Total:      57,
					TotalPages: 2,
				},
				Failures: []kpi.RecurringFailureRow{},
			},
			now,
		)
		if !page.ShowPagination || !page.HasPrev || page.HasNext {
			t.Fatalf("unexpected pagination flags: Show=%v HasPrev=%v HasNext=%v", page.ShowPagination, page.HasPrev, page.HasNext)
		}
		if !strings.Contains(page.PrevHref, "page=2") || !strings.Contains(page.PrevHref, "app=mattermost") || !strings.Contains(page.PrevHref, "sort=rate_desc") {
			t.Fatalf("expected PrevHref to jump directly to page=2 preserving filters, got %q", page.PrevHref)
		}

		htmlBytes, err := RenderKPIOverview(page)
		if err != nil {
			t.Fatalf("RenderKPIOverview: %v", err)
		}
		s := string(htmlBytes)
		for _, want := range []string{
			`57 failure patterns`,
			`Page 5 out of range`,
			`No failure patterns on page 5 (total 57 across 2 pages).`,
			`kpi-pagination`,
			`href="?app=mattermost&amp;page=2&amp;sort=rate_desc&amp;window=14d">Previous</a>`,
			`<span class="btn-page is-disabled" aria-disabled="true">Next</span>`,
		} {
			if !strings.Contains(s, want) {
				t.Fatalf("out-of-range overview missing %q", want)
			}
		}
		if strings.Contains(s, "No active failure patterns") {
			t.Fatal("out-of-range overview must NOT say 'No active failure patterns'")
		}
	})

	t.Run("prs_page_gt_total_pages_with_multiple_pages", func(t *testing.T) {
		params, err := kpi.ParsePRsRedParams(url.Values{
			"app":  {"mattermost"},
			"sort": {kpi.SortAgeDesc},
			"page": {"5"},
		}, now)
		if err != nil {
			t.Fatalf("ParsePRsRedParams: %v", err)
		}

		page := BuildKPIPRsPage(
			SiteInfo{},
			kpi.FilterOptions{},
			kpi.PRRedResponse{
				Filters: params,
				Pagination: kpi.Pagination{
					Page:       5,
					Limit:      50,
					Total:      57,
					TotalPages: 2,
				},
				Lanes: []kpi.RedPRLaneRow{},
			},
			now,
		)
		if !page.ShowPagination || !page.HasPrev || page.HasNext {
			t.Fatalf("unexpected PRs pagination flags: Show=%v HasPrev=%v HasNext=%v", page.ShowPagination, page.HasPrev, page.HasNext)
		}
		if !strings.Contains(page.PrevHref, "page=2") {
			t.Fatalf("expected PrevHref to jump to page=2, got %q", page.PrevHref)
		}

		htmlBytes, err := RenderKPIPRs(page)
		if err != nil {
			t.Fatalf("RenderKPIPRs: %v", err)
		}
		s := string(htmlBytes)
		for _, want := range []string{
			`57 red PR runs total · 0 still red`,
			`Page 5 out of range`,
			`No red PR runs on page 5 (total 57 across 2 pages).`,
			`kpi-pagination`,
			`href="?app=mattermost&amp;page=2&amp;sort=age_desc">Previous</a>`,
			`<span class="btn-page is-disabled" aria-disabled="true">Next</span>`,
		} {
			if !strings.Contains(s, want) {
				t.Fatalf("out-of-range PRs missing %q", want)
			}
		}
		if strings.Contains(s, "No E2E red PR runs") {
			t.Fatal("out-of-range PRs must NOT say 'No E2E red PR runs'")
		}
	})

	t.Run("page_gt_total_pages_when_single_page_exists", func(t *testing.T) {
		params, err := kpi.ParseFailuresParams(url.Values{"page": {"4"}}, now)
		if err != nil {
			t.Fatal(err)
		}
		page := BuildKPIOverviewPage(
			SiteInfo{},
			kpi.FilterOptions{},
			kpi.SummaryResponse{Filters: params},
			kpi.FailuresResponse{
				Filters: params,
				Pagination: kpi.Pagination{
					Page:       4,
					Limit:      50,
					Total:      10,
					TotalPages: 1,
				},
			},
			now,
		)
		if !page.ShowPagination || !page.HasPrev || page.HasNext || page.PrevHref != "?" {
			t.Fatalf("unexpected single-page recovery pagination: %+v", page)
		}
	})
}

func TestKPIHardening_URLSanitizationPathEscapeUTF8AndMobileCSS(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)

	// 1. Protocol-relative RunURL rejected in BuildKPIPRsPage.
	prParams, err := kpi.ParsePRsRedParams(url.Values{}, now)
	if err != nil {
		t.Fatal(err)
	}
	prPage := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
		Filters:    prParams,
		Pagination: kpi.Pagination{Page: 1, Limit: 50, Total: 2, TotalPages: 1},
		Lanes: []kpi.RedPRLaneRow{
			{ReportGroupID: "rg-proto", GHPRNumber: 101, RunURL: "//evil.example/phish", CreatedAt: now},
			{ReportGroupID: "rg-bslash", GHPRNumber: 102, RunURL: `/\evil.example/phish`, CreatedAt: now},
		},
	}, now)
	if prPage.Lanes[0].RunURL != "" || prPage.Lanes[1].RunURL != "" {
		t.Fatalf("expected unsafe RunURLs to neutralize to empty string, got %q and %q", prPage.Lanes[0].RunURL, prPage.Lanes[1].RunURL)
	}

	// 2. SignatureID path-escaped in BuildKPIOverviewPage.
	ovParams, err := kpi.ParseFailuresParams(url.Values{}, now)
	if err != nil {
		t.Fatal(err)
	}
	ovPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{}, kpi.SummaryResponse{Filters: ovParams}, kpi.FailuresResponse{
		Filters:    ovParams,
		Pagination: kpi.Pagination{Page: 1, Limit: 50, Total: 1, TotalPages: 1},
		Failures: []kpi.RecurringFailureRow{
			{
				SignatureID:       "../admin?x=1#frag",
				NormalizedMessage: "boom",
				LastSeenAt:        now,
			},
		},
	}, now)
	wantHref := "/kpi/failures/" + url.PathEscape("../admin?x=1#frag")
	if ovPage.Failures[0].Href != wantHref {
		t.Fatalf("Signature Href = %q, want %q", ovPage.Failures[0].Href, wantHref)
	}

	// 3. Multi-byte UTF-8 rune truncation in shortSignatureLabel.
	multiByte := strings.Repeat("日本語テスト", 12) // 72 runes, 216 bytes
	gotLabel := shortSignatureLabel(nil, multiByte)
	if !utf8.ValidString(gotLabel) {
		t.Fatalf("shortSignatureLabel produced invalid UTF-8: %q", gotLabel)
	}
	if runeLen := utf8.RuneCountInString(gotLabel); runeLen != 64 {
		t.Fatalf("shortSignatureLabel rune count = %d, want 64 (%q)", runeLen, gotLabel)
	}
	if !strings.HasSuffix(gotLabel, "...") {
		t.Fatalf("shortSignatureLabel missing ellipsis: %q", gotLabel)
	}

	// 4. Verify 480px wrapping CSS rules exist in embedded styleCSS.
	if !strings.Contains(styleCSS, ".site-header-bar {\n  display: flex;\n  flex-wrap: wrap;") {
		t.Fatal("expected .site-header-bar to include flex-wrap: wrap")
	}
	if !strings.Contains(styleCSS, ".kpi-card-substats > div {\n  display: flex;\n  flex-wrap: wrap;") {
		t.Fatal("expected .kpi-card-substats > div to include flex-wrap: wrap")
	}
}

func TestKPICustomLimitPreservation(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)

	t.Run("prs_custom_limit_preserved_in_links_and_filter_form", func(t *testing.T) {
		params, err := kpi.ParsePRsRedParams(url.Values{
			"app":   {"mattermost"},
			"sort":  {kpi.SortAgeDesc},
			"limit": {"10"},
			"page":  {"2"},
		}, now)
		if err != nil {
			t.Fatalf("ParsePRsRedParams: %v", err)
		}

		page := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, kpi.PRRedResponse{
			Filters: params,
			Pagination: kpi.Pagination{
				Page:       2,
				Limit:      10,
				Total:      25,
				TotalPages: 3,
			},
			Lanes: []kpi.RedPRLaneRow{
				{ReportGroupID: "rg-1", GHPRNumber: 101, Repository: "mattermost/mattermost", Lane: "e2e", CreatedAt: now},
			},
		}, now)

		if page.Filters.State.Limit != 10 || !page.Filters.State.HasCustomLimit() || !page.Filters.HasActiveFilters {
			t.Fatalf("expected custom limit=10 and HasActiveFilters=true, got %+v", page.Filters.State)
		}
		if page.PrevHref != "?app=mattermost&limit=10&sort=age_desc" {
			t.Fatalf("PrevHref = %q, want %q", page.PrevHref, "?app=mattermost&limit=10&sort=age_desc")
		}
		if page.NextHref != "?app=mattermost&limit=10&page=3&sort=age_desc" {
			t.Fatalf("NextHref = %q, want %q", page.NextHref, "?app=mattermost&limit=10&page=3&sort=age_desc")
		}
		if page.OverviewHref != "/kpi?app=mattermost&limit=10" {
			t.Fatalf("OverviewHref = %q, want %q", page.OverviewHref, "/kpi?app=mattermost&limit=10")
		}
		if page.PRsHref != "/kpi/prs?app=mattermost&limit=10" {
			t.Fatalf("PRsHref = %q, want %q", page.PRsHref, "/kpi/prs?app=mattermost&limit=10")
		}

		htmlBytes, err := RenderKPIPRs(page)
		if err != nil {
			t.Fatalf("RenderKPIPRs: %v", err)
		}
		s := string(htmlBytes)
		for _, want := range []string{
			`limit=10`,
			`href="?app=mattermost&amp;limit=10&amp;sort=age_desc">Previous</a>`,
			`href="?app=mattermost&amp;limit=10&amp;page=3&amp;sort=age_desc">Next</a>`,
			`href="/kpi/prs" class="kpi-btn kpi-btn-ghost">Reset</a>`,
		} {
			if !strings.Contains(s, want) {
				t.Fatalf("rendered /kpi/prs missing %q", want)
			}
		}
	})

	t.Run("overview_custom_limit_100_and_only_limit_active", func(t *testing.T) {
		params, err := kpi.ParseFailuresParams(url.Values{"limit": {"100"}}, now)
		if err != nil {
			t.Fatalf("ParseFailuresParams: %v", err)
		}

		page := BuildKPIOverviewPage(
			SiteInfo{},
			kpi.FilterOptions{},
			kpi.SummaryResponse{Filters: params},
			kpi.FailuresResponse{
				Filters:    params,
				Pagination: kpi.Pagination{Page: 1, Limit: 100, Total: 150, TotalPages: 2},
				Failures: []kpi.RecurringFailureRow{
					{SignatureID: "sig-1", NormalizedMessage: "boom", LastSeenAt: now},
				},
			},
			now,
		)

		if !page.Filters.HasActiveFilters {
			t.Fatal("expected HasActiveFilters=true when custom limit=100 is active")
		}
		if page.NextHref != "?limit=100&page=2" {
			t.Fatalf("NextHref = %q, want %q", page.NextHref, "?limit=100&page=2")
		}
		if page.PRsHref != "/kpi/prs?limit=100" {
			t.Fatalf("PRsHref = %q, want %q", page.PRsHref, "/kpi/prs?limit=100")
		}
		if page.Failures[0].Href != "/kpi/failures/sig-1?limit=100" {
			t.Fatalf("Failure Href = %q, want %q", page.Failures[0].Href, "/kpi/failures/sig-1?limit=100")
		}

		htmlBytes, err := RenderKPIOverview(page)
		if err != nil {
			t.Fatalf("RenderKPIOverview: %v", err)
		}
		s := string(htmlBytes)
		for _, want := range []string{
			`href="/kpi?limit=100"`,
			`href="?limit=100&amp;page=2">Next</a>`,
			`href="/kpi" class="kpi-btn kpi-btn-ghost">Reset</a>`,
		} {
			if !strings.Contains(s, want) {
				t.Fatalf("rendered /kpi missing %q", want)
			}
		}
	})

	t.Run("default_limit_omits_limit_param_and_hidden_input", func(t *testing.T) {
		params, err := kpi.ParsePRsRedParams(url.Values{"limit": {"50"}}, now)
		if err != nil {
			t.Fatalf("ParsePRsRedParams: %v", err)
		}
		page := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
			Filters:    params,
			Pagination: kpi.Pagination{Page: 1, Limit: 50, Total: 80, TotalPages: 2},
			Lanes:      []kpi.RedPRLaneRow{{ReportGroupID: "rg-1", GHPRNumber: 1, CreatedAt: now}},
		}, now)

		if page.Filters.State.HasCustomLimit() || page.Filters.HasActiveFilters {
			t.Fatalf("expected default limit=50 not to mark custom/active filters, got %+v", page.Filters)
		}
		if page.NextHref != "?page=2" {
			t.Fatalf("NextHref = %q, want %q", page.NextHref, "?page=2")
		}
		if got := kpiQueryString(KPIFilterState{}, 1, "", false); got != "" {
			t.Fatalf("zero-value KPIFilterState kpiQueryString = %q, want empty", got)
		}
	})
}

func TestRenderKPI_EngProdUXClarityAndSmallSamples(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	// 1. Small-sample failure detail: 3 failures in 3 test runs across 1 CI run, duplicate SampleMessage, 30 days (no daily table, no SHA-256 box).
	dailySeries := make([]kpi.FailureDailyPoint, 0, 30)
	for d := 0; d < 30; d++ {
		dt := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, d).Format("2006-01-02")
		if dt == "2026-11-21" {
			dailySeries = append(dailySeries, kpi.FailureDailyPoint{
				Date:             dt,
				OccurrenceCount:  3,
				RawAttemptCount:  3,
				GroupCount:       1,
				AffectedTestRuns: 3,
				RatePer1k:        floatPtr(1000.0),
			})
		} else {
			dailySeries = append(dailySeries, kpi.FailureDailyPoint{Date: dt})
		}
	}

	msg := "Assertion is false: id: mute-unmute is visible"
	detail := kpi.FailureDetailResponse{
		Filters:              kpi.FilterParams{Window: kpi.Window30d, WindowDays: 30},
		RequestedSignatureID: "019a1234-5678-7abc-8def-0123456789ab",
		CanonicalSignatureID: "019a1234-5678-7abc-8def-0123456789ab",
		Fingerprint:          "f273fbcfb0ce0bbea78611817c57dcc214f532910bcfd29133b5e791ca1e949a",
		AlgoVersion:          2,
		NormalizedMessage:    msg,
		SampleMessage:        strPtr(msg), // Exact duplicate must be suppressed.
		State:                kpi.FailureStateNotEnoughRuns,
		OccurrenceCount:      3,
		RawAttemptCount:      3,
		GroupCount:           1,
		AffectedTestCount:    3,
		AffectedTestRuns:     3,
		RatePer1k:            floatPtr(1000.0),
		Occurrences14d:       3,
		AffectedRuns14d:      3,
		RatePer1k14d:         floatPtr(1000.0),
		PriorOccurrences14d:  0,
		PriorAffectedRuns14d: 0,
		DeltaRatePer1k:       floatPtr(1000.0),
		LastSeenAt:           floatTimePtr(now.Add(-7 * 24 * time.Hour)),
		FirstSeen: kpi.FailureFirstSeen{
			FirstSeenAt: now.Add(-7 * 24 * time.Hour),
			Repository:  strPtr("mattermost/mattermost-mobile"),
			Lane:        strPtr("mobile-main-maestro-android-e2e"),
			Branch:      strPtr("main"),
			CommitSHA:   strPtr("731b710abcdef"),
		},
		DailySeries: dailySeries,
		AffectedTests: []kpi.FailureAffectedTest{
			{
				TestID:     "t-1",
				FullTitle:  "Maestro E2E > mute_unmute",
				File:       "e2e/mute_unmute.yaml",
				Repository: "mattermost/mattermost-mobile",
				Framework:  "maestro",
				FailCount:  1,
				RunCount:   1,
				GroupCount: 1,
				LastSeenAt: now.Add(-7 * 24 * time.Hour),
			},
		},
		AffectedRepos: []kpi.FailureAffectedRepo{
			{
				Repository:      "mattermost/mattermost-mobile",
				App:             "mobile",
				OccurrenceCount: 3,
				GroupCount:      1,
				AffectedRuns:    3,
				RatePer1k:       floatPtr(1000.0),
				Lanes:           []string{"mobile-main-maestro-android-e2e"},
			},
		},
	}

	detailHTMLBytes, err := RenderKPIFailureDetail(BuildKPIFailureDetailPage(SiteInfo{}, detail, now))
	if err != nil {
		t.Fatalf("RenderKPIFailureDetail: %v", err)
	}
	ds := string(detailHTMLBytes)

	for _, want := range []string{
		`Dormant`,
		`Last 30 days`,
		`100% (3 of 3)`,
		`Low sample`,
		`3 failures`,
		`1 CI run`,
		`1 active day`,
		`2026-11-21: 3 failures (100% (3 of 3), 3 test runs)`,
		`kpi-heatmap-strip`,
		`Active Date`,
		`Repository:`,
		`mobile-main-maestro-android-e2e`,
	} {
		if !strings.Contains(ds, want) {
			t.Fatalf("small-sample failure detail missing %q", want)
		}
	}
	for _, forbid := range []string{
		`1000.0 / 1k`,
		`class="kpi-sample-msg"`,
		`Technical details`,
		`Not enough runs`,
		`1 runs`,
		`1 groups`,
		`<td>2026-10-30</td>`,
		`<svg class="kpi-bar-svg"`,
		`14d trend`,
	} {
		if strings.Contains(ds, forbid) {
			t.Fatalf("small-sample failure detail must not contain %q", forbid)
		}
	}
	idxTests := strings.Index(ds, `Affected Tests`)
	idxDaily := strings.Index(ds, `Failure Activity`)
	if idxTests == -1 || idxDaily == -1 || idxTests > idxDaily {
		t.Fatalf("expected Affected Tests (%d) to render before Failure Activity (%d)", idxTests, idxDaily)
	}

	// 2. Per-repo Scorecard on All Repos avoids blended fake averages & leaks zero raw column names.
	ovParams, err := kpi.ParseFailuresParams(url.Values{}, now)
	if err != nil {
		t.Fatal(err)
	}
	p50Web := 744097.5
	p90Web := 1252457.0
	ovHTMLBytes, err := RenderKPIOverview(BuildKPIOverviewPage(
		SiteInfo{},
		kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/mattermost-mobile", "mattermost/desktop"}},
		kpi.SummaryResponse{
			Filters: ovParams,
			MainPassRate: kpi.MainPassRate{
				ByLane: []kpi.MainLaneRow{
					{App: "mattermost", Repository: "mattermost/mattermost", Lane: "pw-main", LanesPassed: 11, LanesTotal: 11, StrictLanesPassed: 11, StrictLanesTotal: 11, FirstAttemptPassed: 1015, TestsTotal: 1026, OrchestratedRuns: 11},
					{App: "mobile", Repository: "mattermost/mattermost-mobile", Lane: "mob-main", LanesPassed: 2, LanesTotal: 7, FirstAttemptPassed: 322, TestsTotal: 348, UploadOnlyRuns: 7},
				},
			},
			E2EDuration: kpi.E2EDurationSummary{
				P50Ms: &p50Web, P90Ms: &p90Web, SampleCount: 46,
				ByLane: []kpi.DurationLaneRow{
					{App: "mattermost", Repository: "mattermost/mattermost", Lane: "pw-pr", P50Ms: &p50Web, P90Ms: &p90Web, SampleCount: 46, OrchestratedRuns: 46},
				},
			},
			FlakyTests: kpi.FlakySummary{
				Count: 20,
				ByApp: []kpi.AppFlakyCount{{App: "mattermost", Count: 3, Delta: intPtr(3)}, {App: "mobile", Count: 17}},
			},
			PRFalseRed: &kpi.PRFalseRedSummary{
				IsLowerBound: true, RateQualifier: "at least", SettledAfterHours: 24,
				SettledRedLanes: 23, PriorSettledRedLanes: 1, FalseRedRate: floatPtr(0), PriorFalseRedRate: floatPtr(100), DeltaPP: floatPtr(-100),
				ReasonMix: kpi.PRFalseRedReasonMix{Other: 23, Total: 23},
			},
		},
		kpi.FailuresResponse{
			Filters: ovParams,
			Summary: kpi.RecurringFailuresSummary{TotalSignatures: 349, ActiveCount: 167, NotEnoughRunsCount: 182},
		},
		now,
	))
	if err != nil {
		t.Fatalf("RenderKPIOverview scorecard: %v", err)
	}
	ovs := string(ovHTMLBytes)
	for _, want := range []string{
		`Repository Health Scorecard`,
		`Web &amp; Server`,
		`100.0% (11/11)`,
		`28.6% (2/7)`,
		`12m 24s`,
		`Active (167)`,
		`All (349)`,
	} {
		if !strings.Contains(ovs, want) {
			t.Fatalf("All Repos scorecard missing %q", want)
		}
	}
	for _, forbid := range []string{`total_duration_ms`, `test_stats_json`, `Not enough runs: 182`, `-100.0 pp`} {
		if strings.Contains(ovs, forbid) {
			t.Fatalf("All Repos scorecard must not contain %q", forbid)
		}
	}

	// 3. Single-repo PR E2E suppresses noisy -100.0 pp when prior_settled_red_lanes < 10 and labels 100% Other as Unclassified instead of Healthy.
	prParams, err := kpi.ParsePRsRedParams(url.Values{"repo": {"mattermost/desktop"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	prHTMLBytes, err := RenderKPIPRs(BuildKPIPRsPage(
		SiteInfo{},
		kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/desktop"}},
		kpi.PRRedResponse{
			Filters:              prParams,
			SettledAfterHours:    24,
			IsLowerBound:         true,
			RateQualifier:        "at least",
			FalseRedRate:         floatPtr(0),
			PriorFalseRedRate:    floatPtr(100),
			DeltaPP:              floatPtr(-100),
			SettledRedLanes:      8,
			PriorSettledRedLanes: 1,
			ReasonMix:            kpi.PRFalseRedReasonMix{Other: 8, Total: 8},
		},
		now,
	))
	if err != nil {
		t.Fatalf("RenderKPIPRs desktop noise suppression: %v", err)
	}
	prs := string(prHTMLBytes)
	if !strings.Contains(prs, `at least 0.0%`) {
		t.Fatalf("expected lower-bound headline 'at least 0.0%%', got %q", prs)
	}
	if !strings.Contains(prs, `Unclassified`) {
		t.Fatal("expected neutral 'Unclassified' badge when 100% of settled failures are Other")
	}
	for _, forbid := range []string{`Healthy`, `-100.0 pp`, `No reruns green`, `Configured E2E lanes:`, `test_stats_json`, `total_duration_ms`} {
		if strings.Contains(prs, forbid) {
			t.Fatalf("PRs page must not contain %q", forbid)
		}
	}
}

func TestPR151CodeRabbitFixes(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

	// 1. Small-sample failure rate avoids extrapolating <50 affected runs per 1k.
	d := 50.0
	if got, isLow := formatFailureRate(&d, 2, 40); !isLow || got != "5% (2 of 40)" {
		t.Fatalf("formatFailureRate(&50, 2, 40) = (%q, %v), want (5%% (2 of 40), true)", got, isLow)
	}

	// 2. Repository normalization trims .git and preserves mixed case to match SQL storage.
	mixed, err := kpi.ParseSummaryParams(url.Values{"repo": {" Mattermost/Mattermost-Mobile.git "}}, now)
	if err != nil || mixed.Repo != "Mattermost/Mattermost-Mobile" {
		t.Fatalf("ParseSummaryParams mixed-case repo = (%q, %v), want Mattermost/Mattermost-Mobile", mixed.Repo, err)
	}
	norm, err := kpi.ParseSummaryParams(url.Values{"repo": {"mattermost/mattermost-mobile"}}, now)
	if err != nil {
		t.Fatalf("ParseSummaryParams lower repo: %v", err)
	}

	// 3. Overview filter bar preserves ?show=all across pills & ShowAllHref, and ShowLaneSelect >= 2 lanes.
	bar := buildKPIFilterBarWithShowMode(norm, kpi.FilterOptions{
		Repos:     []string{"mattermost/mattermost-mobile"},
		Platforms: []string{"android", "ios"},
		Lanes:     []string{"lane-1", "lane-2"},
	}, "/kpi", kpi.SortOccurrencesDesc, kpiOverviewSortOptions, kpiShowAll)
	if !bar.ShowLaneSelect {
		t.Fatal("ShowLaneSelect must be true when a repo has 2 lanes")
	}
	if !strings.Contains(bar.WindowPills[0].Href, "show=all") || !strings.Contains(bar.PlatformPills[0].Href, "show=all") {
		t.Fatalf("expected show=all preserved on window (%q) and platform (%q) pills", bar.WindowPills[0].Href, bar.PlatformPills[0].Href)
	}
	defaultState := kpiFilterStateFromParams(norm, "/kpi", kpi.SortOccurrencesDesc)
	if href := kpiOverviewHref(defaultState, true); !strings.Contains(href, "show=all") {
		t.Fatalf("kpiOverviewHref(default, true) = %q, want show=all", href)
	}

	// 4. Failure detail preserves show=all on OverviewHref without leaking overview sort/page onto PRsHref, and marks empty daily series.
	posState := defaultState
	posState.Page = 2
	posState.Sort = kpi.SortRateDesc
	rows := buildFailureTableRows([]kpi.RecurringFailureRow{{SignatureID: "sig-pos", LastSeenAt: now}}, posState, now, false)
	if !strings.Contains(rows[0].Href, "page=2") || !strings.Contains(rows[0].Href, "sort="+kpi.SortRateDesc) {
		t.Fatalf("overview failure detail link should preserve list page/sort: %q", rows[0].Href)
	}
	detailParams, _ := kpi.ParseFailureDetailParams(url.Values{"repo": {"mattermost/mattermost-mobile"}, "page": {"2"}, "sort": {kpi.SortRateDesc}}, now)
	detailPage := BuildKPIFailureDetailPageWithShow(SiteInfo{}, kpi.FailureDetailResponse{
		Filters:     detailParams,
		DailySeries: []kpi.FailureDailyPoint{{Date: "2026-11-28", OccurrenceCount: 0, AffectedTestRuns: 0}},
	}, now, true)
	if !strings.Contains(detailPage.OverviewHref, "show=all") || strings.Contains(detailPage.OverviewHref, "page=2") {
		t.Fatalf("detail OverviewHref must carry show=all without overview page: %q", detailPage.OverviewHref)
	}
	if strings.Contains(detailPage.PRsHref, "show=all") || strings.Contains(detailPage.PRsHref, "sort=") {
		t.Fatalf("detail PRsHref should not carry overview show/sort: %q", detailPage.PRsHref)
	}
	if detailPage.HasDaily {
		t.Fatal("HasDaily must be false when no daily point has failures or test runs")
	}

	// 5. PR page distinguishes newer-commit recovery from E2E red & renames Red now.
	prParams, _ := kpi.ParsePRsRedParams(url.Values{}, now)
	prPage := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
		Filters: prParams,
		Lanes: []kpi.RedPRLaneRow{{
			Repository: "mattermost/mattermost",
			Lane:       "playwright-full",
			GHPRNumber: 99,
			CommitSHA:  "abc1234",
			StillRed:   false,
		}},
	}, now)
	if prPage.Lanes[0].StatusLabel != kpiStatusNewerCommitGreen {
		t.Fatalf("recovered PR lane StatusLabel = %q, want Newer commit green", prPage.Lanes[0].StatusLabel)
	}

	// 6. Scorecard uses TimedOutByRepo, exact ByRepo duration, and comparable flaky cohort baseline note.
	deltaNeg5 := -5
	ov := BuildKPIOverviewPageWithShow(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/desktop"}}, kpi.SummaryResponse{
		Filters: norm,
		FlakyTests: kpi.FlakySummary{
			Count:        25,
			Delta:        &deltaNeg5,
			LaneCoverage: kpi.LaneCoverage{TotalRuns: 5},
			ByApp: []kpi.AppFlakyCount{
				{App: "web", Count: 5, Delta: &deltaNeg5},
				{App: "mobile", Count: 20, Delta: nil},
			},
		},
		E2EDuration: kpi.E2EDurationSummary{
			ByLane: []kpi.DurationLaneRow{
				{Repository: "mattermost/mattermost", Lane: "l1", P50Ms: floatPtr(60000), P90Ms: floatPtr(120000), SampleCount: 10, OrchestratedRuns: 10},
				{Repository: "mattermost/mattermost", Lane: "l2", P50Ms: floatPtr(180000), P90Ms: floatPtr(240000), SampleCount: 10, OrchestratedRuns: 10},
			},
			ByRepo: map[string]kpi.DurationRepoRow{
				"mattermost/mattermost": {P50Ms: floatPtr(60000), P90Ms: floatPtr(120000), SampleCount: 20},
			},
		},
		Triage: &kpi.TriageSummary{
			RunCompletion: kpi.RunCompletionSummary{
				TotalRuns:      5,
				TimedOutRuns:   3,
				TimedOutByRepo: map[string]int{"mattermost/mattermost": 3, "mattermost/desktop": 0},
			},
		},
	}, kpi.FailuresResponse{Filters: norm}, now, false)
	if !strings.Contains(ov.Flaky.BaselineNote, "comparable apps only") {
		t.Fatalf("expected comparable apps note in Flaky.BaselineNote, got %q", ov.Flaky.BaselineNote)
	}
	if len(ov.RepoScorecard) > 0 && ov.RepoScorecard[0].PRDurationText != "1m" {
		t.Fatalf("scorecard exact ByRepo duration = %q, want 1m", ov.RepoScorecard[0].PRDurationText)
	}
	if ov.RepoScorecard[0].TimeoutsText != "3 timeouts" {
		t.Fatalf("scorecard web timeouts = %q, want 3 timeouts", ov.RepoScorecard[0].TimeoutsText)
	}

	// Empty duration row (e.g. repo with only main runs) must not inherit global duration from another repo.
	mixedRows := buildRepoScorecard(kpi.FilterOptions{}, kpi.SummaryResponse{
		MainPassRate: kpi.MainPassRate{
			ByLane: []kpi.MainLaneRow{
				{Repository: "mattermost/mattermost", App: "mattermost", LanesPassed: 4, LanesTotal: 5, TestsTotal: 100, FirstAttemptPassed: 95},
				{Repository: "mattermost/mattermost-mobile", App: "mobile", LanesPassed: 3, LanesTotal: 3, TestsTotal: 50, FirstAttemptPassed: 50},
			},
		},
		E2EDuration: kpi.E2EDurationSummary{
			P50Ms:       floatPtr(60000),
			P90Ms:       floatPtr(120000),
			SampleCount: 10,
			ByLane: []kpi.DurationLaneRow{
				{Repository: "mattermost/mattermost", App: "mattermost", Lane: "l1", P50Ms: floatPtr(60000), P90Ms: floatPtr(120000), SampleCount: 10},
			},
		},
	}, defaultState)
	if len(mixedRows) != 2 {
		t.Fatalf("expected 2 mixed scorecard rows, got %d", len(mixedRows))
	}
	if mixedRows[0].PRDurationText != "1m" || mixedRows[1].Repository != "mattermost/mattermost-mobile" || mixedRows[1].PRDurationText != kpiDash {
		t.Fatalf("scorecard duration isolation failed: web=%q mobile=%q (want 1m and %q)",
			mixedRows[0].PRDurationText, mixedRows[1].PRDurationText, kpiDash)
	}
	// Missing app entry in FlakyTests.ByApp renders N/A rather than 0.
	if mixedRows[0].FlakyText != kpiNotAvailable {
		t.Fatalf("scorecard FlakyText without ByApp entry = %q, want %q", mixedRows[0].FlakyText, kpiNotAvailable)
	}

	// Short ?repo= param must not duplicate the full-name tab and must keep ?show=all on All Repos tab.
	shortParams, _ := kpi.ParseSummaryParams(url.Values{"repo": {"mattermost-mobile"}}, now)
	shortBar := buildKPIFilterBarWithShowMode(shortParams, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost", "mattermost/mattermost-mobile"},
	}, "/kpi", kpi.SortOccurrencesDesc, kpiOverviewSortOptions, kpiShowAll)
	if len(shortBar.RepoTabs) != 3 {
		t.Fatalf("short repo tab count = %d, want 3 (no duplicate)", len(shortBar.RepoTabs))
	}
	if !shortBar.RepoTabs[2].Active || !strings.Contains(shortBar.RepoTabs[0].Href, "show=all") {
		t.Fatalf("short repo tab active=%v allReposHref=%q", shortBar.RepoTabs[2].Active, shortBar.RepoTabs[0].Href)
	}

	// Filtering only by ?lane= populates ActiveRepoLabel and keeps ShowLaneSelect enabled.
	laneOnlyParams, _ := kpi.ParseSummaryParams(url.Values{"lane": {"playwright-full"}}, now)
	laneOnlyOv := BuildKPIOverviewPageWithShow(SiteInfo{}, kpi.FilterOptions{Lanes: []string{"playwright-full"}}, kpi.SummaryResponse{Filters: laneOnlyParams}, kpi.FailuresResponse{Filters: laneOnlyParams}, now, false)
	if laneOnlyOv.ActiveRepoLabel != "playwright-full" || !laneOnlyOv.Filters.ShowLaneSelect {
		t.Fatalf("lane-only overview = (label=%q, ShowLaneSelect=%v), want (playwright-full, true)", laneOnlyOv.ActiveRepoLabel, laneOnlyOv.Filters.ShowLaneSelect)
	}

	// Failure detail OverviewHref preserves Page/Limit when populated on d.Filters (as ServeKPIFailureDetail does).
	roundTripParams := detailParams
	roundTripParams.Page = 2
	roundTripParams.Limit = 100
	roundTripDetail := BuildKPIFailureDetailPageWithShow(SiteInfo{}, kpi.FailureDetailResponse{Filters: roundTripParams}, now, true)
	if !strings.Contains(roundTripDetail.OverviewHref, "page=2") || !strings.Contains(roundTripDetail.OverviewHref, "limit=100") {
		t.Fatalf("detail OverviewHref must preserve page/limit when set: %q", roundTripDetail.OverviewHref)
	}
}

func floatTimePtr(t time.Time) *time.Time { return &t }

func TestKPIURLAndPaginationHardening(t *testing.T) {
	// safeExternalURL rejects control characters and non-HTTP(S) schemes.
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"https://github.com/mattermost/mattermost/issues/1", "https://github.com/mattermost/mattermost/issues/1"},
		{"https://github.com/a\nb", ""},
		{"http://example.com/\tfoo", ""},
		{"javascript:alert(1)", ""},
		{"https://", ""},
	} {
		raw := tc.raw
		if got := safeExternalURL(&raw); got != tc.want {
			t.Errorf("safeExternalURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// isSafeLocalReportHref rejects external hosts and control chars.
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"/", true},
		{"/reports/mattermost/main/abcdef1/e2e", true},
		{"https://evil.example/reports/1", false},
		{"//evil.example/reports/1", false},
		{"/\t/reports/1", false},
		{"/other/path", false},
	} {
		if got := isSafeLocalReportHref(tc.raw); got != tc.want {
			t.Errorf("isSafeLocalReportHref(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	// BuildKPIPRsPage neutralizes unsafe or root RunURL to empty (never falls back to /reports or /).
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	prParams, _ := kpi.ParsePRsRedParams(url.Values{}, now)
	prsPage := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
		Filters: prParams,
		Lanes: []kpi.RedPRLaneRow{
			{ReportGroupID: "rg-ext", GHPRNumber: 9, Repository: "mattermost/mattermost", Lane: "e2e", RunURL: "https://phish.example/evil", CreatedAt: now},
			{ReportGroupID: "rg-root", GHPRNumber: 10, Repository: "mattermost/mattermost", Lane: "e2e", RunURL: "/", CreatedAt: now},
		},
	}, now)
	if len(prsPage.Lanes) != 2 || prsPage.Lanes[0].RunURL != "" || prsPage.Lanes[1].RunURL != "" {
		t.Fatalf("unsafe/root RunURL not neutralized to empty: %+v", prsPage.Lanes)
	}

	// ServeHome, ServeRepo, and ServeKPIOverview reject overflowing pages & malformed queries with 400.
	h := &Handler{
		Pool: new(pgxpool.Pool),
		KPI:  &kpi.Store{Pool: new(pgxpool.Pool)},
	}
	r := chi.NewRouter()
	r.Get("/", h.ServeHome)
	r.Get("/reports/{repo}", h.ServeRepo)
	r.Get("/kpi", h.ServeKPIOverview)

	for _, path := range []string{
		"/?page=1001",
		"/reports/mattermost?page=1001",
		"/kpi?window=%ZZ",
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", path, rec.Code)
		}
	}

	// Single-lane views hide irrelevant empty Main/PR cards and always render pagination when rows exist.
	mainLaneParams, _ := kpi.ParseFailuresParams(url.Values{"repo": {"mattermost/mattermost-mobile"}, "lane": {"mobile-main-detox-android"}}, now)
	mainLanePage := BuildKPIOverviewPageWithShow(SiteInfo{}, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost-mobile"},
		Lanes: []string{"mobile-main-detox-android"},
	}, kpi.SummaryResponse{
		Filters: mainLaneParams,
		MainPassRate: kpi.MainPassRate{
			TestLevel: kpi.TestLevelPassRate{FirstAttemptPassed: 94, TotalTests: 95, PassRate: floatPtr(98.95)},
			LaneLevel: kpi.LaneLevelPassRate{TotalLanes: 1, UploadOnlyLanesCount: 1},
		},
	}, kpi.FailuresResponse{
		Filters:    mainLaneParams,
		Pagination: kpi.Pagination{Page: 1, Limit: 50, Total: 1, TotalPages: 1},
		Failures:   []kpi.RecurringFailureRow{{SignatureID: "sig-1", NormalizedMessage: "detox err", State: kpi.FailureStateNotEnoughRuns, OccurrenceCount: 1, LastSeenAt: now}},
	}, now, true)
	if !mainLanePage.MainPass.ShowCard || mainLanePage.PRFalseRed.ShowCard {
		t.Fatalf("main-only lane card visibility = (main=%v, pr=%v), want (true, false)", mainLanePage.MainPass.ShowCard, mainLanePage.PRFalseRed.ShowCard)
	}
	if !mainLanePage.ShowPagination {
		t.Fatal("expected ShowPagination=true when Total=1")
	}
	mainLaneHTML, err := RenderKPIOverview(mainLanePage)
	if err != nil {
		t.Fatalf("RenderKPIOverview main lane: %v", err)
	}
	if !strings.Contains(string(mainLaneHTML), "Page 1 of 1") {
		t.Fatal("expected single-page pagination summary 'Page 1 of 1'")
	}
	if strings.Contains(string(mainLaneHTML), "PR false-red rate") {
		t.Fatal("main-only single-lane page must hide empty PR false-red rate card")
	}
	if !strings.Contains(string(mainLaneHTML), "Low sample") {
		t.Fatal("single-lane page with n=1 run must display Low sample badge instead of red Action needed")
	}
	if strings.Contains(string(mainLaneHTML), "Lanes in Mobile") {
		t.Fatal("single-lane page must hide redundant 1-row Lanes table")
	}

	// RenderKPIFlaky, GitHub URL validation, and per-repo scorecard Timeouts isolation.
	flakyParams, _ := kpi.ParseFlakyParams(url.Values{"repo": {"mattermost/desktop"}}, now)
	flakyPage := BuildKPIFlakyPage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/desktop"}}, kpi.FlakyResponse{
		Filters:         flakyParams,
		WindowDays:      14,
		MinFlakyCommits: 2,
		Pagination:      kpi.Pagination{Page: 1, Limit: 50, Total: 1, TotalPages: 1},
		Tests: []kpi.FlakyTestRow{{
			TestID: "t-flaky-1", ZephyrKey: strPtr("MM-T4055"), File: "e2e/links.spec.ts",
			FullTitle: "Links > opens external URL", Repository: "mattermost/desktop",
			Framework: "playwright", FlakyCommitCount: 3, TotalCommitCount: 4, TotalRuns: 5,
			FlakeRate: 75.0, LastFlakyAt: now.Add(-2 * time.Hour), LastCommitSHA: "abcdef1234567",
			Lanes: []string{"desktop-pr"},
		}},
	}, now)
	flakyHTML, err := RenderKPIFlaky(flakyPage)
	if err != nil {
		t.Fatalf("RenderKPIFlaky: %v", err)
	}
	fs := string(flakyHTML)
	for _, want := range []string{`Flaky Tests`, `MM-T4055`, `3 / 4`, `75.0%`, `desktop-pr`, `https://github.com/mattermost/desktop/commit/abcdef1234567`, `Page 1 of 1`} {
		if !strings.Contains(fs, want) {
			t.Fatalf("RenderKPIFlaky missing %q", want)
		}
	}
	if githubPRURL("../evil", 10) != "" || githubCommitURL("mattermost/desktop", "not-a-sha!") != "" {
		t.Fatal("GitHub URL helpers must reject unsafe repo slugs or non-hex SHAs")
	}
	ovAllParams, _ := kpi.ParseFailuresParams(url.Values{}, now)
	ovTimeoutPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, kpi.SummaryResponse{
		Filters: ovAllParams,
		MainPassRate: kpi.MainPassRate{ByLane: []kpi.MainLaneRow{
			{App: "mattermost", Repository: "mattermost/mattermost", Lane: "main", LanesPassed: 5, LanesTotal: 5, OrchestratedRuns: 5},
		}},
		Triage: &kpi.TriageSummary{RunCompletion: kpi.RunCompletionSummary{
			TotalRuns: 10, TimedOutRuns: 9, TimedOutByRepo: map[string]int{"mattermost/mattermost": 2},
		}},
	}, kpi.FailuresResponse{Filters: ovAllParams}, now)
	if len(ovTimeoutPage.RepoScorecard) != 1 || ovTimeoutPage.RepoScorecard[0].TimeoutsText != "2 timeouts" {
		t.Fatalf("expected per-repo timeouts '2 timeouts' (not global 9), got %+v", ovTimeoutPage.RepoScorecard)
	}
}

func TestKPIHardeningPass_P0AndP1(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	// P0-1, P0-2, P0-4, P1-2, P1-6 on Overview:
	// - Single-lane pulse names repo+lane and marks low sample
	// - Window != 14d qualifies flaky count with (14d) and kpiFlakyHref stays on 14d
	// - PR run time completion uses PRRunCompletion (stage='pr'), never all-stage RunCompletion
	// - ShowAll preserved on RepoTabs / WindowPills / failure drilldown links
	// - Lane filter without Repo still enables ShowLaneSelect and keeps All Repos inactive
	ovParams, err := kpi.ParseFailuresParams(url.Values{
		"repo":   {"mattermost/mattermost-mobile"},
		"lane":   {"mobile-main-detox-android"},
		"window": {"7d"},
	}, now)
	if err != nil {
		t.Fatalf("ParseFailuresParams: %v", err)
	}
	prComp := 90.0
	allComp := 50.0
	ovPage := BuildKPIOverviewPageWithShow(
		SiteInfo{},
		kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/mattermost-mobile"}},
		kpi.SummaryResponse{
			Filters: ovParams,
			MainPassRate: kpi.MainPassRate{
				LaneLevel: kpi.LaneLevelPassRate{PassedLanes: 0, TotalLanes: 1, PassRate: floatPtr(0)},
			},
			FlakyTests:  kpi.FlakySummary{Count: 3},
			E2EDuration: kpi.E2EDurationSummary{SampleCount: 10, P50Ms: floatPtr(60000), P90Ms: floatPtr(90000)},
			Triage: &kpi.TriageSummary{
				RunCompletion: kpi.RunCompletionSummary{
					TotalRuns: 100, CompletedRuns: 50, TimedOutRuns: 10, CompletionRate: &allComp,
				},
				PRRunCompletion: &kpi.RunCompletionSummary{
					TotalRuns: 10, CompletedRuns: 9, TimedOutRuns: 1, CompletionRate: &prComp,
				},
			},
		},
		kpi.FailuresResponse{
			Filters: ovParams,
			Failures: []kpi.RecurringFailureRow{
				{SignatureID: "sig-show", NormalizedMessage: "detox crash", State: kpi.FailureStateActive, OccurrenceCount: 2, LastSeenAt: now},
			},
		},
		now,
		true,
	)
	if !strings.Contains(ovPage.FlakyHref, "window=7d") {
		t.Fatalf("FlakyHref must preserve active window=7d, got %q", ovPage.FlakyHref)
	}
	if !strings.Contains(ovPage.Flaky.RuleNote, "Last 7d") {
		t.Fatalf("Flaky.RuleNote must reflect active 7d window, got %q", ovPage.Flaky.RuleNote)
	}
	if ovPage.E2EDuration.CompletedRuns != 9 || ovPage.E2EDuration.TimedOutRuns != 1 || ovPage.E2EDuration.CompletionRate != "90.0%" {
		t.Fatalf("PR run time card must use PRRunCompletion (9/1/90%%), got %+v", ovPage.E2EDuration)
	}
	if !strings.Contains(ovPage.Failures[0].Href, "show=all") {
		t.Fatalf("failure link must preserve show=all, got %q", ovPage.Failures[0].Href)
	}
	if len(ovPage.Filters.WindowPills) == 0 || !strings.Contains(ovPage.Filters.WindowPills[0].Href, "show=all") {
		t.Fatalf("window pills must preserve show=all, got %+v", ovPage.Filters.WindowPills)
	}

	// Lane-only URL without repo= must not select All Repos and must keep lane dropdown visible.
	laneOnlyParams, _ := kpi.ParseFailuresParams(url.Values{"lane": {"mobile-main-detox-android"}}, now)
	laneOnlyPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost-mobile"},
		Lanes: []string{"mobile-main-detox-android"},
	}, kpi.SummaryResponse{Filters: laneOnlyParams}, kpi.FailuresResponse{Filters: laneOnlyParams}, now)
	if !laneOnlyPage.Filters.ShowLaneSelect || laneOnlyPage.Filters.RepoTabs[0].Active {
		t.Fatalf("lane-only view: ShowLaneSelect=%v AllReposActive=%v", laneOnlyPage.Filters.ShowLaneSelect, laneOnlyPage.Filters.RepoTabs[0].Active)
	}

	// P0-3 on /kpi/prs: resolved via newer commit -> Newer commit green (never "Fixed"); partial main -> "Some errors on main".
	prParams, _ := kpi.ParsePRsRedParams(url.Values{}, now)
	prsPage := BuildKPIPRsPage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
		Filters: prParams,
		Lanes: []kpi.RedPRLaneRow{
			{
				ReportGroupID: "rg-1", Repository: "mattermost/mattermost", Lane: "e2e-pr", GHPRNumber: 42,
				CommitSHA: "abcdef1234567", Settled: true, StillRed: false, WentGreenOnRerun: false,
				FailingOnMain: true, AllSignaturesFailingElsewhere: false, Reason: kpi.ReasonOther,
				CreatedAt: now.Add(-30 * time.Hour),
			},
		},
	}, now)
	if prsPage.Lanes[0].StatusLabel != kpiStatusNewerCommitGreen {
		t.Fatalf("resolved non-rerun row StatusLabel = %q, want 'Newer commit green'", prsPage.Lanes[0].StatusLabel)
	}
	if prsPage.Lanes[0].CauseLabel != "Some errors on main" {
		t.Fatalf("partial main failure CauseLabel = %q, want 'Some errors on main'", prsPage.Lanes[0].CauseLabel)
	}

	// P0-4 & P0-6 & P1-4 on /kpi/flaky: default 14d does not leak ?window=14d back to Overview/PRs/RepoHref; renders LastRunURL and CI runs header.
	flakyParams, _ := kpi.ParseFlakyParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	flakyPage := BuildKPIFlakyPage(SiteInfo{}, kpi.FilterOptions{}, kpi.FlakyResponse{
		Filters:    flakyParams,
		WindowDays: 14,
		Tests: []kpi.FlakyTestRow{{
			TestID: "t-1", FullTitle: "Test > flaky", Repository: "mattermost/mattermost",
			LastFlakyAt: now, LastCommitSHA: "abcdef1234567", LastRunURL: "/reports/mattermost/main/abcdef1/e2e",
			Lanes: []string{"e2e-pw"},
		}},
	}, now)
	if strings.Contains(flakyPage.OverviewHref, "window=14d") || strings.Contains(flakyPage.PRsHref, "window=14d") || strings.Contains(flakyPage.Tests[0].RepoHref, "window=14d") {
		t.Fatalf("flaky page leaked window=14d into links: ov=%q prs=%q repo=%q", flakyPage.OverviewHref, flakyPage.PRsHref, flakyPage.Tests[0].RepoHref)
	}
	flakyHTML, err := RenderKPIFlaky(flakyPage)
	if err != nil {
		t.Fatalf("RenderKPIFlaky: %v", err)
	}
	for _, want := range []string{`>CI runs</th>`, `href="/reports/mattermost/main/abcdef1/e2e"`, `Run &rarr;`} {
		if !strings.Contains(string(flakyHTML), want) {
			t.Fatalf("RenderKPIFlaky missing %q", want)
		}
	}

	// P0-6, P1-2, P1-3, P1-5, P1-7 on Failure Detail:
	// - Root breadcrumb links to /kpi (no repo/lane) with show=all
	// - Multi-repo PR chips leave Href empty while FirstSeen retains explicit PRURL
	// - LatestRunURL renders View latest run
	// - Low-sample 14d rate does not repeat occurrences/runs twice
	failParams, _ := kpi.ParseFailureDetailParams(url.Values{"repo": {"mattermost/mattermost"}, "lane": {"e2e-pw"}}, now)
	rate1k := 1000.0
	prNum := 888
	detailPage := BuildKPIFailureDetailPageWithShow(SiteInfo{}, kpi.FailureDetailResponse{
		Filters:           failParams,
		ErrorClass:        strPtr("TimeoutError"),
		NormalizedMessage: "timeout waiting for selector",
		OccurrenceCount:   33,
		AffectedTestRuns:  33,
		AffectedTestCount: 3,
		RatePer1k:         &rate1k,
		Occurrences14d:    33,
		AffectedRuns14d:   33,
		RatePer1k14d:      &rate1k,
		FirstSeen: kpi.FailureFirstSeen{
			FirstSeenAt: now.Add(-7 * 24 * time.Hour),
			Repository:  strPtr("mattermost/mattermost"),
			GHPRNumber:  &prNum,
			RunURL:      "/reports/mattermost/main/1111111/e2e-pw",
		},
		LatestRunURL: "/reports/mattermost/main/2222222/e2e-pw",
		AffectedRepos: []kpi.FailureAffectedRepo{
			{Repository: "mattermost/mattermost", App: "mattermost"},
			{Repository: "mattermost/desktop", App: "desktop"},
		},
		PRNumbers: []int{888, 101},
		LatestVerdict: &kpi.FailureVerdict{
			Label:     "cleared",
			CreatedAt: now.Add(-time.Hour),
		},
	}, now, true)
	if detailPage.Breadcrumbs[0].Href != detailPage.OverviewHref || detailPage.Breadcrumbs[1].Href != "/kpi?repo=mattermost%2Fmattermost&show=all" {
		t.Fatalf("unexpected breadcrumbs: %+v", detailPage.Breadcrumbs)
	}
	if detailPage.PRLinks[0].Href != "" || !strings.Contains(detailPage.FirstSeen.PRURL, "/mattermost/mattermost/pull/888") {
		t.Fatalf("multi-repo PR links must stay unlinked while FirstSeen keeps PRURL: links=%+v fs=%+v", detailPage.PRLinks, detailPage.FirstSeen)
	}
	detailHTML, err := RenderKPIFailureDetail(detailPage)
	if err != nil {
		t.Fatalf("RenderKPIFailureDetail: %v", err)
	}
	ds := string(detailHTML)
	for _, want := range []string{`Impact (Last 30d)`, `View latest run &rarr;`, `/reports/mattermost/main/2222222/e2e-pw`} {
		if !strings.Contains(ds, want) {
			t.Fatalf("RenderKPIFailureDetail missing %q", want)
		}
	}
	if strings.Contains(ds, "· <time") && strings.Contains(ds, ">\n      · <time") {
		t.Fatal("empty DecidedBy must not produce leading middot")
	}

	// Explicit ?show=active is preserved on window pills, repo tabs, and failure drilldown links.
	activePage := BuildKPIOverviewPageWithShowMode(SiteInfo{}, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost", "mattermost/desktop"},
	}, kpi.SummaryResponse{Filters: ovParams}, kpi.FailuresResponse{
		Filters: ovParams,
		Failures: []kpi.RecurringFailureRow{
			{SignatureID: "sig-act", NormalizedMessage: "act err", State: kpi.FailureStateActive, OccurrenceCount: 1, LastSeenAt: now},
		},
	}, now, "active")
	if !strings.Contains(activePage.Filters.WindowPills[0].Href, "show=active") ||
		!strings.Contains(activePage.Filters.RepoTabs[0].Href, "show=active") ||
		!strings.Contains(activePage.Failures[0].Href, "show=active") {
		t.Fatalf("show=active must be preserved on window pills, repo tabs, and failure links: pills=%+v tabs=%+v fail=%q",
			activePage.Filters.WindowPills, activePage.Filters.RepoTabs, activePage.Failures[0].Href)
	}

	// Lane breakdown PR drilldown preserves both repo= and lane= even under All Repos.
	allReposParams, _ := kpi.ParseFailuresParams(url.Values{}, now)
	lanePRPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost", "mattermost/desktop"},
	}, kpi.SummaryResponse{
		Filters: allReposParams,
		E2EDuration: kpi.E2EDurationSummary{
			ByLane: []kpi.DurationLaneRow{
				{Repository: "mattermost/desktop", Lane: "e2e-desktop", OrchestratedRuns: 2},
			},
		},
		PRFalseRed: &kpi.PRFalseRedSummary{
			ByLane: []kpi.PRFalseRedLaneRow{
				{Repository: "mattermost/desktop", Lane: "e2e-desktop", SettledRedLanes: 2, SettledFalseRedLanes: 1},
			},
		},
	}, kpi.FailuresResponse{Filters: allReposParams}, now)
	if len(lanePRPage.LaneRows) != 1 ||
		!strings.Contains(lanePRPage.LaneRows[0].PRsHref, "repo=mattermost%2Fdesktop") ||
		!strings.Contains(lanePRPage.LaneRows[0].PRsHref, "lane=e2e-desktop") {
		t.Fatalf("lane PR drilldown must preserve both repo and lane: %+v", lanePRPage.LaneRows)
	}
}

func TestKPIOverviewAndPRs_TriageVerdicts(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	prParams, _ := kpi.ParsePRsRedParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	conf := 0.92
	triageData := kpi.PRTriageVerdictsResponse{
		UnblockedPRCount:      1,
		UnblockedVerdictCount: 2,
		BlockedPRCount:        1,
		BlockedVerdictCount:   1,
		TotalTriagedPRCount:   1,
		TotalVerdicts:         3,
		ReusedCount:           1,
		UnblockReasons:        []kpi.TriageReasonCount{{Reason: "R-04", Count: 1}, {Reason: "ai", Count: 1}},
		BlockReasons:          []kpi.TriageReasonCount{{Reason: "ai", Count: 1}},
		Verdicts: []kpi.PRTriageVerdictRow{
			{
				ID:            "v-1",
				ReportGroupID: "01a220ad-cc60-4f7c-823a-111111111111",
				Repository:    "mattermost/mattermost",
				PRNumber:      40217,
				Lane:          "playwright-full-enterprise-upgrade-from-release-12.0",
				CommitSHA:     "8ef4397d64",
				RunURL:        "/reports/mattermost/pr-40217/8ef4397/playwright-full-enterprise-upgrade-from-release-12.0",
				TestTitle:     "Upgrade > login",
				SignatureID:   "sig-123",
				ErrorClass:    "TimeoutError",
				ErrorMessage:  "element missing",
				Label:         "cleared",
				Outcome:       "unblocked",
				DecidedBy:     "rules+ai",
				Rule:          "R-04",
				Confidence:    &conf,
				Model:         "claude-sonnet",
				Summary:       "Known infra flake unrelated to PR diff.",
				TriageURL:     "https://github.com/mattermost/mattermost/actions/runs/46067058066",
				Reused:        true,
				CreatedAt:     now.Add(-time.Hour),
			},
			{
				ID:            "v-2",
				ReportGroupID: "01a220ad-ff05-4f7c-823a-222222222222",
				Repository:    "mattermost/mattermost",
				PRNumber:      40217,
				Lane:          "playwright-full-enterprise-upgrade-from-release-12.1",
				CommitSHA:     "8ef4397d64",
				Label:         "kept_red",
				Outcome:       "blocked",
				DecidedBy:     "ai",
				Model:         "claude-opus",
				Summary:       "Regression matches modified plugin API handler.",
				TriageURL:     "javascript:alert(1)",
				CreatedAt:     now.Add(-30 * time.Minute),
			},
		},
	}

	ovPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost"},
	}, kpi.SummaryResponse{Filters: prParams}, kpi.FailuresResponse{Filters: prParams}, now)
	ApplyPRTriageOverview(&ovPage, triageData)
	ovHTML, err := RenderKPIOverview(ovPage)
	if err != nil {
		t.Fatalf("RenderKPIOverview: %v", err)
	}
	os := string(ovHTML)
	for _, want := range []string{
		`AI triage verdicts`,
		`1 PR triaged · 3 verdicts`,
		`2 verdicts`,
		`1 verdict`,
		`R-04 (1)`,
		`#ai-triage`,
	} {
		if !strings.Contains(os, want) {
			t.Fatalf("RenderKPIOverview missing %q", want)
		}
	}

	prsPage := BuildKPIPRsPageWithTriage(SiteInfo{}, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost"},
	}, kpi.PRRedResponse{Filters: prParams}, triageData, "", now)
	prsHTML, err := RenderKPIPRs(prsPage)
	if err != nil {
		t.Fatalf("RenderKPIPRs: %v", err)
	}
	ps := string(prsHTML)
	for _, want := range []string{
		`AI triage verdicts`,
		`Unblocked`,
		`Blocked`,
		`1 verdict`,
		`Known infra flake unrelated to PR diff.`,
		`Regression matches modified plugin API handler.`,
		`R-04`,
		`92%`,
		`Model: claude-sonnet`,
		`/kpi/failures/sig-123`,
		`/kpi/triage/01a220ad-cc60-4f7c-823a-111111111111`,
		`View triage summary &rarr;`,
		`GitHub run &nearr;`,
		`https://github.com/mattermost/mattermost/actions/runs/46067058066`,
	} {
		if !strings.Contains(ps, want) {
			t.Fatalf("RenderKPIPRs missing %q", want)
		}
	}
	for _, forbid := range []string{
		`javascript:alert(1)`,
		`<span class="kpi-badge kpi-badge-neutral">ai</span>`,
		`<span class="kpi-chip mono">cleared</span>`,
		`<span class="kpi-chip mono">kept_red</span>`,
	} {
		if strings.Contains(ps, forbid) {
			t.Fatalf("RenderKPIPRs must not contain %q", forbid)
		}
	}
}

func TestKPITriageDetail_RenderMarkdownAndSafety(t *testing.T) {
	md := renderSafeTriageMarkdown("### Triage Overview\n> Automated PR gate\n\n| Test | Verdict |\n| --- | --- |\n| `login.spec.ts` | **flaky** [PR](https://github.com/mattermost/mattermost/pull/1) |\n\n- Check [bad](javascript:alert(1))\n- <script>alert(1)</script>\n\n<details>\n<summary>Reasoning</summary>\n\nRetry passed on clean agent.\n\n</details>")
	ms := string(md)
	for _, want := range []string{
		`<h5>Triage Overview</h5>`,
		`<blockquote>Automated PR gate</blockquote>`,
		`<table class="kpi-table kpi-triage-md-table">`,
		`<code>login.spec.ts</code>`,
		`<strong>flaky</strong>`,
		`<a href="https://github.com/mattermost/mattermost/pull/1"`,
		`<details class="kpi-triage-details">`,
		`<summary>Reasoning</summary>`,
		`&lt;script&gt;alert(1)&lt;/script&gt;`,
	} {
		if !strings.Contains(ms, want) {
			t.Fatalf("renderSafeTriageMarkdown missing %q in:\n%s", want, ms)
		}
	}
	for _, forbid := range []string{`<script>`, `href="javascript:`} {
		if strings.Contains(ms, forbid) {
			t.Fatalf("renderSafeTriageMarkdown must not contain %q", forbid)
		}
	}

	// Regression: # H1, #### H4, #hashtag, and multiline <summary> must never infinite-loop in renderTriageParagraph.
	edgeMD := string(renderSafeTriageMarkdown("# H1 Title\n#### H4 Sub\n#hashtag line\n<details>\n<summary>\nmultiline summary\n</summary>\n</details>"))
	for _, want := range []string{
		`<h4>H1 Title</h4>`,
		`<h5>H4 Sub</h5>`,
		`<p>#hashtag line</p>`,
		`<p>&lt;summary&gt; multiline summary &lt;/summary&gt;</p>`,
	} {
		if !strings.Contains(edgeMD, want) {
			t.Fatalf("edge renderSafeTriageMarkdown missing %q in:\n%s", want, edgeMD)
		}
	}
	// Single-line <details><summary>Title</summary>body</details> preserves body, and /kpi/ control chars are rejected.
	inlineDetails := string(renderSafeTriageMarkdown("<details><summary>Title</summary>inline body</details>\n[bad](/kpi/foo\tbar)"))
	if !strings.Contains(inlineDetails, `<summary>Title</summary>`) || !strings.Contains(inlineDetails, `<p>inline body</p>`) || !strings.Contains(inlineDetails, `</details>`) {
		t.Fatalf("single-line details dropped body/closing tag: %s", inlineDetails)
	}
	if strings.Contains(inlineDetails, `href="/kpi/foo`) {
		t.Fatalf("/kpi/ href with control char must be rejected: %s", inlineDetails)
	}
	for _, h := range []*Handler{{}, {KPI: &kpi.Store{}}} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/kpi/triage/01a220ad-cc60-4f7c-823a-111111111111", nil)
		h.ServeKPITriageDetail(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("ServeKPITriageDetail nil KPI/pool status = %d, want 503", rec.Code)
		}
	}

	// Regression: wide/tall Markdown tables cap emitted cells to prevent quadratic HTML bloat.
	const wideCols = 50
	var tbl strings.Builder
	tbl.WriteByte('|')
	for c := range wideCols {
		fmt.Fprintf(&tbl, " C%d |", c)
	}
	tbl.WriteString("\n|")
	for range wideCols {
		tbl.WriteString(" --- |")
	}
	tbl.WriteByte('\n')
	for r := range 120 {
		fmt.Fprintf(&tbl, "| r%d |\n", r)
	}
	wideOut := string(renderSafeTriageMarkdown(tbl.String()))
	if tdCount := strings.Count(wideOut, "<td>"); tdCount > 4000 {
		t.Fatalf("table cell count = %d, want <= 4000", tdCount)
	}
	if !strings.Contains(wideOut, "Table truncated to display limit.") {
		t.Fatal("truncated table missing display-limit notice")
	}

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	pr := 40217
	page := BuildKPITriageDetailPage(SiteInfo{}, kpi.TriageGroupDetail{
		ReportGroupID: "01a220ad-cc60-4f7c-823a-111111111111",
		Repository:    "mattermost/mattermost",
		Branch:        "pr-40217",
		CommitSHA:     "8ef4397d64",
		Lane:          "playwright-full-enterprise-upgrade-from-release-12.0",
		Framework:     "playwright",
		Stage:         "pr",
		Status:        "completed",
		PRNumber:      &pr,
		TriageURL:     "https://github.com/mattermost/mattermost/actions/runs/46067058066",
		TriageSummary: "## Triage Summary\n| Spec | Result |\n| --- | --- |\n| `display.spec.ts` | caused by PR |\n",
		CreatedAt:     now.Add(-2 * time.Hour),
		Verdicts: []kpi.PRTriageVerdictRow{
			{
				ID:            "v-prod",
				ReportGroupID: "01a220ad-cc60-4f7c-823a-111111111111",
				Repository:    "mattermost/mattermost",
				PRNumber:      40217,
				Lane:          "playwright-full-enterprise-upgrade-from-release-12.0",
				Label:         "caused by PR",
				Outcome:       "blocked",
				DecidedBy:     "ai",
				Summary:       "Selector changed in PR.",
				CreatedAt:     now.Add(-time.Hour),
			},
		},
	}, now)
	html, err := RenderKPITriageDetail(page)
	if err != nil {
		t.Fatalf("RenderKPITriageDetail: %v", err)
	}
	hs := string(html)
	for _, want := range []string{
		`Workflow Triage Summary`,
		`<h4>Triage Summary</h4>`,
		`<table class="kpi-table kpi-triage-md-table">`,
		`<code>display.spec.ts</code>`,
		`<span class="kpi-chip mono">caused by PR</span>`,
		`Selector changed in PR.`,
	} {
		if !strings.Contains(hs, want) {
			t.Fatalf("RenderKPITriageDetail missing %q", want)
		}
	}

	emptyPage := BuildKPITriageDetailPage(SiteInfo{}, kpi.TriageGroupDetail{
		ReportGroupID: "01a220ad-ff05-4f7c-823a-222222222222",
		Repository:    "mattermost/mattermost",
		Lane:          "playwright-full-enterprise",
		CreatedAt:     now.Add(-time.Hour),
	}, now)
	emptyHTML, err := RenderKPITriageDetail(emptyPage)
	if err != nil {
		t.Fatalf("RenderKPITriageDetail (empty): %v", err)
	}
	if !strings.Contains(string(emptyHTML), `No Markdown workflow summary stored for this run`) {
		t.Fatal("RenderKPITriageDetail without markdown should show helpful empty state")
	}

	// Regression (CodeRabbit): do not display "flaky rerun" when wentGreen == 0 && failingElsewhere > 0.
	subText, subClass := formatRepoPRFalseRedCell(&repoAccum{
		settledRed:       4,
		settledFalse:     2,
		wentGreen:        0,
		failingElsewhere: 2,
	})
	_ = subText
	if subClass != "shared issue" {
		t.Fatalf("formatRepoPRFalseRedCell sub = %q, want %q", subClass, "shared issue")
	}
}

func TestKPIMetricsBackport_ScorecardDurationFlakyAndFailureDaily(t *testing.T) {
	// 1. ShowLaneSelect appears with >= 2 lanes on a single repo.
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	singleParams, _ := kpi.ParseSummaryParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	bar := buildKPIFilterBar(singleParams, kpi.FilterOptions{
		Repos: []string{"mattermost/mattermost"},
		Lanes: []string{"lane-a", "lane-b"},
	}, "/kpi/prs", kpi.SortAgeDesc, nil)
	if !bar.ShowLaneSelect {
		t.Fatal("ShowLaneSelect must be true when a repository has >= 2 lanes")
	}

	// 3. Flaky card gates HasData on FlakyTests.LaneCoverage and marks mixed comparable cohorts.
	flakyZeroCov := buildFlakyCard(kpi.SummaryResponse{
		MainPassRate: kpi.MainPassRate{LaneCoverage: kpi.LaneCoverage{TotalRuns: 10}},
		FlakyTests:   kpi.FlakySummary{Count: 0, LaneCoverage: kpi.LaneCoverage{TotalRuns: 0}},
	}, "/kpi/flaky")
	if flakyZeroCov.HasData {
		t.Fatal("buildFlakyCard HasData must be false when FlakyTests.LaneCoverage.TotalRuns == 0")
	}
	flakyMixed := buildFlakyCard(kpi.SummaryResponse{
		FlakyTests: kpi.FlakySummary{
			Count:        25,
			Delta:        intPtr(-5),
			LaneCoverage: kpi.LaneCoverage{TotalRuns: 10},
			ByApp: []kpi.AppFlakyCount{
				{App: "web", Count: 5, Delta: intPtr(-5)},
				{App: "mobile", Count: 20, Delta: nil},
			},
		},
	}, "/kpi/flaky")
	if !strings.Contains(flakyMixed.BaselineNote, "comparable apps only") {
		t.Fatalf("expected comparable-apps note in flaky card, got %q", flakyMixed.BaselineNote)
	}

	// 4. Scorecard uses exact ByRepo duration and omits multi-repo multi-lane weighted guesses.
	exactText, exactSub := formatRepoDurationCell(&repoAccum{repo: "mattermost/mattermost", durSamples: 10, durLaneCount: 2}, 2, kpi.E2EDurationSummary{
		ByRepo: map[string]kpi.DurationRepoRow{
			"mattermost/mattermost": {P50Ms: floatPtr(60000), P90Ms: floatPtr(120000), SampleCount: 105},
		},
	})
	if exactText != "1m" || !strings.Contains(exactSub, "2m (105)") {
		t.Fatalf("exact ByRepo duration = (%q, %q), want (1m, p90: 2m (105))", exactText, exactSub)
	}
	approxText, _ := formatRepoDurationCell(&repoAccum{repo: "mattermost/mattermost", durSamples: 10, durLaneCount: 2}, 2, kpi.E2EDurationSummary{})
	if approxText != kpiDash {
		t.Fatalf("multi-lane without exact repo duration = %q, want %q", approxText, kpiDash)
	}

	// 6. Failure detail HasDaily is false when all daily buckets have 0 failures and 0 test runs.
	failParams, _ := kpi.ParseFailureDetailParams(url.Values{"window": {"7d"}}, now)
	emptyDaily := BuildKPIFailureDetailPage(SiteInfo{}, kpi.FailureDetailResponse{
		Filters: failParams,
		DailySeries: []kpi.FailureDailyPoint{
			{Date: "2026-11-28", OccurrenceCount: 0, AffectedTestRuns: 0},
			{Date: "2026-11-29", OccurrenceCount: 0, AffectedTestRuns: 0},
		},
	}, now)
	if emptyDaily.HasDaily {
		t.Fatal("HasDaily must be false when no day has failures or test runs")
	}

	// 7. Empty duration row (e.g. repo with only main runs) must not inherit global duration from another repo.
	mixedRows := buildRepoScorecard(kpi.FilterOptions{}, kpi.SummaryResponse{
		MainPassRate: kpi.MainPassRate{
			ByLane: []kpi.MainLaneRow{
				{Repository: "mattermost/mattermost", App: "mattermost", LanesPassed: 4, LanesTotal: 5, TestsTotal: 100, FirstAttemptPassed: 95},
				{Repository: "mattermost/mattermost-mobile", App: "mobile", LanesPassed: 3, LanesTotal: 3, TestsTotal: 50, FirstAttemptPassed: 50},
			},
		},
		E2EDuration: kpi.E2EDurationSummary{
			P50Ms:       floatPtr(60000),
			P90Ms:       floatPtr(120000),
			SampleCount: 10,
			ByLane: []kpi.DurationLaneRow{
				{Repository: "mattermost/mattermost", App: "mattermost", Lane: "l1", P50Ms: floatPtr(60000), P90Ms: floatPtr(120000), SampleCount: 10},
			},
		},
	}, KPIFilterState{Window: failParams.Window, Limit: failParams.Limit})
	if len(mixedRows) != 2 {
		t.Fatalf("expected 2 mixed scorecard rows, got %d", len(mixedRows))
	}
	if mixedRows[0].PRDurationText != "1m" || mixedRows[1].Repository != "mattermost/mattermost-mobile" || mixedRows[1].PRDurationText != kpiDash {
		t.Fatalf("scorecard duration isolation failed: web=%q mobile=%q (want 1m and %q)",
			mixedRows[0].PRDurationText, mixedRows[1].PRDurationText, kpiDash)
	}
}

func TestFailureFormatAndOverviewRedesign(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		errClass  *string
		msg       string
		wantCat   string
		wantSub   string
		forbidSub string
	}{
		{
			name:    "detox timeout",
			msg:     `Test Failed: Timed out while waiting for expectation: TOEXIST WITH MATCHER(id == “interactive_dialog.screen”) TIMEOUT(<dur>)`,
			wantCat: "UI Timeout",
			wantSub: "Timed out waiting for interactive_dialog.screen",
		},
		{
			name:    "detox element missing",
			msg:     `Test Failed: No elements found for “MATCHER(id == “interactive_dialog.screen”)”`,
			wantCat: "Element Missing",
			wantSub: "Element not found: interactive_dialog.screen",
		},
		{
			name:     "cypress element timeout",
			errClass: strPtr("AssertionError"),
			msg:      "AssertionError: Timed out retrying after <dur>: Expected to find element: `.react-select__option`, but never found it. Queried from:",
			wantCat:  "UI Timeout",
			wantSub:  "Element .react-select__option not found",
		},
		{
			name:    "playwright selector timeout",
			msg:     `Error: Timed out waiting for selector ".sectionNoticeButton.btn-primary" to be visible`,
			wantCat: "UI Timeout",
			wantSub: "Timed out waiting for .sectionNoticeButton.btn-primary",
		},
		{
			name:    "playwright locator timeout",
			msg:     "TimeoutError: locator.scrollIntoViewIfNeeded: Timeout <dur> exceeded.",
			wantCat: "UI Timeout",
			wantSub: "locator.scrollIntoViewIfNeeded timed out",
		},
		{
			name:    "browser closed",
			msg:     "Error: page.waitForSelector: Target page, context or browser has been closed",
			wantCat: "Browser Closed",
			wantSub: "Browser or page closed during page.waitForSelector",
		},
		{
			name:      "api json error",
			errClass:  strPtr("Error"),
			msg:       `Error: apiSetChannelAttributeFieldRequired: {"id":"api.property_field.required.channels_missing_values.app_error","message":"This attribute can't be marked as required yet.","detailed_error":"","request_id":"<hex>","status_code":<num>}`,
			wantCat:   "API Error",
			wantSub:   "apiSetChannelAttributeFieldRequired: This attribute can't be marked as required yet.",
			forbidSub: "request_id",
		},
		{
			name:      "android login unreachable",
			errClass:  strPtr("Error"),
			msg:       "Error: waitForAndroidLoginAvailable: usernameInput not reachable within <dur>",
			wantCat:   "UI Timeout",
			wantSub:   "waitForAndroidLoginAvailable: usernameInput not reachable (timed out)",
			forbidSub: "<dur>",
		},
		{
			name:    "envoy upstream connection refused",
			msg:     `Error: apiCleanupClassification: admin login failed: "upstream connect error or disconnect/reset before headers. reset reason: remote connection failure, transport failure reason: delayed connect error: Connection refused"`,
			wantCat: "Infra",
			wantSub: "apiCleanupClassification: upstream connection refused",
		},
		{
			name:    "hook timeout",
			msg:     `Error: thrown: "Exceeded timeout of <dur> for a hook.`,
			wantCat: "Hook Timeout",
			wantSub: "Test hook exceeded timeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat, _, sum := classifyAndSummarizeFailure(tc.errClass, tc.msg)
			if cat != tc.wantCat {
				t.Fatalf("category = %q, want %q", cat, tc.wantCat)
			}
			if sum != tc.wantSub {
				t.Fatalf("summary = %q, want %q", sum, tc.wantSub)
			}
			if tc.forbidSub != "" && strings.Contains(sum, tc.forbidSub) {
				t.Fatalf("summary unexpectedly contained %q: %q", tc.forbidSub, sum)
			}
			if strings.Contains(sum, "Fixed") {
				t.Fatalf("summary violated copy guardrail: %q", sum)
			}
		})
	}

	if got := shortFrameLocation("postSlashCommandDirect (<repo>/detox/e2e/support/interactive_dialog_plugin_helper.ts:224:78)"); got != "interactive_dialog_plugin_helper.ts" {
		t.Fatalf("shortFrameLocation(detox) = %q", got)
	}
	if got := shortFrameLocation("e2e/interactive_dialog_multiselect.spec.ts:25:7"); got != "interactive_dialog_multiselect.spec.ts" {
		t.Fatalf("shortFrameLocation(spec) = %q", got)
	}

	// Render Overview and verify clean 4-column table (no Trend), no pulse strip, and no duplicate Detox message.
	params, err := kpi.ParseFailuresParams(url.Values{"window": {"30d"}}, now)
	if err != nil {
		t.Fatalf("ParseFailuresParams: %v", err)
	}
	detoxMsg := `Test Failed: Timed out while waiting for expectation: TOEXIST WITH MATCHER(id == “interactive_dialog.screen”) TIMEOUT(<dur>)`
	frame := "postSlashCommandDirect (<repo>/detox/e2e/support/interactive_dialog_plugin_helper.ts:224:78)"
	ovPage := BuildKPIOverviewPage(
		SiteInfo{},
		kpi.FilterOptions{Repos: []string{"mattermost/mattermost-mobile", "mattermost/desktop"}},
		kpi.SummaryResponse{
			Filters: params,
			MainPassRate: kpi.MainPassRate{
				ByLane: []kpi.MainLaneRow{
					{Repository: "mattermost/mattermost-mobile", App: "mobile", Lane: "mobile-main-detox", LanesPassed: 1, LanesTotal: 2},
				},
			},
		},
		kpi.FailuresResponse{
			Filters: params,
			Summary: kpi.RecurringFailuresSummary{ActiveCount: 1, ResurfacedCount: 1, TotalSignatures: 2},
			Failures: []kpi.RecurringFailureRow{
				{
					SignatureID:       "sig-detox",
					NormalizedMessage: detoxMsg,
					TopFrame:          &frame,
					State:             kpi.FailureStateActive,
					OccurrenceCount:   31,
					AffectedTestCount: 21,
					GroupCount:        3,
					Repositories:      []string{"mattermost/mattermost-mobile"},
					LastSeenAt:        now.Add(-24 * time.Hour),
				},
				{
					SignatureID:          "sig-resurf",
					NormalizedMessage:    "Error: page.waitForSelector: Target page, context or browser has been closed",
					State:                kpi.FailureStateResurfaced,
					OccurrenceCount:      4,
					AffectedTestCount:    1,
					GroupCount:           4,
					PriorAffectedRuns14d: 10,
					PriorOccurrences14d:  0,
					AffectedRuns14d:      10,
					Occurrences14d:       4,
					DeltaRatePer1k:       floatPtr(400),
					Repositories:         []string{"mattermost/desktop"},
					LastSeenAt:           now.Add(-48 * time.Hour),
				},
			},
			Pagination: kpi.Pagination{Page: 1, Limit: 50, Total: 2, TotalPages: 1},
		},
		now,
	)
	rendered, err := RenderKPIOverview(ovPage)
	if err != nil {
		t.Fatalf("RenderKPIOverview: %v", err)
	}
	hs := string(rendered)
	for _, want := range []string{
		`>Flaky tests<`,
		`<th>Failure</th>`,
		`<th>Triage</th>`,
		`data-kpi-anchor="nav"`,
		`data-kpi-anchor="failures"`,
		`Timed out waiting for interactive_dialog.screen`,
		`interactive_dialog_plugin_helper.ts`,
		`21 tests · 3 runs`,
		`Resurfaced`,
	} {
		if !strings.Contains(hs, want) {
			t.Fatalf("redesigned overview HTML missing %q", want)
		}
	}
	for _, forbid := range []string{
		`kpi-status-strip`,
		`Flaky (14d)`,
		`<th>Trend</th>`,
		`14d trend`,
		`No prior baseline`,
		`>Untriaged<`,
		`Test Failed: Timed out while waiting for expectation: TOEXIST...`,
	} {
		if strings.Contains(hs, forbid) {
			t.Fatalf("redesigned overview HTML unexpectedly contained %q", forbid)
		}
	}

	// Verify Error: Error: deduplication in AI triage verdict views and Reset placed before window pills.
	vViews := buildKPITriageVerdictViews(KPIFilterState{}, []kpi.PRTriageVerdictRow{
		{
			Label:        "cleared",
			Outcome:      "unblocked",
			DecidedBy:    "ai",
			ErrorClass:   "Error",
			ErrorMessage: "Error: Global setup failed: fetch failed",
			CreatedAt:    now,
		},
	}, now)
	if len(vViews) != 1 || vViews[0].ErrorText != "Global setup failed: fetch failed" || vViews[0].DecidedBy != "AI" {
		t.Fatalf("triage view error/decidedBy cleanup failed: %+v", vViews)
	}

	// Verify Reset appears before window pills in rendered nav bar.
	repoParams, _ := kpi.ParseFailuresParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	resetPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/desktop"}}, kpi.SummaryResponse{
		Filters: repoParams,
	}, kpi.FailuresResponse{Filters: repoParams}, now)
	resetBytes, err := RenderKPIOverview(resetPage)
	if err != nil {
		t.Fatalf("RenderKPIOverview reset order: %v", err)
	}
	rs := string(resetBytes)
	idxReset := strings.Index(rs, `>Reset</a>`)
	idx7d := strings.Index(rs, `>7d</a>`)
	if idxReset == -1 || idx7d == -1 || idxReset > idx7d {
		t.Fatalf("expected Reset (%d) before 7d pill (%d) so window pills stay pinned right", idxReset, idx7d)
	}
}

func TestKPIPRsTriagePagination(t *testing.T) {
	for _, raw := range []string{"0", "-2", "abc", "999999999999999999"} {
		if _, err := kpi.ParseTriagePage(raw); !errors.Is(err, kpi.ErrValidation) {
			t.Fatalf("ParseTriagePage(%q) err = %v, want ErrValidation", raw, err)
		}
	}
	if p, err := kpi.ParseTriagePage(""); err != nil || p != 1 {
		t.Fatalf("ParseTriagePage(\"\") = (%d, %v), want (1, nil)", p, err)
	}
	if p, err := kpi.ParseTriagePage("4"); err != nil || p != 4 {
		t.Fatalf("ParseTriagePage(\"4\") = (%d, %v), want (4, nil)", p, err)
	}

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	prParams, _ := kpi.ParsePRsRedParams(url.Values{"repo": {"mattermost/mattermost"}, "page": {"3"}, "sort": {kpi.SortPRDesc}}, now)

	verdicts := make([]kpi.PRTriageVerdictRow, 20)
	for i := range verdicts {
		verdicts[i] = kpi.PRTriageVerdictRow{
			Label:        "cleared",
			Outcome:      "unblocked",
			DecidedBy:    "rules+ai",
			Rule:         "R-04",
			PRNumber:     40000 + i,
			CommitSHA:    "8ef4397abc",
			Lane:         "playwright-pr",
			Repository:   "mattermost/mattermost",
			Summary:      fmt.Sprintf("Cleared lane %d", i),
			ErrorClass:   "Error",
			ErrorMessage: "timeout",
			CreatedAt:    now.Add(-time.Duration(i) * time.Minute),
		}
	}

	redResp := kpi.PRRedResponse{
		Filters:    prParams,
		Pagination: kpi.Pagination{Page: 3, Limit: 25, Total: 100, TotalPages: 4},
	}

	// Page 1 of 63 (1250 total verdicts).
	p1 := BuildKPIPRsPageWithTriage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, redResp, kpi.PRTriageVerdictsResponse{
		UnblockedVerdictCount: 800,
		BlockedVerdictCount:   450,
		TotalTriagedPRCount:   300,
		TotalVerdicts:         1250,
		Verdicts:              verdicts,
		Pagination:            kpi.Pagination{Page: 1, Limit: 20, Total: 1250, TotalPages: 63},
	}, "", now)
	if !p1.Triage.ShowPagination || p1.Triage.HasPrev || !p1.Triage.HasNext || p1.Triage.RowStart != 1 || p1.Triage.ShowEnd != 20 || p1.Triage.TotalPages != 63 {
		t.Fatalf("unexpected page 1 triage pagination: %+v", p1.Triage)
	}
	if !strings.Contains(p1.Triage.NextHref, "triage_page=2") || !strings.Contains(p1.Triage.NextHref, "page=3") || !strings.Contains(p1.Triage.NextHref, "sort=pr_desc") {
		t.Fatalf("expected NextHref to set triage_page=2 while preserving page=3 & sort=pr_desc, got %q", p1.Triage.NextHref)
	}

	// Page 2 with outcome filter + Red PR runs preserving triage & triage_page.
	p2 := BuildKPIPRsPageWithTriage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, redResp, kpi.PRTriageVerdictsResponse{
		UnblockedVerdictCount: 800,
		BlockedVerdictCount:   450,
		TotalTriagedPRCount:   300,
		TotalVerdicts:         1250,
		Verdicts:              verdicts,
		Pagination:            kpi.Pagination{Page: 2, Limit: 20, Total: 800, TotalPages: 40},
	}, kpiTriageUnblocked, now)
	if !p2.Triage.HasPrev || !p2.Triage.HasNext || p2.Triage.RowStart != 21 || p2.Triage.ShowEnd != 40 {
		t.Fatalf("unexpected page 2 triage pagination: %+v", p2.Triage)
	}
	if strings.Contains(p2.Triage.PrevHref, "triage_page=") || !strings.Contains(p2.Triage.PrevHref, "triage=unblocked") || !strings.Contains(p2.Triage.PrevHref, "page=3") {
		t.Fatalf("expected PrevHref to omit triage_page=1 and preserve triage & page=3, got %q", p2.Triage.PrevHref)
	}
	if !strings.Contains(p2.Triage.NextHref, "triage_page=3") || !strings.Contains(p2.Triage.NextHref, "triage=unblocked") || !strings.Contains(p2.Triage.NextHref, "sort=pr_desc") {
		t.Fatalf("expected NextHref to point to triage_page=3 preserving triage & sort, got %q", p2.Triage.NextHref)
	}
	if strings.Contains(p2.Triage.AllHref, "triage_page=") || !strings.Contains(p2.Triage.AllHref, "page=3") {
		t.Fatalf("expected AllHref to reset triage_page while preserving Red PR page=3, got %q", p2.Triage.AllHref)
	}
	if !strings.Contains(p2.PrevHref, "triage=unblocked") || !strings.Contains(p2.PrevHref, "triage_page=2") {
		t.Fatalf("expected Red PR PrevHref to preserve triage & triage_page=2, got %q", p2.PrevHref)
	}

	// Out-of-range page renders helpful empty state + Previous jump directly to last valid page.
	pOut := BuildKPIPRsPageWithTriage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, redResp, kpi.PRTriageVerdictsResponse{
		UnblockedVerdictCount: 800,
		BlockedVerdictCount:   450,
		TotalTriagedPRCount:   300,
		TotalVerdicts:         1250,
		Verdicts:              nil,
		Pagination:            kpi.Pagination{Page: 99, Limit: 20, Total: 1250, TotalPages: 63},
	}, "", now)
	if !pOut.Triage.ShowPagination || !pOut.Triage.HasPrev || pOut.Triage.HasNext {
		t.Fatalf("unexpected out-of-range triage pagination: %+v", pOut.Triage)
	}
	if !strings.Contains(pOut.Triage.PrevHref, "triage_page=63") {
		t.Fatalf("expected out-of-range PrevHref to jump directly to triage_page=63, got %q", pOut.Triage.PrevHref)
	}
	outBytes, err := RenderKPIPRs(pOut)
	if err != nil {
		t.Fatalf("RenderKPIPRs out-of-range: %v", err)
	}
	outHTML := string(outBytes)
	for _, want := range []string{
		`No verdicts on page 99 (63 pages total).`,
		`Page 99 of 63 (1250 verdicts)`,
		`data-kpi-anchor="ai-triage"`,
		`triage_page=63`,
	} {
		if !strings.Contains(outHTML, want) {
			t.Fatalf("out-of-range rendered HTML missing %q", want)
		}
	}
	if strings.Contains(outHTML, `data-kpi-anchor="#ai-triage"`) {
		t.Fatalf("pagination links must not set data-kpi-anchor=\"#ai-triage\"")
	}

	// Bare Red PR page 2 -> page 1 returns "?" which must not become "?&triage=..."
	bareParams, _ := kpi.ParsePRsRedParams(url.Values{"page": {"2"}}, now)
	barePage := BuildKPIPRsPageWithTriage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
		Filters:    bareParams,
		Pagination: kpi.Pagination{Page: 2, Limit: 25, Total: 50, TotalPages: 2},
	}, kpi.PRTriageVerdictsResponse{
		UnblockedVerdictCount: 25,
		TotalVerdicts:         25,
		Pagination:            kpi.Pagination{Page: 2, Limit: 20, Total: 25, TotalPages: 2},
	}, kpiTriageUnblocked, now)
	if barePage.PrevHref != "?triage=unblocked&triage_page=2" {
		t.Fatalf("expected bare PrevHref \"?triage=unblocked&triage_page=2\", got %q", barePage.PrevHref)
	}
}

func TestPR155CodeRabbitSSRFixes(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// 1. Turkish dotted 'İ' changes UTF-8 byte length under strings.ToLower; ASCII folding keeps byte slices valid.
	in := "İstep Failed: upstream connect error or disconnect"
	if got := extractErrorPrefix(in, "upstream connect error"); got != "İstep Failed" {
		t.Fatalf("extractErrorPrefix with 'İ' = %q, want %q", got, "İstep Failed")
	}
	md := "<DETAILS>\n<SUMMARY>İnfo</SUMMARY>\nbody\n</DETAILS>"
	renderedMD := string(renderSafeTriageMarkdown(md))
	for _, want := range []string{`<details class="kpi-triage-details">`, `<summary>İnfo</summary>`, `<p>body</p>`, `</details>`} {
		if !strings.Contains(renderedMD, want) {
			t.Fatalf("renderSafeTriageMarkdown missing %q in %q", want, renderedMD)
		}
	}

	// 2. Shared 4000-cell budget caps total cells across multiple Markdown tables.
	row := "| a | b | c | d |\n"
	table := "| c1 | c2 | c3 | c4 |\n|---|---|---|---|\n" + strings.Repeat(row, 600) // 2404 cells each (600 body + 1 header * 4 cols)
	multiMD := string(renderSafeTriageMarkdown(table + "\n" + table))
	if gotCells := strings.Count(multiMD, "<th>") + strings.Count(multiMD, "<td>"); gotCells > maxTriageTableCells {
		t.Fatalf("rendered %d table cells across multiple tables, exceeds limit %d", gotCells, maxTriageTableCells)
	}
	if !strings.Contains(multiMD, "Table truncated to display limit.") {
		t.Fatalf("expected truncation notice when multiple tables exceed %d cells", maxTriageTableCells)
	}

	// 3. Scorecard links preserve platform and stage filters.
	rowData := formatRepoScorecardRow(
		&repoAccum{repo: "mattermost/mattermost-mobile", app: "mobile"},
		1,
		kpi.SummaryResponse{},
		map[string]kpi.AppFlakyCount{},
		KPIFilterState{Platform: "ios", Stage: "pr", Window: "30d", Limit: 25},
	)
	if !strings.Contains(rowData.Href, "platform=ios") || !strings.Contains(rowData.PRsHref, "platform=ios") {
		t.Fatalf("expected scorecard links to preserve platform=ios, got Href=%q PRsHref=%q", rowData.Href, rowData.PRsHref)
	}

	// 4. Failure detail KPIs breadcrumb preserves page & sort via overviewHref, and overview row link carries page/sort.
	ovParams, _ := kpi.ParseSummaryParams(url.Values{"repo": {"mattermost/mattermost"}}, now)
	failListParams, _ := kpi.ParseFailuresParams(url.Values{"repo": {"mattermost/mattermost"}, "page": {"3"}, "sort": {kpi.SortRateDesc}}, now)
	ovPage := BuildKPIOverviewPage(SiteInfo{}, kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}}, kpi.SummaryResponse{
		Filters: ovParams,
	}, kpi.FailuresResponse{
		Filters: failListParams,
		Failures: []kpi.RecurringFailureRow{{
			SignatureID:       "sig-1",
			NormalizedMessage: "boom",
			OccurrenceCount:   5,
		}},
	}, now)
	if len(ovPage.Failures) != 1 || !strings.Contains(ovPage.Failures[0].Href, "page=3") || !strings.Contains(ovPage.Failures[0].Href, "sort="+kpi.SortRateDesc) {
		t.Fatalf("expected failure row href to carry page=3 and sort=%s, got %+v", kpi.SortRateDesc, ovPage.Failures)
	}
	failParams, _ := kpi.ParseFailureDetailParams(url.Values{"repo": {"mattermost/mattermost"}, "page": {"3"}, "sort": {kpi.SortRateDesc}}, now)
	failPage := BuildKPIFailureDetailPage(SiteInfo{}, kpi.FailureDetailResponse{
		Filters:              failParams,
		CanonicalSignatureID: "sig-1",
	}, now)
	if len(failPage.Breadcrumbs) == 0 || failPage.Breadcrumbs[0].Href != failPage.OverviewHref {
		t.Fatalf("expected KPIs breadcrumb href %q == overviewHref %q", failPage.Breadcrumbs[0].Href, failPage.OverviewHref)
	}

	// 5. Triage pagination totalPages is capped at kpi.MaxTriagePage so PrevHref/NextHref never emit an out-of-range triage_page.
	capped := BuildKPIPRsPageWithTriage(SiteInfo{}, kpi.FilterOptions{}, kpi.PRRedResponse{
		Filters: kpi.FilterParams{WindowDays: 30, Page: 1, Limit: 25},
	}, kpi.PRTriageVerdictsResponse{
		TotalVerdicts: 50000,
		Pagination:    kpi.Pagination{Page: kpi.MaxTriagePage + 2, Limit: 20, Total: 50000, TotalPages: 2500},
	}, "", now)
	if capped.Triage.TotalPages != kpi.MaxTriagePage {
		t.Fatalf("expected Triage.TotalPages capped at %d, got %d", kpi.MaxTriagePage, capped.Triage.TotalPages)
	}
	if !strings.Contains(capped.Triage.PrevHref, fmt.Sprintf("triage_page=%d", kpi.MaxTriagePage)) {
		t.Fatalf("expected capped PrevHref with triage_page=%d, got %q", kpi.MaxTriagePage, capped.Triage.PrevHref)
	}
	if capped.Triage.HasNext || capped.Triage.NextHref != "" {
		t.Fatalf("expected no Next link past MaxTriagePage, got HasNext=%v NextHref=%q", capped.Triage.HasNext, capped.Triage.NextHref)
	}
}
