package htmlpage

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	tdTestID    = "019a1234-5678-7abc-8def-0123456789ab"
	tdSigID     = "019a1234-5678-7abc-8def-0123456789cd"
	tdTitle     = "Links > opens <b>external</b> URL & more+stuff #1"
	tdSecret    = "hunter2supersecret"
	tdBaseURL   = "https://mattermost.atlassian.net/secure/CreateIssueDetails!init.jspa"
	tdOrigin    = "https://tsio.example.com"
	tdReportURL = "/reports/mattermost/desktop/main/abcdef1/e2e"
)

func testDetailSeeded() kpi.TestDetailResponse {
	pr := 42
	first := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	verdict := "kept_red"
	frame := "at click (/work/e2e/links.spec.ts:10:5)"
	return kpi.TestDetailResponse{
		ComputedAt: time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
		Filters:    kpi.FilterParams{Window: kpi.Window30d},
		TestID:     tdTestID, TestKey: "k", ZephyrKey: strPtr("MM-T4055"),
		File: "e2e/links.spec.ts", FullTitle: tdTitle, Repository: "mattermost/desktop", App: "mattermost/desktop",
		Framework: "playwright", GitHubFileURL: "https://github.com/mattermost/desktop/blob/main/e2e/links.spec.ts",
		State: "new", IsFlaky: true, LatestVerdictLabel: &verdict,
		Summary: kpi.TestDetailSummary{
			FlakeRate: fp(75), FlakyCommits: 3, TotalCommits: 4, RunsAffected: 5, TotalRuns: 9,
			PassCount: 4, FailCount: 2, FlakyCount: 3, FirstFlakyAt: &first, LastFlakyAt: &last,
		},
		RunHistory: []kpi.TestDetailRunPoint{
			{Outcome: "passed", Lane: "desktop-pr", ShortSHA: "abcdef1", CreatedAt: first, ReportURL: tdReportURL},
			{Outcome: "flaky", Lane: "desktop-pr", ShortSHA: "abcdef2", GHPRNumber: &pr, CreatedAt: last, ReportURL: "https://evil.example/x"},
			{Outcome: "skipped", Lane: "desktop-pr", ShortSHA: "abcdef3", CreatedAt: last},
		},
		HowItFails: []kpi.TestDetailFailureGroup{{
			SignatureID: tdSigID, Category: "Timeout", ShortSummary: "Login failed password=" + tdSecret + " for <i>user</i>",
			ErrorClass: strPtr("TimeoutError"), TopFrame: &frame, OccurrenceCount: 4, LatestVerdictLabel: &verdict,
		}},
		WhereItFlakes: []kpi.TestDetailLaneRow{{Lane: "desktop-pr", Stage: "pr", Platform: "linux", RunsCount: 9, FlakyCount: 3, FlakeRate: fp(33.3)}},
		RecentRuns: []kpi.TestDetailRunPoint{
			{
				Outcome: "flaky", Lane: "desktop-pr", Platform: "linux", ShortSHA: "abcdef1", GHPRNumber: &pr, Branch: "feat/x",
				GitHubPRURL: "https://github.com/mattermost/desktop/pull/42", CreatedAt: last, ReportURL: tdReportURL,
				AttemptsSummary: "a1:failed, a2:passed",
			},
			{Outcome: "passed", Lane: "desktop-pr", ShortSHA: "abcdef0", Branch: "main", CreatedAt: first, ReportURL: tdReportURL, AttemptsSummary: "a1:passed"},
		},
	}
}

func renderTestDetail(t *testing.T, resp kpi.TestDetailResponse, rawQuery string) string {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPITestDetail(BuildKPITestDetailPage(SiteInfo{}, resp, q, nil, tdOrigin, now))
	if err != nil {
		t.Fatalf("RenderKPITestDetail: %v", err)
	}
	return string(out)
}

