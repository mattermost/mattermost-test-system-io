package htmlpage

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func ovGrade(status kpi.GradeStatus, label string, v float64) kpi.GradeResult {
	return kpi.GradeResult{Status: status, Label: label, Value: &v, GapText: "2 tests below limit"}
}

func ovSeededResponse() kpi.OverviewResponse {
	defaults := kpi.DefaultTargets()
	spark := []*float64{fp(90), fp(92), nil, fp(95), fp(96)}
	var cards []kpi.OverviewKpiCard
	for i, m := range kpiMetricMetas {
		v := 90.0 + float64(i)
		cards = append(cards, kpi.OverviewKpiCard{
			Metric:         m.Key,
			Slug:           m.Slug,
			Title:          m.Title,
			Value:          &v,
			DisplayValue:   "90.0%",
			ComparisonText: "vs prior 30 days",
			DirectionLabel: "Improving",
			Target:         defaults[m.Key],
			Grade:          ovGrade(kpi.GradeOnTrack, "On track", v),
			SampleSize:     12000,
			SampleLabel:    "90.0% (12000 of 13000 runs)",
			Sparkline:      spark,
			Href:           "/kpi/" + m.Slug + "?window=30d",
		})
	}
	week := func(start string, v float64) kpi.WeeklyTrendPoint {
		return kpi.WeeklyTrendPoint{WeekStart: start, HasActivity: true, MainPassRate: fp(v), FirstTryTestRate: fp(v), PRFalseRedRate: fp(v / 10), FlakyTestRate: fp(v / 50), E2EP50Ms: fp(600000 + v*1000)}
	}
	repoSeries := func(repo, name string, base float64) kpi.RepoWeeklyTrendSeries {
		return kpi.RepoWeeklyTrendSeries{Repository: repo, DisplayName: name, Series: []kpi.WeeklyTrendPoint{week("2026-11-02", base), week("2026-11-09", base+1), week("2026-11-16", base+2)}}
	}
	momCell := func(metric string, v float64, n int) kpi.OverviewMoMCell {
		return kpi.OverviewMoMCell{Metric: metric, Value: &v, DisplayValue: "91.0%", SampleSize: n, Grade: ovGrade(kpi.GradeOnTrack, "On track", v)}
	}
	var cellsA, cellsB []kpi.OverviewMoMCell
	for _, m := range kpiMetricMetas {
		cellsA = append(cellsA, momCell(m.Key, 88, 40))
		cellsB = append(cellsB, momCell(m.Key, 93, 45))
	}
	platforms := []kpi.RepoPlatformRow{
		{Platform: "ios", RunsCount: 1500, MainPassRate: ovGrade(kpi.GradeOnTrack, "On track", 97), FirstTryTestRate: ovGrade(kpi.GradeAtRisk, "At risk", 96), PRFalseRedRate: ovGrade(kpi.GradeOnTrack, "On track", 2), FlakyTestRate: ovGrade(kpi.GradeOnTrack, "On track", 1)},
		{Platform: "android", RunsCount: 900, MainPassRate: ovGrade(kpi.GradeOffTrack, "Off track", 70), FirstTryTestRate: ovGrade(kpi.GradeOffTrack, "Off track", 80), PRFalseRedRate: ovGrade(kpi.GradeOffTrack, "Off track", 20), FlakyTestRate: ovGrade(kpi.GradeOffTrack, "Off track", 9)},
	}
	score := func(repo, name string, orch bool) kpi.OverviewScorecardRow {
		return kpi.OverviewScorecardRow{
			Repository: repo, DisplayName: name, IsOrchestrated: orch, RunsCount: 1200,
			MainPassRate: ovGrade(kpi.GradeOnTrack, "On track", 96), FirstTryTestRate: ovGrade(kpi.GradeOnTrack, "On track", 99.5),
			PRFalseRedRate: ovGrade(kpi.GradeAtRisk, "At risk", 6), FlakyTestRate: ovGrade(kpi.GradeOnTrack, "On track", 1),
			PRRunTimeP50Ms: kpi.GradeResult{Status: kpi.GradeNotApplicable, Label: "No data"},
		}
	}
	return kpi.OverviewResponse{
		ComputedAt:        time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
		Filters:           kpi.FilterParams{Window: kpi.Window30d, Repo: "mattermost/mattermost-mobile"},
		HighlightedMetric: kpi.MetricMainPassRate,
		SampleSize:        13000,
		FilterOptions:     kpi.FilterOptions{Repos: []string{"mattermost/mattermost", "mattermost/mattermost-mobile"}, Platforms: []string{"ios", "android"}},
		Cards: kpi.PanelResult[kpi.OverviewCardsPanel]{Data: &kpi.OverviewCardsPanel{
			Cards:        cards,
			HealthRollup: kpi.OverviewHealthRollup{OnTrack: 4, AtRisk: 1, PeriodLabel: "Last 30 days"},
		}},
		WeeklyTrends: kpi.PanelResult[kpi.OverviewWeeklyTrendsPanel]{Data: &kpi.OverviewWeeklyTrendsPanel{
			Overall: repoSeries("", "", 90).Series,
			ByRepo:  []kpi.RepoWeeklyTrendSeries{repoSeries("mattermost/mattermost", "Web & Server", 90), repoSeries("mattermost/mattermost-mobile", "Mobile", 80)},
		}},
		MoMTable: kpi.PanelResult[kpi.OverviewMoMPanel]{Data: &kpi.OverviewMoMPanel{Months: []kpi.OverviewMoMRow{
			{MonthKey: "2026-10", MonthLabel: "Oct 2026", Metrics: cellsA},
			{MonthKey: "2026-11", MonthLabel: "Nov 2026", Metrics: cellsB},
			{MonthKey: "2026-12", MonthLabel: "Dec 2026", IsCurrent: true, IsPartial: true, Metrics: cellsB},
		}}},
		Scorecard: kpi.PanelResult[kpi.OverviewScorecardPanel]{Data: &kpi.OverviewScorecardPanel{Repos: []kpi.OverviewScorecardRow{
			score("mattermost/mattermost", "Web & Server", true), score("mattermost/mattermost-mobile", "Mobile", false),
		}}},
		TopFailures: kpi.PanelResult[kpi.OverviewTopFailuresPanel]{Data: &kpi.OverviewTopFailuresPanel{TotalCount: 2, Items: []kpi.OverviewTopFailureItem{
			{SignatureID: "sig/../1", Category: "Timeout", ShortSummary: "<script>alert(1)</script> timed out", State: "active", OccurrenceCount: 1234, AffectedRunPct: fp(4.25), TrendDirection: "rising"},
		}}},
		TopFlaky: kpi.PanelResult[kpi.OverviewTopFlakyPanel]{Data: &kpi.OverviewTopFlakyPanel{TotalCount: 1, Items: []kpi.OverviewTopFlakyItem{
			{TestID: "t1", FullTitle: "MM-T1 flaky login", Repository: "mattermost/mattermost", FlakyCommitCount: 3, TotalCommitCount: 4, FlakeRate: 75, ImpactScore: 12},
		}}},
		TriageSummary: kpi.PanelResult[kpi.OverviewTriagePanel]{Data: &kpi.OverviewTriagePanel{
			TotalVerdicts: 10, TriagedPRs: 6, UnblockedCount: 7, BlockedCount: 3, NeedsReviewCount: 1,
			Reasons: []kpi.TriageReasonCount{{Reason: "rules+ai", Count: 6}, {Reason: "R-12", Count: 4}},
		}},
		PlatformComparison: kpi.PanelResult[[]kpi.RepoPlatformRow]{Data: &platforms},
	}
}

