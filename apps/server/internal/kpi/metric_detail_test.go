package kpi

import (
	"strings"
	"testing"
	"time"
)

func TestBuildMetricFailedRunsQuery_RunTimeRequiresCompleted(t *testing.T) {
	f := FilterParams{
		CurFromDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		CurToDate:   time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
	}
	sql, _ := buildMetricFailedRunsQuery(MetricPRRunTimeP50Ms, "pr", f)
	if !strings.Contains(sql, "gr.is_completed = true") {
		t.Fatalf("run-time query must require gr.is_completed = true, got: %s", sql)
	}
}

func TestBuildMetricRetriedTestsQuery_PlatformScopeFiltersReports(t *testing.T) {
	const platIOS = "ios"
	base := FilterParams{
		CurFromDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		CurToDate:   time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC),
	}
	unfilteredSQL, _ := buildMetricRetriedTestsQuery(base)
	if strings.Contains(unfilteredSQL, "NULLIF(r.platform, '')") {
		t.Fatalf("unfiltered query must keep all reports eligible, got: %s", unfilteredSQL)
	}

	scoped := base
	scoped.Platform = platIOS
	scopedSQL, args := buildMetricRetriedTestsQuery(scoped)
	if !strings.Contains(scopedSQL, "JOIN report_groups rg ON rg.id = gr.report_group_id") {
		t.Fatalf("platform-filtered query must join report_groups, got: %s", scopedSQL)
	}
	if !strings.Contains(scopedSQL, "COALESCE(NULLIF(r.platform, ''), NULLIF(rg.platform, ''), '') =") {
		t.Fatalf("platform-filtered query must constrain effective report platform, got: %s", scopedSQL)
	}
	if len(args) < 4 || args[3] != platIOS {
		t.Fatalf("expected platform arg %q in args=%v", platIOS, args)
	}
}
