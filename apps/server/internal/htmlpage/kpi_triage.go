package htmlpage

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const kpiTriagePath = "/kpi/triage"

var (
	kpiTriageTabs = []struct{ value, label string }{
		{kpi.TriageFilterAll, "All verdicts"},
		{kpi.TriageFilterUnblocked, kpiTriageLabelUnblocked},
		{kpi.TriageFilterBlocked, kpiTriageLabelBlocked},
		{kpi.TriageFilterNeedsReview, "Needs review"},
	}
	kpiTriageUntrackedRepos = []string{"mattermost/desktop", "mattermost/mattermost-mobile"}
)

// KPITriageTile is one summary card on the triage index.
type KPITriageTile struct {
	Title string
	Value string
	Sub   string
	Meta  string
	Extra string
}

// KPITriageConflictRow is one verdict inside a conflict side.
type KPITriageConflictRow struct {
	Lane   string
	Source string
	Href   string
}

// KPITriageConflict is one failure signature with opposite verdicts on a PR.
type KPITriageConflict struct {
	Heading string
	SigText string
	SigHref string
	Sides   []KPITriageConflictSide
}

// KPITriageConflictSide groups the verdicts of one outcome inside a conflict.
type KPITriageConflictSide struct {
	Title string
	Rows  []KPITriageConflictRow
}

// KPITriageConfRow is one confidence bucket with its bar geometry.
type KPITriageConfRow struct {
	Label     string
	Count     string
	Share     string
	FillW     float64
	FillClass string
}

// KPITriagePage is the view model for GET /kpi/triage.
type KPITriagePage struct {
	Site  SiteInfo
	Title string

	Chrome         KPIChrome
	Notices        []string
	Subtitle       string
	Scope          string
	ClearScopeHref string

	Untracked     string
	UntrackedHref string

	Tiles     []KPITriageTile
	Conflicts []KPITriageConflict

	Weekly      BarChartData
	HasWeekly   bool
	WeeklyTable KPITrendTable
	WeeklyFoot  string

	Confidence []KPITriageConfRow
	CostText   string

	Tabs       []KPINavLink
	Rows       []KPITriageVerdictView
	RowsTotal  string
	Pager      KPICursorPager
	Path       string
	LimitHides []KPIHiddenParam
	Limits     []KPIFilterOption
}

// KPITriageBadge is one outcome count badge on the detail hero.
type KPITriageBadge struct {
	Class string
	Label string
}

// KPITriageDetailPage is the view model for GET /kpi/triage/{report_group_id}.
type KPITriageDetailPage struct {
	Site  SiteInfo
	Title string

	Chrome      KPIChrome
	Notices     []string
	Breadcrumbs []Crumb
	BackHref    string

	Lane        string
	Meta        string
	Badges      []KPITriageBadge
	RecordedISO string
	RecordedRel string
	RunHref     string
	TriageURL   string

	Summary    template.HTML
	HasSummary bool
	Verdicts   []KPITriageVerdictView
}

func kpiTriageShare(n, total int) string {
	if total <= 0 {
		return kpiDash
	}
	return kpiNum1(float64(n)/float64(total)*100) + "%"
}

func kpiTriageCost(c *float64) string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("$%.2f", *c)
}

func kpiTriageReasonLine(rs []kpi.TriageReasonCount, empty string) string {
	if len(rs) == 0 {
		return empty
	}
	parts := make([]string, 0, 2)
	for _, r := range rs[:min(2, len(rs))] {
		parts = append(parts, kpiTriageReason(r.Reason)+" ("+kpiInt(r.Count)+")")
	}
	return strings.Join(parts, " · ")
}

func kpiTriageSource(r kpi.PRTriageVerdictRow) string {
	var parts []string
	if d := humanizeDecidedBy(r.DecidedBy); d != "" {
		parts = append(parts, d)
	}
	if rule := strings.TrimSpace(r.Rule); rule != "" {
		parts = append(parts, rule)
	}
	if r.Confidence != nil {
		parts = append(parts, fmt.Sprintf("%.0f%% confident", *r.Confidence*100))
	}
	return strings.Join(parts, " · ")
}

