package kpi

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParseRawQueryPermissive_MalformedEscapes(t *testing.T) {
	q, notices := ParseRawQueryPermissive("window=%ZZ&repo=mattermost/mattermost&bad=%E0%A4")
	if len(notices) == 0 {
		t.Fatal("expected notices for malformed query pairs")
	}
	if got := q.Get("repo"); got != "mattermost/mattermost" {
		t.Fatalf("repo = %q, want mattermost/mattermost", got)
	}
	if got := q.Get("window"); got != "" {
		t.Fatalf("malformed window should be dropped, got %q", got)
	}
}

func TestParseKPIQuery_AllowlistAndSafeFallbacks(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	opts := AllowlistOptions{
		DefaultWindow:    Window30d,
		DefaultSort:      "impact_desc",
		AllowedSorts:     []string{"impact_desc", SortFlakeRateDesc},
		AllowedPlatforms: []string{"web", "ios", "android"},
		WithPagination:   true,
	}

	// Valid 6m window + valid repo normalization + valid limit/cursor.
	tok, err := EncodeCursor(testKeysetCursor{Score: 10, ID: "abc", Ts: 1})
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	q := url.Values{
		"window":   {Window6m},
		"repo":     {" mattermost/mattermost-mobile.git "},
		"platform": {"ios"},
		"sort":     {SortFlakeRateDesc},
		"limit":    {"50"},
		"cursor":   {tok},
	}
	res := ParseKPIQuery(q, now, opts)
	if len(res.Notices) != 0 {
		t.Fatalf("unexpected notices: %v", res.Notices)
	}
	if res.Filters.Window != Window6m || res.Filters.WindowDays != 180 {
		t.Fatalf("window = %s (%d), want 6m (180)", res.Filters.Window, res.Filters.WindowDays)
	}
	if res.Filters.Repo != "mattermost/mattermost-mobile" || res.Filters.Platform != "ios" ||
		res.Filters.Sort != SortFlakeRateDesc || res.Filters.Limit != 50 || res.Cursor != tok {
		t.Fatalf("unexpected sanitized result: %+v", res)
	}

	// Invalid values fall back cleanly with notices (no panic, no error).
	badQ := url.Values{
		"window":   {"999d"},
		"stage":    {"bogus"},
		"platform": {"bad\x00plat"},
		"sort":     {"drop_table"},
		"limit":    {"500"},
		"cursor":   {"!!!invalid!!!"},
		"app":      {"bad\x00app"},
		"lane":     {strings.Repeat("x", 300)},
	}
	badRes := ParseKPIQuery(badQ, now, opts)
	if len(badRes.Notices) != 8 {
		t.Fatalf("expected 8 notices, got %d: %v", len(badRes.Notices), badRes.Notices)
	}
	if badRes.Filters.Window != Window30d || badRes.Filters.WindowDays != 30 {
		t.Fatalf("fallback window = %s (%d), want 30d (30)", badRes.Filters.Window, badRes.Filters.WindowDays)
	}
	if badRes.Filters.Sort != "impact_desc" || badRes.Filters.Limit != MaxKeysetLimit || badRes.Cursor != "" ||
		badRes.Filters.Stage != "" || badRes.Filters.Platform != "" || badRes.Filters.App != "" || badRes.Filters.Lane != "" {
		t.Fatalf("unexpected fallback fields: %+v", badRes)
	}

	// Non-positive or non-numeric limit defaults to 25.
	lowLim := ParseKPIQuery(url.Values{"limit": {"-5"}}, now, opts)
	if lowLim.Filters.Limit != DefaultKeysetLimit || len(lowLim.Notices) != 1 {
		t.Fatalf("negative limit = %+v", lowLim)
	}
	nanLim := ParseKPIQuery(url.Values{"limit": {"abc"}}, now, opts)
	if nanLim.Filters.Limit != DefaultKeysetLimit || len(nanLim.Notices) != 1 {
		t.Fatalf("non-numeric limit = %+v", nanLim)
	}

	// When AllowedSorts is empty, non-empty sort is cleared to DefaultSort with a notice.
	noSortOpts := AllowlistOptions{DefaultWindow: Window30d}
	noSortRes := ParseKPIQuery(url.Values{"sort": {"evil_sort"}}, now, noSortOpts)
	if noSortRes.Filters.Sort != "" || len(noSortRes.Notices) != 1 {
		t.Fatalf("empty AllowedSorts with empty DefaultSort = %+v, want Sort=\"\" and 1 notice", noSortRes)
	}
	defaultSortOpts := AllowlistOptions{DefaultWindow: Window30d, DefaultSort: SortCreatedDesc}
	defaultSortRes := ParseKPIQuery(url.Values{"sort": {"evil_sort"}}, now, defaultSortOpts)
	if defaultSortRes.Filters.Sort != SortCreatedDesc || len(defaultSortRes.Notices) != 1 {
		t.Fatalf("empty AllowedSorts with DefaultSort = %+v, want Sort=%q and 1 notice", defaultSortRes, SortCreatedDesc)
	}

	// "all" / "ALL" platform normalizes silently to "" (no notice); custom platforms stay scoped (never widened to "").
	allPlatRes := ParseKPIQuery(url.Values{"platform": {allAlias}}, now, AllowlistOptions{AllowedPlatforms: DefaultAllowedPlatforms})
	if allPlatRes.Filters.Platform != "" || len(allPlatRes.Notices) != 0 {
		t.Fatalf("platform=all -> %+v, want Platform=\"\" and 0 notices", allPlatRes)
	}
	upperAllPlatRes := ParseKPIQuery(url.Values{"platform": {"ALL"}}, now, AllowlistOptions{AllowedPlatforms: DefaultAllowedPlatforms})
	if upperAllPlatRes.Filters.Platform != "" || len(upperAllPlatRes.Notices) != 0 {
		t.Fatalf("platform=ALL -> %+v, want Platform=\"\" and 0 notices", upperAllPlatRes)
	}
	customPlatRes := ParseKPIQuery(url.Values{"platform": {"Linux-ARM64"}}, now, AllowlistOptions{AllowedPlatforms: DefaultAllowedPlatforms})
	if customPlatRes.Filters.Platform != "linux-arm64" || len(customPlatRes.Notices) != 0 {
		t.Fatalf("platform=Linux-ARM64 -> %+v, want Platform=\"linux-arm64\" and 0 notices", customPlatRes)
	}

	// "all" / "ALL" repo normalizes silently to "" (no notice); other repos pass through unchanged for Store validation.
	allRepoRes := ParseKPIQuery(url.Values{"repo": {allAlias}}, now, AllowlistOptions{})
	if allRepoRes.Filters.Repo != "" || len(allRepoRes.Notices) != 0 {
		t.Fatalf("repo=all -> %+v, want Repo=\"\" and 0 notices", allRepoRes)
	}
	upperAllRepoRes := ParseKPIQuery(url.Values{"repo": {"ALL"}}, now, AllowlistOptions{})
	if upperAllRepoRes.Filters.Repo != "" || len(upperAllRepoRes.Notices) != 0 {
		t.Fatalf("repo=ALL -> %+v, want Repo=\"\" and 0 notices", upperAllRepoRes)
	}
	unknownRepoRes := ParseKPIQuery(url.Values{"repo": {"unknown/repo"}}, now, AllowlistOptions{})
	if unknownRepoRes.Filters.Repo != "unknown/repo" || len(unknownRepoRes.Notices) != 0 {
		t.Fatalf("repo=unknown/repo -> %+v, want Repo=\"unknown/repo\" and 0 notices", unknownRepoRes)
	}

	// Mixed-case repo .git trimming preserves case.
	mixedRepoRes := ParseKPIQuery(url.Values{"repo": {" Mattermost/Mattermost-Mobile.git "}}, now, AllowlistOptions{})
	if mixedRepoRes.Filters.Repo != "Mattermost/Mattermost-Mobile" || len(mixedRepoRes.Notices) != 0 {
		t.Fatalf("mixed repo = %+v, want Mattermost/Mattermost-Mobile and 0 notices", mixedRepoRes)
	}

	// Multi-byte UTF-8 rune count boundary: 64 runes (app/platform) & 256 runes (repo/lane) must pass.
	okUnicode := url.Values{
		"app":      {strings.Repeat("é", 64)},
		"repo":     {strings.Repeat("é", 256)},
		"lane":     {strings.Repeat("é", 256)},
		"platform": {strings.Repeat("é", 64)},
	}
	okUniRes := ParseKPIQuery(okUnicode, now, AllowlistOptions{})
	if len(okUniRes.Notices) != 0 || okUniRes.Filters.App == "" || okUniRes.Filters.Repo == "" || okUniRes.Filters.Lane == "" || okUniRes.Filters.Platform == "" {
		t.Fatalf("expected 64/256 Unicode runes to pass cleanly, got %+v", okUniRes)
	}

	// Over-limit Unicode runes, NUL bytes, and invalid UTF-8 bytes must be cleared with notices.
	for _, tc := range []struct {
		name string
		q    url.Values
	}{
		{"long_unicode_app", url.Values{"app": {strings.Repeat("é", 65)}}},
		{"long_unicode_repo", url.Values{"repo": {strings.Repeat("é", 257)}}},
		{"long_unicode_lane", url.Values{"lane": {strings.Repeat("é", 257)}}},
		{"long_unicode_platform", url.Values{"platform": {strings.Repeat("é", 65)}}},
		{"nul_app", url.Values{"app": {"matter\x00most"}}},
		{"nul_repo", url.Values{"repo": {"mattermost/repo\x00"}}},
		{"nul_lane", url.Values{"lane": {"e2e\x00-pr"}}},
		{"nul_platform", url.Values{"platform": {"ios\x00"}}},
		{"invalid_utf8_app", url.Values{"app": {"app\xff"}}},
		{"invalid_utf8_repo", url.Values{"repo": {"mattermost/repo\xff"}}},
		{"invalid_utf8_lane", url.Values{"lane": {"lane\xff"}}},
		{"invalid_utf8_platform", url.Values{"platform": {"plat\xff"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseKPIQuery(tc.q, now, AllowlistOptions{})
			if len(got.Notices) == 0 {
				t.Fatalf("%s: expected notice for invalid/oversized filter, got none", tc.name)
			}
			if got.Filters.App != "" || got.Filters.Repo != "" || got.Filters.Lane != "" || got.Filters.Platform != "" {
				t.Fatalf("%s: expected cleared filters, got %+v", tc.name, got.Filters)
			}
		})
	}
}

func TestSanitizeSearchQuery_ControlCharNotice(t *testing.T) {
	var cleanNotices []string
	if got := SanitizeSearchQuery("login", 128, &cleanNotices); got != "login" || len(cleanNotices) != 0 {
		t.Fatalf("clean query = (%q, %v), want (\"login\", nil)", got, cleanNotices)
	}

	var ctrlNotices []string
	if got := SanitizeSearchQuery("lo\tgin", 128, &ctrlNotices); got != "login" || len(ctrlNotices) != 1 {
		t.Fatalf("control-char query = (%q, %v), want (\"login\", [notice])", got, ctrlNotices)
	}
}
