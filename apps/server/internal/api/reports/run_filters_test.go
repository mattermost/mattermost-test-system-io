package reports

import (
	"net/url"
	"strings"
	"testing"
)

func TestRunFilterParams_StaleRollupFallsBackToSummary(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RunFilterParams{Status: runStatusFailed}.AppendSQL(&b, &args, "rg")
	sqlStr := b.String()

	for _, needle := range []string{
		"rg.kpi_rollups_refreshed_at IS NOT NULL AND rg.kpi_rollups_version >= rg.kpi_summary_version",
		"rg.kpi_rollups_refreshed_at IS NULL OR rg.kpi_rollups_version < rg.kpi_summary_version OR NOT EXISTS",
		"rg.test_stats_json->>'failed'",
		"rg.test_stats_json->>'Failed'",
	} {
		if !strings.Contains(sqlStr, needle) {
			t.Fatalf("failed SQL missing freshness guard %q:\n%s", needle, sqlStr)
		}
	}
}

func TestRunFilterParams_AppendHavingSQL(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RunFilterParams{
		Event:   RunStagePR,
		Status:  runStatusFailed,
		Cause:   "flaky_rerun",
		Lane:    "smoke",
		Window:  "30d",
		Settled: true,
	}.AppendHavingSQL(&b, &args, "rg")
	sqlStr := b.String()

	for _, needle := range []string{
		"HAVING BOOL_OR(rg.stage = $1)",
		"BOOL_OR(rg.name = $2)",
		"BOOL_OR((",
		"kpi_group_rollups gr",
		"r2.gh_pr_number = gr.gh_pr_number",
	} {
		if !strings.Contains(sqlStr, needle) {
			t.Fatalf("AppendHavingSQL missing %q:\n%s", needle, sqlStr)
		}
	}

	b.Reset()
	args = nil
	RunFilterParams{Status: runStatusPassed}.AppendHavingSQL(&b, &args, "rg")
	if !strings.Contains(b.String(), "NOT BOOL_OR(") {
		t.Fatalf("status=passed HAVING must negate BOOL_OR across run groups: %s", b.String())
	}
}

func TestParseRunFilterParams_Platform(t *testing.T) {
	f, notices := ParseRunFilterParamsWithNotices(url.Values{"platform": {" iOS "}})
	if f.Platform != "ios" || !f.Active() || len(notices) != 0 {
		t.Fatalf("valid platform parse = (%+v, %v), want ios with 0 notices", f, notices)
	}

	fAll, allNotices := ParseRunFilterParamsWithNotices(url.Values{"platform": {"ALL"}})
	if fAll.Platform != "" || fAll.Active() || len(allNotices) != 0 {
		t.Fatalf("all platform parse = (%+v, %v), want empty with 0 notices", fAll, allNotices)
	}

	fBad, badNotices := ParseRunFilterParamsWithNotices(url.Values{"platform": {"bad\x00plat"}})
	if fBad.Platform != "" || len(badNotices) != 1 {
		t.Fatalf("control-char platform = (%+v, %v), want cleared with 1 notice", fBad, badNotices)
	}

	fLong, longNotices := ParseRunFilterParamsWithNotices(url.Values{"platform": {strings.Repeat("a", maxRunPlatformLen+1)}})
	if fLong.Platform != "" || len(longNotices) != 1 {
		t.Fatalf("oversize platform = (%+v, %v), want cleared with 1 notice", fLong, longNotices)
	}
}

func TestRunFilterParams_PlatformRedAndCauseSQL(t *testing.T) {
	params := RunFilterParams{
		Event:    RunStagePR,
		Status:   runStatusFailed,
		Cause:    "flaky_rerun",
		Platform: "ios",
		Settled:  true,
	}

	for _, tc := range []struct {
		name string
		gen  func(*strings.Builder, *[]any)
	}{
		{
			name: "AppendSQL",
			gen: func(b *strings.Builder, args *[]any) {
				params.AppendSQL(b, args, "rg")
			},
		},
		{
			name: "AppendHavingSQL",
			gen: func(b *strings.Builder, args *[]any) {
				params.AppendHavingSQL(b, args, "rg")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			args := []any{}
			tc.gen(&b, &args)
			sqlStr := b.String()

			if strings.Contains(sqlStr, "gr.is_all_platforms = true") {
				t.Fatalf("%s with platform=ios must not query gr.is_all_platforms = true:\n%s", tc.name, sqlStr)
			}
			for _, needle := range []string{
				"gr.is_all_platforms = false",
				"lower(gr.platform) = $2",
				"lower(COALESCE(NULLIF(r.platform, ''), NULLIF(rg.platform, ''), '')) = $2",
				"lower(COALESCE(rg.platform, '')) = $2",
				"gr.is_red = true",
				"r2.gh_pr_number = gr.gh_pr_number",
				"r.failed_cases > 0",
			} {
				if !strings.Contains(sqlStr, needle) {
					t.Fatalf("%s missing %q:\n%s", tc.name, needle, sqlStr)
				}
			}
			if len(args) < 2 || args[0] != RunStagePR || args[1] != "ios" {
				t.Fatalf("%s unexpected leading args: %v", tc.name, args)
			}
		})
	}

	var b strings.Builder
	var args []any
	RunFilterParams{Status: runStatusPassed, Platform: "ios"}.AppendHavingSQL(&b, &args, "rg")
	passedSQL := b.String()
	if !strings.Contains(passedSQL, "NOT BOOL_OR(") || !strings.Contains(passedSQL, "gr.is_all_platforms = false") {
		t.Fatalf("status=passed with platform=ios HAVING missing platform-scoped negation:\n%s", passedSQL)
	}

	b.Reset()
	args = nil
	RunFilterParams{Platform: " Linux-ARM64 "}.AppendSQL(&b, &args, "rg")
	if len(args) != 1 || args[0] != "linux-arm64" {
		t.Fatalf("AppendSQL direct Platform normalization args = %v, want [linux-arm64]", args)
	}
	b.Reset()
	args = nil
	RunFilterParams{Platform: " Linux-ARM64 "}.AppendHavingSQL(&b, &args, "rg")
	if len(args) != 1 || args[0] != "linux-arm64" {
		t.Fatalf("AppendHavingSQL direct Platform normalization args = %v, want [linux-arm64]", args)
	}
}
