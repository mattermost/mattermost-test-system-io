package htmlpage

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func flakySeededResponse() kpi.FlakyIndexResponse {
	next := "next-cur"
	prev := "prev-cur"
	return kpi.FlakyIndexResponse{
		ComputedAt:    time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
		Filters:       kpi.FilterParams{Window: kpi.Window14d, Sort: kpi.SortImpactDesc, Repo: "mattermost/desktop"},
		FilterOptions: kpi.FilterOptions{Repos: []string{"mattermost/desktop", "mattermost/mattermost"}},
		StateFilter:   kpi.FlakyStateAll,
		SampleSize:    420,
		Summary: kpi.FlakyIndexSummary{
			FlakyRate:       kpi.GradeResult{Status: kpi.GradeAtRisk, Label: "At risk", Value: fp(2.4)},
			FlakyCount:      10,
			TotalTested:     420,
			ComparisonText:  "up from 1.9% prior",
			DirectionLabel:  "Worsening",
			StateWindowDays: 14,
			NewCount:        3,
			OngoingCount:    7,
			FixedCount:      2,
			AllCount:        12,
		},
		ByApp: []kpi.AppFlakyCount{{App: "desktop", Count: 10}, {App: "mobile", Count: 15}},
		WeeklySeries: []kpi.WeeklyTrendPoint{
			{WeekStart: "2026-11-16", FlakyTestRate: fp(1.9)},
			{WeekStart: "2026-11-23"},
			{WeekStart: "2026-11-30", FlakyTestRate: fp(2.4)},
		},
		Page: kpi.CursorPage[kpi.FlakyTestRow]{
			Items: []kpi.FlakyTestRow{{
				TestID: "019a1234-5678-7abc-8def-0123456789ab", ZephyrKey: strPtr("MM-T4055"), File: "e2e/links.spec.ts",
				FullTitle: "Links > opens <b>external</b> URL", Repository: "mattermost/desktop", Framework: "playwright",
				Platform: strPtr("linux"), FlakyCommitCount: 3, TotalCommitCount: 4, TotalRuns: 9, FlakeRate: 75, ImpactScore: 27,
				State: kpi.FlakyStateNew, LastFlakyAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), LastCommitSHA: "abcdef1234567",
				LastRunURL: "/reports/mattermost/desktop/main/abcdef1/e2e", Lanes: []string{"desktop-pr"},
			}, {
				TestID: "019a1234-5678-7abc-8def-0123456789ac", FullTitle: "Second", Repository: "mattermost/desktop",
				FlakeRate: 10, State: kpi.FlakyStateFixed, LastRunURL: "https://evil.example/x",
			}},
			NextCursor: &next, PrevCursor: &prev, HasNext: true, TotalCount: 12,
		},
	}
}

func renderFlaky(t *testing.T, resp kpi.FlakyIndexResponse, rawQuery string) string {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPI("kpi-flaky-content", BuildKPIFlakyPage(SiteInfo{}, resp, q, nil, now))
	if err != nil {
		t.Fatalf("RenderKPIFlaky: %v", err)
	}
	return string(out)
}

func TestRenderKPIFlaky_Seeded(t *testing.T) {
	out := renderFlaky(t, flakySeededResponse(), "repo=mattermost/desktop")
	for _, want := range []string{
		`Flaky test rate`, `2.4%`, `up from 1.9% prior`, `Worsening`,
		`First flaky in the last 14 days`,
		`role="img" aria-label="Weekly flaky test rate chart for Desktop, last 14 days"`,
		`<caption class="kpi-sr-only">Flaky tests matching current filters</caption>`,
		`<th scope="col">Test</th>`,
		`href="/kpi/tests/019a1234-5678-7abc-8def-0123456789ab?repo=mattermost%2Fdesktop&amp;window=14d"`,
		`Links &gt; opens &lt;b&gt;external&lt;/b&gt; URL`,
		`e2e/links.spec.ts · playwright · linux · MM-T4055`,
		`3 of 4`, `>27<`, `75%`, `desktop-pr`,
		`https://github.com/mattermost/desktop/commit/abcdef1234567`,
		`href="/reports/mattermost/desktop/main/abcdef1/e2e"`,
		`All tracked (12, incl. 2 fixed)`, `Still flaky (7)`,
		`Desktop: 10`, `Mobile: 15`, `Showing 2 of 12 flaky tests`,
		`<option value="impact_desc" selected>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "evil.example") {
		t.Error("unsafe run URL rendered")
	}
	if strings.Contains(out, "<b>external</b>") {
		t.Error("title not escaped")
	}
	if !regexp.MustCompile(`<a class="kpi-pill is-active" href="[^"]*" aria-current="true">All tracked`).MatchString(out) {
		t.Error("active state tab missing aria-current")
	}
}

