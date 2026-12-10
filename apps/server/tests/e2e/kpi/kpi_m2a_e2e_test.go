//go:build e2e
// +build e2e

package kpie2e

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	kpiapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
	"github.com/mattermost/mattermost-test-system-io/apps/server/migrations"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestM2a_TargetsMigrationAndResolveTargets(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	upSQL, err := migrations.FS.ReadFile("000042_kpi_targets.up.sql")
	if err != nil {
		t.Fatalf("read 000042 up: %v", err)
	}
	downSQL, err := migrations.FS.ReadFile("000042_kpi_targets.down.sql")
	if err != nil {
		t.Fatalf("read 000042 down: %v", err)
	}

	// Verify down -> up cleanly drops and re-seeds Section 2.3 defaults.
	if _, err := env.Pool.Exec(ctx, string(downSQL)); err != nil {
		t.Fatalf("apply 000042 down: %v", err)
	}
	var reg *string
	if err := env.Pool.QueryRow(ctx, `SELECT to_regclass('public.kpi_targets')`).Scan(&reg); err != nil {
		t.Fatalf("to_regclass after down: %v", err)
	}
	if reg != nil {
		t.Fatalf("kpi_targets still exists after down: %s", *reg)
	}
	if _, err := env.Pool.Exec(ctx, string(upSQL)); err != nil {
		t.Fatalf("re-apply 000042 up: %v", err)
	}

	store := &kpi.Store{Pool: env.Pool, CacheTTL: time.Minute}
	asOfFeb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	defaults, err := store.ResolveTargets(ctx, "", asOfFeb)
	if err != nil {
		t.Fatalf("ResolveTargets defaults: %v", err)
	}
	if defaults[kpi.MetricMainPassRate].Threshold != 95.0 ||
		defaults[kpi.MetricFirstTryTestRate].Threshold != 99.0 ||
		defaults[kpi.MetricPRFalseRedRate].Threshold != 5.0 ||
		defaults[kpi.MetricFlakyTestRate].Threshold != 1.5 ||
		defaults[kpi.MetricPRRunTimeP50Ms].Threshold != 900_000.0 {
		t.Fatalf("unexpected seeded defaults: %+v", defaults)
	}
	if defaults[kpi.MetricMainPassRate].Label != kpi.DefaultTargetLabel {
		t.Fatalf("label = %q, want %q", defaults[kpi.MetricMainPassRate].Label, kpi.DefaultTargetLabel)
	}

	// Insert historical global change (2026-06-01) and per-repo override (2026-04-01).
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO kpi_targets (metric, repository, direction, threshold, unit, min_sample_size, label, effective_from)
		VALUES
			('main_pass_rate', '', 'gte', 97.0, 'percent', 1, 'Mid-year target', '2026-06-01'),
			('main_pass_rate', 'mattermost/mattermost-mobile', 'gte', 91.0, 'percent', 5, 'Mobile override', '2026-04-01')
	`); err != nil {
		t.Fatalf("insert override targets: %v", err)
	}
	store.InvalidateCache()

	asOfJul := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	globalJul, err := store.ResolveTargets(ctx, "mattermost/mattermost", asOfJul)
	if err != nil {
		t.Fatalf("ResolveTargets global jul: %v", err)
	}
	if globalJul[kpi.MetricMainPassRate].Threshold != 97.0 {
		t.Fatalf("global jul main_pass_rate = %+v, want 97.0", globalJul[kpi.MetricMainPassRate])
	}

	mobileJul, err := store.ResolveTargets(ctx, "mattermost/mattermost-mobile", asOfJul)
	if err != nil {
		t.Fatalf("ResolveTargets mobile jul: %v", err)
	}
	if mobileJul[kpi.MetricMainPassRate].Threshold != 91.0 || mobileJul[kpi.MetricMainPassRate].MinSampleSize != 5 {
		t.Fatalf("mobile jul main_pass_rate = %+v, want 91.0 min_sample_size=5", mobileJul[kpi.MetricMainPassRate])
	}

	// Before 2026-04-01, mobile still resolves the 2026-01-01 global default 95.0.
	mobileFeb, err := store.ResolveTargets(ctx, "mattermost/mattermost-mobile", asOfFeb)
	if err != nil {
		t.Fatalf("ResolveTargets mobile feb: %v", err)
	}
	if mobileFeb[kpi.MetricMainPassRate].Threshold != 95.0 {
		t.Fatalf("mobile feb main_pass_rate = %+v, want 95.0", mobileFeb[kpi.MetricMainPassRate])
	}
}

func TestM2a_RebuildGroupRollupsWeeklyTrendAndETag(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)      // Thursday
	week1Day := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC) // Tue of Nov 09 week
	// Nov 16 week is intentionally empty (no runs).
	week3Day := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC) // Tue of Nov 23 week (partial/current)

	var testFlakyID, testCleanID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO tests (repository, framework, test_key, file, full_title)
		VALUES ('mattermost/mattermost', 'playwright', 'h:m2a-flaky', 'e2e/flaky.spec.ts', 'Flaky test')
		RETURNING id
	`).Scan(&testFlakyID); err != nil {
		t.Fatalf("insert flaky test: %v", err)
	}
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO tests (repository, framework, test_key, file, full_title)
		VALUES ('mattermost/mattermost', 'playwright', 'h:m2a-clean', 'e2e/clean.spec.ts', 'Clean test')
		RETURNING id
	`).Scan(&testCleanID); err != nil {
		t.Fatalf("insert clean test: %v", err)
	}

	insertGroup := func(stage, lane, sha, runID string, createdAt time.Time, flakyStatuses []string, orchJSON string) uuid.UUID {
		var gid, rid, sid uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO report_groups (
				framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
				stage, orchestration_json, created_at, updated_at, last_upload_at
			) VALUES ('playwright', $1, 'completed', 'mattermost/mattermost', 'main', $2, $3, '1', $4, NULLIF($5, '')::jsonb, $6, $6, $6)
			RETURNING id
		`, lane, sha, runID, stage, orchJSON, createdAt).Scan(&gid); err != nil {
			t.Fatalf("insert group: %v", err)
		}
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO reports (report_group_id, name, status, created_at, updated_at)
			VALUES ($1, $2, 'complete', $3, $3) RETURNING id
		`, gid, lane, createdAt).Scan(&rid); err != nil {
			t.Fatalf("insert report: %v", err)
		}
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO suites (report_id, title, file, ordinal)
			VALUES ($1, 'Suite', 'e2e/suite.spec.ts', 0) RETURNING id
		`, rid).Scan(&sid); err != nil {
			t.Fatalf("insert suite: %v", err)
		}
		for i, st := range flakyStatuses {
			if _, err := env.Pool.Exec(ctx, `
				INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, ordinal, test_id)
				VALUES ($1, 'Flaky test', 'Flaky test', $2, $3, $3, $4)
			`, sid, st, i, testFlakyID); err != nil {
				t.Fatalf("insert flaky test_case: %v", err)
			}
		}
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, ordinal, test_id)
			VALUES ($1, 'Clean test', 'Clean test', 'passed', 0, 10, $2)
		`, sid, testCleanID); err != nil {
			t.Fatalf("insert clean test_case: %v", err)
		}
		return gid
	}

	// Seed 2 commits in week 1 where testFlakyID is mixed on both commits (1 of 2 tests flaky = 50%).
	gid1 := insertGroup("main", "e2e-main", "sha-m2a-1", "run-m2a-1", week1Day, []string{"failed", "passed"}, "")
	insertGroup("main", "e2e-main", "sha-m2a-2", "run-m2a-2", week1Day.Add(time.Hour), []string{"failed", "passed"}, "")
	// Seed 1 PR orchestrated group in week 3 (with pruned orchestration_runs, preserved via orchestration_json).
	insertGroup("pr", "e2e-pr", "sha-m2a-3", "run-m2a-3", week3Day, []string{"passed"},
		`{"status":"completed","counts":{"completed_fail":0,"abandoned":0},"durations":{"retest_unit_count":0,"begin_at":"2026-11-24T10:00:00Z","last_test_at":"2026-11-24T10:10:00Z"}}`)

	// Dry-run rebuild scans 3 groups without modifying rollups.
	dry, err := kpi.RebuildGroupRollups(ctx, env.Pool, kpi.RebuildOptions{
		BatchSize: 2,
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("dry-run RebuildGroupRollups: %v", err)
	}
	if dry.GroupsScanned != 3 || dry.GroupsRebuilt != 0 || dry.BatchesRun != 2 {
		t.Fatalf("dry-run summary = %+v, want scanned=3 rebuilt=0 batches=2", dry)
	}

	// Advisory lock contention test: hold lock on another conn, verify SkippedLocked=true.
	lockConn, err := env.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire lockConn: %v", err)
	}
	var gotLock bool
	if err := lockConn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('kpi_rollup_rebuild', 0))`).Scan(&gotLock); err != nil || !gotLock {
		lockConn.Release()
		t.Fatalf("acquire advisory lock on test conn: got=%v err=%v", gotLock, err)
	}
	skipped, err := kpi.RebuildGroupRollups(ctx, env.Pool, kpi.RebuildOptions{BatchSize: 2})
	if err != nil {
		lockConn.Release()
		t.Fatalf("locked RebuildGroupRollups: %v", err)
	}
	if !skipped.SkippedLocked {
		lockConn.Release()
		t.Fatalf("expected SkippedLocked=true while advisory lock held, got %+v", skipped)
	}
	_, _ = lockConn.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('kpi_rollup_rebuild', 0))`)
	lockConn.Release()

	// Real rebuild across batches rebuilds all 3 groups.
	rebuilt, err := kpi.RebuildGroupRollups(ctx, env.Pool, kpi.RebuildOptions{
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("real RebuildGroupRollups: %v", err)
	}
	if rebuilt.GroupsScanned != 3 || rebuilt.GroupsRebuilt != 3 || rebuilt.GroupsFailed != 0 || rebuilt.BatchesRun != 2 {
		t.Fatalf("rebuilt summary = %+v, want scanned=3 rebuilt=3 failed=0 batches=2", rebuilt)
	}

	// QueryWeeklyTrend over 30d ending Nov 26:
	// - Nov 09 week: active, 50% flaky rate (1 of 2 tests)
	// - Nov 16 week: empty -> nil metrics
	// - Nov 23 week: active + IsPartial=true ("Partial week"), PR duration = 600000ms preserved from orchestration_json
	store := &kpi.Store{Pool: env.Pool, Now: func() time.Time { return now }}
	f := kpi.ParseKPIQuery(nil, now, kpi.AllowlistOptions{DefaultWindow: kpi.Window30d}).Filters
	trend, err := store.QueryWeeklyTrend(ctx, f)
	if err != nil {
		t.Fatalf("QueryWeeklyTrend: %v", err)
	}
	byWeek := map[string]kpi.WeeklyTrendPoint{}
	for _, pt := range trend {
		byWeek[pt.WeekStart] = pt
	}

	w1, ok := byWeek["2026-11-09"]
	if !ok || !w1.HasActivity || w1.FlakyTestRate == nil || *w1.FlakyTestRate != 50.0 {
		t.Fatalf("week 2026-11-09 = %+v, want HasActivity=true FlakyTestRate=50.0", w1)
	}
	w2, ok := byWeek["2026-11-16"]
	if !ok || w2.HasActivity || w2.FlakyTestRate != nil || w2.FlakyTestCount != nil || w2.RecurringFailuresCount != nil || w2.MainPassRate != nil {
		t.Fatalf("empty week 2026-11-16 must have HasActivity=false and nil metrics, got %+v", w2)
	}
	w3, ok := byWeek["2026-11-23"]
	if !ok || !w3.HasActivity || !w3.IsPartial || w3.BucketLabel != kpi.PartialWeekLabel {
		t.Fatalf("week 2026-11-23 = %+v, want partial active week", w3)
	}
	if w3.E2EP50Ms == nil || *w3.E2EP50Ms != 600_000 {
		t.Fatalf("week 2026-11-23 E2EP50Ms = %v, want 600000 preserved from orchestration_json", w3.E2EP50Ms)
	}

	// Verify QueryFlakyIndex computes weighted flaky / total tests across window (1 of 2 = 50%).
	flakyIdx, err := store.QueryFlakyIndex(ctx, f, kpi.FlakyStateAll, "", "")
	if err != nil {
		t.Fatalf("QueryFlakyIndex: %v", err)
	}
	if flakyIdx.Summary.FlakyCount != 1 || flakyIdx.Summary.TotalTested != 2 ||
		flakyIdx.Summary.FlakyRate.Value == nil || *flakyIdx.Summary.FlakyRate.Value != 50.0 {
		t.Fatalf("QueryFlakyIndex summary = (%d, %d, %v), want (1, 2, 50.0)",
			flakyIdx.Summary.FlakyCount, flakyIdx.Summary.TotalTested, flakyIdx.Summary.FlakyRate.Value)
	}

	// Verify /api/v1/kpi/summary emits ETag and Cache-Control max-age=60.
	resp, err := http.Get(env.ServerURL + "/api/v1/kpi/summary")
	if err != nil {
		t.Fatalf("GET /api/v1/kpi/summary: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.Header.Get("ETag") == "" {
		t.Fatal("expected ETag header on /api/v1/kpi/summary")
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "public, max-age=60, stale-while-revalidate=60" {
		t.Fatalf("Cache-Control = %q, want public, max-age=60, stale-while-revalidate=60", cc)
	}

	// Verify warm-cache ETag -> 304 Not Modified and active InvalidateCache() -> 200 with new ETag.
	cachedStore := &kpi.Store{Pool: env.Pool, CacheTTL: 60 * time.Second}
	cachedH := &kpiapi.Handlers{Store: cachedStore}

	rec1 := httptest.NewRecorder()
	cachedH.Summary(rec1, httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("cached status 1 = %d, want 200", rec1.Code)
	}
	etag1 := rec1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("expected ETag on cached summary")
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	cachedH.Summary(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("conditional cached status = %d, want 304", rec2.Code)
	}

	cachedStore.InvalidateCache()
	time.Sleep(2 * time.Millisecond)
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil)
	req3.Header.Set("If-None-Match", etag1)
	rec3 := httptest.NewRecorder()
	cachedH.Summary(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("post-invalidation status = %d, want 200", rec3.Code)
	}
	if rec3.Header().Get("ETag") == "" || rec3.Header().Get("ETag") == etag1 {
		t.Fatalf("expected refreshed ETag after invalidation, got %q (same as %q)", rec3.Header().Get("ETag"), etag1)
	}

	// Verify CacheDisabled=true emits Cache-Control: no-store and no ETag.
	disabledH := &kpiapi.Handlers{Store: &kpi.Store{Pool: env.Pool, CacheDisabled: true}}
	recDis := httptest.NewRecorder()
	disabledH.Summary(recDis, httptest.NewRequest(http.MethodGet, "/api/v1/kpi/summary", nil))
	if recDis.Code != http.StatusOK {
		t.Fatalf("disabled cache status = %d, want 200", recDis.Code)
	}
	if cc := recDis.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("disabled Cache-Control = %q, want no-store", cc)
	}
	if etag := recDis.Header().Get("ETag"); etag != "" {
		t.Fatalf("disabled ETag = %q, want empty", etag)
	}

	// Verify RefreshStaleGroupSummariesCountWithRule refreshes both summaries and KPI rollups
	// for all 3 directly-seeded groups (whose last_summary_at is NULL) and returns count=3
	// even when RefreshStaleGroupRollupsCount afterward sees 0 stale rollups.
	if _, err := env.Pool.Exec(ctx, `
		UPDATE report_groups
		   SET last_summary_at = NULL, kpi_rollups_refreshed_at = NULL
		 WHERE id = $1
	`, gid1); err != nil {
		t.Fatalf("mark group stale: %v", err)
	}
	summariesRefreshed, err := reports.RefreshStaleGroupSummariesCountWithRule(ctx, env.Pool, nil, 10, teststatus.RuleLegacy)
	if err != nil {
		t.Fatalf("RefreshStaleGroupSummariesCountWithRule: %v", err)
	}
	if summariesRefreshed != 3 {
		t.Fatalf("summariesRefreshed = %d, want 3", summariesRefreshed)
	}
	rollupsRefreshed, err := kpi.RefreshStaleGroupRollupsCount(ctx, env.Pool, nil, 10)
	if err != nil {
		t.Fatalf("RefreshStaleGroupRollupsCount: %v", err)
	}
	if rollupsRefreshed != 0 {
		t.Fatalf("rollupsRefreshed after summary refresh = %d, want 0", rollupsRefreshed)
	}
}
