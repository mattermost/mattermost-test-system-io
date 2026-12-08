package kpi

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBuildGitHubFileURL_EscapesPathSegments(t *testing.T) {
	got := buildGitHubFileURL("mattermost/mattermost", "/tests/cart#retry.spec.ts")
	want := "https://github.com/mattermost/mattermost/blob/main/tests/cart%23retry.spec.ts"
	if got != want {
		t.Fatalf("buildGitHubFileURL = %q, want %q", got, want)
	}
	if empty := buildGitHubFileURL("mattermost/mattermost", "/"); empty != "" {
		t.Fatalf("expected empty URL for slash-only file, got %q", empty)
	}
}

func TestBuildTestDetailRunPoint_PlatformFilterOverridesGroupPlatform(t *testing.T) {
	gm := testGroupMeta{
		id:        uuid.New(),
		repo:      "mattermost/mattermost-mobile",
		stage:     "main",
		lane:      "detox-e2e",
		platform:  "android",
		commitSHA: "abcdef1234567890",
		rawBranch: "refs/heads/main",
		ghRunID:   "12345",
		ghAttempt: "1",
		createdAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}
	atts := []testAttemptRec{{platform: "ios", status: testOutcomePassed, retry: 0}}

	pt, _ := buildTestDetailRunPoint(gm, atts, "ios")
	if pt.Platform != "ios" {
		t.Fatalf("Platform under ios filter = %q, want ios", pt.Platform)
	}
	wantURL := "/reports/mattermost-mobile/main/abcdef1/detox-e2e?gh_run_id=12345&gh_run_attempt=1&platform=ios"
	if pt.ReportURL != wantURL {
		t.Fatalf("ReportURL under ios filter = %q, want %q", pt.ReportURL, wantURL)
	}

	unfiltered, _ := buildTestDetailRunPoint(gm, atts, "")
	if unfiltered.Platform != "android" {
		t.Fatalf("unfiltered Platform = %q, want android", unfiltered.Platform)
	}
}
