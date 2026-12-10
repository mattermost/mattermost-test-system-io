package htmlpage

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	kpiSlugFirstTry = "first-try"
	kpiSlugRunTime  = "run-time"
)

const kpiMetricInapplicableRepo = "mattermost/mattermost-mobile"

var (
	kpiTestsWordRe   = regexp.MustCompile(`(?i)\btests?\b(\s+results?\b)?`)
	kpiReportsEvents = []string{"pr", "main", "release", "nightly", "manual", "other"}
	kpiReportsWindow = []string{kpi.Window7d, kpi.Window14d, kpi.Window30d, kpi.Window90d, kpi.Window6m}
)

// KPIMetricHero is the graded hero card and the definition aside.
type KPIMetricHero struct {
	Grade          KPIGradePill
	Value          string
	Sample         string
	TargetText     string
	GapText        string
	FillW          float64
	TargetX        float64
	FillClass      string
	Comparison     string
	Direction      string
	DirectionClass string
	Definition     string
}

// KPIShareRow is one repository row of the failure-share breakdown.
type KPIShareRow struct {
	Name    string
	Href    string
	BarW    float64
	Class   string
	Summary string
	Detail  string
}

// KPIMetricLaneRow is one lane row of the metric detail table.
type KPIMetricLaneRow struct {
	Lane     string
	LaneHref string
	Repo     string
	RepoHref string
	Value    string
	Warn     bool
	Extra    []string
	Status   KPIScoreCell
}

// KPIMetricLaneTable is one lanes table; the 100%-passing lanes get their own collapsed table.
type KPIMetricLaneTable struct {
	Caption string
	Headers []string
	Rows    []KPIMetricLaneRow
}

// KPIMetricReason is one top failure reason.
type KPIMetricReason struct {
	Category string
	Counts   string
	Summary  string
	Href     string
}

// KPIMetricRun is one failed or slowest run entry.
type KPIMetricRun struct {
	Title string
	Href  string
	Meta  string
}

// KPIMetricPage is the view model for GET /kpi/{main-pass,first-try,run-time}.
type KPIMetricPage struct {
	Site  SiteInfo
	Title string

	Chrome         KPIChrome
	Notices        []string
	Heading        string
	BackHref       string
	Subtitle       string
	Scope          string
	ClearScopeHref string

	HeroErr *KPIPanelErr
	Hero    *KPIMetricHero

	TrendErr    *KPIPanelErr
	TrendTitle  string
	Chart       LineChartData
	TrendTable  KPITrendTable
	HasTrendTbl bool

	ShowShare     bool
	ShareErr      *KPIPanelErr
	ShareHeading  string
	ShareSubtitle string
	Shares        []KPIShareRow

	LanesErr      *KPIPanelErr
	LanesTitle    string
	LanesSubtitle string
	Lanes         KPIMetricLaneTable
	PerfectLabel  string
	PerfectLanes  KPIMetricLaneTable
	LanesNote     string

	ShowReasons  bool
	ReasonsErr   *KPIPanelErr
	ReasonsTitle string
	ReasonsSub   string
	Reasons      []KPIMetricReason
	ReasonsLink  string

	RunsErr     *KPIPanelErr
	RunsTitle   string
	RunsEmpty   string
	Runs        []KPIMetricRun
	ReportsLink string
	ReportsText string
}

func kpiClampPct(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	return math.Min(100, math.Round(v*10)/10)
}

func kpiReportsHref(repo, event, status, lane, window string) string {
	q := url.Values{}
	if repo != "" {
		q.Set("repository", repo)
	}
	if e := strings.ToLower(strings.TrimSpace(event)); slices.Contains(kpiReportsEvents, e) {
		q.Set("event", e)
	}
	if status != "" {
		q.Set("status", status)
	}
	if l := strings.TrimSpace(lane); l != "" {
		q.Set("lane", l)
	}
	if slices.Contains(kpiReportsWindow, window) {
		q.Set("window", window)
	}
	if len(q) == 0 {
		return "/reports"
	}
	return "/reports?" + q.Encode()
}

func kpiInternalPath(raw string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") {
		return ""
	}
	return raw
}

func kpiMetricSample(slug, label string) string {
	s := kpiTileSample(label)
	if slug != kpiSlugFirstTry {
		return s
	}
	return kpiTestsWordRe.ReplaceAllStringFunc(s, func(m string) string {
		if sub := kpiTestsWordRe.FindStringSubmatch(m); sub[1] != "" {
			return m
		}
		return kpiIf(strings.EqualFold(m, "tests"), "test results", "test result")
	})
}

