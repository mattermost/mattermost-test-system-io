package htmlpage

import (
	"html"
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
	fxSigID     = "019a1234-5678-7abc-8def-0123456789cd"
	fxSecret    = "hunter2supersecret"
	fxCursorOut = "next-cur"
)

func failuresSeeded() kpi.FailuresIndexResponse {
	next := fxCursorOut
	prev := "prev-cur"
	verdict := verdictLabelKeptRed
	frame := "at click (/work/e2e/links.spec.ts:10:5)"
	quiet := 3
	return kpi.FailuresIndexResponse{
		ComputedAt:      time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
		Filters:         kpi.FilterParams{Window: kpi.Window30d, Sort: kpi.SortOccurrencesDesc, Limit: 25, Repo: "mattermost/desktop"},
		FilterOptions:   kpi.FilterOptions{Repos: []string{"mattermost/desktop", "mattermost/mattermost"}},
		StateFilter:     kpi.FailuresTabActive,
		ErrorTypeFilter: "UI Timeout",
		TokenFilter:     "login",
		SearchQuery:     "links",
		SampleSize:      9,
		Summary: kpi.FailuresIndexSummary{
			TotalSignatures: 9, ActiveCount: 3, ResurfacedCount: 1, QuietCount: 1, NotEnoughRunsCount: 1,
			DormantCount: 2, NewCount: 2, RisingCount: 1, TotalOccurrences: 40,
		},
		SharedRootCauses: []kpi.SharedRootCauseGroup{
			{Token: "login", Label: "login screen", SignatureCount: 2, DistinctTestCount: 3, TotalOccurrences: 12, SampleSummary: "Timed out waiting for login", SignatureIDs: []string{fxSigID}},
			{Token: "channel", Label: "channel <b>x</b>", SignatureCount: 1, TotalOccurrences: 1, MemberSignatures: []string{"Member one password=" + fxSecret}},
		},
		ErrorTypeChips: []kpi.ErrorTypeChip{{Category: "UI Timeout", Count: 4}, {Category: "Assertion", Count: 2}},
		Page: kpi.CursorPage[kpi.RecurringFailureRow]{
			Items: []kpi.RecurringFailureRow{{
				SignatureID: fxSigID, Category: "UI Timeout", State: kpi.FailureStateQuiet, QuietDays: &quiet,
				ShortSummary: "Login failed password=" + fxSecret + " for <i>user</i>", NormalizedMessage: "raw",
				ErrorClass: strPtr("TimeoutError"), TopFrame: &frame, OccurrenceCount: 1234, AffectedTestCount: 3, GroupCount: 5,
				AffectedRunPct: fp(2.5), Occurrences14d: 7, TrendDirection: "Rising", Trend14d: []int{0, 1, 2, 0, 3},
				Repositories: []string{"mattermost/desktop"}, LatestVerdictLabel: &verdict,
				LastSeenAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
			}, {
				SignatureID: "019a1234-5678-7abc-8def-0123456789ce", State: kpi.FailureStateActive, NormalizedMessage: "Second failure",
				OccurrenceCount: 1, AffectedTestCount: 1, GroupCount: 1, Occurrences14d: 1,
				LastSeenAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC),
			}},
			NextCursor: &next, PrevCursor: &prev, HasNext: true, TotalCount: 9,
		},
	}
}

func renderFailures(t *testing.T, resp kpi.FailuresIndexResponse, rawQuery string) string {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPIFailures(BuildKPIFailuresPage(SiteInfo{}, resp, q, nil, now))
	if err != nil {
		t.Fatalf("RenderKPIFailures: %v", err)
	}
	return string(out)
}

