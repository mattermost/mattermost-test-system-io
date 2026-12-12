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

const (
	kpiFalseRedPath  = "/kpi/false-red"
	kpiFromPRsCookie = "tsio_kpi_from"
	kpiFromPRsValue  = "prs"
	kpiFalseRedLanes = "/reports?event=pr&status=failed"
)

var (
	kpiFalseRedLimits   = []int{25, 50, 100}
	kpiFalseRedCauseSet = []struct {
		cause, label, description, class string
		counts                           bool
	}{
		{kpi.CauseFlakyRerun, "Flaky rerun", "Failed, then passed on rerun with the same code", "kpi-fr-rerun", true},
		{kpi.CauseSharedOrMain, "Shared or main issue", "The same failure also happened on the main branch or on other PRs", "kpi-fr-shared", false},
		{kpi.CausePRSpecific, "PR-specific", "Only this PR is failing, so it is likely a real problem in the change", "kpi-fr-pr", false},
	}
)

// KPIFalseRedBanner is the notice shown when the page was reached through the legacy /kpi/prs 301.
type KPIFalseRedBanner struct {
	TriageHref  string
	ReportsHref string
}

// KPIFalseRedHero is the graded hero card and the definition aside.
type KPIFalseRedHero struct {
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
	Settling       string
}

// KPIFalseRedRepoRow is one repository row of the by-repo table.
type KPIFalseRedRepoRow struct {
	Name        string
	Slug        string
	Href        string
	Rate        string
	RateBad     bool
	FalseReds   string
	RedRuns     string
	Unsettled   string
	Grade       KPIGradePill
	ReportsHref string
}

// KPIFalseRedSegment is one attribution bucket: SVG bar geometry plus its card and table row.
type KPIFalseRedSegment struct {
	Label       string
	Description string
	Class       string
	Count       string
	CountText   string
	Share       string
	X           float64
	W           float64
	CountsAs    bool
	ReportsHref string
	FilterHref  string
	Filtered    bool
}

// KPIFalseRedMix is the attribution breakdown of the red PR runs.
type KPIFalseRedMix struct {
	Total     int
	Heading   string
	AriaLabel string
	Segments  []KPIFalseRedSegment
}

// KPIFalseRedTest links a flaky test to its detail page.
type KPIFalseRedTest struct {
	Title string
	Href  string
}

// KPIFalseRedRun is one red PR run row.
type KPIFalseRedRun struct {
	Label       string
	RunHref     string
	SHA         string
	CommitURL   string
	Lane        string
	Where       string
	Reason      string
	ReasonClass string
	Attempt     string
	Tests       []KPIFalseRedTest
	WhenISO     string
	WhenRel     string
	Pending     bool
}

// KPIFalseRedTestRow is one test behind the false reds.
type KPIFalseRedTestRow struct {
	Title string
	Href  string
	Meta  string
}

// KPIFalseRedPage is the view model for GET /kpi/false-red.
type KPIFalseRedPage struct {
	Site  SiteInfo
	Title string

	Chrome   KPIChrome
	Notices  []string
	Subtitle string
	Banner   *KPIFalseRedBanner
	BackHref string

	Scope          string
	ClearScopeHref string
	CauseLabel     string
	ClearCauseHref string

	Hero *KPIFalseRedHero

	ByRepo []KPIFalseRedRepoRow
	Mix    KPIFalseRedMix

	RunsSub    string
	Runs       []KPIFalseRedRun
	RunsTotal  string
	Pager      KPICursorPager
	Path       string
	LimitHides []KPIHiddenParam
	Limits     []KPIFilterOption

	TestsBehind []KPIFalseRedTestRow
	FlakyHref   string
}

func kpiFalseRedReasonLabel(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case kpi.ReasonWentGreenOnRerun, kpi.CauseFlakyRerun:
		return "Flaky rerun"
	case kpi.ReasonFailingElsewhere, kpi.CauseSharedOrMain:
		return "Shared or main issue"
	case kpi.ReasonOther, kpi.CausePRSpecific:
		return "PR-specific"
	}
	return nonEmpty(strings.TrimSpace(reason), "Other")
}

func kpiLimitOptions(limit int) []KPIFilterOption {
	limit = kpiNonZero(limit, kpi.DefaultKeysetLimit)
	opts := kpiFalseRedLimits
	if !slices.Contains(opts, limit) {
		opts = append(slices.Clone(opts), limit)
		slices.Sort(opts)
	}
	out := make([]KPIFilterOption, 0, len(opts))
	for _, n := range opts {
		out = append(out, KPIFilterOption{Value: strconv.Itoa(n), Label: strconv.Itoa(n) + " per page", Selected: n == limit})
	}
	return out
}