func kpiTriageTiles(s kpi.TriageIndexSummary, resp kpi.TriageIndexResponse) []KPITriageTile {
	total := s.TotalVerdicts
	above85 := resp.ConfidenceDistribution.Above85
	meta := "No verdicts in window"
	if total > 0 {
		meta = kpiInt(s.NeedsReviewCount) + " " + pluralWord(s.NeedsReviewCount, "needs", "need") + " review (low confidence, conflicting verdicts, or an unclear outcome)"
		if s.ReusedCount > 0 {
			meta += " · " + kpiInt(s.ReusedCount) + " reused (" + kpiTriageShare(s.ReusedCount, total) + ")"
		}
	}
	volume := "on " + kpiInt(s.TriagedPRs) + " " + pluralWord(s.TriagedPRs, "PR", "PRs")
	if c := kpiTriageCost(s.TotalAICostUSD); c != "" {
		volume += " · " + c + " AI cost"
	}
	return []KPITriageTile{
		{Title: "Verdicts", Value: kpiInt(total), Meta: volume},
		{Title: kpiTriageLabelUnblocked, Value: kpiInt(s.UnblockedCount), Sub: kpiTriageShare(s.UnblockedCount, total),
			Meta: kpiTriageReasonLine(resp.UnblockReasons, "No unblock reasons recorded")},
		{Title: kpiTriageLabelBlocked, Value: kpiInt(s.BlockedCount), Sub: kpiTriageShare(s.BlockedCount, total),
			Meta: kpiTriageReasonLine(resp.BlockReasons, "No block reasons recorded")},
		{Title: "High confidence (≥ 85%)", Value: kpiTriageShare(above85, total), Sub: kpiInt(above85) + " " + pluralWord(above85, "verdict", "verdicts"),
			Meta: meta},
		{Title: "Overturn rate", Value: kpiDash, Meta: s.OverturnRate.Label,
			Extra: "Share of unblocked runs that later turned out to be real failures. Not measured yet."},
	}
}

func kpiTriageConflictRows(rows []kpi.PRTriageVerdictRow, persist url.Values) []KPITriageConflictRow {
	out := make([]KPITriageConflictRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, KPITriageConflictRow{Lane: r.Lane, Source: kpiTriageSource(r), Href: kpiTriageDetailHref(r.ReportGroupID, persist)})
	}
	return out
}

func kpiTriageConflicts(cs []kpi.TriageConflict, persist url.Values) []KPITriageConflict {
	out := make([]KPITriageConflict, 0, len(cs))
	for _, c := range cs {
		item := KPITriageConflict{
			Heading: "PR #" + strconv.Itoa(c.GHPRNumber) + " · " + friendlyRepoName(c.Repository),
			SigText: nonEmpty(c.SignatureSummary, "Inspect shared failure pattern"),
			Sides: []KPITriageConflictSide{
				{Title: kpiTriageLabelUnblocked, Rows: kpiTriageConflictRows(c.Unblocked, persist)},
				{Title: kpiTriageLabelBlocked, Rows: kpiTriageConflictRows(c.Blocked, persist)},
			},
		}
		if c.SignatureID != "" {
			item.SigHref = kpiQueryWith("/kpi/failures/"+url.PathEscape(c.SignatureID), persist)
		}
		out = append(out, item)
	}
	return out
}