func TestRenderKPIFailures_Seeded(t *testing.T) {
	resp := failuresSeeded()
	if !strings.Contains(resp.Page.Items[0].ShortSummary, fxSecret) {
		t.Fatal("fixture must carry the secret before redaction")
	}
	out := renderFailures(t, resp, "repo=mattermost/desktop&state=active&token=login&error_type=UI+Timeout&q=links")
	for _, want := range []string{
		"Failure patterns", "Active patterns", "Still occurring · 1 came back after a quiet spell", "Dormant", "9 total",
		"New this period", "Rising",
		"Likely shared root causes", "login screen", "12 hits", "2 patterns · 3 tests", "Timed out waiting for login",
		"Active (4)", "New (2)", "Rising (1)", "Dormant (2)", "All (9)",
		"All types", "UI Timeout", "Assertion",
		"Token: login", "Type: UI Timeout",
		"Login failed", "[REDACTED]", "1,234", "2.5% of test runs", "3 tests · 5 CI runs", "Quiet (3d)", "Rising", "7 hits",
		"links.spec.ts", "Desktop", "Not triaged", "Blocked",
		"Showing 2 of 9 failure patterns",
		"<option value=\"occurrences_desc\" selected>",
		"<option value=\"25\" selected>",
		"<caption class=\"kpi-sr-only\">Failure patterns</caption>",
		"<th scope=\"col\">Failure</th>",
		"<th scope=\"row\" class=\"kpi-sig-cell\">",
		"role=\"img\" aria-label=\"Failures per day, last 14 days\"",
		"href=\"/kpi/failures/" + fxSigID + "?repo=mattermost%2Fdesktop&amp;window=30d\"",
		"aria-label=\"Pattern activity state\"", "aria-label=\"Filter by error type\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, forbid := range []string{fxSecret, "<script>alert", "javascript:", "Fixed", "error_context", "<b>x</b>", "<i>user</i>", "/kpi/prs"} {
		if strings.Contains(out, forbid) {
			t.Errorf("must not contain %q", forbid)
		}
	}
	for _, re := range []string{
		`<a class="kpi-pill is-active" href="[^"]*" aria-current="true">Active \(4\)`,
		`<a class="kpi-pill tabular is-active" href="[^"]*" aria-current="true">UI Timeout`,
		`<a class="kpi-cause is-active" href="[^"]*" aria-current="true">`,
		`<a class="kpi-pill" href="[^"]*">Rising \(1\)`,
	} {
		if !regexp.MustCompile(re).MatchString(out) {
			t.Errorf("missing pattern %s", re)
		}
	}
	if strings.Contains(out, "aria-pressed") {
		t.Error("filters must navigate with links carrying aria-current, not toggle buttons")
	}
}

func TestBuildKPIFailuresPage_TogglesAndTabs(t *testing.T) {
	resp := failuresSeeded()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	q := url.Values{"repo": {"mattermost/desktop"}, "state": {"active"}, "token": {"login"}, "error_type": {"UI Timeout"}, "q": {"links"}, "cursor": {"stale"}}
	page := BuildKPIFailuresPage(SiteInfo{}, resp, q, nil, now)

	if got := page.Causes[0].Href; strings.Contains(got, "token=") || strings.Contains(got, "cursor=") {
		t.Errorf("active cause must clear its token and cursor: %q", got)
	}
	if got := page.Causes[1].Href; !strings.Contains(got, "token=channel") || !strings.Contains(got, "q=links") {
		t.Errorf("inactive cause must set its token and keep the rest: %q", got)
	}
	var activeChip KPIFailuresChip
	for _, c := range page.Chips {
		if c.Active && c.Label != "All types" {
			activeChip = c
		}
	}
	if activeChip.Label != "UI Timeout" || strings.Contains(activeChip.Href, "error_type=") {
		t.Errorf("active chip must clear error_type: %+v", activeChip)
	}
	for _, tab := range page.Tabs {
		if !strings.Contains(tab.Href, "state=") || !strings.Contains(tab.Href, "token=login") {
			t.Errorf("tab %q must set state and keep filters: %q", tab.Label, tab.Href)
		}
	}

	resp.Summary.HistoryTooShort = true
	page = BuildKPIFailuresPage(SiteInfo{}, resp, q, nil, now)
	for _, tab := range page.Tabs {
		if strings.HasPrefix(tab.Label, "New") {
			t.Error("New tab must be hidden when history is too short")
		}
	}
	if got := page.Cards[2]; got.Value != "History too short" {
		t.Errorf("new card = %+v", got)
	}

	resp.StateFilter = kpi.FailuresTabRising
	page = BuildKPIFailuresPage(SiteInfo{}, resp, url.Values{"state": {"rising"}}, nil, now)
	for _, tab := range page.Tabs {
		if tab.Active != strings.HasPrefix(tab.Label, "Rising") {
			t.Errorf("tab %q active = %v", tab.Label, tab.Active)
		}
	}
}