func kpiHiddenParamsWith(q url.Values, extra string) []KPIHiddenParam {
	var out []KPIHiddenParam
	for _, k := range append(slices.Clone(kpiPersistentParams), extra) {
		if v := q.Get(k); v != "" {
			out = append(out, KPIHiddenParam{Name: k, Value: v})
		}
	}
	return out
}

func kpiFalseRedHero(resp kpi.FalseRedResponse) *KPIFalseRedHero {
	h := resp.Hero
	target := kpi.DefaultTargets()[kpi.MetricPRFalseRedRate]
	if h.Grade.Target > 0 {
		target.Threshold = h.Grade.Target
	}
	hero := &KPIFalseRedHero{
		Grade:      kpiGradePill(h.Grade),
		Value:      kpiGradeValue(kpi.GradeResult{Value: h.FalseRedRate}, kpi.UnitPercent),
		TargetText: kpiTargetText(target),
		GapText:    kpiGapText(h.Grade.GapText),
		FillClass:  kpiFillClass(h.Grade.Status),
	}
	hero.Sample = kpiInt(h.SettledFalseRedLanes) + " false " + pluralWord(h.SettledFalseRedLanes, "red", "reds") +
		" across " + kpiInt(h.SettledRedLanes) + " settled red PR " + pluralWord(h.SettledRedLanes, "run", "runs")
	hero.FillW, hero.TargetX = kpiBarLayout(h.FalseRedRate, target, kpi.MetricPRFalseRedRate)
	if ct := strings.TrimSpace(h.ComparisonText); ct != "" {
		hero.Comparison = ct
	}
	if d := strings.TrimSpace(h.DirectionLabel); d != "" && !strings.EqualFold(d, "unknown") && !strings.EqualFold(d, "no data") {
		hero.Direction, hero.DirectionClass = d, kpiDirectionClass(d)
	}
	hero.Settling = kpiInt(h.StillRedLanes) + " still red · " +
		kpiIf(resp.IsLowerBound, "Minimum estimate (some red PRs have not been rerun yet)", "All red PRs settled")
	return hero
}

func kpiFalseRedRepoRows(rows []kpi.FalseRedRepoRow, persist url.Values) []KPIFalseRedRepoRow {
	out := make([]KPIFalseRedRepoRow, 0, len(rows))
	for _, r := range rows {
		row := KPIFalseRedRepoRow{
			Name:        nonEmpty(r.DisplayName, friendlyRepoName(r.Repository)),
			Slug:        r.Repository,
			Href:        kpiQueryWith("/kpi", persist, "repo", r.Repository, "platform", "", "lane", ""),
			Rate:        kpiGradeValue(kpi.GradeResult{Value: r.FalseRedRate}, kpi.UnitPercent),
			RateBad:     r.Grade.Status == kpi.GradeOffTrack,
			FalseReds:   kpiInt(r.SettledFalseRedLanes),
			RedRuns:     kpiInt(r.SettledRedLanes),
			Grade:       kpiGradePill(r.Grade),
			ReportsHref: kpiInternalPath(r.ReportsHref),
		}
		if r.UnsettledRedLanes > 0 {
			row.Unsettled = "+" + kpiInt(r.UnsettledRedLanes) + " unsettled"
		}
		out = append(out, row)
	}
	return out
}

func kpiFalseRedMix(resp kpi.FalseRedResponse, q url.Values) KPIFalseRedMix {
	mix := resp.ReasonMix
	counts := map[string]int{kpi.CauseFlakyRerun: mix.WentGreenOnRerun, kpi.CauseSharedOrMain: mix.FailingElsewhere, kpi.CausePRSpecific: mix.Other}
	total := max(0, mix.Total)
	m := KPIFalseRedMix{Total: total, Heading: "Why the " + kpiInt(total) + " red PR runs failed"}
	var parts []string
	var x float64
	for _, meta := range kpiFalseRedCauseSet {
		seg := KPIFalseRedSegment{Label: meta.label, Description: meta.description, Class: meta.class, CountsAs: meta.counts}
		count := counts[meta.cause]
		share := 0.0
		if total > 0 {
			share = float64(count) / float64(total) * 100
		}
		href := kpiFalseRedLanes + "&cause=" + url.QueryEscape(meta.cause)
		for _, c := range resp.Attribution {
			if c.Cause != meta.cause {
				continue
			}
			count = c.Count
			if !math.IsNaN(c.Share) && !math.IsInf(c.Share, 0) && total > 0 {
				share = c.Share
			}
			href = nonEmpty(kpiInternalPath(c.ReportsHref), href)
		}
		seg.Count = kpiInt(count)
		seg.Share = kpiNum1(kpiClampPct(share)) + "%"
		seg.CountText = kpiInt(count) + " of " + kpiInt(total) + " · " + seg.Share
		seg.ReportsHref = href
		seg.Filtered = resp.CauseFilter == meta.cause
		seg.FilterHref = kpiQueryWith(kpiFalseRedPath, q, "cause", kpiIf(seg.Filtered, "", meta.cause))
		if total > 0 {
			seg.W = kpiClampPct(float64(count) / float64(total) * 100)
			seg.X = math.Min(100, math.Round(x*10)/10)
			x += seg.W
		}
		parts = append(parts, kpiInt(count)+" "+strings.ToLower(seg.Label))
		m.Segments = append(m.Segments, seg)
	}
	m.AriaLabel = "Of " + kpiInt(total) + " red PR runs: " + strings.Join(parts, ", ")
	return m
}

