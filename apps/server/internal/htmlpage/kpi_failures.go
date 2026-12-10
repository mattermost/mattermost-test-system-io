package htmlpage

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

const (
	kpiFailuresPath      = "/kpi/failures"
	kpiFailuresHitsLabel = "hit"
	kpiFailuresCauseMax  = 3
)

var kpiFailuresSorts = []KPIFilterOption{
	{Value: kpi.SortOccurrencesDesc, Label: "Most hits"},
	{Value: kpi.SortRateDesc, Label: "Highest failure rate"},
	{Value: kpi.SortTrendDesc, Label: "Fastest rising (14d)"},
	{Value: kpi.SortLastSeenDesc, Label: "Most recently seen"},
	{Value: kpi.SortNameAsc, Label: "Pattern name A–Z"},
}

var kpiFailuresFormParams = append(slices.Clone(kpiPersistentParams), "state", "error_type", "token", "q", "sort", "limit")

// KPIFailuresCard is one of the four pattern summary cards.
type KPIFailuresCard struct {
	Title string
	Value string
	Hint  string
	Class string
}

// KPIFailuresCause is one likely shared root cause card; Href toggles its token filter.
type KPIFailuresCause struct {
	Label   string
	Href    string
	Active  bool
	Hits    string
	Spread  string
	Members []string
	Sample  string
}

// KPIFailuresChip is one error-type filter link.
type KPIFailuresChip struct {
	Label  string
	Count  string
	Href   string
	Active bool
}

// KPIFailuresClear is one removable active-filter link.
type KPIFailuresClear struct {
	Label string
	Href  string
}

// KPIFailuresRow is one recurring failure pattern row.
type KPIFailuresRow struct {
	Category     string
	StateLabel   string
	StateClass   string
	Summary      string
	Href         string
	Meta         string
	Hits         string
	HitsSub      string
	Spread       string
	Spark        SparklineData
	TrendLabel   string
	TrendClass   string
	Hits14d      string
	VerdictLabel string
	VerdictClass string
	LastISO      string
	LastRel      string
}

// KPIFailuresPage is the view model for GET /kpi/failures.
type KPIFailuresPage struct {
	Site  SiteInfo
	Title string

	Chrome   KPIChrome
	Notices  []string
	Subtitle string

	Cards  []KPIFailuresCard
	Causes []KPIFailuresCause

	Path        string
	Tabs        []KPINavLink
	Chips       []KPIFailuresChip
	Clears      []KPIFailuresClear
	SortOptions []KPIFilterOption
	Limits      []KPIFilterOption
	SearchQuery string
	SearchHides []KPIHiddenParam
	SortHides   []KPIHiddenParam
	LimitHides  []KPIHiddenParam
	ClearQuery  string

	Rows       []KPIFailuresRow
	TotalText  string
	EmptyQuery bool
	Pager      KPICursorPager
}

func kpiFailuresAllowedSorts() []string {
	out := []string{kpi.SortCountDesc}
	for _, o := range kpiFailuresSorts {
		out = append(out, o.Value)
	}
	return out
}

func kpiFailuresHidden(q url.Values, skip string) []KPIHiddenParam {
	var out []KPIHiddenParam
	for _, k := range kpiFailuresFormParams {
		if k == skip {
			continue
		}
		if v := q.Get(k); v != "" {
			out = append(out, KPIHiddenParam{Name: k, Value: v})
		}
	}
	return out
}

func kpiFailuresActiveCount(s kpi.FailuresIndexSummary) int {
	return s.ActiveCount + s.ResurfacedCount
}

func kpiFailuresRedirectState(q url.Values, s kpi.FailuresIndexSummary) string {
	state := q.Get("state")
	switch {
	case state == kpi.FailuresTabNew && s.HistoryTooShort:
		return kpi.FailuresTabActive
	case state != "" || kpiFailuresActiveCount(s) > 0:
		return ""
	case !s.HistoryTooShort && s.NewCount > 0:
		return kpi.FailuresTabNew
	case s.RisingCount > 0:
		return kpi.FailuresTabRising
	case s.DormantCount > 0:
		return kpi.FailuresTabDormant
	}
	return ""
}