func TestRenderKPIIndex_QueryEchoEscaped(t *testing.T) {
	const q = `"><script>alert(1)</script>`
	const escaped = `value="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`
	raw := "q=" + url.QueryEscape(q)
	failures := func() kpi.FailuresIndexResponse {
		r := failuresSeeded()
		r.SearchQuery, r.TokenFilter, r.ErrorTypeFilter = q, "", ""
		return r
	}
	for _, tc := range []struct {
		name, want string
		render     func() string
	}{
		{"flaky", escaped, func() string { r := flakySeededResponse(); r.SearchQuery = q; return renderFlaky(t, r, raw) }},
		{"failures", escaped, func() string { return renderFailures(t, failures(), raw) }},
		{"failures empty", "No failure patterns matched", func() string {
			r := failures()
			r.Page = kpi.CursorPage[kpi.RecurringFailureRow]{}
			return renderFailures(t, r, raw)
		}},
	} {
		out := tc.render()
		if strings.Contains(out, "<script>alert(1)") {
			t.Errorf("%s: search query echoed unescaped", tc.name)
		}
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s: missing %q", tc.name, tc.want)
		}
	}
}

func TestRenderKPIIndex_PagerCarriesFilters(t *testing.T) {
	flaky := flakySeededResponse()
	flaky.StateFilter = kpi.FlakyStateNew
	flaky.SearchQuery = "login"
	flaky.Filters.Sort = kpi.SortNameAsc
	flaky.Filters.Window = kpi.Window7d
	flaky.Filters.Page = 2
	failures := failuresSeeded()
	failures.StateFilter = kpi.FailuresTabRising
	failures.Filters.Sort = kpi.SortNameAsc
	failures.Filters.Window = kpi.Window7d
	failures.Filters.Limit = 50
	failures.Filters.Page = 2
	failuresOut := renderFailures(t, failures, "repo=mattermost/desktop&state=bogus&sort=bogus&window=9y&limit=50&cursor=old&token=login&error_type=UI+Timeout&q=links")
	for _, tc := range []struct {
		path, out string
		want      map[string]string
	}{
		{"/kpi/flaky", renderFlaky(t, flaky, "repo=mattermost/desktop&state=bogus&q=stale&sort=bogus&window=9y&cursor=old"),
			map[string]string{"cursor": "", "state": "new", "q": "login", "sort": "name_asc", "window": "7d", "repo": "mattermost/desktop"}},
		{"/kpi/failures", failuresOut, map[string]string{
			"cursor": "", "state": "rising", "token": "login", "error_type": "UI Timeout", "q": "links",
			"sort": "name_asc", "window": "7d", "limit": "50", "repo": "mattermost/desktop",
		}},
	} {
		for _, rel := range []struct{ rel, page string }{{"next", "3"}, {"prev", "1"}} {
			m := regexp.MustCompile(`rel="` + rel.rel + `" href="([^"]+)"`).FindStringSubmatch(tc.out)
			if m == nil {
				t.Fatalf("%s %s link missing", tc.path, rel.rel)
			}
			u, err := url.Parse(html.UnescapeString(m[1]))
			if err != nil {
				t.Fatal(err)
			}
			if got := u.Query().Get("page"); got != rel.page {
				t.Errorf("%s %s link page = %q, want %q (%s)", tc.path, rel.rel, got, rel.page, u)
			}
			for k, v := range tc.want {
				if got := u.Query().Get(k); got != v {
					t.Errorf("%s %s link %s = %q, want %q (%s)", tc.path, rel.rel, k, got, v, u)
				}
			}
			if u.Path != tc.path {
				t.Errorf("%s %s link path = %q", tc.path, rel.rel, u.Path)
			}
		}
	}
	if !strings.Contains(failuresOut, `name="state" value="rising"`) || !strings.Contains(failuresOut, `name="error_type" value="UI Timeout"`) {
		t.Error("sort/search/limit forms must carry the active filters as hidden inputs")
	}
}

func TestRenderKPIFlaky_EmptyStates(t *testing.T) {
	tests := []struct {
		name   string
		search string
		want   string
		absent string
	}{
		{"empty", "", "No flaky tests recorded in this window.", "Clear search"},
		{"empty with q", "login <x>", `No flaky tests matched "login &lt;x&gt;".`, "recorded in this window"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := flakySeededResponse()
			resp.Page = kpi.CursorPage[kpi.FlakyTestRow]{}
			resp.SearchQuery = tc.search
			resp.WeeklySeries = nil
			resp.Summary.TotalTested = 0
			out := renderFlaky(t, resp, "q="+url.QueryEscape(tc.search))
			if !strings.Contains(out, tc.want) {
				t.Errorf("missing %q", tc.want)
			}
			if strings.Contains(out, tc.absent) {
				t.Errorf("unexpected %q", tc.absent)
			}
			for _, want := range []string{"No data for this period.", "No tests ran in the last 14 days"} {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(out, "Flaky tests matching current filters") {
				t.Error("table rendered for empty page")
			}
		})
	}
}

func TestBuildKPIFlakyPage_WindowLinks(t *testing.T) {
	resp := flakySeededResponse()
	page := BuildKPIFlakyPage(SiteInfo{}, resp, url.Values{}, nil, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	var active string
	hrefs := map[string]string{}
	for _, w := range page.Chrome.Windows {
		hrefs[w.Label] = w.Href
		if w.Active {
			active = w.Label
		}
	}
	if active != kpi.Window14d {
		t.Fatalf("active window = %q, want 14d", active)
	}
	if !strings.Contains(hrefs[kpi.Window30d], "window=30d") {
		t.Fatalf("30d link %q must set window explicitly because the page default is 14d", hrefs[kpi.Window30d])
	}
}
