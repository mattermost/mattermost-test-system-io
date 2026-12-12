package htmlpage

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func mdSeededResponse(metric, slug string) kpi.MetricDetailResponse {
	target := kpi.DefaultTargets()[metric]
	v := 91.0
	if metric == kpi.MetricPRRunTimeP50Ms {
		v = 840000
	}
	grade := kpi.GradeResult{Status: kpi.GradeAtRisk, Label: "At risk", Value: &v, GapText: "2 tests below limit"}
	week := func(start string, x float64) kpi.WeeklyTrendPoint {
		return kpi.WeeklyTrendPoint{WeekStart: start, HasActivity: true, MainPassRate: fp(x), FirstTryTestRate: fp(x), E2EP50Ms: fp(600000 + x*1000)}
	}
	trend := []kpi.WeeklyTrendPoint{week("2026-11-02", 90), week("2026-11-09", 92), week("2026-11-16", 94)}
	dur := int64(930000)
	pr := 42
	laneVal := 80.0
	lanes := []kpi.MetricLaneRow{
		{Repository: "mattermost/mattermost", DisplayName: "Web & Server", Lane: "e2e-chrome", Stage: "main", RunsCount: 20, PassedCount: 16, TotalCount: 900, Value: &laneVal, DisplayValue: "80.0%", Grade: kpi.GradeResult{Status: kpi.GradeOffTrack, Label: "Off track"}},
		{Repository: "mattermost/mattermost-mobile", DisplayName: "Mobile", Lane: "ios", Stage: "main", RunsCount: 3, PassedCount: 3, Value: &laneVal, DisplayValue: "100%", Grade: kpi.GradeResult{Status: kpi.GradeOnTrack}, IsLowSample: true, IsPerfect: true},
		{Repository: "mattermost/mattermost", DisplayName: "Web & Server", Lane: "e2e-firefox", Stage: "main", RunsCount: 12, PassedCount: 12, Value: &laneVal, DisplayValue: "100%", Grade: kpi.GradeResult{Status: kpi.GradeOnTrack, Label: "On track"}, IsPerfect: true},
	}
	var unorch []string
	if slug == kpiSlugRunTime {
		lanes = lanes[:1]
		lanes[0].Stage = "pr"
		unorch = []string{"mattermost/mattermost-mobile"}
	}
	shares := []kpi.MetricRepoShareRow{
		{Repository: "mattermost/mattermost", DisplayName: "Web & Server", Count: 4, Total: 20, SharePercent: 80},
		{Repository: "mattermost/mattermost-mobile", DisplayName: "Mobile", Count: 0, Total: 5, SharePercent: 0},
	}
	return kpi.MetricDetailResponse{
		ComputedAt:    time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
		Metric:        metric,
		Slug:          slug,
		Filters:       kpi.FilterParams{Window: kpi.Window30d},
		FilterOptions: kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/mattermost-mobile"}},
		SampleSize:    1234,
		Hero: kpi.PanelResult[kpi.MetricDetailHero]{Data: &kpi.MetricDetailHero{
			Metric: metric, Slug: slug, Title: "Hero <b>title</b>", Definition: "Share measured on attempt-1 of each test.",
			Value: &v, DisplayValue: "91.0%", ComparisonText: "vs prior 30 days", DirectionLabel: "Improving",
			Target: target, Grade: grade, SampleSize: 1234, SampleLabel: "91.0% (1200 of 1300 tests)",
		}},
		WeeklyTrend:        kpi.PanelResult[kpi.OverviewWeeklyTrendsPanel]{Data: &kpi.OverviewWeeklyTrendsPanel{Overall: trend}},
		FailureShareByRepo: kpi.PanelResult[[]kpi.MetricRepoShareRow]{Data: &shares},
		Lanes:              kpi.PanelResult[kpi.MetricLanesPanel]{Data: &kpi.MetricLanesPanel{Items: lanes, UnorchestratedRepos: unorch}},
		TopReasons: kpi.PanelResult[[]kpi.MetricReasonRow]{Data: &[]kpi.MetricReasonRow{
			{SignatureID: "sig/../1", Category: "Timeout", ShortSummary: "<script>alert(1)</script> timed out", OccurrenceCount: 1500, GroupCount: 1},
		}},
		FailedRuns: kpi.PanelResult[[]kpi.MetricFailedRunRow]{Data: &[]kpi.MetricFailedRunRow{
			{ReportGroupID: "g1", Lane: "e2e-chrome", ShortSHA: "abc1234", GHPRNumber: &pr, CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), RunURL: "/reports/mattermost/main/abc/e2e-chrome", TestsFailed: 3, TestsTotal: 900, DurationMs: &dur},
			{ReportGroupID: "g2", Lane: "e2e-nodur", ShortSHA: "def5678", CreatedAt: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), RunURL: "https://evil.example/x", TestsFailed: 1, TestsTotal: 10},
		}},
	}
}