func TestRenderKPIFailures_SortOptions(t *testing.T) {
	for _, tc := range []struct{ sort, selected string }{
		{kpi.SortRateDesc, "rate_desc"},
		{kpi.SortTrendDesc, "trend_desc"},
		{kpi.SortLastSeenDesc, "last_seen_desc"},
		{kpi.SortNameAsc, "name_asc"},
		{kpi.SortCountDesc, "occurrences_desc"},
	} {
		resp := failuresSeeded()
		resp.Filters.Sort = tc.sort
		out := renderFailures(t, resp, "sort="+tc.sort)
		if !strings.Contains(out, `<option value="`+tc.selected+`" selected>`) {
			t.Errorf("sort %s: option %s not selected", tc.sort, tc.selected)
		}
		if strings.Count(out, " selected>") < 2 {
			t.Errorf("sort %s: expected sort and limit selections", tc.sort)
		}
	}
}

func TestRenderKPIFailures_QueryEchoEscaped(t *testing.T) {
	resp := failuresSeeded()
	resp.SearchQuery = `"><script>alert(1)</script>`
	resp.TokenFilter = ""
	resp.ErrorTypeFilter = ""
	out := renderFailures(t, resp, "q="+url.QueryEscape(resp.SearchQuery))
	if strings.Contains(out, "<script>alert(1)") {
		t.Fatal("search query echoed unescaped")
	}
	if !strings.Contains(out, `value="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`) {
		t.Fatal("escaped search value missing in input")
	}
	resp.Page = kpi.CursorPage[kpi.RecurringFailureRow]{}
	out = renderFailures(t, resp, "q="+url.QueryEscape(resp.SearchQuery))
	if !strings.Contains(out, "No failure patterns matched") || strings.Contains(out, "<script>alert(1)") {
		t.Fatal("empty search state must echo the query escaped")
	}
}