func kpiFalseRedRuns(items []kpi.RedPRLaneRow, persist url.Values, now time.Time) []KPIFalseRedRun {
	out := make([]KPIFalseRedRun, 0, len(items))
	for _, it := range items {
		run := KPIFalseRedRun{
			Label:     kpiIf(it.GHPRNumber > 0, "#"+strconv.Itoa(it.GHPRNumber), it.Branch),
			RunHref:   safeRunHref(it.RunURL),
			SHA:       shortSHA(it.CommitSHA),
			CommitURL: githubCommitURL(it.Repository, it.CommitSHA),
			Lane:      it.Lane,
			Where:     strings.TrimSpace(friendlyRepoName(it.Repository) + kpiIf(derefString(it.Platform) != "", " · "+derefString(it.Platform), "")),
			Reason:    kpiFalseRedReasonLabel(nonEmpty(it.Cause, it.Reason)),
			Pending:   !it.Settled,
			Attempt:   strings.TrimSpace(it.GHRunAttempt),
		}
		run.ReasonClass = kpiIf(it.Cause == kpi.CauseFlakyRerun || it.Reason == kpi.ReasonWentGreenOnRerun, kpiBadgeWarn, kpiBadgeNeutral)
		run.WhenISO, run.WhenRel = formatKPITimestamp(it.CreatedAt, now)
		for _, t := range it.FlakyTests {
			if t.TestID == "" {
				continue
			}
			run.Tests = append(run.Tests, KPIFalseRedTest{Title: nonEmpty(t.FullTitle, t.TestID), Href: kpiQueryWith("/kpi/tests/"+url.PathEscape(t.TestID), persist)})
		}
		out = append(out, run)
	}
	return out
}

func kpiFalseRedTests(items []kpi.FalseRedTestSummary, persist url.Values) []KPIFalseRedTestRow {
	out := make([]KPIFalseRedTestRow, 0, len(items))
	for _, t := range items {
		var meta []string
		if t.File != "" {
			meta = append(meta, t.File)
		}
		meta = append(meta, friendlyRepoName(t.Repository),
			kpiInt(t.FalseReds)+" false "+pluralWord(t.FalseReds, "red", "reds"),
			kpiInt(t.RunsCount)+" "+pluralWord(t.RunsCount, "run", "runs"))
		row := KPIFalseRedTestRow{Title: nonEmpty(t.FullTitle, t.TestID), Meta: strings.Join(meta, " · ")}
		if t.TestID != "" {
			row.Href = kpiQueryWith("/kpi/tests/"+url.PathEscape(t.TestID), persist)
		}
		out = append(out, row)
	}
	return out
}