func renderMetric(t *testing.T, resp kpi.MetricDetailResponse, slug, rawQuery string) string {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPIMetric(BuildKPIMetricPage(SiteInfo{}, resp, slug, q, nil, now))
	if err != nil {
		t.Fatalf("RenderKPIMetric: %v", err)
	}
	return string(out)
}

func TestRenderKPIMetric_Slugs(t *testing.T) {
	tests := []struct {
		name, slug, metric string
		want               []string
		absent             []string
	}{
		{
			name: "main-pass", slug: "main-pass", metric: kpi.MetricMainPassRate,
			want: []string{
				"Hero &lt;b&gt;title&lt;/b&gt;", "How this is measured", "Of all end-to-end test runs on the main branch (first attempt)", "Tests that passed after an automatic retry still count as passing", "&larr; Back to overview", "1,200 of 1,300 tests", "Target 95% or more",
				"Where the 4 failed runs come from", "4 of 4 failures", "80% pass (16 of 20)",
				"Main lanes, worst first", "Pass rate", "Runs green", "16 of 20", "Show 2 lanes at 100%", "Too few runs",
				"Top reasons main runs failed", "/kpi/failures/sig%2F..%2F1", "1,500 hits",
				"Failed main runs", "3 of 900 tests failed", "PR #42", "Open report", "/reports?event=main&amp;status=failed&amp;window=30d", "All failed main runs in Reports",
				"Show data table", "e2e-chrome", "repository=mattermost%2Fmattermost&amp;window=30d",
			},
			absent: []string{"Orchestrated PR run share", "evil.example", "<script>alert(1)</script>"},
		},
		{
			name: kpiSlugFirstTry, slug: kpiSlugFirstTry, metric: kpi.MetricFirstTryTestRate,
			want: []string{
				"1,200 of 1,300 test results", "Where the 4 retried or failed tests come from", "80% first-try (16 of 20)",
				"Main lanes by first-try rate, worst first", "First-try rate", "First-try tests", "16 of 900",
				"Top reasons main runs failed", "All patterns",
			},
			absent: []string{"Orchestrated PR run share"},
		},
		{
			name: kpiSlugRunTime, slug: kpiSlugRunTime, metric: kpi.MetricPRRunTimeP50Ms,
			want: []string{
				"PR lanes, slowest first", "Median time", "20 runs", "mattermost/mattermost-mobile isn&#39;t orchestrated yet.",
				"Slowest orchestrated PR runs", "15m 30s", "event=pr", "All PR runs in Reports",
			},
			absent: []string{"Repository Breakdown", "Top reasons", "Where the", "e2e-nodur", "status=failed"},
		},
	}
	svgRe := regexp.MustCompile(`<svg class="kpi-chart-svg"[^>]*>`)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			html := renderMetric(t, mdSeededResponse(tc.metric, tc.slug), tc.slug, "window=30d")
			for _, w := range tc.want {
				if !strings.Contains(html, w) {
					t.Errorf("page missing %q", w)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(html, a) {
					t.Errorf("page should not contain %q", a)
				}
			}
			charts := svgRe.FindAllString(html, -1)
			if len(charts) != 1 || !strings.Contains(charts[0], "role=\"img\"") || !regexp.MustCompile(`aria-label="[^"]+"`).MatchString(charts[0]) {
				t.Fatalf("want one role=img chart svg with aria-label, got %v", charts)
			}
			if strings.Contains(html, "aria-label=\"\"") || strings.Contains(html, `role="alert"`) {
				t.Fatal("empty aria-label or unexpected panel error")
			}
			if got := strings.Count(html, "<caption"); got < 2 {
				t.Fatalf("captions = %d, want >= 2", got)
			}
			if !strings.Contains(html, `aria-current="page"`) {
				t.Fatal("overview nav link needs aria-current")
			}
		})
	}
}

func TestRenderKPIMetric_ShareBarsAccessible(t *testing.T) {
	html := renderMetric(t, mdSeededResponse(kpi.MetricMainPassRate, "main-pass"), "main-pass", "")
	if got := strings.Count(html, `role="img" aria-label="Web &amp; Server: 4 of 4 failures`); got != 1 {
		t.Fatalf("share bar aria-labels = %d, want 1", got)
	}
	if !strings.Contains(html, "kpi-fill-bad") || !strings.Contains(html, "kpi-fill-good") {
		t.Fatal("share bars should use bad and good fills")
	}
}

