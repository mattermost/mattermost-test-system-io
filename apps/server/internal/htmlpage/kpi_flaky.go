package htmlpage

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const kpiFlakyPath = "/kpi/flaky"

var kpiFlakySorts = []KPIFilterOption{
	{Value: kpi.SortImpactDesc, Label: "Impact (most CI time wasted)"},
	{Value: kpi.SortFlakeRateDesc, Label: "Flake rate"},
	{Value: kpi.SortLastFlakyDesc, Label: "Most recently flaky"},
	{Value: kpi.SortNameAsc, Label: "Test A–Z"},
	{Value: kpi.SortFlakyCommitsDesc, Label: "Flaky commits"},
	{Value: kpi.SortTotalRunsDesc, Label: "CI runs"},
}

var kpiFlakyFormParams = append(slices.Clone(kpiPersistentParams), "state", "q", "sort", "limit")

// KPIFlakyRate is the graded flaky-rate summary card.
type KPIFlakyRate struct {
	Grade          KPIGradePill
	Value          string
	Sample         string
	TargetText     string
	FillClass      string
	FillW          float64
	TargetX        float64
	Comparison     string
	Direction      string
	DirectionClass string
}

// KPIFlakyCount is one of the New, Fixed and Still flaky summary cards.
type KPIFlakyCount struct {
	Title string
	Value string
	Hint  string
}

// KPIFlakyRow is one tracked flaky test row.
type KPIFlakyRow struct {
	Title      string
	Href       string
	Meta       string
	Repo       string
	Lanes      []string
	RateW      float64
	RateText   string
	RateClass  string
	Commits    string
	Impact     string
	LastISO    string
	LastRel    string
	SHA        string
	CommitURL  string
	RunURL     string
	StateClass string
	StateLabel string
}

// KPIFlakyPage is the view model for GET /kpi/flaky.
type KPIFlakyPage struct {
	Site  SiteInfo
	Title string

	Chrome   KPIChrome
	Notices  []string
	Subtitle string

	Rate   KPIFlakyRate
	Counts []KPIFlakyCount

	Chart         LineChartData
	ChartTable    KPITrendTable
	HasChartTable bool

	TableSub    string
	Apps        []string
	Tabs        []KPINavLink
	Path        string
	SortOptions []KPIFilterOption
	SearchQuery string
	SearchHides []KPIHiddenParam
	SortHides   []KPIHiddenParam
	ClearQuery  string

	Rows       []KPIFlakyRow
	TotalText  string
	EmptyQuery bool
	Pager      KPICursorPager
}

func kpiFlakyAllowedSorts() []string {
	out := make([]string, len(kpiFlakySorts))
	for i, o := range kpiFlakySorts {
		out[i] = o.Value
	}
	return out
}

func kpiFlakyHidden(q url.Values, skip string) []KPIHiddenParam {
	var out []KPIHiddenParam
	for _, k := range kpiFlakyFormParams {
		if k == skip {
			continue
		}
		if v := q.Get(k); v != "" {
			out = append(out, KPIHiddenParam{Name: k, Value: v})
		}
	}
	return out
}

func kpiFlakyState(state string) (class, label string) {
	switch state {
	case kpi.FlakyStateNew:
		return kpiBadgeBad, "New"
	case kpi.FlakyStateFixed:
		return kpiBadgeGood, "Fixed"
	}
	return kpiBadgeWarn, "Still flaky"
}

func kpiFlakyRows(items []kpi.FlakyTestRow, persist url.Values, now time.Time) []KPIFlakyRow {
	rows := make([]KPIFlakyRow, 0, len(items))
	for _, t := range items {
		var meta []string
		for _, s := range []string{t.File, t.Framework, derefString(t.Platform), derefString(t.ZephyrKey)} {
			if s != "" {
				meta = append(meta, s)
			}
		}
		row := KPIFlakyRow{
			Title:     nonEmpty(t.FullTitle, t.TestKey),
			Meta:      strings.Join(meta, " · "),
			Repo:      friendlyRepoName(t.Repository),
			Lanes:     t.Lanes,
			RateW:     kpiClampPct(t.FlakeRate),
			RateText:  kpiNum1(t.FlakeRate) + "%",
			RateClass: kpiIf(t.FlakeRate >= 25, "kpi-fill-bad", "kpi-fill-warn"),
			Commits:   kpiInt(t.FlakyCommitCount) + " of " + kpiInt(t.TotalCommitCount),
			Impact:    kpiIf(t.ImpactScore > 0, kpiInt(t.ImpactScore), kpiDash),
			SHA:       shortSHA(t.LastCommitSHA),
			CommitURL: githubCommitURL(t.Repository, t.LastCommitSHA),
			RunURL:    safeRunHref(t.LastRunURL),
		}
		if t.TestID != "" {
			row.Href = kpiQueryWith("/kpi/tests/"+url.PathEscape(t.TestID), persist)
		}
		row.LastISO, row.LastRel = formatKPITimestamp(t.LastFlakyAt, now)
		row.StateClass, row.StateLabel = kpiFlakyState(t.State)
		rows = append(rows, row)
	}
	return rows
}