func renderOverview(t *testing.T, resp kpi.OverviewResponse, rawQuery string) string {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPI("kpi-overview-content", BuildKPIOverviewPage(SiteInfo{}, resp, q, nil, now))
	if err != nil {
		t.Fatalf("RenderKPIOverview: %v", err)
	}
	return string(out)
}

func TestRenderKPIOverview_Seeded(t *testing.T) {
	html := renderOverview(t, ovSeededResponse(), "repo=mattermost%2Fmattermost-mobile&window=30d")

	if got := strings.Count(html, "<article class=\"kpi-card"); got != 5 {
		t.Fatalf("cards = %d, want 5", got)
	}
	if got := strings.Count(html, "kpi-sparkline\" viewBox"); got != 5 {
		t.Fatalf("card sparklines = %d, want 5", got)
	}
	svgRe := regexp.MustCompile(`<svg class="kpi-chart-svg"[^>]*>`)
	charts := svgRe.FindAllString(html, -1)
	if len(charts) != 1 {
		t.Fatalf("trend chart svgs = %d, want 1", len(charts))
	}
	if !strings.Contains(charts[0], "role=\"img\"") || !regexp.MustCompile(`aria-label="[^"]+"`).MatchString(charts[0]) {
		t.Fatalf("chart svg needs role=img and a non-empty aria-label: %s", charts[0])
	}
	if strings.Contains(html, "aria-label=\"\"") {
		t.Fatal("found an empty aria-label")
	}
	if !strings.Contains(html, "<title>Main pass rate weekly trend across repositories, last 30 days</title>") {
		t.Fatal("chart <title> missing")
	}

	momStart := strings.Index(html, "Month over month KPI comparison")
	scoreStart := strings.Index(html, "Repository KPI scorecard for")
	mom := html[momStart:scoreStart]
	if got := strings.Count(mom, "<tr>"); got != 1+len(kpiMetricMetas) {
		t.Fatalf("MoM rows = %d, want %d", got, 1+len(kpiMetricMetas))
	}
	for _, want := range []string{"Oct 2026", "Dec 2026 (partial)", "Oct 2026 → Nov 2026", "Improving", "45 runs", "15 min or less"} {
		if !strings.Contains(mom, want) {
			t.Errorf("MoM table missing %q", want)
		}
	}

	scoreEnd := strings.Index(html, "Platform comparison for")
	score := html[scoreStart:scoreEnd]
	if got := strings.Count(score, "Drill down &rarr;"); got != 2 {
		t.Fatalf("scorecard rows = %d, want 2", got)
	}
	for _, want := range []string{"Web &amp; Server", "Mobile", "Not orchestrated yet", "repo=mattermost%2Fmattermost-mobile"} {
		if !strings.Contains(score, want) {
			t.Errorf("scorecard missing %q", want)
		}
	}

	for _, want := range []string{
		"Platform comparison for Mobile",
		`aria-current="true"`, "platform=ios", "platform=android",
		"12,000 of 13,000 runs", "Target 95% or more",
		"4 on track", "1 at risk", "1,234", "4.3% of test runs",
		"6 PRs triaged", "Rules &#43; AI (6)", "Rule R-12 (4)", "3 of 4 commits", "/kpi/tests/t1", "/kpi/failures/sig%2F..%2F1",
		"Show data table", `<caption class="kpi-sr-only">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if !regexp.MustCompile(`href="/kpi/flaky\?[^"]*window=30d`).MatchString(html) {
		t.Error("overview flaky link must carry the window explicitly")
	}
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Fatal("failure summary was not escaped")
	}
	if strings.Contains(html, `role="alert"`) {
		t.Fatal("no panel errors expected")
	}
}

func TestRenderKPIOverview_Empty(t *testing.T) {
	html := renderOverview(t, kpi.OverviewResponse{Filters: kpi.FilterParams{Window: kpi.Window30d}}, "")
	for _, want := range []string{
		"No KPI data recorded in this window yet.",
		"No KPI summary data recorded in this window yet.",
		"No data for this period.",
		"No monthly history recorded yet.",
		"No repository runs recorded in this window.",
		"No failure patterns recorded in this window.",
		"No flaky tests detected in this window.",
		"No AI triage verdicts recorded in this window.",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("empty overview missing %q", want)
		}
	}
	if strings.Contains(html, "Platform comparison") && strings.Contains(html, "kpi-platform-title") {
		t.Fatal("platform comparison must be hidden without a repo")
	}
	if strings.Contains(html, `<article class="kpi-card`) {
		t.Fatal("no cards expected")
	}
}

