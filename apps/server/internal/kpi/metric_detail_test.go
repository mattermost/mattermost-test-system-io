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
