package htmlpage

import (
	"net/url"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func TestKPIQueryWith(t *testing.T) {
	q := url.Values{"repo": {"mattermost/desktop"}, "window": {"7d"}, "cursor": {"abc"}, "page": {"3"}, "sort": {"name_asc"}}
	tests := []struct {
		name string
		path string
		q    url.Values
		kv   []string
		want string
	}{
		{"no query", "/kpi", nil, nil, "/kpi"},
		{"change window resets cursor and page", "/kpi/flaky", q, []string{"window", "30d"}, "/kpi/flaky?repo=mattermost%2Fdesktop&sort=name_asc&window=30d"},
		{"empty value deletes", "/kpi", q, []string{"window", ""}, "/kpi?repo=mattermost%2Fdesktop&sort=name_asc"},
		{"cursor change keeps filters", "/kpi", q, []string{"cursor", "xyz"}, "/kpi?cursor=xyz&page=3&repo=mattermost%2Fdesktop&sort=name_asc&window=7d"},
		{"odd trailing key ignored", "/kpi", nil, []string{"repo"}, "/kpi"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := q.Encode()
			if got := kpiQueryWith(tc.path, tc.q, tc.kv...); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if q.Encode() != before {
				t.Fatalf("input query mutated")
			}
		})
	}
}

func TestBuildKPIChrome(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		path        string
		q           url.Values
		wantActive  string
		wantWindows int
		wantWindow  bool
		wantNav     string
		wantHidden  int
	}{
		{"overview default", "/kpi", nil, "30d", 4, true, "Overview", 0},
		{"14d shown when active", "/kpi/flaky", url.Values{"window": {"14d"}}, "14d", 5, true, "Flaky tests", 1},
		{"invalid window falls back", "/kpi/failures", url.Values{"window": {"9y"}}, "30d", 4, true, "Failure patterns", 0},
		{"detail hides window", "/kpi/failures/abc", nil, "30d", 4, false, "Failure patterns", 0},
		{"tests detail maps to flaky", "/kpi/tests/abc", nil, "30d", 4, false, "Flaky tests", 0},
		{"triage", "/kpi/triage", url.Values{"window": {"6m"}}, "6m", 4, true, "AI triage", 1},
		{"false-red is overview", "/kpi/false-red", nil, "30d", 4, true, "Overview", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := buildKPIChrome(tc.path, tc.q, nil, nil, time.Time{}, now)
			if c.ShowWindow != tc.wantWindow {
				t.Fatalf("ShowWindow = %v", c.ShowWindow)
			}
			var activeNav string
			for _, n := range c.Nav {
				if n.Active {
					if activeNav != "" {
						t.Fatalf("multiple active nav items")
					}
					activeNav = n.Label
				}
			}
			if activeNav != tc.wantNav {
				t.Fatalf("active nav = %q, want %q", activeNav, tc.wantNav)
			}
			var activeWin string
			for _, w := range c.Windows {
				if w.Active {
					activeWin = w.Label
				}
			}
			if activeWin != tc.wantActive || len(c.Windows) != tc.wantWindows {
				t.Fatalf("active window = %q of %d, want %q of %d", activeWin, len(c.Windows), tc.wantActive, tc.wantWindows)
			}
			if len(c.Hidden) != tc.wantHidden {
				t.Fatalf("hidden = %v", c.Hidden)
			}
			if c.ShowFilters || c.Freshness.ISO != "" {
				t.Fatalf("no filters/freshness expected: %+v", c)
			}
		})
	}
}

func TestBuildKPIChromePreservesFilters(t *testing.T) {
	q := url.Values{"repo": {"mattermost/desktop"}, "platform": {"ios"}, "window": {"7d"}, "cursor": {"abc"}, "sort": {"x"}}
	c := buildKPIChrome("/kpi/flaky", q, []string{"mattermost/desktop"}, []string{"ios"}, time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC), time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC))
	if got, want := c.Nav[2].Href, "/kpi/failures?platform=ios&repo=mattermost%2Fdesktop&window=7d"; got != want {
		t.Fatalf("nav href = %q, want %q", got, want)
	}
	for _, w := range c.Windows {
		switch w.Label {
		case "30d":
			if w.Href != "/kpi/flaky?platform=ios&repo=mattermost%2Fdesktop" {
				t.Fatalf("30d href = %q", w.Href)
			}
		case "90d":
			if w.Href != "/kpi/flaky?platform=ios&repo=mattermost%2Fdesktop&window=90d" {
				t.Fatalf("90d href = %q", w.Href)
			}
		}
	}
	if !c.ShowFilters || c.RepoSelected != "mattermost/desktop" || c.Repos[0].Label != "Desktop" || !c.Repos[0].Selected || c.Platforms[0].Label != "iOS" {
		t.Fatalf("filters = %+v", c)
	}
	if len(c.Hidden) != 1 || c.Hidden[0].Name != "window" {
		t.Fatalf("hidden = %+v", c.Hidden)
	}
	if c.Freshness.Rel != "2h ago" || c.Freshness.ISO == "" {
		t.Fatalf("freshness = %+v", c.Freshness)
	}
}

func TestBuildKPIChromeWindowLinksKeepStateAndSearch(t *testing.T) {
	q := url.Values{"state": {"active"}, "q": {"network"}, "window": {"7d"}, "page": {"3"}, "cursor": {"abc"}}
	c := buildKPIChrome("/kpi/failures", q, nil, nil, time.Time{}, time.Unix(0, 0))
	for _, w := range c.Windows {
		if w.Label == "90d" {
			if want := "/kpi/failures?q=network&state=active&window=90d"; w.Href != want {
				t.Fatalf("90d href = %q, want %q", w.Href, want)
			}
			return
		}
	}
	t.Fatal("no 90d link")
}

func TestKPIGradePill(t *testing.T) {
	tests := []struct {
		name      string
		in        kpi.GradeResult
		wantLabel string
		wantClass string
	}{
		{"on track", kpi.GradeResult{Status: kpi.GradeOnTrack, Label: "On track"}, "On track", kpiBadgeGood},
		{"at risk fallback", kpi.GradeResult{Status: kpi.GradeAtRisk}, "At risk", kpiBadgeWarn},
		{"off track", kpi.GradeResult{Status: kpi.GradeOffTrack, Label: "Off track"}, "Off track", kpiBadgeBad},
		{"n/a reason kept", kpi.GradeResult{Status: kpi.GradeNotApplicable, Label: "Too few runs"}, "Too few runs", kpiBadgeNeutral},
		{"unknown", kpi.GradeResult{}, "Not tracked", kpiBadgeNeutral},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := kpiGradePill(tc.in)
			if got.Label != tc.wantLabel || got.Class != tc.wantClass {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestKPICursorPager(t *testing.T) {
	q := url.Values{"repo": {"r"}, "sort": {"s"}}
	got := kpiCursorPager("/kpi/flaky", q, "", "n1")
	if got.PrevHref != "" || got.NextHref != "/kpi/flaky?cursor=n1&repo=r&sort=s" {
		t.Fatalf("got %+v", got)
	}
	if p := kpiCursorPager("/kpi", nil, "", ""); p != (KPICursorPager{}) {
		t.Fatalf("got %+v", p)
	}
}
