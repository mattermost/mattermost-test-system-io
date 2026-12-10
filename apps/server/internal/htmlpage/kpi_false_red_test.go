package htmlpage

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const frPlatform = "ios"

func frSeededResponse(now time.Time) kpi.FalseRedResponse {
	next := "next-cursor"
	prev := "prev-cursor"
	platform := frPlatform
	grade := kpi.GradeResult{Status: kpi.GradeOffTrack, Label: "Off track", GapText: "4.0 pp above limit", Value: fp(9), Target: 5}
	return kpi.FalseRedResponse{
		ComputedAt:        now.Add(-5 * time.Minute),
		Filters:           kpi.FilterParams{Window: kpi.Window30d, Limit: 25, Repo: "mattermost/mattermost"},
		FilterOptions:     kpi.FilterOptions{Repos: []string{"mattermost/mattermost"}, Platforms: []string{frPlatform}},
		SettledAfterHours: 24,
		IsLowerBound:      true,
		SampleSize:        30,
		Hero: kpi.FalseRedHero{
			Grade: grade, FalseRedRate: fp(9), ComparisonText: "vs 4.0% prior", DirectionLabel: "Worsening",
			SettledRedLanes: 22, SettledFalseRedLanes: 2, StillRedLanes: 3,
			Definition: "Share of settled (>24h) red PR E2E lanes that went green on rerun of the same commit (lower bound).",
		},
		ByRepo: []kpi.FalseRedRepoRow{{
			Repository: "mattermost/mattermost", DisplayName: "Server", FalseRedRate: fp(9), Grade: grade,
			SettledRedLanes: 22, SettledFalseRedLanes: 2, UnsettledRedLanes: 4,
			ReportsHref: "/reports?event=pr&status=failed&repository=mattermost%2Fmattermost",
		}},
		Attribution: []kpi.FalseRedAttributionCard{
			{Cause: kpi.CauseFlakyRerun, Label: "Flaky rerun", Count: 2, Share: 10, ReportsHref: "/reports?event=pr&status=failed&cause=flaky_rerun"},
			{Cause: kpi.CauseSharedOrMain, Count: 10, Share: 50, ReportsHref: "https://evil.example/x"},
		},
		ReasonMix:   kpi.PRFalseRedReasonMix{WentGreenOnRerun: 2, FailingElsewhere: 10, Other: 8, Total: 20},
		CauseFilter: kpi.CauseFlakyRerun,
		FalseReds: kpi.CursorPage[kpi.RedPRLaneRow]{
			Items: []kpi.RedPRLaneRow{
				{
					ReportGroupID: "rg-1", Repository: "mattermost/mattermost", Lane: "e2e-pw", GHPRNumber: 701, CommitSHA: "1234567890ab",
					Platform: &platform, GHRunAttempt: "2", CreatedAt: now.Add(-2 * time.Hour), Settled: false, Cause: kpi.CauseFlakyRerun,
					RunURL:     "/reports/mattermost/pr-701/1234567/e2e-pw",
					FlakyTests: []kpi.FalseRedTestRef{{TestID: "t-1", FullTitle: "<script>alert(1)</script> login"}},
				},
				{ReportGroupID: "rg-2", Repository: "mattermost/mattermost", Lane: "e2e-pw", Branch: "feature/x", CommitSHA: "abcdef012345", CreatedAt: now.Add(-48 * time.Hour), Settled: true, Reason: kpi.ReasonOther, RunURL: "https://phish.example/evil"},
			},
			NextCursor: &next, PrevCursor: &prev, HasNext: true, TotalCount: 60,
		},
		TestsBehindFalseReds: []kpi.FalseRedTestSummary{{TestID: "t 1", FullTitle: "login flow", File: "login.spec.ts", Repository: "mattermost/mattermost", FalseReds: 1, RunsCount: 3}},
		UnsettledRedLanes:    4,
	}
}