func TestRenderKPITestDetail_Seeded(t *testing.T) {
	out := renderTestDetail(t, testDetailSeeded(), "repo=mattermost/desktop")
	for _, want := range []string{
		"New flaky", "Desktop · playwright", "Blocked",
		"Links &gt; opens &lt;b&gt;external&lt;/b&gt; URL &amp; more&#43;stuff #1",
		"e2e/links.spec.ts · mattermost/desktop · MM-T4055",
		"Flaky commit rate", "75%", "3 of 4 commits flaky",
		"CI runs affected", "9 total runs · last 30 days",
		"Nov 20", "First flaky in window", "3 flaky · 2 failed",
		"Run history · all 3 runs in window",
		"Run 1 of 3: Passed · desktop-pr · abcdef1", "Run 2 of 3: Flaky · desktop-pr · abcdef2 · PR #42",
		"How it fails", "4 hits", "links.spec.ts",
		"Where it flakes", "33.3%",
		"Failed, then passed", "Passed first try",
		"Open file in GitHub",
		`<caption class="kpi-sr-only">Lanes where this test runs and flakes</caption>`,
		`<caption class="kpi-sr-only">Recent CI runs for this test</caption>`,
		`<th scope="col">Attempts</th>`,
		`href="/kpi/failures/` + tdSigID + `?`,
		`href="` + tdReportURL + `"`,
		`href="https://github.com/mattermost/desktop/pull/42"`,
		`href="/kpi/flaky?repo=mattermost%2Fdesktop`,
		`<dialog id="kpi-jira-dialog"`, `aria-labelledby="kpi-jira-title"`,
		`<button type="button" class="kpi-btn kpi-btn-ghost" data-kpi-dialog-open="kpi-jira-dialog">Create Jira ticket</button>`,
		`data-kpi-copy="kpi-jira-summary kpi-jira-body"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "evil.example") {
		t.Error("unsafe report URL rendered")
	}
	if strings.Contains(out, "<b>external</b>") || strings.Contains(out, "<i>user</i>") {
		t.Error("untrusted text not escaped")
	}
	if !strings.Contains(out, `aria-current="page"`) {
		t.Error("nav active state missing aria-current")
	}
}

func TestRenderKPITestDetail_RedactsFailureText(t *testing.T) {
	resp := testDetailSeeded()
	if !strings.Contains(resp.HowItFails[0].ShortSummary, tdSecret) {
		t.Fatal("fixture must carry the secret before redaction")
	}
	out := renderTestDetail(t, resp, "")
	if !strings.Contains(out, "Login failed") || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("redacted failure summary missing from page")
	}
	if strings.Contains(out, tdSecret) {
		t.Fatal("secret rendered on page")
	}
	page := BuildKPITestDetailPage(SiteInfo{}, resp, url.Values{}, nil, tdOrigin, time.Now())
	if !strings.Contains(page.Jira.Body, "Login failed") || !strings.Contains(page.Jira.Body, "[REDACTED]") {
		t.Fatalf("jira body missing redacted signature: %q", page.Jira.Body)
	}
	if strings.Contains(page.Jira.Body, tdSecret) || strings.Contains(page.Jira.URL, tdSecret) {
		t.Fatal("secret leaked into jira ticket")
	}
}

func TestBuildKPITestDetailPage_JiraURLEscaped(t *testing.T) {
	page := BuildKPITestDetailPage(SiteInfo{}, testDetailSeeded(), url.Values{}, nil, tdOrigin, time.Now())
	wantSummary := "[Flaky E2E] MM-T4055: " + tdTitle
	if page.Jira.Summary != wantSummary {
		t.Fatalf("summary = %q, want %q", page.Jira.Summary, wantSummary)
	}
	for _, want := range []string{
		"Test: " + tdTitle, "Zephyr: MM-T4055", "Repository: Desktop (mattermost/desktop)", "File: e2e/links.spec.ts",
		"Framework: playwright", "Flake rate: 75% (3 of 4 commits, 5 runs affected)",
		"Top failure signatures:", "- [Timeout] Login failed", "(4 runs)",
		"Latest report: " + tdOrigin + tdReportURL, "TSIO Test ID: " + tdTestID,
	} {
		if !strings.Contains(page.Jira.Body, want) {
			t.Errorf("jira body missing %q in %q", want, page.Jira.Body)
		}
	}
	base, rawQuery, _ := strings.Cut(page.Jira.URL, "?")
	if base != tdBaseURL {
		t.Fatalf("base = %q", base)
	}
	if strings.ContainsAny(rawQuery, " <>\"'") || strings.Count(rawQuery, "&") != 2 {
		t.Fatalf("query not escaped: %q", rawQuery)
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("issuetype") != "1" || q.Get("summary") != page.Jira.Summary || q.Get("description") != page.Jira.Body {
		t.Fatalf("round-trip mismatch: %v", q)
	}

	out := renderTestDetail(t, testDetailSeeded(), "")
	idx := strings.Index(out, "Open in Jira")
	if idx < 0 {
		t.Fatal("Open in Jira link missing")
	}
	hrefStart := strings.LastIndex(out[:idx], `href="`) + len(`href="`)
	href := html.UnescapeString(out[hrefStart : hrefStart+strings.Index(out[hrefStart:], `"`)])
	u, err := url.Parse(href)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "mattermost.atlassian.net" || u.Query().Get("summary") != page.Jira.Summary || u.Query().Get("description") != page.Jira.Body {
		t.Fatalf("rendered jira href does not round-trip: %s", href)
	}
	if !strings.Contains(out, `rel="noopener noreferrer"`) {
		t.Error("jira link missing rel")
	}
}

func TestBuildKPITestDetailPage_NoZephyrNoRuns(t *testing.T) {
	resp := testDetailSeeded()
	resp.ZephyrKey = nil
	resp.Summary = kpi.TestDetailSummary{}
	resp.RunHistory, resp.RecentRuns, resp.HowItFails, resp.WhereItFlakes = nil, nil, nil, nil
	page := BuildKPITestDetailPage(SiteInfo{}, resp, url.Values{}, nil, "", time.Now())
	if page.Jira.Summary != "[Flaky E2E] "+tdTitle {
		t.Fatalf("summary = %q", page.Jira.Summary)
	}
	if !strings.Contains(page.Jira.Body, "Flake rate: N/A (0 of 0 commits, 0 runs affected)") ||
		strings.Contains(page.Jira.Body, "Zephyr:") || strings.Contains(page.Jira.Body, "Latest report:") ||
		strings.Contains(page.Jira.Body, "Top failure signatures:") {
		t.Fatalf("unexpected body: %q", page.Jira.Body)
	}
	out := renderTestDetail(t, resp, "")
	for _, want := range []string{
		"No runs recorded for this test in this window.", "No failure signatures recorded in this window.",
		"No lane breakdown recorded in this window.", "No recent runs recorded in this window.", "None",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty page missing %q", want)
		}
	}
	if strings.Contains(out, "Latest report") {
		t.Error("latest report button rendered without runs")
	}
}