func kpiShareRow(slug string, r kpi.MetricRepoShareRow, total int, href string) KPIShareRow {
	row := KPIShareRow{Name: nonEmpty(r.DisplayName, friendlyRepoName(r.Repository)), Href: href, BarW: kpiClampPct(r.SharePercent)}
	if slug == kpiSlugRunTime {
		row.Class = "kpi-fill-good"
		row.Summary = kpiInt(r.Count) + " of " + kpiInt(total) + " runs"
		row.Detail = kpiNum1(math.Round(r.SharePercent)) + "% of orchestrated runs"
		return row
	}
	passed := max(0, r.Total-r.Count)
	pct := 0.0
	if r.Total > 0 {
		pct = math.Round(float64(passed)/float64(r.Total)*1000) / 10
	}
	word := kpiIf(slug == kpiSlugFirstTry, kpiSlugFirstTry, "pass")
	row.Class = kpiIf(r.Count == 0, "kpi-fill-good", "kpi-fill-bad")
	row.Summary = kpiInt(r.Count) + " of " + kpiInt(total) + " failures"
	row.Detail = kpiNum1(pct) + "% " + word + " (" + kpiInt(passed) + " of " + kpiInt(r.Total) + ")"
	return row
}

func kpiShareHeading(slug string, total int) string {
	switch slug {
	case kpiSlugRunTime:
		return "Orchestrated PR run share by repo"
	case kpiSlugFirstTry:
		return kpiIf(total > 0, "Where the "+kpiInt(total)+" retried or failed tests come from", "Where retried or failed tests come from")
	}
	return kpiIf(total > 0, "Where the "+kpiInt(total)+" failed runs come from", "Where failed runs come from")
}