func TestRenderKPIOverview_PanelErrors(t *testing.T) {
	resp := ovSeededResponse()
	perr := &kpi.PanelError{Code: "PANEL_TIMEOUT", Message: "panel query timed out", TimedOut: true}
	resp.Cards = kpi.PanelResult[kpi.OverviewCardsPanel]{Error: perr}
	resp.WeeklyTrends = kpi.PanelResult[kpi.OverviewWeeklyTrendsPanel]{Error: perr}
	resp.MoMTable = kpi.PanelResult[kpi.OverviewMoMPanel]{Error: perr}
	resp.Scorecard = kpi.PanelResult[kpi.OverviewScorecardPanel]{Error: perr}
	resp.TopFailures = kpi.PanelResult[kpi.OverviewTopFailuresPanel]{Error: perr}
	resp.TopFlaky = kpi.PanelResult[kpi.OverviewTopFlakyPanel]{Error: perr}
	resp.TriageSummary = kpi.PanelResult[kpi.OverviewTriagePanel]{Error: perr}
	resp.PlatformComparison = kpi.PanelResult[[]kpi.RepoPlatformRow]{Error: &kpi.PanelError{Message: "panel query failed"}}

	html := renderOverview(t, resp, "repo=mattermost%2Fmattermost-mobile&window=7d")
	if got := strings.Count(html, `role="alert"`); got != 8 {
		t.Fatalf("error boxes = %d, want 8", got)
	}
	retry := `href="/kpi?repo=mattermost%2Fmattermost-mobile&amp;window=7d">Retry</a>`
	if got := strings.Count(html, retry); got != 8 {
		t.Fatalf("retry links to the same URL = %d, want 8", got)
	}
	for _, want := range []string{"Weekly KPI Trends: Section query timed out", "Platform comparison: Section unavailable"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestRenderKPIOverview_MetricTabs(t *testing.T) {
	tests := []struct {
		name      string
		metric    string
		wantTitle string
		wantUnit  string
	}{
		{"default", kpi.MetricMainPassRate, "Main pass rate weekly trend", "%"},
		{"flaky", kpi.MetricFlakyTestRate, "Flaky test rate weekly trend", "%"},
		{"run time in minutes", kpi.MetricPRRunTimeP50Ms, "PR run time (median) weekly trend", " min"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := ovSeededResponse()
			resp.Filters.Repo = ""
			resp.HighlightedMetric = tc.metric
			html := renderOverview(t, resp, "metric="+tc.metric)
			if !strings.Contains(html, tc.wantTitle) {
				t.Fatalf("missing %q", tc.wantTitle)
			}
			if got := strings.Count(html, `kpi-pill is-active" href="/kpi?metric=`); got != 1 {
				t.Fatalf("active metric tabs = %d, want 1", got)
			}
			if got := strings.Count(html, `aria-label="Select weekly trend metric"`); got != 1 {
				t.Fatalf("metric tab nav = %d, want 1", got)
			}
			if !strings.Contains(html, "Web &amp; Server") || !strings.Contains(html, tc.wantUnit+"</title>") {
				t.Fatalf("multi-repo series or unit %q missing", tc.wantUnit)
			}
		})
	}
}

func TestKPIOverviewHelpers(t *testing.T) {
	t.Run("tile sample", func(t *testing.T) {
		for in, want := range map[string]string{
			"":                             "",
			"90.0% (12000 of 13000 runs)":  "12,000 of 13,000 runs",
			"#12345 of 3 runs":             "#12345 of 3 runs",
			"999 runs":                     "999 runs",
			"8 of 10000 tests":             "8 of 10,000 tests",
			"plain text":                   "plain text",
			"95.5% (1234567 test results)": "1,234,567 test results",
		} {
			if got := kpiTileSample(in); got != want {
				t.Errorf("kpiTileSample(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("target text", func(t *testing.T) {
		d := kpi.DefaultTargets()
		for key, want := range map[string]string{
			kpi.MetricMainPassRate:   "95% or more",
			kpi.MetricFlakyTestRate:  "1.5% or less",
			kpi.MetricPRRunTimeP50Ms: "15 min or less",
		} {
			if got := kpiTargetText(d[key]); got != want {
				t.Errorf("kpiTargetText(%s) = %q, want %q", key, got, want)
			}
		}
	})
	t.Run("merge href", func(t *testing.T) {
		persist := url.Values{"repo": {"a/b"}, "window": {"7d"}}
		for in, want := range map[string]string{
			"/kpi/main-pass":                "/kpi/main-pass?repo=a%2Fb&window=7d",
			"/kpi/main-pass?window=90d&x=1": "/kpi/main-pass?repo=a%2Fb&window=90d&x=1",
			"//evil.example/kpi":            "",
			"https://evil.example/kpi":      "",
			"/reports/x":                    "",
			"":                              "",
		} {
			if got := kpiMergeHref(in, persist); got != want {
				t.Errorf("kpiMergeHref(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("mom direction", func(t *testing.T) {
		cell := func(v float64, n int) *kpi.OverviewMoMCell { return &kpi.OverviewMoMCell{Value: &v, SampleSize: n} }
		tests := []struct {
			name       string
			metric     string
			cur, prior *kpi.OverviewMoMCell
			want       string
		}{
			{"no prior", kpi.MetricMainPassRate, cell(90, 10), nil, "No prior period"},
			{"few samples", kpi.MetricMainPassRate, cell(90, 2), cell(80, 10), "Not enough data"},
			{"steady", kpi.MetricMainPassRate, cell(90, 10), cell(90, 10), "Steady"},
			{"higher pass is better", kpi.MetricMainPassRate, cell(95, 10), cell(90, 10), "Improving"},
			{"lower flaky is better", kpi.MetricFlakyTestRate, cell(2, 10), cell(1, 10), "Worsening"},
			{"faster", kpi.MetricPRRunTimeP50Ms, cell(1, 10), cell(2, 10), "Faster"},
		}
		for _, tc := range tests {
			if got := kpiMoMDirection(tc.metric, tc.cur, tc.prior); got != tc.want {
				t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
			}
		}
	})
}