func TestRenderKPIFalseRed(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	q := url.Values{"repo": {"mattermost/mattermost"}, "cause": {"flaky_rerun"}, "limit": {"25"}}

	tests := []struct {
		name    string
		resp    kpi.FalseRedResponse
		fromPRs bool
		want    []string
		forbid  []string
	}{
		{
			name: "populated",
			resp: frSeededResponse(now),
			want: []string{
				`PR false-red rate`,
				`PR false-red rate: 9%`,
				`2 false reds across 22 settled red PR runs`,
				`Target 5% or less`,
				`counted per lane, meaning one end-to-end test suite`,
				`3 still red · Minimum estimate`,
				`<caption class="kpi-sr-only">PR false-red rate by repository</caption>`,
				`<caption class="kpi-sr-only">Red PR runs and false reds this period</caption>`,
				`<caption class="kpi-sr-only">Red PR run failure attribution breakdown</caption>`,
				`scope="row"`,
				`unsettled</div>`,
				`Red runs in Reports`,
				`role="img" aria-label="Of 20 red PR runs: 2 flaky rerun, 10 shared or main issue, 8 pr-specific"`,
				`<title>Flaky rerun: 2 of 20 · 10%</title>`,
				`/reports?event=pr&amp;status=failed&amp;cause=shared_or_main`,
				`Counts as false red`,
				`Reason and failed tests`,
				`&larr; Back to overview`,
				`attempt 2`,
				`aria-current="true">Filtering table`,
				`Pending (&lt;24h)`,
				`&lt;script&gt;alert(1)&lt;/script&gt; login`,
				`href="/kpi/tests/t-1?`,
				`href="/kpi/tests/t%201?`,
				`href="/reports/mattermost/pr-701/1234567/e2e-pw"`,
				`Scoped to`,
				`Cause: Flaky rerun`,
				`4 red PR runs are under 24h old`,
				`rel="next" href="/kpi/false-red?cause=flaky_rerun&amp;cursor=next-cursor`,
				`rel="prev" href="/kpi/false-red?cause=flaky_rerun&amp;cursor=prev-cursor`,
				`All flaky tests`,
				`href="/kpi/flaky?`,
				`data-kpi-filter="limit"`,
				`<option value="25" selected>`,
			},
			forbid: []string{`<script>alert(1)</script>`, `evil.example`, `phish.example`, `class="kpi-banner"`, `(lower bound)`, `settled (>24h)`, `(minimum estimate)`},
		},
		{
			name:    "banner when arriving from prs",
			resp:    frSeededResponse(now),
			fromPRs: true,
			want:    []string{`class="kpi-banner" role="status"`, `Looking for PR E2E?`, `href="/kpi/triage?`, `href="/reports?event=pr&amp;status=failed"`, `<button type="button" class="kpi-btn" data-kpi-dismiss>`},
		},
		{
			name: "empty",
			resp: kpi.FalseRedResponse{Filters: kpi.FilterParams{Window: kpi.Window30d}},
			want: []string{
				`No repository breakdown recorded in this window.`,
				`No red PR runs recorded in this window.`,
				`No matching red PR runs in this window.`,
				`No flaky tests linked to false reds in this window.`,
			},
			forbid: []string{`class="kpi-banner"`, `<svg class="kpi-mix-svg"`, `class="pagination-actions"`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := BuildKPIFalseRedPage(SiteInfo{}, tc.resp, q, nil, tc.fromPRs, now)
			out, err := RenderKPIFalseRed(page)
			if err != nil {
				t.Fatalf("RenderKPIFalseRed: %v", err)
			}
			s := string(out)
			for _, w := range tc.want {
				if !strings.Contains(s, w) {
					t.Errorf("missing %q", w)
				}
			}
			for _, f := range tc.forbid {
				if strings.Contains(s, f) {
					t.Errorf("must not contain %q", f)
				}
			}
		})
	}
}