func TestRenderKPIMetric_PanelErrorsAndEmpty(t *testing.T) {
	resp := mdSeededResponse(kpi.MetricMainPassRate, "main-pass")
	pe := &kpi.PanelError{Message: "boom", TimedOut: true}
	resp.Hero = kpi.PanelResult[kpi.MetricDetailHero]{Error: pe}
	resp.WeeklyTrend = kpi.PanelResult[kpi.OverviewWeeklyTrendsPanel]{Error: pe}
	resp.FailureShareByRepo = kpi.PanelResult[[]kpi.MetricRepoShareRow]{Error: pe}
	resp.Lanes = kpi.PanelResult[kpi.MetricLanesPanel]{Error: pe}
	resp.TopReasons = kpi.PanelResult[[]kpi.MetricReasonRow]{Error: pe}
	resp.FailedRuns = kpi.PanelResult[[]kpi.MetricFailedRunRow]{Error: pe}
	html := renderMetric(t, resp, "main-pass", "repo=mattermost%2Fmattermost")
	if got := strings.Count(html, `role="alert"`); got != 6 {
		t.Fatalf("panel errors = %d, want 6", got)
	}
	if !strings.Contains(html, "Section query timed out") || !strings.Contains(html, "Retry") {
		t.Fatal("error box should offer retry and timeout wording")
	}

	empty := kpi.MetricDetailResponse{Filters: kpi.FilterParams{Window: kpi.Window30d}}
	html = renderMetric(t, empty, kpiSlugRunTime, "")
	for _, w := range []string{"PR run time (median)", "No data for this period.", "No lane data recorded in this window.", "No orchestrated PR runs with recorded duration"} {
		if !strings.Contains(html, w) {
			t.Errorf("empty page missing %q", w)
		}
	}
}

func TestRenderKPIMetric_Scope(t *testing.T) {
	resp := mdSeededResponse(kpi.MetricPRRunTimeP50Ms, kpiSlugRunTime)
	resp.Filters.Repo = "mattermost/mattermost-mobile"
	resp.Filters.Platform = "ios"
	resp.Hero.Data.Grade = kpi.GradeResult{Status: kpi.GradeNotApplicable}
	html := renderMetric(t, resp, kpiSlugRunTime, "repo=mattermost%2Fmattermost-mobile&platform=ios")
	for _, w := range []string{"Scoped to Mobile · iOS", "Clear scope", "Run time is not tracked for this repository yet."} {
		if !strings.Contains(strings.ReplaceAll(html, "&middot;", "·"), w) {
			t.Errorf("scoped page missing %q", w)
		}
	}
}

func TestServeKPIMetric_UnknownSlug404(t *testing.T) {
	h := &Handler{}
	for _, slug := range []string{"bogus", "false-red", ""} {
		rec := httptest.NewRecorder()
		h.ServeKPIMetric(slug)(rec, httptest.NewRequest(http.MethodGet, "/kpi/"+slug, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("slug %q: status = %d, want 404", slug, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeKPIMetric("main-pass")(rec, httptest.NewRequest(http.MethodGet, "/kpi/main-pass", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: status = %d, want 503", rec.Code)
	}
}

func TestBuildKPIMetricPage_SubtitleBySampleSize(t *testing.T) {
	tests := []struct {
		name      string
		slug      string
		metric    string
		sample    int
		targetMin int
		want      string
	}{
		{"zero", "main-pass", kpi.MetricMainPassRate, 0, 0, "No data for these filters in this period yet."},
		{"three", "main-pass", kpi.MetricMainPassRate, 3, 0, "Too few runs to grade yet (3 so far; needs at least 5)."},
		{"min", "main-pass", kpi.MetricMainPassRate, kpi.DefaultMinSampleSize, 0, "Based on 1,234 runs in the"},
		{"target min above default", "main-pass", kpi.MetricMainPassRate, 6, 8, "Too few runs to grade yet (6 so far; needs at least 8)."},
		{"first-try says tests", "first-try", kpi.MetricFirstTryTestRate, 3, 0, "Too few test results to grade yet (3 so far; needs at least 5)."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := mdSeededResponse(tc.metric, tc.slug)
			h := *resp.Hero.Data
			h.SampleSize = tc.sample
			if tc.targetMin > 0 {
				h.Target.MinSampleSize = tc.targetMin
			}
			if tc.sample < max(kpi.DefaultMinSampleSize, h.Target.MinSampleSize) {
				h.Grade = kpi.GradeResult{Status: kpi.GradeNotApplicable, Label: "Too few runs"}
			}
			resp.Hero.Data = &h
			page := BuildKPIMetricPage(SiteInfo{}, resp, tc.slug, url.Values{}, nil, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
			if !strings.Contains(page.Subtitle, tc.want) {
				t.Fatalf("subtitle = %q, want it to contain %q", page.Subtitle, tc.want)
			}
		})
	}
}
