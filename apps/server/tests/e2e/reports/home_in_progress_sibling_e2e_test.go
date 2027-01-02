//go:build e2e
// +build e2e

package reportse2e

import (
	"slices"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestHomeStatusFilterExcludesRunsWithInProgressSibling(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	base := time.Now().UTC().Add(-time.Hour)

	runs := []struct {
		id          string
		failed      int
		flaky       bool
		liveSibling string
	}{
		{id: "passed-live", liveSibling: pagingRepo},
		{id: "flaky-live", flaky: true, liveSibling: pagingRepo},
		{id: "failed-live", failed: 1, liveSibling: pagingRepo},
		{id: "passed-done"},
		{id: "flaky-done", flaky: true},
		{id: "passed-live-elsewhere", liveSibling: "paging-owner/another-repo"},
	}
	for i, r := range runs {
		at := base.Add(-time.Duration(i) * time.Minute)
		insertProjectedGroup(t, env, "shard-a", "full", r.id, "abcdef0123456789abcdef0123456789abcdef01", at, 3, r.failed)
		if r.flaky {
			if _, err := env.Pool.Exec(ctx, `
				UPDATE report_groups SET test_stats_json = jsonb_set(test_stats_json, '{Flaky}', '1') WHERE gh_run_id = $1
			`, r.id); err != nil {
				t.Fatalf("mark %s flaky: %v", r.id, err)
			}
		}
		if r.liveSibling == "" {
			continue
		}
		insertProjectedGroup(t, env, "shard-b", "full", r.id, "abcdef0123456789abcdef0123456789abcdef01", at, 0, 0)
		if _, err := env.Pool.Exec(ctx, `
			UPDATE report_groups
			   SET status = 'in_progress', orchestration_json = '{"status":"in_progress"}', repository = $2
			 WHERE gh_run_id = $1 AND name = 'shard-b'
		`, r.id, r.liveSibling); err != nil {
			t.Fatalf("mark %s sibling in progress: %v", r.id, err)
		}
	}

	tests := []struct {
		status string
		want   []string
	}{
		{"passed", []string{"passed-done", "flaky-done", "passed-live-elsewhere"}},
		{"flaky", []string{"flaky-done"}},
		{"failed", []string{"failed-live"}},
		{"", []string{"passed-live", "flaky-live", "failed-live", "passed-done", "flaky-done", "passed-live-elsewhere"}},
	}
	for _, tc := range tests {
		t.Run("status="+tc.status, func(t *testing.T) {
			var got []string
			for offset := range len(runs) {
				page, err := reports.LoadHomePageDataWithRuleFiltered(ctx, env.Pool, 1, offset, pagingRepo, "branch:main-master",
					reports.RunFilterParams{Status: tc.status}, teststatus.RuleLegacy)
				if err != nil {
					t.Fatalf("offset %d: %v", offset, err)
				}
				if page.Total != len(tc.want) {
					t.Errorf("offset %d: total = %d, want %d", offset, page.Total, len(tc.want))
				}
				for _, r := range page.Static {
					got = append(got, r.GHRunID)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("runs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHomeStatusFilterScopesInProgressSiblingToPlatform(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	base := time.Now().UTC().Add(-time.Hour)

	runs := []struct {
		id           string
		flaky        bool
		livePlatform string
	}{
		{id: "passed-android-live", livePlatform: "android"},
		{id: "flaky-android-live", flaky: true, livePlatform: "android"},
		{id: "passed-ios-live", livePlatform: "ios"},
		{id: "flaky-ios-live", flaky: true, livePlatform: "ios"},
		{id: "passed-done"},
	}
	for i, r := range runs {
		at := base.Add(-time.Duration(i) * time.Minute)
		insertProjectedGroup(t, env, "ios-done", "full", r.id, "abcdef0123456789abcdef0123456789abcdef01", at, 3, 0)
		flaky := 0
		if r.flaky {
			flaky = 1
		}
		if _, err := env.Pool.Exec(ctx, `
			UPDATE report_groups
			   SET platform = 'ios', test_stats_json = jsonb_set(test_stats_json, '{Flaky}', to_jsonb($2::int))
			 WHERE gh_run_id = $1
		`, r.id, flaky); err != nil {
			t.Fatalf("set %s platform: %v", r.id, err)
		}
		if r.livePlatform == "" {
			continue
		}
		insertProjectedGroup(t, env, "live", "full", r.id, "abcdef0123456789abcdef0123456789abcdef01", at, 0, 0)
		if _, err := env.Pool.Exec(ctx, `
			UPDATE report_groups
			   SET status = 'in_progress', orchestration_json = '{"status":"in_progress"}', platform = $2
			 WHERE gh_run_id = $1 AND name = 'live'
		`, r.id, r.livePlatform); err != nil {
			t.Fatalf("mark %s sibling in progress: %v", r.id, err)
		}
	}

	tests := []struct {
		platform string
		status   string
		want     []string
	}{
		{"ios", "passed", []string{"passed-android-live", "flaky-android-live", "passed-done"}},
		{" iOS ", "flaky", []string{"flaky-android-live"}},
		{"android", "passed", nil},
		{"", "passed", []string{"passed-done"}},
	}
	for _, tc := range tests {
		t.Run("platform="+tc.platform+"&status="+tc.status, func(t *testing.T) {
			page, err := reports.LoadHomePageDataWithRuleFiltered(ctx, env.Pool, 10, 0, pagingRepo, "branch:main-master",
				reports.RunFilterParams{Status: tc.status, Platform: tc.platform}, teststatus.RuleLegacy)
			if err != nil {
				t.Fatalf("load home: %v", err)
			}
			var got []string
			for _, r := range page.Static {
				got = append(got, r.GHRunID)
			}
			if page.Total != len(tc.want) || !slices.Equal(got, tc.want) {
				t.Errorf("total = %d, runs = %v, want %v", page.Total, got, tc.want)
			}
		})
	}
}