func TestBuildKPIFalseRedPageLinksAndMix(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	resp := frSeededResponse(now)
	q := url.Values{"repo": {"mattermost/mattermost"}, "cause": {"flaky_rerun"}, "limit": {"50"}, "from": {"prs"}, "cursor": {"old"}}
	resp.Filters.Limit = 50
	page := BuildKPIFalseRedPage(SiteInfo{}, resp, q, nil, true, now)

	t.Run("filters survive pagination and drop from", func(t *testing.T) {
		for _, href := range []string{page.Pager.NextHref, page.Pager.PrevHref} {
			if strings.Contains(href, "from=") || !strings.Contains(href, "limit=50") || !strings.Contains(href, "cause=flaky_rerun") || !strings.Contains(href, "repo=mattermost%2Fmattermost") {
				t.Fatalf("pager href %q must keep filters and drop from", href)
			}
		}
		if got := len(page.Limits); got != 3 || !page.Limits[1].Selected {
			t.Fatalf("limits = %+v, want 25/50/100 with 50 selected", page.Limits)
		}
	})

	t.Run("cause chip toggles", func(t *testing.T) {
		var on, off int
		for _, s := range page.Mix.Segments {
			switch s.Filtered {
			case true:
				on++
				if strings.Contains(s.FilterHref, "cause=") {
					t.Fatalf("active cause link %q must clear cause", s.FilterHref)
				}
			case false:
				off++
				if !strings.Contains(s.FilterHref, "cause=") || strings.Contains(s.FilterHref, "cursor=") {
					t.Fatalf("inactive cause link %q must set cause and reset cursor", s.FilterHref)
				}
			}
		}
		if on != 1 || off != 2 {
			t.Fatalf("filtered segments on=%d off=%d, want 1 and 2", on, off)
		}
	})

	t.Run("mix geometry fits the bar", func(t *testing.T) {
		var end float64
		for _, s := range page.Mix.Segments {
			if s.X < end-0.15 || s.X+s.W > 100.15 {
				t.Fatalf("segment %q x=%v w=%v overlaps or overflows (prev end %v)", s.Label, s.X, s.W, end)
			}
			end = s.X + s.W
		}
		if page.Mix.Segments[1].ReportsHref == "https://evil.example/x" || !strings.HasPrefix(page.Mix.Segments[1].ReportsHref, "/reports") {
			t.Fatalf("unsafe attribution href not replaced: %q", page.Mix.Segments[1].ReportsHref)
		}
	})
}

func TestKPIFalseRedReasonLabel(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{kpi.ReasonWentGreenOnRerun, "Flaky rerun"},
		{kpi.CauseFlakyRerun, "Flaky rerun"},
		{kpi.ReasonFailingElsewhere, "Shared or main issue"},
		{kpi.CauseSharedOrMain, "Shared or main issue"},
		{kpi.ReasonOther, "PR-specific"},
		{kpi.CausePRSpecific, "PR-specific"},
		{"  Weird ", "Weird"},
		{"", "Other"},
	} {
		if got := kpiFalseRedReasonLabel(tc.in); got != tc.want {
			t.Errorf("kpiFalseRedReasonLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestKPIFromPRsBannerSignal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		target     string
		cookie     string
		wantShow   bool
		wantCookie bool
	}{
		{"neither", "/kpi/false-red", "", false, false},
		{"query", "/kpi/false-red?from=prs", "", true, false},
		{"other query value", "/kpi/false-red?from=x", "", false, false},
		{"cookie", "/kpi/false-red", "prs", true, true},
		{"other cookie value", "/kpi/false-red", "x", false, false},
		{"both", "/kpi/false-red?from=prs", "prs", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: kpiFromPRsCookie, Value: tc.cookie})
			}
			show, hasCookie := kpiFromPRsRequested(req, req.URL.Query())
			if show != tc.wantShow || hasCookie != tc.wantCookie {
				t.Fatalf("kpiFromPRsRequested = (%v, %v), want (%v, %v)", show, hasCookie, tc.wantShow, tc.wantCookie)
			}
		})
	}

	rec := httptest.NewRecorder()
	clearKPIFromPRsCookie(rec, httptest.NewRequest(http.MethodGet, "/kpi/false-red", nil))
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != kpiFromPRsCookie || cookies[0].MaxAge >= 0 || cookies[0].Path != "/" || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("clear cookie = %+v, want expired %s on / with SameSite=Lax", cookies, kpiFromPRsCookie)
	}
}