// BuildKPIFalseRedPage maps a FalseRedResponse into the page view model. q is the request query
// already synced to the sanitized scope filters; window, cause and limit are synced here.
func BuildKPIFalseRedPage(site SiteInfo, resp kpi.FalseRedResponse, q url.Values, notices []string, fromPRs bool, now time.Time) KPIFalseRedPage {
	qq := url.Values{}
	for k, v := range q {
		qq[k] = slices.Clone(v)
	}
	qq.Del("from")
	set := func(k, v string) {
		if v == "" {
			qq.Del(k)
		} else {
			qq.Set(k, v)
		}
	}
	window := nonEmpty(resp.Filters.Window, kpi.Window30d)
	set("window", window)
	set("cause", resp.CauseFilter)
	if qq.Has("limit") && resp.Filters.Limit > 0 {
		qq.Set("limit", strconv.Itoa(resp.Filters.Limit))
	}
	persist := kpiPersistentQuery(qq)

	page := KPIFalseRedPage{
		Site:           site,
		Title:          "PR false-red rate · KPIs · Test System IO",
		Chrome:         buildKPIChrome(kpiFalseRedPath, qq, resp.FilterOptions.Repos, resp.FilterOptions.Platforms, resp.ComputedAt, now),
		Notices:        slices.Clone(notices),
		Subtitle:       "PR runs that went E2E red, then passed on rerun with no code change, " + kpiWindowLabel(window) + ".",
		Scope:          kpiMetricScope(resp.Filters),
		ClearScopeHref: kpiQueryWith(kpiFalseRedPath, qq, "repo", "", "platform", "", "lane", ""),
		ClearCauseHref: kpiQueryWith(kpiFalseRedPath, qq, "cause", ""),
		BackHref:       kpiQueryWith(kpiOverviewPath, persist),
		Path:           kpiFalseRedPath,
		LimitHides:     kpiHiddenParamsWith(qq, "cause"),
		FlakyHref:      kpiQueryWith("/kpi/flaky", persist),
		Hero:           kpiFalseRedHero(resp),
		ByRepo:         kpiFalseRedRepoRows(resp.ByRepo, persist),
		Mix:            kpiFalseRedMix(resp, qq),
		Runs:           kpiFalseRedRuns(resp.FalseReds.Items, persist, now),
		TestsBehind:    kpiFalseRedTests(resp.TestsBehindFalseReds, persist),
	}
	if resp.SampleSize > 0 {
		page.Subtitle += " Based on " + kpiInt(resp.SampleSize) + " " + pluralWord(resp.SampleSize, "run", "runs") + "."
	}
	if fromPRs {
		page.Banner = &KPIFalseRedBanner{TriageHref: kpiQueryWith("/kpi/triage", persist), ReportsHref: kpiFalseRedLanes}
	}
	if resp.CauseFilter != "" {
		page.CauseLabel = kpiFalseRedReasonLabel(resp.CauseFilter)
	}
	if resp.UnsettledRedLanes > 0 {
		page.Notices = append(page.Notices, kpiInt(resp.UnsettledRedLanes)+" red PR "+
			kpiIf(resp.UnsettledRedLanes == 1, "run is", "runs are")+" under "+
			kpiInt(kpiNonZero(resp.SettledAfterHours, 24))+"h old (still settling) and excluded from the minimum false-red rate.")
	}
	page.RunsSub = kpiIf(page.CauseLabel != "", "Filtered by "+page.CauseLabel, "Red PR runs recorded in this window")

	page.Limits = kpiLimitOptions(resp.Filters.Limit)
	total := resp.FalseReds.TotalCount
	page.RunsTotal = kpiInt(len(page.Runs)) + " of " + kpiInt(total) + " red PR " + pluralWord(total, "run", "runs")
	next := ""
	if resp.FalseReds.HasNext {
		next = derefString(resp.FalseReds.NextCursor)
	}
	page.Pager = kpiCursorPager(kpiFalseRedPath, qq, derefString(resp.FalseReds.PrevCursor), next)
	return page
}

func kpiFromPRsRequested(r *http.Request, q url.Values) (show, hasCookie bool) {
	if c, err := r.Cookie(kpiFromPRsCookie); err == nil && c.Value == kpiFromPRsValue {
		return true, true
	}
	return q.Get("from") == kpiFromPRsValue, false
}

func clearKPIFromPRsCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     kpiFromPRsCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})
}

// ServeKPIFalseRed serves GET /kpi/false-red.
func (h *Handler) ServeKPIFalseRed(w http.ResponseWriter, r *http.Request) {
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
		DefaultWindow:  kpi.Window30d,
		DefaultSort:    kpi.SortCreatedDesc,
		WithPagination: true,
	})
	if sq.Filters.Repo != "" {
		h.KPI.ValidateRepoFilter(ctx, &sq.Filters, &sq.Notices)
	}
	kpiSyncQuery(q, sq.Filters)

	resp, err := h.KPI.QueryFalseRed(ctx, sq.Filters, q.Get("cause"), sq.Cursor)
	if err != nil {
		handleKPIHTMLError(w, h.Logger, "htmlpage kpi false-red failed", "failed to load false-red rate", err)
		return
	}
	notices := slices.Clone(sq.Notices)
	for _, n := range resp.Notices {
		kpi.AppendNoticeUnique(&notices, n)
	}
	fromPRs, hasCookie := kpiFromPRsRequested(r, q)
	html, err := RenderKPIFalseRed(BuildKPIFalseRedPage(h.Site, resp, q, notices, fromPRs, now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi false-red render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	if hasCookie {
		clearKPIFromPRsCookie(w, r)
	}
	if fromPRs {
		writeHTML(w, html)
		return
	}
	// The banner depends on tsio_kpi_from; a cached banner-less copy must not answer the redirect.
	w.Header().Set("Vary", "Cookie")
	writeKPIHTML(w, html)
}