func redirectKPIFailuresState(w http.ResponseWriter, r *http.Request, q url.Values, state string) {
	target := kpiQueryWith(kpiFailuresPath, q, "state", state, "cursor", "")
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func kpiFailuresTrend(direction string) (label, class string) {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case "new":
		return "New", "kpi-trend-new"
	case "rising":
		return "Rising", "kpi-trend-rising"
	case "falling":
		return "Falling", "kpi-trend-falling"
	}
	return nonEmpty(strings.TrimSpace(direction), "Steady"), "kpi-trend-steady"
}

func kpiFailureSummaryText(shortSummary, normalized string) string {
	for _, s := range []string{shortSummary, normalized} {
		if t := kpi.StripLastLogLines(s); t != "" {
			return verdicts.RedactString(t)
		}
	}
	return shortSignatureLabel(nil, "")
}

func kpiFailuresCards(s kpi.FailuresIndexSummary) []KPIFailuresCard {
	resurfaced := "Still occurring"
	if s.ResurfacedCount > 0 {
		resurfaced += " · " + kpiInt(s.ResurfacedCount) + " came back after a quiet spell"
	}
	fresh := KPIFailuresCard{Title: "New this period", Value: kpiInt(s.NewCount), Hint: "Active patterns first seen in the last 14 days", Class: kpiIf(s.NewCount > 0, "kpi-trend-new", "")}
	if s.HistoryTooShort {
		fresh.Value, fresh.Hint, fresh.Class = "History too short", "Requires at least 28 days of baseline history", ""
	}
	return []KPIFailuresCard{
		{Title: "Active patterns", Value: kpiInt(kpiFailuresActiveCount(s)), Hint: resurfaced},
		{Title: "Dormant", Value: kpiInt(s.DormantCount), Hint: "Not seen lately · " + kpiInt(s.TotalSignatures) + " total patterns"},
		fresh,
		{Title: "Rising", Value: kpiInt(s.RisingCount), Hint: "More hits than the 14 days before", Class: kpiIf(s.RisingCount > 0, "kpi-trend-rising", "")},
	}
}

func kpiFailuresCauses(groups []kpi.SharedRootCauseGroup, active string, q url.Values) []KPIFailuresCause {
	out := make([]KPIFailuresCause, 0, len(groups))
	for _, g := range groups {
		on := g.Token != "" && g.Token == active
		c := KPIFailuresCause{
			Label:  verdicts.RedactString(nonEmpty(g.Label, g.Token)),
			Href:   kpiQueryWith(kpiFailuresPath, q, "token", kpiIf(on, "", g.Token)),
			Active: on,
			Hits:   kpiInt(g.TotalOccurrences) + " " + pluralWord(g.TotalOccurrences, kpiFailuresHitsLabel, "hits"),
			Spread: kpiInt(g.SignatureCount) + " " + pluralWord(g.SignatureCount, "pattern", "patterns"),
		}
		if g.DistinctTestCount > 0 {
			c.Spread += " · " + kpiInt(g.DistinctTestCount) + " " + pluralWord(g.DistinctTestCount, "test", "tests")
		}
		for _, m := range g.MemberSignatures[:min(len(g.MemberSignatures), kpiFailuresCauseMax)] {
			c.Members = append(c.Members, verdicts.RedactString(m))
		}
		if len(c.Members) == 0 {
			c.Sample = verdicts.RedactString(g.SampleSummary)
		}
		out = append(out, c)
	}
	return out
}

