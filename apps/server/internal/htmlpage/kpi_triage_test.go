package htmlpage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	trGroupID    = "01a220ad-cc60-4f7c-823a-111111111111"
	trEvilScript = "<script>alert(1)</script>"
)

func triageSeededIndex(now time.Time) kpi.TriageIndexResponse {
	next, prev := "next-cursor", "prev-cursor"
	conf, low := 0.92, 0.55
	cost := 1.5
	blockedRow := kpi.PRTriageVerdictRow{
		ID: "v-1", ReportGroupID: trGroupID, Repository: "mattermost/mattermost", PRNumber: 701, Lane: "playwright-full",
		CommitSHA: "1234567890ab", RunURL: "/reports/mattermost/pr-701/1234567/e2e-pw", TestTitle: "login " + trEvilScript,
		SignatureID: "sig 1", ErrorClass: "Error", ErrorMessage: "Error: selector missing", Label: "kept_red", Outcome: "blocked",
		DecidedBy: "ai", Rule: "OWNED_BY_PR", Confidence: &conf, Model: "model-x", Summary: "Selector changed in PR " + trEvilScript,
		TriageURL: "https://github.com/mattermost/mattermost/actions/runs/1", CreatedAt: now.Add(-time.Hour),
	}
	unblockedRow := kpi.PRTriageVerdictRow{
		ID: "v-2", ReportGroupID: "01a220ad-cc60-4f7c-823a-222222222222", Repository: "mattermost/mattermost", PRNumber: 702, Lane: "cypress",
		RunURL: "https://phish.example/evil", Label: "cleared", Outcome: "unblocked", DecidedBy: "rules+ai", Confidence: &low, Reused: true,
		NeedsReview: true, TriageURL: "javascript:alert(1)", CreatedAt: now.Add(-2 * time.Hour),
	}
	return kpi.TriageIndexResponse{
		ComputedAt:    now.Add(-5 * time.Minute),
		Filters:       kpi.FilterParams{Window: kpi.Window30d, Limit: 25, Repo: "mattermost/mattermost"},
		FilterOptions: kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}},
		VerdictFilter: kpi.TriageFilterBlocked,
		SampleSize:    10,
		Summary: kpi.TriageIndexSummary{
			TotalVerdicts: 10, TriagedPRs: 1, UnblockedCount: 6, BlockedCount: 3, NeedsReviewCount: 2, ReusedCount: 1,
			TotalAICostUSD: &cost, OverturnRate: kpi.OverturnRatePlaceholder{Label: "Not tracked yet", Description: "needs follow-up runs"},
		},
		UnblockReasons: []kpi.TriageReasonCount{{Reason: "flaky", Count: 4}, {Reason: "rules", Count: 2}, {Reason: "ai", Count: 1}},
		BlockReasons:   []kpi.TriageReasonCount{{Reason: "OWNED_BY_PR", Count: 3}},
		Conflicts: []kpi.TriageConflict{{
			Repository: "mattermost/mattermost", GHPRNumber: 701, SignatureID: "sig-9", SignatureSummary: "Timeout " + trEvilScript,
			Unblocked: []kpi.PRTriageVerdictRow{unblockedRow}, Blocked: []kpi.PRTriageVerdictRow{blockedRow},
		}},
		WeeklyCounts: []kpi.TriageWeeklyCount{
			{WeekStart: "2026-11-16", Unblocked: 2, Blocked: 1, Total: 3},
			{WeekStart: "2026-11-23", IsPartial: true, Unblocked: 4, Blocked: 2, Other: 1, Total: 7},
		},
		ConfidenceDistribution: kpi.TriageConfidenceDist{Below70: 2, Mid70_85: 1, Above85: 6, Unscored: 1},
		Page: kpi.CursorPage[kpi.PRTriageVerdictRow]{
			Items: []kpi.PRTriageVerdictRow{blockedRow, unblockedRow}, NextCursor: &next, PrevCursor: &prev, HasNext: true, TotalCount: 10,
		},
	}
}

func renderTriageIndex(t *testing.T, resp kpi.TriageIndexResponse, q url.Values) string {
	t.Helper()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPITriage(BuildKPITriagePage(SiteInfo{}, resp, q, nil, now))
	if err != nil {
		t.Fatalf("RenderKPITriage: %v", err)
	}
	return string(out)
}

