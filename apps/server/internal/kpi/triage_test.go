package kpi

import (
	"testing"
	"time"
)

func TestAggregateTriageIndexRows_UnifiedMetricDateBasisAndConflictFlags(t *testing.T) {
	// Window ends on Sunday 2026-11-29; verdict was created on Monday 2026-11-30 for the Sunday run.
	from := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	metas := BuildUTCMondayWeeks(from, to, to)
	if len(metas) != 1 || metas[0].WeekKey != "2026-11-23" {
		t.Fatalf("unexpected metas: %+v", metas)
	}

	highConf := 0.95
	rows := []PRTriageVerdictRow{
		{
			ID:           "v1",
			Repository:   "mattermost/mattermost",
			PRNumber:     40217,
			SignatureID:  "sig-1",
			ErrorClass:   "TimeoutError",
			ErrorMessage: "waiting for selector foo",
			Outcome:      triageOutcomeUnblocked,
			Confidence:   &highConf,
			CreatedAt:    time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC), // Monday after Sunday window
			metricDate:   to,                                            // Sunday run metric_date
		},
		{
			ID:           "v2",
			Repository:   "mattermost/mattermost",
			PRNumber:     40217,
			SignatureID:  "sig-1",
			ErrorClass:   "TimeoutError",
			ErrorMessage: "waiting for selector foo",
			Outcome:      triageOutcomeBlocked,
			Confidence:   &highConf,
			CreatedAt:    time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC),
			metricDate:   to,
		},
	}

	agg := aggregateTriageIndexRows(rows, metas)
	if len(agg.weeklyOut) != 1 || agg.weeklyOut[0].Total != 2 || agg.weeklyOut[0].Unblocked != 1 || agg.weeklyOut[0].Blocked != 1 {
		t.Fatalf("weeklyOut = %+v, want total=2 (unblocked=1, blocked=1) in 2026-11-23", agg.weeklyOut)
	}

	if len(agg.conflicts) != 1 {
		t.Fatalf("len(conflicts) = %d, want 1", len(agg.conflicts))
	}
	c := agg.conflicts[0]
	for _, r := range append(append([]PRTriageVerdictRow{}, c.Unblocked...), c.Blocked...) {
		if !r.IsConflict || !r.NeedsReview {
			t.Fatalf("conflict verdict %s missing flags: IsConflict=%v NeedsReview=%v", r.ID, r.IsConflict, r.NeedsReview)
		}
	}
}
