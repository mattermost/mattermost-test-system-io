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

func TestParseRunFilterParamsWithNotices(t *testing.T) {
	validQ, _ := url.ParseQuery("event=pr&status=failed&cause=flaky_rerun&lane=+desktop-main+")
	f, notices := ParseRunFilterParamsWithNotices(validQ)
	if f.Event != "pr" || f.Status != "failed" || f.Cause != "flaky_rerun" || f.Lane != "desktop-main" || len(notices) != 0 {
		t.Fatalf("valid parse = (%+v, %v), want pr/failed/flaky_rerun/desktop-main with 0 notices", f, notices)
	}

	badQ, _ := url.ParseQuery("event=bogus&status=nope&cause=weird&lane=" + strings.Repeat("x", 257))
	fBad, badNotices := ParseRunFilterParamsWithNotices(badQ)
	if fBad.Active() {
		t.Fatalf("expected inactive filters on bogus values, got %+v", fBad)
	}
	if len(badNotices) != 4 {
		t.Fatalf("expected 4 fallback notices, got %v", badNotices)
	}

	nulQ := url.Values{"lane": {"bad\x00lane"}}
	fNul, nulNotices := ParseRunFilterParamsWithNotices(nulQ)
	if fNul.Lane != "" || len(nulNotices) != 1 {
		t.Fatalf("expected cleared lane with 1 notice on NUL byte, got (%+v, %v)", fNul, nulNotices)
	}

	for _, tc := range []struct {
		name string
		lane string
	}{
		{name: "bell", lane: "bad\x07lane"},
		{name: "escape", lane: "bad\x1blane"},
		{name: "del", lane: "bad\x7flane"},
		{name: "interior_newline", lane: "bad\nlane"},
	} {
		fCtrl, ctrlNotices := ParseRunFilterParamsWithNotices(url.Values{"lane": {tc.lane}})
		if fCtrl.Lane != "" || len(ctrlNotices) != 1 {
			t.Fatalf("%s: expected cleared lane with 1 notice, got (%+v, %v)", tc.name, fCtrl, ctrlNotices)
		}
	}

	utf8Q := url.Values{"lane": {"  release-10.0-café  "}}
	fUTF8, utf8Notices := ParseRunFilterParamsWithNotices(utf8Q)
	if fUTF8.Lane != "release-10.0-café" || len(utf8Notices) != 0 {
		t.Fatalf("expected trimmed valid UTF-8 lane with 0 notices, got (%+v, %v)", fUTF8, utf8Notices)
	}
}

func TestRunFilterParamsLaneAppendSQL(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RunFilterParams{Event: RunStageMain, Lane: "mobile-main-detox-ios"}.AppendSQL(&b, &args, "report_groups")
	wantSQL := " AND report_groups.stage = $1 AND report_groups.name = $2"
	if b.String() != wantSQL {
		t.Fatalf("sql = %q, want %q", b.String(), wantSQL)
	}
	if len(args) != 2 || args[0] != RunStageMain || args[1] != "mobile-main-detox-ios" {
		t.Fatalf("args = %v, want [main mobile-main-detox-ios]", args)
	}
}

func TestRunFilterParamsStatusFailedAndFlakySQL(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RunFilterParams{Event: RunStagePR, Status: runStatusFailed}.AppendSQL(&b, &args, "report_groups")
	sqlStr := b.String()
	for _, needle := range []string{
		"kpi_group_rollups gr",
		"gr.is_red = true",
		"->>'Failed'",
		"->>'failed'",
	} {
		if !strings.Contains(sqlStr, needle) {
			t.Fatalf("failed SQL missing %q: %s", needle, sqlStr)
		}
	}

	b.Reset()
	args = nil
	RunFilterParams{Status: runStatusFlaky}.AppendSQL(&b, &args, "report_groups")
	flakySQL := b.String()
	for _, needle := range []string{"->>'Flaky'", "->>'flaky'"} {
		if !strings.Contains(flakySQL, needle) {
			t.Fatalf("flaky SQL missing %q: %s", needle, flakySQL)
		}
	}

	// V2: window + settled predicates and parsing.
	fV2, noticesV2 := ParseRunFilterParamsWithNotices(url.Values{
		"event":   {"pr"},
		"status":  {"failed"},
		"window":  {"30d"},
		"settled": {"1"},
	})
	if fV2.Window != "30d" || !fV2.Settled || len(noticesV2) != 0 {
		t.Fatalf("unexpected V2 ParseRunFilterParamsWithNotices: %+v notices=%v", fV2, noticesV2)
	}
	b.Reset()
	args = nil
	fV2.AppendSQL(&b, &args, "report_groups")
	v2SQL := b.String()
	for _, needle := range []string{
		"AT TIME ZONE 'UTC')::date >=",
		"gr.group_created_at <",
		"kpi_e2e_lanes",
	} {
		if !strings.Contains(v2SQL, needle) {
			t.Fatalf("V2 SQL missing %q: %s", needle, v2SQL)
		}
	}
}