func TestRenderKPITriage_Seeded(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	resp := triageSeededIndex(now)
	if resp.Page.Items[0].TestTitle == "" || resp.Page.Items[1].TriageURL != "javascript:alert(1)" || !strings.Contains(resp.Page.Items[1].RunURL, "phish.example") {
		t.Fatal("fixture must carry the unsafe values before sanitization")
	}
	q := url.Values{"repo": {"mattermost/mattermost"}, "verdict": {"blocked"}, "limit": {"25"}}
	out := renderTriageIndex(t, resp, q)

	for _, want := range []string{
		"AI triage",
		"AI triage summary",
		"on 1 PR · $1.50 AI cost",
		"flaky (4)",
		"Rules (2)",
		"High confidence (≥ 85%)",
		"60%",
		"2 need review (low confidence, conflicting verdicts, or an unclear outcome) · 1 reused (10%)",
		"Not tracked yet",
		"Share of unblocked runs that later turned out to be real failures. Not measured yet.",
		"Same failure, opposite verdicts",
		"PR #701 · Web &amp; Server",
		"View verdict &rarr;",
		"Verdicts per week",
		"UTC Monday-start weeks",
		"Nov 23 (partial)",
		"<caption class=\"kpi-sr-only\">Weekly AI triage verdict counts</caption>",
		"<caption class=\"kpi-sr-only\">AI triage verdicts by confidence bucket</caption>",
		"<caption class=\"kpi-sr-only\">AI triage verdicts</caption>",
		"role=\"img\"",
		"kpi-series-good",
		"kpi-series-bad",
		"kpi-series-other",
		"Low confidence (&lt; 70%)",
		"Total AI call cost: $1.50 across 10 verdicts.",
		"Filter verdicts by outcome",
		"aria-current=\"true\">Blocked</a>",
		"<span class=\"kpi-badge kpi-state-active\">Blocked</span>",
		"<span class=\"kpi-badge kpi-state-quiet\">Unblocked</span>",
		"Needs review</span>",
		"OWNED_BY_PR",
		"92%",
		"Rules &#43; AI",
		"Reused",
		"scope=\"row\"",
		"href=\"/reports/mattermost/pr-701/1234567/e2e-pw\"",
		"href=\"/kpi/triage/" + trGroupID + "?",
		"href=\"/kpi/failures/sig%201?",
		"GitHub run",
		"Showing 2 of 10 verdicts",
		"data-kpi-filter=\"limit\"",
		"<option value=\"25\" selected>",
		"name=\"verdict\" value=\"blocked\"",
		"rel=\"next\" href=\"/kpi/triage?cursor=next-cursor&amp;",
		"rel=\"prev\" href=\"/kpi/triage?cursor=prev-cursor&amp;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("triage index missing %q", want)
		}
	}
	for _, forbid := range []string{trEvilScript, "phish.example", "javascript:", "triage_page"} {
		if strings.Contains(out, forbid) {
			t.Errorf("triage index must not contain %q", forbid)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("untrusted text must be rendered escaped")
	}
	for _, rel := range []string{"next", "prev"} {
		m := regexp.MustCompile(`rel="` + rel + `" href="([^"]+)"`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("missing %s pager link", rel)
		}
		for _, key := range []string{"repo=mattermost%2Fmattermost", "verdict=blocked", "limit=25", "window=30d"} {
			if !strings.Contains(m[1], key) {
				t.Errorf("%s pager link %q must keep %q", rel, m[1], key)
			}
		}
	}
}

func TestRenderKPITriage_VerdictFilterTabs(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	resp := triageSeededIndex(now)
	page := BuildKPITriagePage(SiteInfo{}, resp, url.Values{"repo": {"mattermost/mattermost"}, "verdict": {"blocked"}}, nil, now)
	if len(page.Tabs) != 4 {
		t.Fatalf("tabs = %d, want 4", len(page.Tabs))
	}
	for _, tab := range page.Tabs {
		if tab.Active != (tab.Label == "Blocked") {
			t.Errorf("tab %q active = %v", tab.Label, tab.Active)
		}
		if strings.Contains(tab.Href, "cursor=") || !strings.Contains(tab.Href, "repo=mattermost%2Fmattermost") {
			t.Errorf("tab %q href %q must reset cursor and keep repo", tab.Label, tab.Href)
		}
	}
	if strings.Contains(page.Tabs[0].Href, "verdict=") || !strings.Contains(page.Tabs[3].Href, "verdict=needs_review") {
		t.Errorf("all tab must drop verdict, needs_review tab must set it: %q %q", page.Tabs[0].Href, page.Tabs[3].Href)
	}
}