func kpiTriageWeekly(weeks []kpi.TriageWeeklyCount, title string) (BarChartData, KPITrendTable, bool) {
	var labels []string
	var unblocked, blocked, other []*float64
	var anyOther, anyData bool
	table := KPITrendTable{Caption: "Weekly AI triage verdict counts", Headers: []string{"Week", "Unblocked", "Blocked", "Other", "Total"}}
	val := func(n int) *float64 { v := float64(n); return &v }
	for _, w := range weeks {
		label := ChartDateLabel(w.WeekStart)
		rowLabel := w.WeekStart
		if w.IsPartial {
			label += " (partial)"
			rowLabel += " (partial)"
		}
		labels = append(labels, label)
		unblocked = append(unblocked, val(w.Unblocked))
		blocked = append(blocked, val(w.Blocked))
		other = append(other, val(w.Other))
		anyOther = anyOther || w.Other > 0
		anyData = anyData || w.Total > 0
		table.Rows = append(table.Rows, KPITrendRow{Label: rowLabel, Cells: []string{kpiInt(w.Unblocked), kpiInt(w.Blocked), kpiInt(w.Other), kpiInt(w.Total)}})
	}
	if !anyData {
		return BarChartData{}, KPITrendTable{}, false
	}
	series := []ChartSeries{
		{Label: "Unblocked", Class: "kpi-series-good", Values: unblocked},
		{Label: "Blocked", Class: "kpi-series-bad", Values: blocked},
	}
	if anyOther {
		series = append(series, ChartSeries{Label: "Other", Class: "kpi-series-other", Values: other})
	}
	chart := BarChart(labels, series, true, "")
	chart.Title = title
	return chart, table, !chart.Empty
}

func kpiTriageConfidence(d kpi.TriageConfidenceDist) []KPITriageConfRow {
	total := d.Below70 + d.Mid70_85 + d.Above85 + d.Unscored
	defs := []struct {
		label string
		n     int
		class string
	}{
		{"Low confidence (< 70%)", d.Below70, kpiFillClass(kpi.GradeOffTrack)},
		{"Medium (70–85%)", d.Mid70_85, kpiFillClass(kpi.GradeAtRisk)},
		{"High (≥ 85%)", d.Above85, kpiFillClass(kpi.GradeOnTrack)},
		{"Unscored", d.Unscored, kpiFillClass("")},
	}
	out := make([]KPITriageConfRow, 0, len(defs))
	for _, def := range defs {
		row := KPITriageConfRow{Label: def.label, Count: kpiInt(def.n), Share: kpiTriageShare(def.n, total), FillClass: def.class}
		if total > 0 {
			row.FillW = kpiClampPct(float64(def.n) / float64(total) * 100)
		}
		out = append(out, row)
	}
	return out
}