func TestRenderKPIFailures_PagerCarriesFilters(t *testing.T) {
	resp := failuresSeeded()
	resp.StateFilter = kpi.FailuresTabRising
	resp.Filters.Sort = kpi.SortNameAsc
	resp.Filters.Window = kpi.Window7d
	resp.Filters.Limit = 50
	resp.Filters.Page = 2
	out := renderFailures(t, resp, "repo=mattermost/desktop&state=bogus&sort=bogus&window=9y&limit=50&cursor=old&token=login&error_type=UI+Timeout&q=links")
	for _, tc := range []struct{ rel, page string }{{"next", "3"}, {"prev", "1"}} {
		m := regexp.MustCompile(`rel="` + tc.rel + `" href="([^"]+)"`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("%s link missing", tc.rel)
		}
		u, err := url.Parse(html.UnescapeString(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"page": tc.page, "cursor": "", "state": "rising", "token": "login", "error_type": "UI Timeout", "q": "links",
			"sort": "name_asc", "window": "7d", "limit": "50", "repo": "mattermost/desktop",
		}
		for k, v := range want {
			if got := u.Query().Get(k); got != v {
				t.Errorf("%s link %s = %q, want %q (%s)", tc.rel, k, got, v, u)
			}
		}
		if u.Path != "/kpi/failures" {
			t.Errorf("%s link path = %q", tc.rel, u.Path)
		}
	}
	if !strings.Contains(out, `name="state" value="rising"`) || !strings.Contains(out, `name="error_type" value="UI Timeout"`) {
		t.Error("sort/search/limit forms must carry the active filters as hidden inputs")
	}
}

func TestRenderKPIFailures_Empty(t *testing.T) {
	resp := failuresSeeded()
	resp.Page = kpi.CursorPage[kpi.RecurringFailureRow]{}
	resp.SharedRootCauses = nil
	resp.ErrorTypeChips = nil
	resp.TokenFilter, resp.ErrorTypeFilter, resp.SearchQuery = "", "", ""
	resp.Summary = kpi.FailuresIndexSummary{}
	out := renderFailures(t, resp, "")
	for _, want := range []string{"No failure patterns match these filters.", "Active patterns"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, forbid := range []string{"Likely shared root causes", "Filter by error type", "Failure patterns</caption>", "Clear search", "Active filters"} {
		if strings.Contains(out, forbid) {
			t.Errorf("unexpected %q", forbid)
		}
	}
}

func TestKPIFailuresRedirectState(t *testing.T) {
	sum := func(mod func(*kpi.FailuresIndexSummary)) kpi.FailuresIndexSummary {
		s := kpi.FailuresIndexSummary{ActiveCount: 1, NewCount: 2, RisingCount: 3, DormantCount: 4}
		mod(&s)
		return s
	}
	for _, tc := range []struct {
		name string
		q    url.Values
		sum  kpi.FailuresIndexSummary
		want string
	}{
		{"active has rows", url.Values{}, sum(func(*kpi.FailuresIndexSummary) {}), ""},
		{"explicit state kept", url.Values{"state": {"active"}}, sum(func(s *kpi.FailuresIndexSummary) { s.ActiveCount = 0 }), ""},
		{"empty active goes to new", url.Values{}, sum(func(s *kpi.FailuresIndexSummary) { s.ActiveCount = 0 }), "new"},
		{"short history skips new", url.Values{}, sum(func(s *kpi.FailuresIndexSummary) { s.ActiveCount, s.HistoryTooShort = 0, true }), "rising"},
		{"then dormant", url.Values{}, sum(func(s *kpi.FailuresIndexSummary) { s.ActiveCount, s.NewCount, s.RisingCount = 0, 0, 0 }), "dormant"},
		{"nothing anywhere", url.Values{}, kpi.FailuresIndexSummary{}, ""},
		{"new with short history", url.Values{"state": {"new"}}, sum(func(s *kpi.FailuresIndexSummary) { s.HistoryTooShort = true }), "active"},
		{"new with history", url.Values{"state": {"new"}}, sum(func(*kpi.FailuresIndexSummary) {}), ""},
	} {
		if got := kpiFailuresRedirectState(tc.q, tc.sum); got != tc.want {
			t.Errorf("%s: redirect = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRedirectKPIFailuresState_DropsCursor(t *testing.T) {
	q := url.Values{"repo": {"mattermost/desktop"}, "cursor": {"abc"}, "page": {"3"}}
	rec := httptest.NewRecorder()
	redirectKPIFailuresState(rec, httptest.NewRequest(http.MethodGet, "/kpi/failures?"+q.Encode(), nil), q, kpi.FailuresTabNew)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got, want := rec.Header().Get("Location"), "/kpi/failures?repo=mattermost%2Fdesktop&state=new"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

func TestKPIFailuresHandler_Errors(t *testing.T) {
	for _, h := range []*Handler{{}, {KPI: &kpi.Store{}}} {
		rec := httptest.NewRecorder()
		h.ServeKPIFailures(rec, httptest.NewRequest(http.MethodGet, "/kpi/failures", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("nil store: status = %d, want 503", rec.Code)
		}
	}
	router := chi.NewRouter()
	router.Get("/kpi/failures", (&Handler{KPI: &kpi.Store{Pool: new(pgxpool.Pool)}}).ServeKPIFailures)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/kpi/failures?window=%ZZ", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed query: status = %d, want 400", rec.Code)
	}
}

func TestKPIFailuresAllowedSortsMatchAPI(t *testing.T) {
	got := kpiFailuresAllowedSorts()
	for _, want := range []string{kpi.SortOccurrencesDesc, kpi.SortCountDesc, kpi.SortRateDesc, kpi.SortTrendDesc, kpi.SortLastSeenDesc, kpi.SortNameAsc} {
		found := false
		for _, g := range got {
			found = found || g == want
		}
		if !found {
			t.Errorf("sort %q not allowed", want)
		}
	}
}