func TestRenderKPITriage_Empty(t *testing.T) {
	resp := kpi.TriageIndexResponse{Filters: kpi.FilterParams{Window: kpi.Window30d}, VerdictFilter: kpi.TriageFilterAll}
	out := renderTriageIndex(t, resp, url.Values{})
	for _, want := range []string{
		"No AI triage verdicts recorded in this window.",
		"No triage verdicts match these filters.",
		"No unblock reasons recorded",
		"No block reasons recorded",
		"No verdicts in window",
		"AI call cost is not recorded",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("empty triage index missing %q", want)
		}
	}
	for _, forbid := range []string{"Same failure, opposite verdicts", "rel=\"next\"", "NaN", "Inf"} {
		if strings.Contains(out, forbid) {
			t.Errorf("empty triage index must not contain %q", forbid)
		}
	}
}

func TestRenderKPITriage_UntrackedRepo(t *testing.T) {
	resp := kpi.TriageIndexResponse{Filters: kpi.FilterParams{Window: kpi.Window30d, Repo: "mattermost/desktop"}}
	out := renderTriageIndex(t, resp, url.Values{"repo": {"mattermost/desktop"}})
	for _, want := range []string{"AI triage is not tracked for", "View Web &amp; Server triage", "repo=mattermost%2Fmattermost", "Clear scope"} {
		if !strings.Contains(out, want) {
			t.Errorf("untracked triage missing %q", want)
		}
	}
	if strings.Contains(out, "AI triage summary") {
		t.Error("untracked repo must not render summary tiles")
	}
}

func triageSeededDetail(now time.Time) kpi.TriageGroupDetail {
	pr := 40217
	cost := 0.25
	conf := 0.8
	return kpi.TriageGroupDetail{
		ReportGroupID: trGroupID, Repository: "mattermost/mattermost", Branch: "pr-40217", CommitSHA: "8ef4397d64",
		Lane: "playwright-full-enterprise", Framework: "playwright", Stage: "pr", Status: "completed", PRNumber: &pr,
		RunURL: "/reports/mattermost/pr-40217/8ef4397/e2e", TriageURL: "https://github.com/mattermost/mattermost/actions/runs/46067058066",
		TriageSummary: "## Triage Summary\n| Spec | Result |\n| --- | --- |\n| display.spec.ts | caused by PR |\n" + trEvilScript,
		AICostUSD:     &cost, CreatedAt: now.Add(-2 * time.Hour), ComputedAt: now.Add(-time.Minute),
		Verdicts: []kpi.PRTriageVerdictRow{
			{ID: "v-prod", ReportGroupID: trGroupID, Repository: "mattermost/mattermost", PRNumber: pr, Lane: "playwright-full-enterprise", Label: "caused by PR",
				Outcome: "blocked", DecidedBy: "ai", Confidence: &conf, Summary: "Selector changed in PR.", TestTitle: "display spec", SignatureID: "sig-1",
				ErrorClass: "Error", ErrorMessage: "Error: Global setup failed: fetch failed", CreatedAt: now.Add(-time.Hour)},
			{ID: "v-flaky", ReportGroupID: trGroupID, Repository: "mattermost/mattermost", PRNumber: pr, Lane: "playwright-full-enterprise", Label: "cleared",
				Outcome: "unblocked", DecidedBy: "rules", Rule: "flaky", Reused: true, CreatedAt: now.Add(-time.Hour)},
		},
	}
}