// BuildKPITriagePage maps a TriageIndexResponse into the page view model. q is the request
// query already synced to the sanitized scope filters.
func BuildKPITriagePage(site SiteInfo, resp kpi.TriageIndexResponse, q url.Values, notices []string, now time.Time) KPITriagePage {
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
	window := nonEmpty(resp.Filters.Window, kpi.Window30d)
	set("window", window)
	verdict := nonEmpty(resp.VerdictFilter, kpi.TriageFilterAll)
	set("verdict", kpiIf(verdict == kpi.TriageFilterAll, "", verdict))
	if qq.Has("limit") && resp.Filters.Limit > 0 {
		qq.Set("limit", strconv.Itoa(resp.Filters.Limit))
	}
	persist := kpiPersistentQuery(qq)
	scope := kpiMetricScope(resp.Filters)
	sampleWindow := kpiWindowLabel(window)

	page := KPITriagePage{
		Site:           site,
		Title:          "AI triage · KPIs · Test System IO",
		Chrome:         buildKPIChrome(kpiTriagePath, qq, resp.FilterOptions.Repos, resp.FilterOptions.Platforms, resp.ComputedAt, now),
		Notices:        slices.Clone(notices),
		Subtitle:       "How often AI unblocks or blocks red PR runs, and where verdicts need review, " + sampleWindow + ".",
		Scope:          scope,
		ClearScopeHref: kpiQueryWith(kpiTriagePath, qq, "repo", "", "platform", "", "lane", ""),
		Path:           kpiTriagePath,
		LimitHides:     kpiHiddenParamsWith(qq, "verdict"),
		Limits:         kpiLimitOptions(resp.Filters.Limit),
	}
	if resp.SampleSize > 0 {
		page.Subtitle += " Based on " + kpiInt(resp.SampleSize) + " " + pluralWord(resp.SampleSize, "verdict", "verdicts") + "."
	}
	if repo := resp.Filters.Repo; slices.Contains(kpiTriageUntrackedRepos, repo) && resp.Summary.TotalVerdicts == 0 {
		page.Untracked = "AI triage is not tracked for " + friendlyRepoName(repo)
		page.UntrackedHref = kpiQueryWith(kpiTriagePath, qq, "repo", "mattermost/mattermost", "platform", "", "lane", "")
		return page
	}

	page.Tiles = kpiTriageTiles(resp.Summary, resp)
	page.Conflicts = kpiTriageConflicts(resp.Conflicts, persist)
	page.Weekly, page.WeeklyTable, page.HasWeekly = kpiTriageWeekly(resp.WeeklyCounts, "Weekly AI triage verdicts chart, "+sampleWindow+" (stacked by outcome)")
	if resp.Summary.TriagedPRs == 1 {
		page.WeeklyFoot = "All verdicts so far come from one PR, so the history is short."
	}
	page.Confidence = kpiTriageConfidence(resp.ConfidenceDistribution)
	page.CostText = "AI call cost is not recorded in this dataset."
	if c := kpiTriageCost(resp.Summary.TotalAICostUSD); c != "" {
		page.CostText = "Total AI call cost: " + c + " across " + kpiInt(resp.Summary.TotalVerdicts) + " " + pluralWord(resp.Summary.TotalVerdicts, "verdict", "verdicts") + "."
	}
	for _, t := range kpiTriageTabs {
		page.Tabs = append(page.Tabs, KPINavLink{
			Label:  t.label,
			Href:   kpiQueryWith(kpiTriagePath, qq, "verdict", kpiIf(t.value == kpi.TriageFilterAll, "", t.value)),
			Active: t.value == verdict,
		})
	}

	page.Rows = buildKPITriageVerdictViews(persist, resp.Page.Items, now)
	total := resp.Page.TotalCount
	page.RowsTotal = kpiInt(len(page.Rows)) + " of " + kpiInt(total) + " " + pluralWord(total, "verdict", "verdicts")
	next := ""
	if resp.Page.HasNext {
		next = derefString(resp.Page.NextCursor)
	}
	page.Pager = kpiCursorPager(kpiTriagePath, qq, derefString(resp.Page.PrevCursor), next)
	return page
}

// BuildKPITriageDetailPage maps a TriageGroupDetail into the page view model. q is the request
// query already synced to the sanitized scope filters.
func BuildKPITriageDetailPage(site SiteInfo, detail kpi.TriageGroupDetail, q url.Values, notices []string, now time.Time) KPITriageDetailPage {
	qq := url.Values{}
	for k, v := range q {
		qq[k] = slices.Clone(v)
	}
	qq.Set("window", nonEmpty(qq.Get("window"), kpi.Window30d))
	persist := kpiPersistentQuery(qq)
	path := kpiTriagePath + "/" + url.PathEscape(detail.ReportGroupID)

	var unblocked, blocked, other, review int
	for _, v := range detail.Verdicts {
		if v.NeedsReview {
			review++
		}
		switch v.Outcome {
		case kpiTriageUnblocked:
			unblocked++
		case kpiTriageBlocked:
			blocked++
		default:
			other++
		}
	}
	var badges []KPITriageBadge
	if review > 0 {
		badges = append(badges, KPITriageBadge{kpiBadgeWarn, kpiInt(review) + " " + pluralWord(review, "needs", "need") + " review"})
	}
	for _, b := range []struct {
		n     int
		class string
		label string
	}{{unblocked, kpiBadgeGood, kpiTriageLabelUnblocked}, {blocked, kpiBadgeBad, kpiTriageLabelBlocked}, {other, kpiBadgeNeutral, "Other"}} {
		if b.n > 0 {
			badges = append(badges, KPITriageBadge{b.class, kpiInt(b.n) + " " + b.label})
		}
	}

	meta := []string{friendlyRepoName(detail.Repository)}
	if detail.PRNumber != nil {
		meta = append(meta, "PR #"+strconv.Itoa(*detail.PRNumber))
	}
	prRef := ""
	if detail.PRNumber != nil {
		prRef = "pr-" + strconv.Itoa(*detail.PRNumber)
	}
	for _, s := range []string{detail.Branch, shortSHA(detail.CommitSHA), capitalizeFramework(detail.Framework), detail.Stage, detail.Status} {
		if s == "" || (prRef != "" && (s == prRef || s == "pr")) {
			continue
		}
		meta = append(meta, s)
	}
	if c := kpiTriageCost(detail.AICostUSD); c != "" {
		meta = append(meta, c+" AI cost")
	}

	recorded := detail.CreatedAt
	if len(detail.Verdicts) > 0 {
		recorded = detail.Verdicts[0].CreatedAt
	}
	recISO, recRel := formatKPITimestamp(recorded, now)
	lane := nonEmpty(detail.Lane, "Triage run")
	triageURL := detail.TriageURL
	backHref := kpiQueryWith(kpiTriagePath, persist)

	return KPITriageDetailPage{
		Site:    site,
		Title:   lane + " · AI triage · KPIs · Test System IO",
		Chrome:  buildKPIChrome(path, qq, nil, nil, detail.ComputedAt, now),
		Notices: slices.Clone(notices),
		Breadcrumbs: []Crumb{
			{Label: "KPIs", Href: kpiQueryWith(kpiPathOverview, persist)},
			{Label: "AI triage", Href: backHref},
			{Label: lane},
		},
		BackHref:    backHref,
		Lane:        lane,
		Meta:        strings.Join(meta, " · "),
		Badges:      badges,
		RecordedISO: recISO,
		RecordedRel: recRel,
		RunHref:     safeRunHref(detail.RunURL),
		TriageURL:   safeExternalURL(&triageURL),
		Summary:     renderSafeTriageMarkdown(detail.TriageSummary),
		HasSummary:  strings.TrimSpace(detail.TriageSummary) != "",
		Verdicts:    buildKPITriageVerdictViews(persist, detail.Verdicts, now),
	}
}