func kpiFailuresRows(items []kpi.RecurringFailureRow, persist url.Values, now time.Time) []KPIFailuresRow {
	rows := make([]KPIFailuresRow, 0, len(items))
	for _, f := range items {
		var meta []string
		repos := make([]string, 0, len(f.Repositories))
		for _, r := range f.Repositories {
			repos = append(repos, friendlyRepoName(r))
		}
		if len(repos) > 0 {
			meta = append(meta, strings.Join(repos, ", "))
		}
		if where := nonEmpty(shortFrameLocation(derefString(f.TopFrame)), derefString(f.ErrorClass)); where != "" {
			meta = append(meta, verdicts.RedactString(where))
		}
		spark := make([]*float64, len(f.Trend14d))
		for i, n := range f.Trend14d {
			v := float64(n)
			spark[i] = &v
		}
		row := KPIFailuresRow{
			Category: f.Category,
			Summary:  kpiFailureSummaryText(f.ShortSummary, f.NormalizedMessage),
			Meta:     strings.Join(meta, " · "),
			Hits:     kpiInt(f.OccurrenceCount),
			HitsSub:  kpiAffectedPct(f.AffectedRunPct, f.RatePer1k),
			Spread:   kpiInt(f.AffectedTestCount) + " " + pluralWord(f.AffectedTestCount, "test", "tests") + " · " + kpiInt(f.GroupCount) + " CI " + pluralWord(f.GroupCount, "run", "runs"),
			Spark:    Sparkline(spark),
			Hits14d:  kpiInt(f.Occurrences14d) + " " + pluralWord(f.Occurrences14d, kpiFailuresHitsLabel, "hits"),
		}
		row.Spark.Title = "Failures per day, last 14 days"
		row.StateLabel, row.StateClass = mapFailureStateBadge(f.State, f.QuietDays)
		row.TrendLabel, row.TrendClass = kpiFailuresTrend(f.TrendDirection)
		if f.SignatureID != "" {
			row.Href = kpiQueryWith(kpiFailuresPath+"/"+url.PathEscape(f.SignatureID), persist)
		}
		if f.LatestVerdictLabel != nil && *f.LatestVerdictLabel != "" {
			row.VerdictClass, row.VerdictLabel = kpiTestVerdict(*f.LatestVerdictLabel)
		}
		row.LastISO, row.LastRel = formatKPITimestamp(f.LastSeenAt, now)
		rows = append(rows, row)
	}
	return rows
}

