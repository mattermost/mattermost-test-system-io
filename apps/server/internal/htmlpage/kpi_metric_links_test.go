package htmlpage

import (
	"net/url"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func TestBuildKPIMetricPage_ReportsLinksKeepPlatformAndWindow(t *testing.T) {
	tests := []struct {
		name         string
		platform     string
		window       string
		query        url.Values
		wantPlatform string
		wantWindow   string
	}{
		{"default window", "", "", url.Values{}, "", kpi.Window30d},
		{"platform with default window", "ios", kpi.Window30d, url.Values{"platform": {"ios"}}, "ios", kpi.Window30d},
		{"platform with requested window", "ios", kpi.Window90d, url.Values{"platform": {"ios"}, "window": {kpi.Window90d}}, "ios", kpi.Window90d},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := mdSeededResponse(kpi.MetricMainPassRate, "main-pass")
			resp.Filters.Platform = tc.platform
			resp.Filters.Window = tc.window
			page := BuildKPIMetricPage(SiteInfo{}, resp, "main-pass", tc.query, nil, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))

			links := map[string]string{"footer": page.ReportsLink}
			for _, row := range append(page.Lanes.Rows, page.PerfectLanes.Rows...) {
				links["lane "+row.Lane] = row.LaneHref
			}
			if len(links) != 4 {
				t.Fatalf("links = %v, want the footer and 3 lanes", links)
			}
			for name, href := range links {
				u, err := url.Parse(href)
				if err != nil {
					t.Fatalf("%s link %q: %v", name, href, err)
				}
				if got := u.Query().Get("platform"); got != tc.wantPlatform {
					t.Errorf("%s link platform = %q, want %q (%s)", name, got, tc.wantPlatform, href)
				}
				if got := u.Query().Get("window"); got != tc.wantWindow {
					t.Errorf("%s link window = %q, want %q (%s)", name, got, tc.wantWindow, href)
				}
			}
		})
	}
}