func TestRenderKPITriageDetail_Seeded(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	detail := triageSeededDetail(now)
	if !strings.Contains(detail.TriageSummary, trEvilScript) {
		t.Fatal("fixture must carry the script before escaping")
	}
	out, err := RenderKPITriageDetail(BuildKPITriageDetailPage(SiteInfo{}, detail, url.Values{"repo": {"mattermost/mattermost"}}, nil, now))
	if err != nil {
		t.Fatalf("RenderKPITriageDetail: %v", err)
	}
	html := string(out)
	for _, want := range []string{
		"playwright-full-enterprise",
		"Web &amp; Server · PR #40217 · 8ef4397 · Playwright · completed · $0.25 AI cost",
		"<span class=\"kpi-badge kpi-state-quiet tabular\">1 Unblocked</span>",
		"<span class=\"kpi-badge kpi-state-active tabular\">1 Blocked</span>",
		"<span class=\"kpi-badge kpi-state-active\">Blocked</span>",
		"<span class=\"kpi-badge kpi-state-quiet\">Unblocked</span>",
		"aria-label=\"Breadcrumb\"",
		"aria-current=\"page\">playwright-full-enterprise</span>",
		"AI Triage Summary",
		"<div class=\"kpi-triage-md\"><h4>Triage Summary</h4>",
		"<table class=\"kpi-table kpi-triage-md-table\">",
		"&lt;script&gt;alert(1)&lt;/script&gt;",
		"Recorded Verdicts",
		"<caption class=\"kpi-sr-only\">Recorded verdicts for this triage group</caption>",
		"scope=\"col\"",
		"Global setup failed: fetch failed",
		"href=\"/kpi/failures/sig-1?",
		"Selector changed in PR.",
		"80%",
		"Rules",
		"Reused",
		"Open test report &rarr;",
		"GitHub Actions run &nearr;",
		"All AI verdicts",
		"href=\"/kpi/triage?repo=mattermost%2Fmattermost",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("triage detail missing %q", want)
		}
	}
	if strings.Contains(html, trEvilScript) {
		t.Error("triage summary must be escaped")
	}
}

func TestRenderKPITriageDetail_EmptySummaryAndVerdicts(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	detail := kpi.TriageGroupDetail{ReportGroupID: trGroupID, Repository: "mattermost/mattermost", CreatedAt: now.Add(-time.Hour), TriageURL: "javascript:alert(1)"}
	out, err := RenderKPITriageDetail(BuildKPITriageDetailPage(SiteInfo{}, detail, url.Values{}, nil, now))
	if err != nil {
		t.Fatalf("RenderKPITriageDetail: %v", err)
	}
	html := string(out)
	for _, want := range []string{"No Markdown workflow summary stored for this run", "No individual verdicts recorded for this run.", "Triage run"} {
		if !strings.Contains(html, want) {
			t.Errorf("empty triage detail missing %q", want)
		}
	}
	if strings.Contains(html, "javascript:") {
		t.Error("unsafe triage URL must be dropped")
	}
}

func TestKPITriageHandlers_Errors(t *testing.T) {
	for _, h := range []*Handler{{}, {KPI: &kpi.Store{}}} {
		for name, fn := range map[string]http.HandlerFunc{"index": h.ServeKPITriage, "detail": h.ServeKPITriageDetail} {
			rec := httptest.NewRecorder()
			fn(rec, httptest.NewRequest(http.MethodGet, "/kpi/triage/"+trGroupID, nil))
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s nil store: status = %d, want 503", name, rec.Code)
			}
		}
	}

	h := &Handler{KPI: &kpi.Store{Pool: new(pgxpool.Pool)}}
	router := chi.NewRouter()
	router.Get("/kpi/triage", h.ServeKPITriage)
	router.Get("/kpi/triage/{id}", h.ServeKPITriageDetail)
	for _, path := range []string{"/kpi/triage?window=%ZZ", "/kpi/triage/not-a-uuid", "/kpi/triage/" + trGroupID + "?window=%ZZ"} {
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
		writeKPITriageDetailError(rec, nil, tc.err)
		if rec.Code != tc.want {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
	}
}