func TestServeKPITestDetail_Errors(t *testing.T) {
	rec := httptest.NewRecorder()
	(&Handler{}).ServeKPITestDetail(rec, httptest.NewRequest(http.MethodGet, "/kpi/tests/"+tdTestID, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: status = %d, want 503", rec.Code)
	}

	router := chi.NewRouter()
	router.Get("/kpi/tests/{id}", (&Handler{KPI: &kpi.Store{Pool: new(pgxpool.Pool)}}).ServeKPITestDetail)
	for _, path := range []string{"/kpi/tests/not-a-uuid", "/kpi/tests/" + tdTestID + "?window=%ZZ"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s: status = %d, want 400", path, rec.Code)
		}
	}

	for _, tc := range []struct {
		err  error
		want int
	}{
		{kpi.ErrNotFound, http.StatusNotFound},
		{context.DeadlineExceeded, http.StatusServiceUnavailable},
		{kpi.ErrOverloaded, http.StatusServiceUnavailable},
		{errors.New("boom"), http.StatusInternalServerError},
	} {
		rec := httptest.NewRecorder()
		writeKPITestDetailError(rec, nil, tc.err)
		if rec.Code != tc.want {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestKPIRequestOrigin(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/kpi/tests/x", nil)
	r.Host = "tsio.example.com"
	if got := kpiRequestOrigin(r); got != "http://tsio.example.com" {
		t.Fatalf("origin = %q", got)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := kpiRequestOrigin(r); got != tdOrigin {
		t.Fatalf("origin = %q", got)
	}
	r.Host = ""
	if got := kpiRequestOrigin(r); got != "" {
		t.Fatalf("empty host origin = %q", got)
	}
}