// ServeKPITriage serves GET /kpi/triage.
func (h *Handler) ServeKPITriage(w http.ResponseWriter, r *http.Request) {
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

	resp, err := h.KPI.QueryTriageIndex(ctx, sq.Filters, q.Get("verdict"), sq.Cursor)
	if err != nil {
		handleKPIHTMLError(w, h.Logger, "htmlpage kpi triage failed", "failed to load AI triage", err)
		return
	}
	notices := slices.Clone(sq.Notices)
	for _, n := range resp.Notices {
		kpi.AppendNoticeUnique(&notices, n)
	}
	html, err := RenderKPITriage(BuildKPITriagePage(h.Site, resp, q, notices, now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi triage render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeKPIHTML(w, html)
}

func writeKPITriageDetailError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if errors.Is(err, kpi.ErrNotFound) {
		http.Error(w, "triage run not found", http.StatusNotFound)
		return
	}
	handleKPIHTMLError(w, logger, "htmlpage kpi triage detail failed", "failed to load triage summary", err)
}

// ServeKPITriageDetail serves GET /kpi/triage/{id}.
func (h *Handler) ServeKPITriageDetail(w http.ResponseWriter, r *http.Request) {
	if h.KPI == nil || h.KPI.Pool == nil {
		http.Error(w, "kpi pages unavailable", http.StatusServiceUnavailable)
		return
	}
	groupID, err := uuid.Parse(strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		http.Error(w, "invalid report group id", http.StatusBadRequest)
		return
	}
	q, err := parseRawQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), kpiQueryTimeout)
	defer cancel()

	now := h.KPI.NowTime()
	sq := kpi.ParseKPIQuery(q, now, kpi.AllowlistOptions{DefaultWindow: kpi.Window30d})
	kpiSyncQuery(q, sq.Filters)
	q.Set("window", nonEmpty(sq.Filters.Window, kpi.Window30d))

	detail, err := h.KPI.QueryTriageSummaryByGroup(ctx, groupID)
	if err != nil {
		writeKPITriageDetailError(w, h.Logger, err)
		return
	}
	html, err := RenderKPITriageDetail(BuildKPITriageDetailPage(h.Site, detail, q, sq.Notices, now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi triage detail render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeKPIHTML(w, html)
}