func kpiFlakyChart(series []kpi.WeeklyTrendPoint, scope, windowLbl string) (LineChartData, KPITrendTable) {
	pts := slices.Clone(series)
	slices.SortStableFunc(pts, func(a, b kpi.WeeklyTrendPoint) int { return strings.Compare(a.WeekStart, b.WeekStart) })
	labels := make([]string, len(pts))
	vals := make([]*float64, len(pts))
	tbl := KPITrendTable{Caption: "Weekly flaky test rate for " + scope, Headers: []string{"Week", scope}}
	for i, pt := range pts {
		labels[i] = kpiWeeklyLabel(pt)
		vals[i] = pt.FlakyTestRate
		cell := kpiDash
		if v, ok := kpiFinite(pt.FlakyTestRate); ok {
			cell = kpiNum1(v) + "%"
		}
		tbl.Rows = append(tbl.Rows, KPITrendRow{Label: labels[i], Cells: []string{cell}})
	}
	var target *float64
	if t := kpi.DefaultTargets()[kpi.MetricFlakyTestRate].Threshold; !math.IsNaN(t) && !math.IsInf(t, 0) {
		target = &t
	}
	chart := LineChart(labels, []ChartSeries{{Label: scope, Class: "kpi-series-1", Values: vals}}, target, "%")
	chart.Title = "Weekly flaky test rate chart for " + scope + ", " + windowLbl
	return chart, tbl
}

func kpiFlakyRate(s kpi.FlakyIndexSummary, windowLbl string) KPIFlakyRate {
	target := kpi.DefaultTargets()[kpi.MetricFlakyTestRate]
	rate := KPIFlakyRate{
		Grade:      kpiGradePill(s.FlakyRate),
		Value:      kpiGradeValue(s.FlakyRate, kpi.UnitPercent),
		TargetText: kpiTargetText(target),
		FillClass:  kpiFillClass(s.FlakyRate.Status),
	}
	rate.FillW, rate.TargetX = kpiBarLayout(s.FlakyRate.Value, target, kpi.MetricFlakyTestRate)
	if s.TotalTested == 0 {
		rate.Sample = "No tests ran in the " + windowLbl
		return rate
	}
	rate.Sample = kpiInt(s.FlakyCount) + " of " + kpiInt(s.TotalTested) + " distinct " + pluralWord(s.TotalTested, "test", "tests") + " in the " + windowLbl
	if ct := strings.TrimSpace(s.ComparisonText); ct != "" {
		rate.Comparison = ct
	}
	if d := strings.TrimSpace(s.DirectionLabel); d != "" {
		rate.Direction, rate.DirectionClass = d, kpiDirectionClass(d)
	}
	return rate
}

