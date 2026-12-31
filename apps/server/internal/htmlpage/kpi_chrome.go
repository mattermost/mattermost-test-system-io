package htmlpage

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

var (
	kpiPersistentParams = []string{"app", "repo", "lane", "stage", "platform", "window"}
	kpiHiddenParams     = []string{"app", "lane", "stage", "window"}
	kpiChromeWindows    = []string{kpi.Window7d, kpi.Window30d, kpi.Window90d, kpi.Window6m}
	kpiEntityDetailPath = []string{"/kpi/tests/", "/kpi/failures/", "/kpi/triage/"}
)

// KPINavLink is one nav or window link in the shared KPI chrome.
type KPINavLink struct {
	Label  string
	Href   string
	Active bool
}

// KPIHiddenParam carries a filter through the repo/platform GET form.
type KPIHiddenParam struct {
	Name  string
	Value string
}

// KPIFreshness is the "data as of" timestamp; empty ISO hides the line.
type KPIFreshness struct {
	ISO string
	Rel string
}

// KPIChrome is the view model for the "kpi-chrome" partial.
type KPIChrome struct {
	Path             string
	Nav              []KPINavLink
	ShowWindow       bool
	Windows          []KPINavLink
	Hidden           []KPIHiddenParam
	Repos            []KPIFilterOption
	RepoSelected     string
	Platforms        []KPIFilterOption
	PlatformSelected string
	ShowFilters      bool
	Freshness        KPIFreshness
}

// KPIGradePill is the view model for the "kpi-grade-pill" partial.
type KPIGradePill struct {
	Class string
	Label string
}

// KPICursorPager is the view model for the "kpi-cursor-pager" partial.
type KPICursorPager struct {
	PrevHref string
	NextHref string
}

// kpiQueryWith returns path plus a copy of q with the given name/value pairs applied
// (empty value deletes). Changing anything other than the cursor resets cursor and page.
func kpiQueryWith(path string, q url.Values, kv ...string) string {
	out := url.Values{}
	for k, v := range q {
		out[k] = slices.Clone(v)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i] != "cursor" && kv[i] != "page" {
			out.Del("cursor")
			out.Del("page")
		}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			out.Del(kv[i])
		} else {
			out.Set(kv[i], kv[i+1])
		}
	}
	if len(out) == 0 {
		return path
	}
	return path + "?" + out.Encode()
}

func kpiPersistentQuery(q url.Values) url.Values {
	out := url.Values{}
	for _, k := range kpiPersistentParams {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			out.Set(k, v)
		}
	}
	return out
}

func kpiNavActive(path, to string, alts ...string) bool {
	for _, p := range append([]string{to}, alts...) {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

func kpiOverviewActive(path string) bool {
	switch path {
	case "/kpi", "/kpi/", "/kpi/main-pass", "/kpi/first-try", "/kpi/run-time", "/kpi/false-red":
		return true
	}
	return false
}

func kpiRelabel(opts []KPIFilterOption, label func(string) string) []KPIFilterOption {
	for i := range opts {
		opts[i].Label = label(opts[i].Value)
	}
	return opts
}

// buildKPIChrome builds the shared nav, window links, repo/platform filter and freshness
// for a v2 KPI page. q is the request query; filters are preserved across every link.
func buildKPIChrome(path string, q url.Values, repos, platforms []string, asOf, now time.Time) KPIChrome {
	persist := kpiPersistentQuery(q)
	active := persist.Get("window")
	if active != kpi.Window14d && !slices.Contains(kpiChromeWindows, active) {
		active = kpi.Window30d
		persist.Del("window")
	}
	c := KPIChrome{
		Path:             path,
		RepoSelected:     persist.Get("repo"),
		PlatformSelected: persist.Get("platform"),
		ShowWindow:       !slices.ContainsFunc(kpiEntityDetailPath, func(p string) bool { return strings.HasPrefix(path, p) }),
	}
	for _, it := range []struct {
		label, to string
		on        bool
	}{
		{"Overview", "/kpi", kpiOverviewActive(path)},
		{"Flaky tests", "/kpi/flaky", kpiNavActive(path, "/kpi/flaky", "/kpi/tests")},
		{"Failure patterns", "/kpi/failures", kpiNavActive(path, "/kpi/failures")},
		{"AI triage", "/kpi/triage", kpiNavActive(path, "/kpi/triage")},
	} {
		c.Nav = append(c.Nav, KPINavLink{Label: it.label, Href: kpiQueryWith(it.to, persist), Active: it.on})
	}
	windows := kpiChromeWindows
	if active == kpi.Window14d {
		windows = []string{kpi.Window7d, kpi.Window14d, kpi.Window30d, kpi.Window90d, kpi.Window6m}
	}
	windowBase := maps.Clone(persist)
	for _, k := range []string{"state", "q"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			windowBase.Set(k, v)
		}
	}
	for _, w := range windows {
		val := w
		if w == kpi.Window30d {
			val = ""
		}
		c.Windows = append(c.Windows, KPINavLink{Label: w, Href: kpiQueryWith(path, windowBase, "window", val), Active: w == active})
	}
	for _, k := range kpiHiddenParams {
		if v := persist.Get(k); v != "" {
			c.Hidden = append(c.Hidden, KPIHiddenParam{Name: k, Value: v})
		}
	}
	c.Repos = kpiRelabel(buildStringFilterOptions(repos, c.RepoSelected), friendlyRepoName)
	c.Platforms = kpiRelabel(buildStringFilterOptions(platforms, c.PlatformSelected), formatPlatformLabel)
	c.ShowFilters = len(repos) > 0 || len(platforms) > 0
	if !asOf.IsZero() {
		c.Freshness.ISO, c.Freshness.Rel = formatKPITimestamp(asOf, now)
	}
	return c
}

// kpiGradePill maps a grade to the shared badge classes; an empty label falls back to the status name.
func kpiGradePill(g kpi.GradeResult) KPIGradePill {
	p := KPIGradePill{Label: g.Label}
	switch g.Status {
	case kpi.GradeOnTrack:
		p.Class, p.Label = kpiBadgeGood, nonEmpty(p.Label, "On track")
	case kpi.GradeAtRisk:
		p.Class, p.Label = kpiBadgeWarn, nonEmpty(p.Label, "At risk")
	case kpi.GradeOffTrack:
		p.Class, p.Label = kpiBadgeBad, nonEmpty(p.Label, "Off track")
	default:
		p.Class, p.Label = kpiBadgeNeutral, nonEmpty(p.Label, "Not tracked")
	}
	return p
}

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func kpiPagePager(path string, q url.Values, page int, hasNext bool) KPICursorPager {
	var p KPICursorPager
	if page > 1 {
		p.PrevHref = kpiQueryWith(path, q, "cursor", "", "page", strconv.Itoa(page-1))
	}
	if hasNext {
		p.NextHref = kpiQueryWith(path, q, "cursor", "", "page", strconv.Itoa(max(page, 1)+1))
	}
	return p
}

func kpiCursorPager(path string, q url.Values, prev, next string) KPICursorPager {
	var p KPICursorPager
	if prev != "" {
		p.PrevHref = kpiQueryWith(path, q, "cursor", prev)
	}
	if next != "" {
		p.NextHref = kpiQueryWith(path, q, "cursor", next)
	}
	return p
}