func TestRenderSafeTriageMarkdown(t *testing.T) {
	ms := string(renderSafeTriageMarkdown("### Triage Overview\n> Automated PR gate\n\n| Test | Verdict |\n| --- | --- |\n| `login.spec.ts` | **flaky** [PR](https://github.com/mattermost/mattermost/pull/1) |\n\n- Check [bad](javascript:alert(1))\n- <script>alert(1)</script>\n\n<details>\n<summary>Reasoning</summary>\n\nRetry passed on clean agent.\n\n</details>"))
	for _, want := range []string{
		`<h5>Triage Overview</h5>`,
		`<blockquote>Automated PR gate</blockquote>`,
		`<table class="kpi-table kpi-triage-md-table">`,
		`<caption class="kpi-sr-only">Table from triage summary</caption>`,
		`<th scope="col">Test</th>`,
		`<code>login.spec.ts</code>`,
		`<strong>flaky</strong>`,
		`<a href="https://github.com/mattermost/mattermost/pull/1"`,
		`<details class="kpi-triage-details">`,
		`<summary>Reasoning</summary>`,
		`&lt;script&gt;alert(1)&lt;/script&gt;`,
	} {
		if !strings.Contains(ms, want) {
			t.Errorf("missing %q in:\n%s", want, ms)
		}
	}
	for _, forbid := range []string{`<script>`, `href="javascript:`} {
		if strings.Contains(ms, forbid) {
			t.Errorf("must not contain %q", forbid)
		}
	}

	// # H1, #### H4, #hashtag and a multiline <summary> must not loop forever.
	edge := string(renderSafeTriageMarkdown("# H1 Title\n#### H4 Sub\n#hashtag line\n<details>\n<summary>\nmultiline summary\n</summary>\n</details>"))
	for _, want := range []string{`<h4>H1 Title</h4>`, `<h5>H4 Sub</h5>`, `<p>#hashtag line</p>`, `<p>&lt;summary&gt; multiline summary &lt;/summary&gt;</p>`} {
		if !strings.Contains(edge, want) {
			t.Errorf("edge missing %q in:\n%s", want, edge)
		}
	}

	// Single-line details keep their body; a /kpi/ href with a control char is rejected; tags fold ASCII case only.
	inline := string(renderSafeTriageMarkdown("<details><summary>Title</summary>inline body</details>\n[bad](/kpi/foo\tbar)\n<DETAILS>\n<SUMMARY>İnfo</SUMMARY>\nbody\n</DETAILS>"))
	for _, want := range []string{`<summary>Title</summary>`, `<p>inline body</p>`, `<summary>İnfo</summary>`, `<p>body</p>`} {
		if !strings.Contains(inline, want) {
			t.Errorf("inline missing %q in:\n%s", want, inline)
		}
	}
	if strings.Contains(inline, `href="/kpi/foo`) {
		t.Errorf("/kpi/ href with control char must be rejected: %s", inline)
	}

	hrefRe := regexp.MustCompile(`href="([^"]*)"`)
	for _, tc := range []struct{ name, md string }{
		{"mixed-case javascript", "[x](JaVaScRiPt:alert(1))"},
		{"leading-space javascript", "[x]( javascript:alert(1))"},
		{"entity-encoded javascript", "[x](&#106;avascript:alert(1))"},
		{"data uri", "[x](data:text/html,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)"},
		{"vbscript", "[x](vbscript:msgbox(1))"},
		{"protocol-relative", "[x](//evil.com/path)"},
		{"quote in href", "[x](https://ok.example/a\"onmouseover=\"alert(1))"},
		{"raw img onerror", "<img src=x onerror=alert(1)>"},
		{"raw svg onload", "<svg onload=alert(1)>"},
	} {
		got := string(renderSafeTriageMarkdown(tc.md))
		low := strings.ToLower(got)
		for _, forbid := range []string{"<img", "<svg", "<script", `onmouseover="`, `onerror="`, `onload="`} {
			if strings.Contains(low, forbid) {
				t.Errorf("%s: must not contain %q in:\n%s", tc.name, forbid, got)
			}
		}
		for _, m := range hrefRe.FindAllStringSubmatch(got, -1) {
			h := strings.ToLower(m[1])
			safe := strings.HasPrefix(h, "https://") || strings.HasPrefix(h, "http://") || (strings.HasPrefix(h, "/") && !strings.HasPrefix(h, "//"))
			if !safe {
				t.Errorf("%s: unsafe href %q in:\n%s", tc.name, m[1], got)
			}
		}
	}
	for _, md := range []string{"<img src=x onerror=alert(1)>", "<svg onload=alert(1)>"} {
		if got := string(renderSafeTriageMarkdown(md)); !strings.Contains(got, "&lt;") {
			t.Errorf("raw tag must be escaped, got %s", got)
		}
	}

	// The cell budget is shared across tables so a huge summary cannot bloat the page.
	table := "| c1 | c2 | c3 | c4 |\n|---|---|---|---|\n" + strings.Repeat("| a | b | c | d |\n", 600)
	multi := string(renderSafeTriageMarkdown(table + "\n" + table))
	if got := strings.Count(multi, "<th>") + strings.Count(multi, "<td>"); got > maxTriageTableCells {
		t.Errorf("rendered %d cells, limit %d", got, maxTriageTableCells)
	}
	if !strings.Contains(multi, "Table truncated to display limit.") {
		t.Error("missing truncation notice")
	}
}
