package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func TestBuildKPIRebuildOptions(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

	opts, err := buildKPIRebuildOptions(kpiRebuildFlags{
		window:    "90d",
		batchSize: 100,
		sleep:     50 * time.Millisecond,
		format:    "text",
	}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.Since == nil || !opts.Since.Equal(now.Add(-90*24*time.Hour)) {
		t.Fatalf("Since = %v, want 90d before now", opts.Since)
	}

	opts6m, err := buildKPIRebuildOptions(kpiRebuildFlags{
		window:    "6m",
		batchSize: 250,
		sleep:     10 * time.Millisecond,
		format:    "json",
	}, now)
	if err != nil {
		t.Fatalf("6m unexpected error: %v", err)
	}
	if opts6m.Since == nil || !opts6m.Since.Equal(now.Add(-180*24*time.Hour)) {
		t.Fatalf("6m Since = %v, want 180d before now", opts6m.Since)
	}

	optsAll, err := buildKPIRebuildOptions(kpiRebuildFlags{
		window:    "all",
		batchSize: 100,
		format:    "text",
	}, now)
	if err != nil {
		t.Fatalf("all unexpected error: %v", err)
	}
	if optsAll.Since != nil {
		t.Fatalf("all Since = %v, want nil", optsAll.Since)
	}

	// Invalid inputs fail cleanly.
	for _, bad := range []kpiRebuildFlags{
		{window: "90d", batchSize: 0, format: "text"},
		{window: "90d", batchSize: 1001, format: "text"},
		{window: "90d", batchSize: 100, maxBatches: -1, format: "text"},
		{window: "90d", batchSize: 100, sleep: -time.Millisecond, format: "text"},
		{window: "90d", batchSize: 100, format: "yaml"},
		{window: "bogus", batchSize: 100, format: "text"},
		{since: "2026-11-20", until: "2026-11-10", batchSize: 100, format: "text"},
	} {
		if _, err := buildKPIRebuildOptions(bad, now); err == nil {
			t.Fatalf("expected error for flags %+v", bad)
		}
	}

	var buf bytes.Buffer
	if err := renderKPIRebuildSummary(&buf, kpi.RebuildSummary{
		DryRun:        true,
		GroupsScanned: 12,
		BatchesRun:    1,
		DurationMs:    42,
	}, "json"); err != nil {
		t.Fatalf("render json: %v", err)
	}
	if !strings.Contains(buf.String(), `"groups_scanned": 12`) {
		t.Fatalf("unexpected json output: %s", buf.String())
	}
}