func kpiNonZero(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

func kpiMetricLaneRow(slug string, r kpi.MetricLaneRow, persist url.Values) KPIMetricLaneRow {
	row := KPIMetricLaneRow{
		Lane:     r.Lane,
		LaneHref: kpiReportsHref(r.Repository, r.Stage, "", r.Lane, persist.Get("window")),
		Repo:     nonEmpty(r.DisplayName, friendlyRepoName(r.Repository)),
		RepoHref: kpiQueryWith(kpiOverviewPath, persist, "repo", r.Repository, "platform", "", "lane", ""),
		Value:    kpiNormalizeDisplay(r.DisplayValue, r.Value),
		Warn:     r.Grade.Status == kpi.GradeOffTrack,
	}
	switch slug {
	case kpiSlugFirstTry:
		row.Extra = []string{kpiInt(r.PassedCount) + " of " + kpiInt(kpiNonZero(r.TotalCount, r.RunsCount)), kpiInt(r.RunsCount)}
	case kpiSlugRunTime:
		row.Extra = []string{kpiInt(r.RunsCount) + " " + pluralWord(r.RunsCount, "run", "runs")}
	default:
		row.Extra = []string{kpiInt(r.PassedCount) + " of " + kpiInt(r.RunsCount)}
	}
	if r.Grade.Status == kpi.GradeNotApplicable || r.RunsCount < kpi.DefaultMinSampleSize || r.IsLowSample {
		row.Status = KPIScoreCell{Plain: true, Value: nonEmpty(r.Grade.Label, "Too few runs")}
	} else {
		row.Status = KPIScoreCell{Grade: kpiGradePill(r.Grade)}
	}
	return row
}

func kpiMetricLaneHeaders(slug string) []string {
	switch slug {
	case kpiSlugFirstTry:
		return []string{"Lane", "Repo", "First-try rate", "First-try tests", "Runs", "Status"}
	case kpiSlugRunTime:
		return []string{"Lane", "Repo", "Median time", "Runs", "Status"}
	}
	return []string{"Lane", "Repo", "Pass rate", "Runs green", "Status"}
}

// BuildKPIMetricPage maps a MetricDetailResponse into the page view model. q is the sanitized
// request query; slug is the canonical URL slug.
func BuildKPIMetricPage(site SiteInfo, resp kpi.MetricDetailResponse, slug string, q url.Values, notices []string, now time.Time) KPIMetricPage {
	metric, _, _ := kpi.ResolveMetricSlug(slug)
	meta := kpiMetricMetaFor(metric)
	path := kpiOverviewPath + "/" + slug
	persist := kpiPersistentQuery(q)
	retry := kpiQueryWith(path, q)
	repo := resp.Filters.Repo
	window := nonEmpty(resp.Filters.Window, kpi.Window30d)
	windowLbl := kpiWindowLabel(window)
	isRunTime := slug == kpiSlugRunTime
	stageLabel := kpiIf(isRunTime, "PR", "main")

	heading := meta.Title
	if h := resp.Hero.Data; h != nil && h.Title != "" {
		heading = h.Title
	}
	page := KPIMetricPage{
		Site:     site,
		Title:    heading + " · KPIs · Test System IO",
		Chrome:   buildKPIChrome(path, q, resp.FilterOptions.Repos, resp.FilterOptions.Platforms, resp.ComputedAt, now),
		Notices:  notices,
		Heading:  heading,
		BackHref: kpiQueryWith(kpiOverviewPath, persist),
	}

	if scope := kpiMetricScope(resp.Filters); scope != "" {
		page.Scope = scope
		page.ClearScopeHref = kpiQueryWith(path, q, "repo", "", "platform", "", "lane", "")
	}

	unit := kpiIf(slug == kpiSlugFirstTry, "test results", "runs")
	switch h := resp.Hero.Data; {
	case resp.Hero.Error == nil && h != nil && h.Grade.Status == kpi.GradeNotApplicable:
		inapplicable := resp.Filters.Platform != "" && repo != "" && !repoMatchesParam(repo, kpiMetricInapplicableRepo)
		switch {
		case h.SampleSize > 0 && h.SampleSize < max(kpi.DefaultMinSampleSize, h.Target.MinSampleSize):
			page.Subtitle = "Too few " + unit + " to grade yet (" + kpiInt(h.SampleSize) + " so far; needs at least " + kpiInt(max(kpi.DefaultMinSampleSize, h.Target.MinSampleSize)) + ")."
		case !inapplicable && isRunTime && repo != "":
			page.Subtitle = "Run time is not tracked for this repository yet."
		case isRunTime:
			page.Subtitle = "No orchestrated PR runs in this period yet."
		default:
			page.Subtitle = "No data for these filters in this period yet."
		}
	case resp.SampleSize > 0:
		page.Subtitle = "Based on " + kpiInt(resp.SampleSize) + " " + unit + " in the " + windowLbl + "."
	}

	target := kpi.DefaultTargets()[metric]
	page.HeroErr = kpiPanelErr(heading, resp.Hero.Error, retry)
	if h := resp.Hero.Data; h != nil {
		target = h.Target
		page.Hero = kpiMetricHero(slug, h)
	}

	page.TrendErr = kpiPanelErr("Weekly Trend", resp.WeeklyTrend.Error, retry)
	page.TrendTitle = kpiIf(repo != "", heading+" weekly trend", "Weekly trend by repo")
	page.Chart, page.TrendTable = buildOverviewTrend(resp.WeeklyTrend.Data, meta, repo, target)
	page.Chart.Title = heading + " weekly trend chart, " + windowLbl
	if !page.Chart.Empty {
		page.TrendTable.Caption = heading + " weekly values by repository"
		page.HasTrendTbl = true
	}

	page.ShowShare = !isRunTime
	if page.ShowShare {
		page.ShareErr = kpiPanelErr("Repository Breakdown", resp.FailureShareByRepo.Error, retry)
		var shares []kpi.MetricRepoShareRow
		if resp.FailureShareByRepo.Data != nil {
			shares = *resp.FailureShareByRepo.Data
		}
		total := 0
		for _, r := range shares {
			total += r.Count
		}
		page.ShareHeading = kpiShareHeading(slug, total)
		page.ShareSubtitle = "Fix these repos first to move the overall number"
		for _, r := range shares {
			href := kpiQueryWith(kpiOverviewPath, persist, "repo", r.Repository, "platform", "", "lane", "")
			page.Shares = append(page.Shares, kpiShareRow(slug, r, total, href))
		}
	}

	page.LanesErr = kpiPanelErr("Lanes", resp.Lanes.Error, retry)
	switch slug {
	case kpiSlugFirstTry:
		page.LanesTitle, page.LanesSubtitle = "Main lanes by first-try rate, worst first", "Lanes with fewer than 5 runs show values but aren't graded"
	case kpiSlugRunTime:
		page.LanesTitle, page.LanesSubtitle = "PR lanes, slowest first", "Sorted by median duration descending · orchestrated lanes only"
	default:
		page.LanesTitle, page.LanesSubtitle = "Main lanes, worst first", "Lanes with fewer than 5 runs show values but aren't graded"
	}
	fillMetricLanes(&page, slug, resp.Lanes.Data, persist)

	page.ShowReasons = !isRunTime
	if page.ShowReasons {
		page.ReasonsErr = kpiPanelErr("Top failure reasons", resp.TopReasons.Error, retry)
		page.ReasonsTitle = "Top reasons " + stageLabel + " runs failed"
		page.ReasonsSub = "Failure patterns on " + stageLabel + ", " + windowLbl
		page.ReasonsLink = kpiQueryWith("/kpi/failures", persist)
		if resp.TopReasons.Data != nil {
			page.Reasons = kpiMetricReasons(*resp.TopReasons.Data, persist)
		}
	}

	page.RunsTitle = kpiIf(isRunTime, "Slowest orchestrated PR runs", "Failed main runs")
	page.RunsErr = kpiPanelErr(page.RunsTitle, resp.FailedRuns.Error, retry)
	page.RunsEmpty = kpiIf(isRunTime, "No orchestrated PR runs with recorded duration in this window.", "No failed runs recorded in this window.")
	if resp.FailedRuns.Data != nil {
		page.Runs = kpiMetricRuns(*resp.FailedRuns.Data, isRunTime, now)
	}
	page.ReportsLink = kpiReportsHref(repo, kpiIf(isRunTime, "pr", "main"), kpiIf(isRunTime, "", "failed"), "", window)
	page.ReportsText = kpiIf(isRunTime, "All PR runs in Reports", "All failed main runs in Reports")
	return page
}

// ServeKPIMetric serves GET /kpi/{main-pass,first-try,run-time} for the given slug.
func (h *Handler) ServeKPIMetric(slug string) http.HandlerFunc {
	_, canonSlug, known := kpi.ResolveMetricSlug(slug)
	return func(w http.ResponseWriter, r *http.Request) {
		if !known {
			http.NotFound(w, r)
			return
		}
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
		sq := kpi.ParseKPIQuery(q, now, kpi.AllowlistOptions{DefaultWindow: kpi.Window30d})
		if sq.Filters.Repo != "" {
			h.KPI.ValidateRepoFilter(ctx, &sq.Filters, &sq.Notices)
		}
		kpiSyncQuery(q, sq.Filters)

		resp, err := h.KPI.QueryMetricDetail(ctx, canonSlug, sq.Filters)
		if err != nil {
			if errors.Is(err, kpi.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			handleKPIHTMLError(w, h.Logger, "htmlpage kpi metric detail failed", "failed to load kpi metric", err)
			return
		}
		notices := slices.Clone(sq.Notices)
		for _, n := range resp.Notices {
			kpi.AppendNoticeUnique(&notices, n)
		}
		html, err := RenderKPIMetric(BuildKPIMetricPage(h.Site, resp, canonSlug, q, notices, now))
		if err != nil {
			if h.Logger != nil {
				h.Logger.Warn("htmlpage kpi metric render failed", slog.String("error", err.Error()))
			}
			http.Error(w, "failed to render page", http.StatusInternalServerError)
			return
		}
		if resp.Degraded {
			writeHTML(w, html)
			return
		}
		writeKPIHTML(w, html)
	}
}

func kpiMetricScope(f kpi.FilterParams) string {
	var scope []string
	if f.Repo != "" {
		scope = append(scope, friendlyRepoName(f.Repo))
	}
	if f.Platform != "" {
		scope = append(scope, formatPlatformLabel(f.Platform))
	}
	if f.Lane != "" {
		scope = append(scope, f.Lane)
	}
	return strings.Join(scope, " · ")
}

func kpiMetricDefinition(slug string) string {
	switch slug {
	case kpiSlugFirstTry:
		return "Of all test results on the main branch, the share that passed the first time they ran, without needing a retry."
	case kpiSlugRunTime:
		return "The typical (median) time a pull request's end-to-end test run takes from start to finish, for repositories that use the orchestrated pipeline."
	}
	return "Of all end-to-end test runs on the main branch (first attempt), the share that finished with no failing tests. Tests that passed after an automatic retry still count as passing."
}

func kpiMetricHero(slug string, h *kpi.MetricDetailHero) *KPIMetricHero {
	hero := &KPIMetricHero{
		Grade:      kpiGradePill(h.Grade),
		Value:      kpiNormalizeDisplay(h.DisplayValue, h.Value),
		Sample:     kpiMetricSample(slug, h.SampleLabel),
		TargetText: kpiTargetText(h.Target),
		GapText:    kpiGapText(h.Grade.GapText),
		FillClass:  kpiFillClass(h.Grade.Status),
		Definition: kpiMetricDefinition(slug),
	}
	hero.FillW, hero.TargetX = kpiBarLayout(h.Value, h.Target, h.Metric)
	gl := strings.ToLower(strings.TrimSpace(h.Grade.Label))
	if ct := strings.TrimSpace(h.ComparisonText); ct != "" && strings.ToLower(ct) != gl {
		hero.Comparison = ct
	}
	if d := strings.TrimSpace(h.DirectionLabel); d != "" && !strings.EqualFold(d, "unknown") && !strings.EqualFold(d, "no data") {
		hero.Direction, hero.DirectionClass = h.DirectionLabel, kpiDirectionClass(h.DirectionLabel)
	}
	return hero
}

func fillMetricLanes(page *KPIMetricPage, slug string, d *kpi.MetricLanesPanel, persist url.Values) {
	isRunTime := slug == kpiSlugRunTime
	headers := kpiMetricLaneHeaders(slug)
	page.Lanes = KPIMetricLaneTable{Caption: page.LanesTitle, Headers: headers}
	if d == nil {
		return
	}
	var perfect []KPIMetricLaneRow
	for _, r := range d.Items {
		row := kpiMetricLaneRow(slug, r, persist)
		if !isRunTime && r.IsPerfect {
			perfect = append(perfect, row)
		} else {
			page.Lanes.Rows = append(page.Lanes.Rows, row)
		}
	}
	if len(page.Lanes.Rows) == 0 {
		page.Lanes.Rows, perfect = perfect, nil
	}
	if len(perfect) > 0 {
		page.PerfectLabel = "Show " + kpiInt(len(perfect)) + " " + pluralWord(len(perfect), "lane", "lanes") + " at 100%"
		page.PerfectLanes = KPIMetricLaneTable{Caption: page.LanesTitle + ", lanes at 100%", Headers: headers, Rows: perfect}
	}
	if isRunTime && len(d.UnorchestratedRepos) > 0 {
		page.LanesNote = strings.Join(d.UnorchestratedRepos, " and ") + kpiIf(len(d.UnorchestratedRepos) == 1, " isn't", " aren't") + " orchestrated yet."
	}
}

func kpiMetricReasons(rows []kpi.MetricReasonRow, persist url.Values) []KPIMetricReason {
	out := make([]KPIMetricReason, 0, len(rows))
	for _, r := range rows {
		out = append(out, KPIMetricReason{
			Category: nonEmpty(r.Category, "Failure"),
			Counts: kpiInt(r.GroupCount) + " " + pluralWord(r.GroupCount, "run", "runs") + " · " +
				kpiInt(r.OccurrenceCount) + " " + pluralWord(r.OccurrenceCount, "hit", "hits"),
			Summary: r.ShortSummary,
			Href:    kpiQueryWith("/kpi/failures/"+url.PathEscape(r.SignatureID), persist),
		})
	}
	return out
}

func kpiMetricRuns(rows []kpi.MetricFailedRunRow, isRunTime bool, now time.Time) []KPIMetricRun {
	var out []KPIMetricRun
	for _, r := range rows {
		if isRunTime && (r.DurationMs == nil || *r.DurationMs <= 0) {
			continue
		}
		detail := kpiInt(r.TestsFailed) + " of " + kpiInt(r.TestsTotal) + " tests failed"
		if isRunTime {
			detail = formatDurationPrecise(*r.DurationMs)
		}
		_, rel := formatKPITimestamp(r.CreatedAt, now)
		detail += " · " + rel
		if r.GHPRNumber != nil {
			detail += " · PR #" + kpiInt(*r.GHPRNumber)
		}
		out = append(out, KPIMetricRun{Title: r.Lane + " · " + r.ShortSHA, Href: kpiInternalPath(r.RunURL), Meta: detail})
	}
	return out
}
