//go:build e2e
// +build e2e

package kpie2e

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestKPI_FailureDetailStateWhenLastSeenBeforeHistoryLookback(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	lastSeen := today.AddDate(0, 0, -400)

	insertSig := func(fingerprint string, mergedInto *uuid.UUID) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, first_seen_at, merged_into_id)
			VALUES ($1, $2, 'TimeoutError', 'stale state timeout', $3, $4)
			RETURNING id
		`, fingerprint, errorsig.AlgoVersion, lastSeen, mergedInto).Scan(&id); err != nil {
			t.Fatalf("insert signature: %v", err)
		}
		return id
	}
	root := insertSig(strings.Repeat("a", 64), nil)
	member := insertSig(strings.Repeat("b", 64), &root)

	testID := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:stale-state", "Stale > hit 400d ago")
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO kpi_daily_signature_metrics (
			metric_date, repository, app, stage, lane, platform, signature_id,
			occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
		) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', 'e2e-stale-hit', '', $2, 1, 1, 1, $3, '{}', $4)
	`, lastSeen, member, []uuid.UUID{testID}, lastSeen); err != nil {
		t.Fatalf("insert daily sig metric: %v", err)
	}
	for lane, runs := range map[string]int{"e2e-stale-hit": 499, "e2e-stale-other": 500} {
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id,
				run_count, pass_count, fail_count, flaky_count, skip_count
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', $2, '', $3, $4, $4, 0, 0, 0)
		`, today.AddDate(0, 0, -1), lane, testID, runs); err != nil {
			t.Fatalf("insert daily exec (%s): %v", lane, err)
		}
	}

	store := &kpi.Store{Pool: env.Pool}
	for _, tc := range []struct {
		name, lane, wantState string
		wantRuns7d            int
	}{
		{"unscoped_runs_reach_threshold", "", kpi.FailureStateQuiet, 999},
		{"scoped_runs_below_threshold", "e2e-stale-hit", kpi.FailureStateNotEnoughRuns, 499},
		{"scope_never_hit_by_signature", "e2e-stale-other", kpi.FailureStateNotEnoughRuns, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detail, err := store.QueryFailureDetail(ctx, root, failureFilters("7d", "", "", tc.lane))
			if err != nil {
				t.Fatalf("QueryFailureDetail: %v", err)
			}
			if detail.State != tc.wantState || detail.AffectedRuns7d != tc.wantRuns7d {
				t.Fatalf("state = %q runs7d = %d, want %q %d", detail.State, detail.AffectedRuns7d, tc.wantState, tc.wantRuns7d)
			}
			if detail.AffectedTestCount != 0 || detail.AffectedTestRuns != 0 || detail.RatePer1k != nil {
				t.Fatalf("window cohort = tests:%d runs:%d rate:%v, want 0/0/nil", detail.AffectedTestCount, detail.AffectedTestRuns, detail.RatePer1k)
			}
		})
	}
}
