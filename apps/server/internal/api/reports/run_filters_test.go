package reports

import (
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