// BuildKPIFlakyPage maps a FlakyIndexResponse into the page view model. q is the request query
// already synced to the sanitized scope filters; state, search, window, sort and limit are synced here.
func BuildKPIFlakyPage(site SiteInfo, resp kpi.FlakyIndexResponse, q url.Values, notices []string, now time.Time) KPIFlakyPage {
	qq := url.Values{}
	for k, v := range q {
		qq[k] = slices.Clone(v)
	}
	set := func(k, v string) {
		if v == "" {
			qq.Del(k)
		} else {
			qq.Set(k, v)
		}
	}
	state := nonEmpty(resp.StateFilter, kpi.FlakyStateAll)
	sortBy := nonEmpty(resp.Filters.Sort, kpi.SortImpactDesc)
	window := nonEmpty(resp.Filters.Window, kpi.Window14d)
	set("state", kpiIf(state == kpi.FlakyStateAll, "", state))
	set("q", resp.SearchQuery)
	set("sort", kpiIf(sortBy == kpi.SortImpactDesc, "", sortBy))
	set("window", window)
	if qq.Has("limit") && resp.Filters.Limit > 0 {
		qq.Set("limit", strconv.Itoa(resp.Filters.Limit))
	}

	persist := kpiPersistentQuery(qq)
	windowLbl := kpiWindowLabel(window)
	scope := "All repos"
	if resp.Filters.Repo != "" {
		scope = friendlyRepoName(resp.Filters.Repo)
	}
	s := resp.Summary
	days := kpiInt(kpiNonZero(s.StateWindowDays, 14))

	page := KPIFlakyPage{
		Site:        site,
		Title:       "Flaky tests · KPIs · Test System IO",
		Chrome:      buildKPIChrome(kpiFlakyPath, qq, resp.FilterOptions.Repos, resp.FilterOptions.Platforms, resp.ComputedAt, now),
		Notices:     notices,
		Subtitle:    "Tests that failed and passed on retry within the same commit, " + windowLbl + ".",
		Rate:        kpiFlakyRate(s, windowLbl),
		TableSub:    "Ranked by CI impact by default. State counts use " + days + "-day windows.",
		Path:        kpiFlakyPath,
		SearchQuery: resp.SearchQuery,
		SearchHides: kpiFlakyHidden(qq, "q"),
		SortHides:   kpiFlakyHidden(qq, "sort"),
		ClearQuery:  kpiQueryWith(kpiFlakyPath, qq, "q", ""),
		EmptyQuery:  resp.SearchQuery != "",
	}
	if resp.SampleSize > 0 {
		page.Subtitle += " Based on " + kpiInt(resp.SampleSize) + " " + pluralWord(resp.SampleSize, "test", "tests") + "."
	}
	for i := range page.Chrome.Windows {
		if page.Chrome.Windows[i].Label == kpi.Window30d {
			page.Chrome.Windows[i].Href = kpiQueryWith(kpiFlakyPath, persist, "window", kpi.Window30d)
		}
	}
	page.Counts = []KPIFlakyCount{
		{Title: "New", Value: kpiInt(s.NewCount), Hint: "First flaky in the last " + days + " days"},
		{Title: "Fixed", Value: kpiInt(s.FixedCount), Hint: "No flaky result in the last " + days + " days, 5+ runs since"},
		{Title: "Still flaky", Value: kpiInt(s.OngoingCount), Hint: "Flaky before the last " + days + " days and still flaking"},
	}
	page.Chart, page.ChartTable = kpiFlakyChart(resp.WeeklySeries, scope, windowLbl)
	page.HasChartTable = !page.Chart.Empty

	for _, a := range resp.ByApp {
		page.Apps = append(page.Apps, friendlyAppName(a.App)+": "+kpiInt(a.Count))
	}
	allLabel := "All (" + kpiInt(s.AllCount) + ")"
	if s.FixedCount > 0 {
		allLabel = "All tracked (" + kpiInt(s.AllCount) + ", incl. " + kpiInt(s.FixedCount) + " fixed)"
	}
	for _, t := range []struct{ value, label string }{
		{kpi.FlakyStateAll, allLabel},
		{kpi.FlakyStateNew, "New (" + kpiInt(s.NewCount) + ")"},
		{kpi.FlakyStateOngoing, "Still flaky (" + kpiInt(s.OngoingCount) + ")"},
		{kpi.FlakyStateFixed, "Fixed (" + kpiInt(s.FixedCount) + ")"},
	} {
		page.Tabs = append(page.Tabs, KPINavLink{
			Label:  t.label,
			Href:   kpiQueryWith(kpiFlakyPath, qq, "state", kpiIf(t.value == kpi.FlakyStateAll, "", t.value)),
			Active: t.value == state,
		})
	}
	for _, o := range kpiFlakySorts {
		o.Selected = o.Value == sortBy
		page.SortOptions = append(page.SortOptions, o)
	}

	total := resp.Page.TotalCount
	page.Rows = kpiFlakyRows(resp.Page.Items, persist, now)
	page.TotalText = kpiInt(len(page.Rows)) + " of " + kpiInt(total) + " flaky " + pluralWord(total, "test", "tests")
	next := ""
	if resp.Page.HasNext {
		next = derefString(resp.Page.NextCursor)
	}
	page.Pager = kpiCursorPager(kpiFlakyPath, qq, derefString(resp.Page.PrevCursor), next)
	return page
}

// ServeKPIFlaky serves GET /kpi/flaky.
func (h *Handler) ServeKPIFlaky(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	q, err := parseRawQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := h.KPI.NowTime()
	sq := kpi.ParseKPIQuery(q, now, kpi.AllowlistOptions{
		DefaultWindow:  kpi.Window14d,
		DefaultSort:    kpi.SortImpactDesc,
		AllowedSorts:   kpiFlakyAllowedSorts(),
		WithPagination: true,
	})
	if sq.Filters.Repo != "" {
		h.KPI.ValidateRepoFilter(ctx, &sq.Filters, &sq.Notices)
	}
	kpiSyncQuery(q, sq.Filters)

	resp, err := h.KPI.QueryFlakyIndex(ctx, sq.Filters, q.Get("state"), q.Get("q"), sq.Cursor)
	if err != nil {
		handleKPIHTMLError(w, h.Logger, "htmlpage kpi flaky failed", "failed to load flaky tests", err)
		return
	}
	notices := slices.Clone(sq.Notices)
	for _, n := range resp.Notices {
		kpi.AppendNoticeUnique(&notices, n)
	}
	html, err := RenderKPIFlaky(BuildKPIFlakyPage(h.Site, resp, q, notices, now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi flaky render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeKPIHTML(w, html)
}