// BuildKPIFailuresPage maps a FailuresIndexResponse into the page view model. q is the request
// query already synced to the sanitized scope filters; state, token, error type, search, window,
// sort and limit are synced here from the sanitized response.
func BuildKPIFailuresPage(site SiteInfo, resp kpi.FailuresIndexResponse, q url.Values, notices []string, now time.Time) KPIFailuresPage {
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
	state := nonEmpty(resp.StateFilter, kpi.FailuresTabActive)
	sortBy := nonEmpty(resp.Filters.Sort, kpi.SortOccurrencesDesc)
	window := nonEmpty(resp.Filters.Window, kpi.Window30d)
	set("state", kpiIf(state == kpi.FailuresTabActive && !q.Has("state"), "", state))
	set("error_type", resp.ErrorTypeFilter)
	set("token", resp.TokenFilter)
	set("q", resp.SearchQuery)
	set("sort", kpiIf(sortBy == kpi.SortOccurrencesDesc, "", sortBy))
	set("window", window)
	if qq.Has("limit") && resp.Filters.Limit > 0 {
		qq.Set("limit", strconv.Itoa(resp.Filters.Limit))
	}

	persist := kpiPersistentQuery(qq)
	s := resp.Summary
	page := KPIFailuresPage{
		Site:        site,
		Title:       "Failure patterns · KPIs · Test System IO",
		Chrome:      buildKPIChrome(kpiFailuresPath, qq, resp.FilterOptions.Repos, resp.FilterOptions.Platforms, resp.ComputedAt, now),
		Notices:     notices,
		Subtitle:    "Test failures grouped by error signature so one root cause shows up as one row, " + kpiWindowLabel(window) + ".",
		Cards:       kpiFailuresCards(s),
		Causes:      kpiFailuresCauses(resp.SharedRootCauses, resp.TokenFilter, qq),
		Path:        kpiFailuresPath,
		SearchQuery: resp.SearchQuery,
		SearchHides: kpiFailuresHidden(qq, "q"),
		SortHides:   kpiFailuresHidden(qq, "sort"),
		LimitHides:  kpiFailuresHidden(qq, "limit"),
		ClearQuery:  kpiQueryWith(kpiFailuresPath, qq, "q", ""),
		EmptyQuery:  resp.SearchQuery != "",
		Limits:      kpiLimitOptions(resp.Filters.Limit),
	}

	tabs := []struct {
		value, label string
		count        int
	}{
		{kpi.FailuresTabActive, "Active", kpiFailuresActiveCount(s)},
		{kpi.FailuresTabNew, "New", s.NewCount},
		{kpi.FailuresTabRising, "Rising", s.RisingCount},
		{kpi.FailuresTabDormant, "Dormant", s.DormantCount},
		{kpi.FailuresTabAll, "All", s.TotalSignatures},
	}
	for _, t := range tabs {
		if t.value == kpi.FailuresTabNew && s.HistoryTooShort {
			continue
		}
		page.Tabs = append(page.Tabs, KPINavLink{
			Label:  t.label + " (" + kpiInt(t.count) + ")",
			Href:   kpiQueryWith(kpiFailuresPath, qq, "state", t.value),
			Active: t.value == state,
		})
	}

	page.Chips = append(page.Chips, KPIFailuresChip{Label: "All types", Href: kpiQueryWith(kpiFailuresPath, qq, "error_type", ""), Active: resp.ErrorTypeFilter == ""})
	for _, c := range resp.ErrorTypeChips {
		on := c.Category == resp.ErrorTypeFilter
		page.Chips = append(page.Chips, KPIFailuresChip{
			Label:  c.Category,
			Count:  kpiInt(c.Count),
			Href:   kpiQueryWith(kpiFailuresPath, qq, "error_type", kpiIf(on, "", c.Category)),
			Active: on,
		})
	}
	if len(page.Chips) == 1 {
		page.Chips = nil
	}
	if resp.TokenFilter != "" {
		page.Clears = append(page.Clears, KPIFailuresClear{Label: "Token: " + resp.TokenFilter, Href: kpiQueryWith(kpiFailuresPath, qq, "token", "")})
	}
	if resp.ErrorTypeFilter != "" {
		page.Clears = append(page.Clears, KPIFailuresClear{Label: "Type: " + resp.ErrorTypeFilter, Href: kpiQueryWith(kpiFailuresPath, qq, "error_type", "")})
	}
	for _, o := range kpiFailuresSorts {
		o.Selected = o.Value == sortBy || (sortBy == kpi.SortCountDesc && o.Value == kpi.SortOccurrencesDesc)
		page.SortOptions = append(page.SortOptions, o)
	}

	total := resp.Page.TotalCount
	page.Rows = kpiFailuresRows(resp.Page.Items, persist, now)
	page.TotalText = kpiInt(len(page.Rows)) + " of " + kpiInt(total) + " failure " + pluralWord(total, "pattern", "patterns")
	next := ""
	if resp.Page.HasNext {
		next = derefString(resp.Page.NextCursor)
	}
	page.Pager = kpiCursorPager(kpiFailuresPath, qq, derefString(resp.Page.PrevCursor), next)
	return page
}

// ServeKPIFailures serves GET /kpi/failures.
func (h *Handler) ServeKPIFailures(w http.ResponseWriter, r *http.Request) {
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
		DefaultSort:    kpi.SortOccurrencesDesc,
		AllowedSorts:   kpiFailuresAllowedSorts(),
		WithPagination: true,
	})
	if sq.Filters.Repo != "" {
		h.KPI.ValidateRepoFilter(ctx, &sq.Filters, &sq.Notices)
	}
	kpiSyncQuery(q, sq.Filters)

	resp, err := h.KPI.QueryFailuresIndex(ctx, sq.Filters, q.Get("state"), q.Get("error_type"), q.Get("token"), q.Get("q"), sq.Cursor)
	if err != nil {
		handleKPIHTMLError(w, h.Logger, "htmlpage kpi failures failed", "failed to load failure patterns", err)
		return
	}
	if next := kpiFailuresRedirectState(q, resp.Summary); next != "" {
		redirectKPIFailuresState(w, r, q, next)
		return
	}
	notices := slices.Clone(sq.Notices)
	for _, n := range resp.Notices {
		kpi.AppendNoticeUnique(&notices, n)
	}
	html, err := RenderKPIFailures(BuildKPIFailuresPage(h.Site, resp, q, notices, now))
	if err != nil {
		if h.Logger != nil {
			h.Logger.Warn("htmlpage kpi failures render failed", slog.String("error", err.Error()))
		}
		http.Error(w, "failed to render page", http.StatusInternalServerError)
		return
	}
	writeKPIHTML(w, html)
}
