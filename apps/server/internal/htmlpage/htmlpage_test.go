package htmlpage

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

const ratePerfect = "rate-perfect"

func TestRenderHomeEmpty(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title: "Test System IO",
		Site:  SiteInfo{ServerVersion: "0.1.0", Environment: "test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		`<!DOCTYPE html>`,
		`Mattermost Test System IO`,
		`Filter by repository`,
		`home-filters-row`,
		`home-filter-select`,
		`No reports yet`,
		`@media (max-width: 1023px)`,
		`@media (min-width: 1024px)`,
		`flex-direction: column`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestRenderHomeWithLiveAndStatic(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title: "Test System IO",
		LiveRuns: []HomeRunRow{
			{
				RowNum: 1, GroupID: "live-1", Href: "/live", Name: "live-run", RepositoryName: "repo-name",
				Branch: "main", ShortSHA: "abc1234", GHRunID: "demo-1", GHRunAttempt: "1",
				CreatedAtRel: "5m ago", StatusIcon: "live", IsLive: true, Region: "home-live",
				SpecTotal: 10, SpecPass: 5, SpecFail: 1, SpecSkipped: 1, SpecPending: 2, SpecLeased: 1, SpecRetest: 2,
			},
		},
		StaticRuns: []HomeRunRow{
			{
				RowNum: 1, Href: "/reports/r/x", Name: "orchestration-demo-cypress",
				RepositoryName: "repo-name", Branch: "main", ShortSHA: "b111183",
				CreatedAt: "2026-01-01T00:00:00Z", CreatedAtRel: "10m ago", StatusIcon: "passed", HasStats: true,
				Passed: 19, Total: 20, PassRate: "100", PassRateClass: ratePerfect,
				SpecTotal: 451, SpecPass: 449, SpecFail: 1, SpecSkipped: 1,
				Region: "home-static", IsNew: true,
			},
		},
		RowStart: 1,
		ShowEnd:  1,
		Total:    1,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		`data-tsio-region="home-live"`,
		`data-tsio-mode="live"`,
		`live-run`,
		`orchestration-demo-cypress`,
		`2<span class="stat-word"> pending</span>`,
		`1<span class="stat-word"> running</span>`,
		`(2<span class="stat-word"> for retest</span>)`,
		`spec-blue">1<span class="stat-word"> running</span>`,
		`10 specs`,
		`run-card-live`,
		`run-card-static`,
		`live-status-icon`,
		`100%`,
		`datetime="2026-01-01T00:00:00Z"`,
		`<span class="run-specs run-stats-line"`,
		`<span class="run-stat-part">451 specs</span>`,
		`449<span class="stat-word"> passed</span>`,
		`1<span class="stat-word"> failed</span>`,
		`1<span class="stat-word"> skipped</span>`,
		`status-pill-pass`,
		`PASS`,
		`status-new`,
		`NEW`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if !strings.Contains(s, `data-group-id="live-1"`) {
		t.Fatal("missing group id on live row")
	}
}

func TestRenderHomeLiveRows(t *testing.T) {
	html, err := RenderHomeLiveRows([]HomeRunRow{{
		GroupID: "g-1", RowNum: 1, Href: "/live", Name: "live-run", RepositoryName: "repo",
		Branch: "main", CreatedAtRel: "1m ago", StatusIcon: "live", IsLive: true, Region: "home-live",
		SpecTotal: 5, SpecPending: 3,
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		`data-tsio-mode="live"`,
		`3 pending`,
		`5 specs`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestRenderHomePaginationPreviousFromPage2(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title:      "Test System IO",
		Page:       2,
		TotalPages: 2,
		RowStart:   51,
		ShowEnd:    100,
		Total:      100,
		StaticRuns: []HomeRunRow{{RowNum: 1, Href: "/reports/r/x", Name: "run", Region: "home-static"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	if strings.Contains(s, `href=""`) {
		t.Fatal("pagination must not use empty href")
	}
	if !strings.Contains(s, `href="?"`) && !strings.Contains(s, `href="?page=1"`) {
		t.Fatalf("expected previous link to page 1, got: %s", s[strings.Index(s, "pagination-actions"):strings.Index(s, "pagination-actions")+200])
	}
}

func TestRenderHomeWithStaticRunOnly(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title: "Test System IO",
		StaticRuns: []HomeRunRow{{
			RowNum: 1, Href: "/reports/r/x", Name: "orchestration-demo-cypress",
			RepositoryName: "repo-name", Branch: "main", ShortSHA: "b111183",
			CreatedAtRel: "5m ago", StatusIcon: "passed", HasStats: true,
			Passed: 19, Total: 20, PassRate: "100", PassRateClass: ratePerfect,
			Region: "home-static",
		}},
		RowStart: 1,
		ShowEnd:  1,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	if !strings.Contains(s, "orchestration-demo-cypress") {
		t.Fatal("missing run name")
	}
	if !strings.Contains(s, `href="/reports/r/x"`) {
		t.Fatal("missing run link")
	}
}

func TestStatusIconForRun(t *testing.T) {
	if statusIconForRun("completed", &reports.HomeOrchView{Status: "completed"}, 10, true, 0) != statusFailed {
		t.Fatal("expected failed for completed orch with failures")
	}
	if statusIconForRun("incomplete", nil, 0, false, 0) != statusFailed {
		t.Fatal("expected failed for incomplete group")
	}
	if statusIconForRun("completed", &reports.HomeOrchView{Status: "timed_out"}, 3, false, 0) != statusFailed {
		t.Fatal("expected failed for timed_out orch")
	}
	if statusIconForRun("completed", &reports.HomeOrchView{Status: "completed"}, 10, false, 2) != "passed" {
		t.Fatal("expected passed (flaky counts as pass)")
	}
	if statusIconForRun("completed", &reports.HomeOrchView{Status: "in_progress"}, 0, false, 0) != "live" {
		t.Fatal("expected live indicator for in-progress orch")
	}
	// Completed orch, no failures → PASS.
	if statusIconForRun("incomplete", &reports.HomeOrchView{Status: "completed"}, 1319, false, 1) != "passed" {
		t.Fatal("expected passed for incomplete group with completed orch")
	}
	if statusIconForRun("incomplete", &reports.HomeOrchView{
		Status: "completed",
		Counts: reports.HomeOrchCountsView{Abandoned: 6},
	}, 3, false, 0) != statusFailed {
		t.Fatal("expected failed for completed orch with abandoned units")
	}
}

func TestRelativeTimeISO(t *testing.T) {
	old := "2020-01-15T12:00:00Z"
	if relativeTimeISO(old) != "1/15/2020" {
		t.Fatalf("expected locale-style date for old timestamp, got %q", relativeTimeISO(old))
	}
	if relativeTimeISO("not-a-date") != "not-a-date" {
		t.Fatal("expected invalid input passthrough")
	}
}

func TestIsRecentISO(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	if !isRecentISO(now, time.Hour) {
		t.Fatal("expected recent timestamp within 1h")
	}
	old := "2020-01-15T12:00:00Z"
	if isRecentISO(old, time.Hour) {
		t.Fatal("expected old timestamp not recent")
	}
	if isRecentISO("bad", time.Hour) {
		t.Fatal("expected invalid timestamp not recent")
	}
}

func TestPassRateDisplay(t *testing.T) {
	if passRateDisplay(9, 1, 0) != "90" {
		t.Fatal("expected 90%")
	}
	if passRateDisplay(10, 0, 0) != "100" {
		t.Fatal("expected 100%")
	}
}

func TestMapHomeRowsRespectsStatusRule(t *testing.T) {
	staticIn := reports.HomeStaticRun{
		Name:    "run-static",
		Passed:  8,
		Flaky:   1,
		Failed:  1,
		Skipped: 5,
		Total:   15,
	}
	legStatic := mapStaticRun(staticIn, teststatus.RuleLegacy)
	shrStatic := mapStaticRun(staticIn, teststatus.RuleShared)
	if legStatic.PassRate != "90" || shrStatic.PassRate != "90" {
		t.Fatalf("mapStaticRun PassRate legacy=%q shared=%q, want 90 / 90", legStatic.PassRate, shrStatic.PassRate)
	}

	// Live prod Row 1 regression: 1483 passed, 0 failed, 2 flaky, 65 skipped -> "100" / rate-perfect under both rules.
	prodRow1 := reports.HomeStaticRun{
		Name:    "prod-row-1",
		Passed:  1483,
		Failed:  0,
		Flaky:   2,
		Skipped: 65,
		Total:   1550,
	}
	for _, rule := range []teststatus.Rule{teststatus.RuleLegacy, teststatus.RuleShared} {
		got := mapStaticRun(prodRow1, rule)
		if got.PassRate != "100" || got.PassRateClass != ratePerfect {
			t.Fatalf("mapStaticRun(%s) prodRow1 = (%q, %q), want (100, rate-perfect)", rule, got.PassRate, got.PassRateClass)
		}
	}

	// All-skipped run hides pass rate ("") under both rules.
	allSkipped := reports.HomeStaticRun{
		Name:    "all-skipped",
		Skipped: 4,
		Total:   4,
	}
	for _, rule := range []teststatus.Rule{teststatus.RuleLegacy, teststatus.RuleShared} {
		if got := mapStaticRun(allSkipped, rule).PassRate; got != "" {
			t.Fatalf("mapStaticRun(%s) allSkipped PassRate = %q, want empty", rule, got)
		}
	}

	liveIn := reports.HomeLiveRun{
		Name: "run-live",
		Orch: &reports.HomeOrchView{
			Status:     "in_progress",
			TotalUnits: 1,
			Tests:      &reports.HomeOrchTestCountsView{Passed: 8, Flaky: 1, Failed: 1, Skipped: 5, Total: 15},
		},
	}
	legLive := mapLiveRun(liveIn, teststatus.RuleLegacy)
	shrLive := mapLiveRun(liveIn, teststatus.RuleShared)
	if legLive.PassRate != "90" || shrLive.PassRate != "90" {
		t.Fatalf("mapLiveRun PassRate legacy=%q shared=%q, want 90 / 90", legLive.PassRate, shrLive.PassRate)
	}

	// Unclassified remainder (Total > Passed+Failed+Flaky+Skipped) fails closed under shared; legacy keeps main's formula.
	unclassified := reports.HomeStaticRun{Name: "unclassified", Passed: 1, Total: 4}
	if got := mapStaticRun(unclassified, teststatus.RuleShared); got.PassRate != "25" || got.PassRateClass == ratePerfect {
		t.Fatalf("unclassified remainder = (%q, %q), want (25, rate-fail)", got.PassRate, got.PassRateClass)
	}
	orchStatic := reports.HomeStaticRun{Name: "run-orch-static", Passed: 2, Failed: 2, Skipped: 1, Total: 8}
	if got := mapStaticRun(orchStatic, teststatus.RuleLegacy).PassRate; got != "50" {
		t.Fatalf("mapStaticRun legacy with unclassified Total=8 got %q, want 50", got)
	}
}

func TestRenderSignInLinkUsesBrowserOAuthRoute(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title: "Test System IO",
		Site:  SiteInfo{GitHubOAuthEnabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	if !strings.Contains(s, `<a href="/api/v1/auth/github" class="btn-signin">`) {
		t.Fatal("Sign in link should point at GET /api/v1/auth/github")
	}
	if strings.Contains(s, `/api/v1/auth/github/start`) {
		t.Fatal("Sign in link must not use the POST-only /start route")
	}
}

func TestRenderHomePrimaryNavAndNoRetiredKPISSRAssets(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title: "Test System IO",
		Site:  SiteInfo{ServerVersion: "0.1.0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		`<a href="/reports" class="site-nav-link is-active">Reports</a>`,
		`<a href="/kpi" class="site-nav-link">KPIs</a>`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing nav link %q", want)
		}
	}
	for _, forbid := range []string{
		`PR E2E`,
		`kpi.js`,
		`page-kpi`,
		`kpi-cards-grid`,
		`tsio-kpi-pjax`,
	} {
		if strings.Contains(s, forbid) {
			t.Fatalf("retired KPI SSR marker %q unexpectedly present in rendered HTML", forbid)
		}
	}
}

func TestServeHomeAndRepoRejectOverflowingPage(t *testing.T) {
	h := &Handler{
		Pool: new(pgxpool.Pool),
	}
	r := chi.NewRouter()
	r.Get("/", h.ServeHome)
	r.Get("/reports/{repo}", h.ServeRepo)

	for _, path := range []string{
		"/?page=1001",
		"/reports/mattermost?page=1001",
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", path, rec.Code)
		}
	}
}

func TestRenderHomeFiltersNoticesAndPagination(t *testing.T) {
	html, err := RenderHome(HomePage{
		Title:                "Test System IO",
		SelectedRepository:   "mattermost/mattermost",
		SelectedBranchFilter: "main",
		SelectedEvent:        "pr",
		SelectedStatus:       "failed",
		SelectedCause:        "flaky_rerun",
		SelectedLane:         "playwright-full",
		HasActiveFilters:     true,
		Notices:              []string{`invalid status "bogus"; cleared`},
		Page:                 2,
		TotalPages:           3,
		RowStart:             51,
		ShowEnd:              100,
		Total:                120,
		StaticRuns: []HomeRunRow{
			{RowNum: 51, Href: "/reports/r/x", Name: "playwright-full", Region: "home-static"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, want := range []string{
		`id="filter-event"`,
		`value="pr" selected`,
		`id="filter-status"`,
		`value="failed" selected`,
		`id="filter-cause"`,
		`value="flaky_rerun" selected`,
		`id="clear-lane-filter"`,
		`aria-label="Clear lane filter playwright-full"`,
		`id="clear-all-filters"`,
		`Clear filters`,
		`class="home-notices"`,
		`invalid status &#34;bogus&#34;; cleared`,
		`cause=flaky_rerun&amp;event=pr&amp;lane=playwright-full&amp;repository=mattermost%2Fmattermost&amp;status=failed`,
		`page=3`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in rendered HTML", want)
		}
	}

	emptyFilteredHTML, err := RenderHome(HomePage{
		Title:            "Test System IO",
		SelectedLane:     "playwright-full",
		HasActiveFilters: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(emptyFilteredHTML), `No reports match the current filters`) {
		t.Fatal("expected filtered empty state message")
	}
	if strings.Contains(string(emptyFilteredHTML), `No reports yet`) {
		t.Fatal("filtered empty state must not show No reports yet")
	}
}

func TestHomeQueryInvalidLaneRendersNoticeWithoutChip(t *testing.T) {
	for _, rawQ := range []string{
		"repository=mattermost%2Fmattermost&lane=" + strings.Repeat("a", 257),
		"repository=mattermost%2Fmattermost&lane=" + url.QueryEscape("foo\x00bar"),
	} {
		params, err := parseHomeRequestParams(rawQ)
		if err != nil {
			t.Fatalf("parseHomeRequestParams(%q) unexpected err: %v", rawQ, err)
		}
		if params.runFilters.Lane != "" {
			t.Fatalf("expected cleared lane for %q, got %q", rawQ, params.runFilters.Lane)
		}
		if len(params.notices) == 0 {
			t.Fatalf("expected fallback notice for %q", rawQ)
		}
		html, err := RenderHome(HomePage{
			Title:              "Test System IO",
			SelectedRepository: params.repository,
			SelectedLane:       params.runFilters.Lane,
			HasActiveFilters:   params.repository != "" || params.runFilters.Active(),
			Notices:            params.notices,
		})
		if err != nil {
			t.Fatal(err)
		}
		s := string(html)
		if !strings.Contains(s, `class="home-notices"`) {
			t.Fatalf("expected .home-notices for %q", rawQ)
		}
		if strings.Contains(s, `id="clear-lane-filter"`) || strings.Contains(s, `Clear lane filter`) {
			t.Fatalf("unexpected active Clear lane filter chip for %q", rawQ)
		}
	}
}

func TestHomeQuerySanitizesInvalidRepositoryAndBranchFilter(t *testing.T) {
	for _, tc := range []struct {
		name string
		rawQ string
	}{
		{"nul repository", "repository=bad%00repo"},
		{"invalid utf8 repository", "repository=bad%FFrepo"},
		{"oversized repository", "repository=" + strings.Repeat("r", 257)},
		{"nul branch_filter", "branch_filter=branch:bad%00branch"},
		{"invalid utf8 branch_filter", "branch_filter=branch:bad%FFbranch"},
		{"oversized branch_filter", "branch_filter=branch:" + strings.Repeat("b", 257)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params, err := parseHomeRequestParams(tc.rawQ)
			if err != nil {
				t.Fatalf("parseHomeRequestParams(%q) unexpected err: %v", tc.rawQ, err)
			}
			if params.repository != "" {
				t.Fatalf("expected cleared repository, got %q", params.repository)
			}
			if params.branchFilter != "" {
				t.Fatalf("expected cleared branchFilter, got %q", params.branchFilter)
			}
			if len(params.notices) == 0 {
				t.Fatalf("expected fallback notice for %q", tc.rawQ)
			}
			html, err := RenderHome(HomePage{
				Title:   "Test System IO",
				Notices: params.notices,
			})
			if err != nil {
				t.Fatalf("RenderHome: %v", err)
			}
			if !strings.Contains(string(html), `class="home-notices"`) {
				t.Fatalf("expected rendered .home-notices for %q", tc.rawQ)
			}
		})
	}

	h := &Handler{Pool: new(pgxpool.Pool)}
	r := chi.NewRouter()
	r.Get("/reports/{repo}", h.ServeRepo)
	for _, badPath := range []string{"/reports/bad%00repo", "/reports/bad%FFrepo"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, badPath, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", badPath, rec.Code)
		}
	}
}

func TestComputeTotalPagesCapsAtMaxHTMLPage(t *testing.T) {
	cases := []struct {
		total      int
		limit      int
		wantPages  int
		wantCapped bool
	}{
		{0, 50, 1, false},
		{50000, 50, maxHTMLPage, false},
		{50001, 50, maxHTMLPage, true},
		{100000, 50, maxHTMLPage, true},
	}
	for _, tc := range cases {
		gotPages, gotCapped := computeTotalPages(tc.total, tc.limit)
		if gotPages != tc.wantPages || gotCapped != tc.wantCapped {
			t.Fatalf("computeTotalPages(%d, %d) = (%d, %v), want (%d, %v)",
				tc.total, tc.limit, gotPages, gotCapped, tc.wantPages, tc.wantCapped)
		}
	}

	// At Page == maxHTMLPage, RenderHome disables Next and never emits page=1001.
	html, err := RenderHome(HomePage{
		Title:      "Test System IO",
		Page:       maxHTMLPage,
		TotalPages: maxHTMLPage,
		RowStart:   (maxHTMLPage-1)*50 + 1,
		ShowEnd:    maxHTMLPage * 50,
		Total:      50050,
		StaticRuns: []HomeRunRow{{RowNum: 1, Href: "/reports/r/x", Name: "run", Region: "home-static"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), "page=1001") {
		t.Fatal("rendered pagination must not emit link to page=1001")
	}
}
