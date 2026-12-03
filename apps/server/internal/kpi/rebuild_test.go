package kpi

import (
	"testing"
	"time"
)

func TestNextNightlyRunDelay(t *testing.T) {
	// Before 03:00 UTC -> schedules same UTC day at 03:00:00Z.
	before := time.Date(2026, 11, 26, 1, 30, 0, 0, time.UTC)
	if got := nextNightlyRunDelay(before, 3); got != 90*time.Minute {
		t.Fatalf("before 03:00 delay = %v, want 1h30m", got)
	}

	// Exactly 03:00 UTC -> schedules next day at 03:00:00Z (24h).
	exact := time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC)
	if got := nextNightlyRunDelay(exact, 3); got != 24*time.Hour {
		t.Fatalf("exact 03:00 delay = %v, want 24h", got)
	}

	// After 03:00 UTC -> schedules next day at 03:00:00Z.
	after := time.Date(2026, 11, 26, 22, 0, 0, 0, time.UTC)
	if got := nextNightlyRunDelay(after, 3); got != 5*time.Hour {
		t.Fatalf("after 03:00 delay = %v, want 5h", got)
	}
}
