//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestMigration000038_UpDownAndNoConcurrentOrTestCasesIndex(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	down39SQL := testenv.ReadMigration(t, "000039_kpi_e2e_lanes.down.sql")
	up39SQL := testenv.ReadMigration(t, "000039_kpi_e2e_lanes.up.sql")
	upSQL := testenv.ReadMigration(t, "000038_kpi_rollups.up.sql")
	downSQL := testenv.ReadMigration(t, "000038_kpi_rollups.down.sql")
	if strings.Contains(strings.ToUpper(upSQL+downSQL), "CONCURRENTLY") {
		t.Fatal("000038 migration must not contain CREATE/DROP INDEX CONCURRENTLY")
	}

	// Verify zero indexes added to test_cases or suites by 000038.
	rows, err := env.Pool.Query(ctx, `
		SELECT tablename, indexname, indexdef
		  FROM pg_indexes
		 WHERE tablename IN ('test_cases', 'suites')
	`)
	if err != nil {
		t.Fatalf("query pg_indexes: %v", err)
	}
	for rows.Next() {
		var tbl, name, def string
		if err := rows.Scan(&tbl, &name, &def); err != nil {
			rows.Close()
			t.Fatalf("scan pg_indexes: %v", err)
		}
		if strings.Contains(name, "kpi") || strings.Contains(def, "test_id") || strings.Contains(def, "signature_id") {
			rows.Close()
			t.Fatalf("unexpected index on %s: %s (%s)", tbl, name, def)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate pg_indexes: %v", err)
	}

	objects := []string{
		"public.kpi_test_results",
		"public.kpi_group_rollups",
		"public.kpi_group_signature_rollups",
		"public.kpi_daily_lane_metrics",
		"public.kpi_daily_signature_metrics",
		"public.kpi_test_commit_outcomes",
		"public.kpi_daily_test_executions",
	}

	assertRegclass := func(wantPresent bool) {
		t.Helper()
		for _, obj := range objects {
			var reg *string
			if err := env.Pool.QueryRow(ctx, `SELECT to_regclass($1)`, obj).Scan(&reg); err != nil {
				t.Fatalf("to_regclass(%s): %v", obj, err)
			}
			if wantPresent && reg == nil {
				t.Fatalf("expected %s to exist", obj)
			}
			if !wantPresent && reg != nil {
				t.Fatalf("expected %s to be dropped, got %s", obj, *reg)
			}
		}
	}

	assertRegclass(true)

	env.MustExec(t, down39SQL)
	env.MustExec(t, downSQL)
	assertRegclass(false)

	env.MustExec(t, upSQL)
	env.MustExec(t, up39SQL)
	assertRegclass(true)
}

func TestKPI_IncrementalRefreshIdempotencyConcurrencySweepVerdictDeleteAndPrune(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	apiKey := env.IssueAPIKey(t, "kpi-lifecycle")
	sigFP := strings.Repeat("a", 64)

	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'timeout waiting for selector', $3)
		RETURNING id
	`, sigFP, errorsig.AlgoVersion, now).Scan(&sigID); err != nil {
		t.Fatalf("insert signature: %v", err)
	}

	tPass := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:life-pass", "Life > pass")
	tFail := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:life-fail", "Life > fail")

	gid := testenv.InsertGroupRun(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-life", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-777", Commit: "life-sha-1",
		RunID: "life-1", Attempt: "1", Stage: "pr", CreatedAt: now.Add(-1 * time.Hour),
		DurMs: int64Ptr(42000),
	}, 1, true)
	rid := testenv.InsertReport(t, env.Pool, gid, "e2e-life", "")
	sid := testenv.InsertSuite(t, env.Pool, rid, "Life")
	testenv.InsertCase(t, env.Pool, sid, tPass, "pass", "passed", 0, "", 0)
	testenv.InsertCaseWithSig(t, env.Pool, sid, tFail, sigID, "fail", "failed", 0, 1)

	assertDailyExecCounts := func(stage string) {
		t.Helper()
		for _, want := range []struct {
			testID uuid.UUID
			pass   int
			fail   int
		}{
			{testID: tPass, pass: 1, fail: 0},
			{testID: tFail, pass: 0, fail: 1},
		} {
			var passCnt, failCnt, runCnt int
			if err := env.Pool.QueryRow(ctx, `
				SELECT pass_count, fail_count, run_count
				  FROM kpi_daily_test_executions
				 WHERE test_id = $1 AND platform = ''
			`, want.testID).Scan(&passCnt, &failCnt, &runCnt); err != nil {
				t.Fatalf("%s query kpi_daily_test_executions(%s): %v", stage, want.testID, err)
			}
			if passCnt != want.pass || failCnt != want.fail || runCnt != 1 {
				t.Fatalf("%s kpi_daily_test_executions(%s) = pass=%d fail=%d run=%d, want %d/%d/1",
					stage, want.testID, passCnt, failCnt, runCnt, want.pass, want.fail)
			}
		}
	}

	// 1. Catch-up sweep (kpi_rollups_refreshed_at is NULL).
	if err := kpi.RefreshStaleGroupRollups(ctx, env.Pool, nil, 10); err != nil {
		t.Fatalf("RefreshStaleGroupRollups: %v", err)
	}
	var sweptSampleLen int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COALESCE(cardinality(duration_samples_ms), 0)
		  FROM kpi_daily_lane_metrics
		 WHERE repository = 'mattermost/mattermost' AND stage = 'pr' AND lane = 'e2e-life' AND is_all_platforms = true
	`).Scan(&sweptSampleLen); err != nil {
		t.Fatalf("query duration_samples_ms after sweep: %v", err)
	}
	if sweptSampleLen != 1 {
		t.Fatalf("after catch-up sweep: duration_samples_ms cardinality = %d, want 1", sweptSampleLen)
	}
	assertDailyExecCounts("after sweep")

	// 2. Idempotency + -race concurrent refresh stress test.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- kpi.RefreshGroupRollups(ctx, env.Pool, gid)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent RefreshGroupRollups failed: %v", err)
		}
	}

	var sampleLen int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COALESCE(cardinality(duration_samples_ms), 0)
		  FROM kpi_daily_lane_metrics
		 WHERE repository = 'mattermost/mattermost' AND stage = 'pr' AND lane = 'e2e-life' AND is_all_platforms = true
	`).Scan(&sampleLen); err != nil {
		t.Fatalf("query duration_samples_ms: %v", err)
	}
	if sampleLen != 1 {
		t.Fatalf("duration_samples_ms cardinality = %d, want 1 (idempotency violated)", sampleLen)
	}
	assertDailyExecCounts("after concurrent refreshes")

	// 3. POST /api/v1/verdicts triggers KPI rollup refresh (verdicts_total, triaged_test_occurrences).
	// Also confirm secret error_context is never exposed via /kpi/*.
	verdictBody, _ := json.Marshal(map[string]any{
		"repository":      "mattermost/mattermost",
		"report_group_id": gid.String(),
		"verdicts": []any{
			map[string]any{
				"test_id":      tFail.String(),
				"signature_id": sigID.String(),
				"label":        "infra",
				"error_context": map[string]any{
					"token": "ghp_secret_must_never_leak_via_kpi",
				},
			},
		},
	})
	if status := doReq(t, ctx, http.MethodPost, env.ServerURL+"/api/v1/verdicts", apiKey, verdictBody); status != http.StatusOK {
		t.Fatalf("post verdict status = %d, want 200", status)
	}

	var verdictsTotal, triagedOcc int
	if err := env.Pool.QueryRow(ctx, `
		SELECT verdicts_total, triaged_test_occurrences
		  FROM kpi_group_rollups
		 WHERE report_group_id = $1 AND is_all_platforms = true
	`, gid).Scan(&verdictsTotal, &triagedOcc); err != nil {
		t.Fatalf("query verdict rollup: %v", err)
	}
	if verdictsTotal != 1 || triagedOcc != 1 {
		t.Fatalf("after POST /verdicts: verdicts_total=%d triaged=%d, want 1/1", verdictsTotal, triagedOcc)
	}

	// 4. Simulate `tsioctl orchestration prune`: delete orchestration_runs and refresh again!
	// Snapshot must preserve has_orchestration, orch_status, is_red, has_retried_unit, total_duration_ms
	// even if report_groups.orchestration_json still holds a stale non-terminal status.
	if _, err := env.Pool.Exec(ctx, `
		UPDATE report_groups
		   SET orchestration_json = '{"status":"in_progress","counts":{"completed_fail":0,"abandoned":0}}'::jsonb
		 WHERE id = $1
	`, gid); err != nil {
		t.Fatalf("set stale orchestration_json: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, `DELETE FROM orchestration_runs WHERE repository = 'mattermost/mattermost'`); err != nil {
		t.Fatalf("delete orchestration_runs: %v", err)
	}
	if err := kpi.RefreshGroupRollups(ctx, env.Pool, gid); err != nil {
		t.Fatalf("RefreshGroupRollups after prune: %v", err)
	}
	var hasOrch, isRed, hasRetried bool
	var orchStatus *string
	var totalDur *int64
	if err := env.Pool.QueryRow(ctx, `
		SELECT has_orchestration, orch_status, is_red, has_retried_unit, total_duration_ms
		  FROM kpi_group_rollups
		 WHERE report_group_id = $1 AND is_all_platforms = true
	`, gid).Scan(&hasOrch, &orchStatus, &isRed, &hasRetried, &totalDur); err != nil {
		t.Fatalf("query post-prune kpi_group_rollups: %v", err)
	}
	if !hasOrch || orchStatus == nil || *orchStatus != "completed" || !isRed || !hasRetried || totalDur == nil || *totalDur != 42000 {
		t.Fatalf("prune survival failed: hasOrch=%v orchStatus=%v isRed=%v hasRetried=%v totalDur=%v",
			hasOrch, orchStatus, isRed, hasRetried, totalDur)
	}

	var rollupText string
	if err := env.Pool.QueryRow(ctx, `
		SELECT COALESCE((SELECT jsonb_agg(to_jsonb(r))::text FROM kpi_group_rollups r), '')
		    || COALESCE((SELECT jsonb_agg(to_jsonb(m))::text FROM kpi_daily_lane_metrics m), '')
	`).Scan(&rollupText); err != nil {
		t.Fatalf("query rollup text: %v", err)
	}
	if strings.Contains(rollupText, "ghp_secret_must_never_leak_via_kpi") || strings.Contains(rollupText, "error_context") {
		t.Fatal("KPI rollups leaked error_context")
	}
	var sampleCount int
	if err := env.Pool.QueryRow(ctx, `
		SELECT COUNT(d.val)::integer
		  FROM kpi_daily_lane_metrics m
		 CROSS JOIN LATERAL UNNEST(m.duration_samples_ms) AS d(val)
		 WHERE m.stage = 'pr' AND m.is_all_platforms = true AND m.metric_date >= CURRENT_DATE - 29
	`).Scan(&sampleCount); err != nil {
		t.Fatalf("query post-prune duration samples: %v", err)
	}
	if sampleCount != 1 {
		t.Fatalf("post-prune sample_count = %d, want 1", sampleCount)
	}

	// 5. DELETE /api/v1/reports/{id} recomputes daily and commit rollups cleanly.
	if status := doReq(t, ctx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+gid.String(), apiKey, nil); status != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", status)
	}

	remDaily := countRows(t, ctx, env.Pool, "kpi_daily_lane_metrics")
	remCommit := countRows(t, ctx, env.Pool, "kpi_test_commit_outcomes")
	remExec := countRows(t, ctx, env.Pool, "kpi_daily_test_executions")
	if remDaily != 0 || remCommit != 0 || remExec != 0 {
		t.Fatalf("expected 0 remaining rollups after group delete, got daily=%d commit=%d exec=%d", remDaily, remCommit, remExec)
	}

	// Deleting a missing group returns 404.
	if status := doReq(t, ctx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+uuid.NewString(), apiKey, nil); status != http.StatusNotFound {
		t.Fatalf("delete missing status = %d, want 404", status)
	}
}

func TestKPI_ConcurrentDeleteVsVerdictRefreshLeavesZeroOrphans(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	client := &http.Client{Timeout: 30 * time.Second}
	now := time.Now().UTC()
	apiKey := env.IssueAPIKey(t, "kpi-delete-race")

	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'delete race signature', $3)
		RETURNING id
	`, strings.Repeat("b", 64), errorsig.AlgoVersion, now).Scan(&sigID); err != nil {
		t.Fatalf("insert signature: %v", err)
	}

	tHeavy := testenv.InsertTest(t, env.Pool, "mattermost/mattermost", "playwright", "h:race-heavy", "Race > heavy")

	// Deterministic pre-delete supersession (200 with superseded_id != nil) and post-delete 400 checks.
	detGID := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "e2e-det", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-det", Commit: "det-sha",
		RunID: "det-1", Attempt: "1", Stage: "pr", CreatedAt: now,
	})
	detSID := testenv.InsertReportSuite(t, env.Pool, detGID, "e2e-det", "", "Det")
	testenv.InsertCaseWithSig(t, env.Pool, detSID, tHeavy, sigID, "det", "failed", 0, 0)

	postVerdict := func(reqCtx context.Context, groupID uuid.UUID, label string) (*http.Response, []byte, error) {
		body, _ := json.Marshal(map[string]any{
			"repository":      "mattermost/mattermost",
			"report_group_id": groupID.String(),
			"verdicts": []any{
				map[string]any{
					"test_id":      tHeavy.String(),
					"signature_id": sigID.String(),
					"label":        label,
				},
			},
		})
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, env.ServerURL+"/api/v1/verdicts", bytes.NewReader(body))
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", apiKey)
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		return resp, raw, err
	}

	if resp, _, err := postVerdict(ctx, detGID, "initial"); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("deterministic seed verdict failed: err=%v resp=%v", err, resp)
	}
	supResp, supBody, err := postVerdict(ctx, detGID, "infra")
	if err != nil {
		t.Fatalf("deterministic supersede verdict: %v", err)
	}
	if supResp.StatusCode != http.StatusOK {
		t.Fatalf("deterministic supersede status = %d, want 200 (body=%s)", supResp.StatusCode, string(supBody))
	}
	var supParsed struct {
		Verdicts []struct {
			SupersededID *uuid.UUID `json:"superseded_id"`
		} `json:"verdicts"`
	}
	if err := json.Unmarshal(supBody, &supParsed); err != nil {
		t.Fatalf("unmarshal supersede response: %v", err)
	}
	if len(supParsed.Verdicts) != 1 || supParsed.Verdicts[0].SupersededID == nil {
		t.Fatalf("expected 1 superseded verdict with superseded_id != nil, got %s", string(supBody))
	}
	if status := doReq(t, ctx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+detGID.String(), apiKey, nil); status != http.StatusNoContent {
		t.Fatalf("deterministic delete status = %d, want 204", status)
	}
	assertUnknownGroupBadRequest := func(raw []byte) error {
		var errEnv struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(raw, &errEnv); err != nil {
			return fmt.Errorf("decode 400 body %q: %w", string(raw), err)
		}
		if errEnv.Error != "BAD_REQUEST" || !strings.Contains(errEnv.Message, "unknown report_group_id") {
			return fmt.Errorf("unexpected 400 error=%q message=%q (want BAD_REQUEST + unknown report_group_id)", errEnv.Error, errEnv.Message)
		}
		return nil
	}

	afterDelResp, afterDelBody, err := postVerdict(ctx, detGID, "product-bug")
	if err != nil {
		t.Fatalf("post-delete verdict: %v", err)
	}
	if afterDelResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("post-delete verdict status = %d, want 400 (body=%s)", afterDelResp.StatusCode, string(afterDelBody))
	}
	if err := assertUnknownGroupBadRequest(afterDelBody); err != nil {
		t.Fatalf("post-delete verdict: %v", err)
	}

	const numGroups = 16
	gids := make([]uuid.UUID, 0, numGroups)
	for i := range numGroups {
		gid := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
			Framework: "playwright", Name: "e2e-race", Status: "completed",
			Repo: "mattermost/mattermost", Branch: "pr-race", Commit: fmt.Sprintf("race-sha-%d", i%4),
			RunID: fmt.Sprintf("race-%d", i), Attempt: "1", Stage: "pr", CreatedAt: now,
		})
		rid := testenv.InsertReport(t, env.Pool, gid, "e2e-race", "")
		sid := testenv.InsertSuite(t, env.Pool, rid, "Race")
		for j := range 100 {
			testenv.InsertCaseWithSig(t, env.Pool, sid, tHeavy, sigID, "heavy", "failed", 0, j)
		}

		// Pre-seed an active verdict so concurrent POST /api/v1/verdicts calls
		// execute the supersede path (FOR UPDATE + UPDATE verdicts + INSERT verdicts)
		// while racing DELETE /api/v1/reports/{id}.
		seedResp, _, err := postVerdict(ctx, gid, "initial")
		if err != nil {
			t.Fatalf("seed verdict %s: %v", gid, err)
		}
		if seedResp.StatusCode != http.StatusOK {
			t.Fatalf("seed verdict %s status = %d, want 200", gid, seedResp.StatusCode)
		}

		gids = append(gids, gid)
	}

	raceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	supersedeLabels := []string{"infra", "product-bug"}
	var wg sync.WaitGroup
	errCh := make(chan error, numGroups*4)
	for i, gid := range gids {
		for lIdx, label := range supersedeLabels {
			wg.Add(1)
			go func(idx, labelIdx int, groupID uuid.UUID, lbl string) {
				defer wg.Done()
				if (idx+labelIdx)%2 == 0 {
					time.Sleep(time.Duration((idx+labelIdx)%4) * time.Millisecond)
				}
				resp, body, err := postVerdict(raceCtx, groupID, lbl)
				if err != nil {
					errCh <- fmt.Errorf("post verdict %s (%s): %w", groupID, lbl, err)
					return
				}
				switch resp.StatusCode {
				case http.StatusOK:
				case http.StatusBadRequest:
					if err := assertUnknownGroupBadRequest(body); err != nil {
						errCh <- fmt.Errorf("post verdict %s (%s): %w", groupID, lbl, err)
					}
				default:
					errCh <- fmt.Errorf("post verdict %s (%s) status = %d (body=%s)", groupID, lbl, resp.StatusCode, string(body))
				}
			}(i, lIdx, gid, label)
		}

		wg.Add(2)
		go func(groupID uuid.UUID) {
			defer wg.Done()
			if err := kpi.RefreshGroupRollups(raceCtx, env.Pool, groupID); err != nil {
				errCh <- fmt.Errorf("refresh %s: %w", groupID, err)
			}
		}(gid)

		go func(idx int, groupID uuid.UUID) {
			defer wg.Done()
			if idx%2 == 1 {
				time.Sleep(time.Duration((idx%4)+1) * time.Millisecond)
			}
			req, _ := http.NewRequestWithContext(raceCtx, http.MethodDelete, env.ServerURL+"/api/v1/reports/"+groupID.String(), nil)
			req.Header.Set("X-API-Key", apiKey)
			resp, err := client.Do(req)
			if err != nil {
				errCh <- fmt.Errorf("delete %s: %w", groupID, err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				errCh <- fmt.Errorf("delete %s status = %d, want 204", groupID, resp.StatusCode)
			}
		}(i, gid)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	var execRows, execRuns int
	if err := env.Pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(run_count), 0) FROM kpi_daily_test_executions`).Scan(&execRows, &execRuns); err != nil {
		t.Fatalf("count kpi_daily_test_executions: %v", err)
	}
	laneRows := countRows(t, ctx, env.Pool, "kpi_daily_lane_metrics")
	commitRows := countRows(t, ctx, env.Pool, "kpi_test_commit_outcomes")
	groupRows := countRows(t, ctx, env.Pool, "kpi_group_rollups")
	sigRows := countRows(t, ctx, env.Pool, "kpi_daily_signature_metrics")
	groupSigRows := countRows(t, ctx, env.Pool, "kpi_group_signature_rollups")
	if execRows != 0 || execRuns != 0 || laneRows != 0 || commitRows != 0 || groupRows != 0 || sigRows != 0 || groupSigRows != 0 {
		t.Fatalf("leaked rollup rows after concurrent delete/refresh: execRows=%d execRuns=%d lane=%d commit=%d group=%d sig=%d groupSig=%d",
			execRows, execRuns, laneRows, commitRows, groupRows, sigRows, groupSigRows)
	}
}

func int64Ptr(v int64) *int64 { return &v }

func countRows(t *testing.T, ctx context.Context, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// doReq sends an authenticated request and returns the status code; body may be nil.
func doReq(t *testing.T, ctx context.Context, method, url, apiKey string, body []byte) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new %s %s: %v", method, url, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-API-Key", apiKey)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestKPI_RecurringFailuresStatesLineageTrendRateAndVerdictRedaction(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	apiKey := env.IssueAPIKey(t, "kpi-failures-e2e")

	// Tests for each signature scenario:
	// 1. Active + merged_into_id multi-hop lineage (sigOld1 -> sigOld2 -> sigCanon) + 14d vs prior 14d trend + verdict non-leakage.
	// 2. Quiet (>=500 runs in trailing 7d, 0 occurrences in trailing 7d).
	// 3. Not enough runs (<500 runs in trailing 7d, 0 occurrences in trailing 7d).
	// 4. Resurfaced (prior 7d >=500 runs with 0 occurrences, then recurred in trailing 7d) + empty prior 14d (null prior rate & delta).
	tActive := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:rf-active", "RF > active merged test")
	tQuiet := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:rf-quiet", "RF > quiet test")
	tLow := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:rf-low", "RF > low runs test")
	tResurf := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:rf-resurf", "RF > resurfaced test")

	// Seed initial report group for first_seen metadata on sigOld1.
	prFirst := 888
	gFirst := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "e2e-rf-pr", Status: "completed",
		Repo: "mattermost/mattermost", Branch: "pr-888", Commit: "first-seen-sha",
		RunID: "rf-first-1", Attempt: "1", PRNum: &prFirst, Stage: "pr", CreatedAt: today.AddDate(0, 0, -20),
	})

	insertSig := func(fp, msg string, firstSeen time.Time, firstGroup *uuid.UUID, mergedInto *uuid.UUID) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (
				fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message,
				first_seen_at, first_seen_report_group_id, merged_into_id
			) VALUES ($1, $2, 'TimeoutError', $3, 'e2e/spec.ts:42 at https://user:s3cretpass@host/bundle.js:1:2', 'TimeoutError: '||$3, $4, $5, $6)
			RETURNING id
		`, fp, errorsig.AlgoVersion, msg, firstSeen, firstGroup, mergedInto).Scan(&id); err != nil {
			t.Fatalf("insert signature %s: %v", msg, err)
		}
		return id
	}

	// The canonical message carries credentials: stored error text must be redacted on read.
	sigCanon := insertSig(strings.Repeat("1", 64), "canonical selector timeout password=s3cretpw at https://u:hunter2@api.example.com/x?token=abc123", today.AddDate(0, 0, -10), nil, nil)
	sigOld2 := insertSig(strings.Repeat("2", 64), "old selector timeout v2", today.AddDate(0, 0, -18), nil, &sigCanon)
	sigOld1 := insertSig(strings.Repeat("3", 64), "old selector timeout v1", today.AddDate(0, 0, -20), &gFirst, &sigOld2)
	sigQuiet := insertSig(strings.Repeat("4", 64), "quiet network reset", today.AddDate(0, 0, -12), nil, nil)
	sigLow := insertSig(strings.Repeat("5", 64), "low runs error", today.AddDate(0, 0, -12), nil, nil)
	sigResurf := insertSig(strings.Repeat("6", 64), "resurfaced deadlock", today.AddDate(0, 0, -25), nil, nil)

	insertDailySig := func(dayOffset int, lane string, sigID uuid.UUID, occ int, testID uuid.UUID, prNums []int) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_signature_metrics (
				metric_date, repository, app, stage, lane, platform, signature_id,
				occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', $2, '', $3, $4, $4, 1, $5, $6, $7)
		`, d, lane, sigID, occ, []uuid.UUID{testID}, prNums, d.Add(time.Hour)); err != nil {
			t.Fatalf("insert daily sig metric (%d, %s): %v", dayOffset, lane, err)
		}
	}

	insertDailyExec := func(dayOffset int, lane string, testID uuid.UUID, runs, fails int) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id,
				run_count, pass_count, fail_count, flaky_count, skip_count
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', 'pr', $2, '', $3, $4, $5, $6, 0, 0)
		`, d, lane, testID, runs, runs-fails, fails); err != nil {
			t.Fatalf("insert daily exec (%d, %s): %v", dayOffset, lane, err)
		}
	}

	// 1. Active + merged lineage (sigOld1 -> sigOld2 -> sigCanon on tActive):
	//    - Prior 14d (-20d): sigOld1 occ=2, tActive runs=200 => prior_rate_per_1k_14d = 10.0
	//    - Current 14d (-2d): sigOld1 occ=1 + sigCanon occ=3 (=4 total!), tActive runs=100 (must NOT double count!) => rate_per_1k_14d = 40.0, delta = +30.0
	//    - 30d window: total occ = 6, total runs = 300 => rate_per_1k = 20.0
	insertDailySig(-20, "e2e-rf-pr", sigOld1, 2, tActive, []int{888})
	insertDailyExec(-20, "e2e-rf-pr", tActive, 200, 2)
	insertDailySig(-2, "e2e-rf-pr", sigOld1, 1, tActive, []int{889})
	insertDailySig(-2, "e2e-rf-pr", sigCanon, 3, tActive, []int{890})
	insertDailyExec(-2, "e2e-rf-pr", tActive, 100, 4)

	// 2. Quiet (sigQuiet on tQuiet):
	//    - Seen -10d (occ=2, runs=100), 0 occ in trailing 7d, 500 runs in trailing 7d (-3d: 300, -1d: 200) -> Quiet (10d)
	insertDailySig(-10, "e2e-rf-pr", sigQuiet, 2, tQuiet, []int{891})
	insertDailyExec(-10, "e2e-rf-pr", tQuiet, 100, 2)
	insertDailyExec(-3, "e2e-rf-pr", tQuiet, 300, 0)
	insertDailyExec(-1, "e2e-rf-pr", tQuiet, 200, 0)

	// 3. Not enough runs (sigLow on tLow):
	//    - Seen -9d (occ=1, runs=50), 0 occ in trailing 7d, 499 runs in trailing 7d (-2d: 499) -> Not enough runs (9d)
	insertDailySig(-9, "e2e-rf-pr", sigLow, 1, tLow, []int{892})
	insertDailyExec(-9, "e2e-rf-pr", tLow, 50, 1)
	insertDailyExec(-2, "e2e-rf-pr", tLow, 499, 0)

	// 4. Resurfaced (sigResurf on tResurf):
	//    - Seen -12d (occ=1, runs=10), quiet -11d..-5d (7 days, 0 occ, 550 runs at -8d), recurred -1d (occ=1, runs=50)
	//    - Notice prior 14d (-27d..-14d) has ZERO runs for tResurf => prior_rate_per_1k_14d = nil, delta_rate_per_1k = nil!
	insertDailySig(-12, "e2e-rf-pr", sigResurf, 1, tResurf, []int{893})
	insertDailyExec(-12, "e2e-rf-pr", tResurf, 10, 1)
	insertDailyExec(-8, "e2e-rf-pr", tResurf, 550, 0)
	insertDailySig(-1, "e2e-rf-pr", sigResurf, 1, tResurf, []int{894})
	insertDailyExec(-1, "e2e-rf-pr", tResurf, 50, 1)

	// Attach a verdict to sigOld1 (with secret error_context) via POST /api/v1/verdicts.
	verdictBody, _ := json.Marshal(map[string]any{
		"repository": "mattermost/mattermost",
		"verdicts": []any{
			map[string]any{
				"test_id":      tActive.String(),
				"signature_id": sigOld1.String(),
				"label":        "flaky-infra",
				"decided_by":   "llm",
				"summary":      "Redis connection dropped; ping oncall@example.com password=s3cretsum",
				"model":        "claude-sonnet",
				"triage_url":   "https://github.com/mattermost/mattermost/actions/runs/999",
				"error_context": map[string]any{
					"token": "ghp_super_secret_error_context_12345",
				},
			},
		},
	})
	vReq, _ := http.NewRequest(http.MethodPost, env.ServerURL+"/api/v1/verdicts", bytes.NewReader(verdictBody))
	vReq.Header.Set("Content-Type", "application/json")
	vReq.Header.Set("X-API-Key", apiKey)
	vResp, err := http.DefaultClient.Do(vReq)
	if err != nil {
		t.Fatalf("post verdict: %v", err)
	}
	vResp.Body.Close()
	if vResp.StatusCode != http.StatusOK {
		t.Fatalf("post verdict status = %d, want 200", vResp.StatusCode)
	}

	// ---- Assert /api/v1/kpi/failures?window=30d ----
	rawFailures := getRaw(t, env.ServerURL+"/api/v1/kpi/failures?window=30d&sort=occurrences_desc")
	if strings.Contains(rawFailures, "ghp_super_secret_error_context_12345") || strings.Contains(rawFailures, "error_context") {
		t.Fatal("/kpi/failures leaked error_context")
	}
	var failResp kpi.FailuresResponse
	if err := json.Unmarshal([]byte(rawFailures), &failResp); err != nil {
		t.Fatalf("unmarshal /kpi/failures: %v", err)
	}

	if failResp.Summary.TotalSignatures != 4 ||
		failResp.Summary.ActiveCount != 1 ||
		failResp.Summary.ResurfacedCount != 1 ||
		failResp.Summary.QuietCount != 1 ||
		failResp.Summary.NotEnoughRunsCount != 1 ||
		failResp.Summary.TotalOccurrences != 11 ||
		failResp.Summary.TriagedCount != 1 {
		t.Fatalf("unexpected failures summary: %+v", failResp.Summary)
	}

	bySig := map[string]kpi.RecurringFailureRow{}
	for _, row := range failResp.Failures {
		bySig[row.SignatureID] = row
		if row.State == "Fixed" {
			t.Fatalf("state must never be Fixed: %+v", row)
		}
	}

	activeRow, ok := bySig[sigCanon.String()]
	if !ok {
		t.Fatalf("canonical signature %s missing from /kpi/failures (keys=%v)", sigCanon, len(bySig))
	}
	if _, mergedPresent := bySig[sigOld1.String()]; mergedPresent {
		t.Fatal("merged alias sigOld1 must not appear as a separate row")
	}
	if activeRow.State != kpi.FailureStateActive || activeRow.QuietDays != nil {
		t.Fatalf("activeRow state = (%q, %v), want Active/nil", activeRow.State, activeRow.QuietDays)
	}
	if activeRow.OccurrenceCount != 6 || activeRow.AffectedTestCount != 1 || activeRow.AffectedTestRuns != 300 {
		t.Fatalf("activeRow counts = occ:%d tests:%d runs:%d, want 6/1/300",
			activeRow.OccurrenceCount, activeRow.AffectedTestCount, activeRow.AffectedTestRuns)
	}
	assertNearPtr(t, "active rate_per_1k (30d)", activeRow.RatePer1k, 20.0, 1e-6)
	assertNearPtr(t, "active rate_per_1k_14d", activeRow.RatePer1k14d, 40.0, 1e-6)
	assertNearPtr(t, "active prior_rate_per_1k_14d", activeRow.PriorRatePer1k14d, 10.0, 1e-6)
	assertNearPtr(t, "active delta_rate_per_1k", activeRow.DeltaRatePer1k, 30.0, 1e-6)
	if activeRow.LatestVerdictLabel == nil || *activeRow.LatestVerdictLabel != "flaky-infra" {
		t.Fatalf("activeRow latest_verdict_label = %v, want flaky-infra", activeRow.LatestVerdictLabel)
	}
	if len(activeRow.MergedSignatureIDs) != 2 {
		t.Fatalf("activeRow merged_signature_ids = %v, want 2 merged IDs", activeRow.MergedSignatureIDs)
	}

	quietRow, ok := bySig[sigQuiet.String()]
	if !ok || quietRow.State != kpi.FailureStateQuiet || quietRow.QuietDays == nil || *quietRow.QuietDays != 10 {
		t.Fatalf("quietRow = %+v, want Quiet (10d)", quietRow)
	}

	lowRow, ok := bySig[sigLow.String()]
	if !ok || lowRow.State != kpi.FailureStateNotEnoughRuns || lowRow.QuietDays == nil || *lowRow.QuietDays != 9 {
		t.Fatalf("lowRow = %+v, want Not enough runs (9d)", lowRow)
	}

	resurfRow, ok := bySig[sigResurf.String()]
	if !ok || resurfRow.State != kpi.FailureStateResurfaced || resurfRow.QuietDays != nil {
		t.Fatalf("resurfRow = %+v, want Resurfaced/nil", resurfRow)
	}
	if resurfRow.PriorRatePer1k14d != nil || resurfRow.DeltaRatePer1k != nil {
		t.Fatalf("resurfRow prior/delta = (%v, %v), want nil/nil due to 0 prior runs",
			resurfRow.PriorRatePer1k14d, resurfRow.DeltaRatePer1k)
	}

	// Verify Resurfaced persists under window=14d as well.
	fail14d := getJSON[kpi.FailuresResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=14d")
	foundResurf14d := false
	for _, r := range fail14d.Failures {
		if r.SignatureID == sigResurf.String() {
			foundResurf14d = true
			if r.State != kpi.FailureStateResurfaced {
				t.Fatalf("under window=14d resurfRow state = %q, want Resurfaced", r.State)
			}
		}
	}
	if !foundResurf14d {
		t.Fatal("sigResurf missing under window=14d")
	}

	// ---- Assert GET /api/v1/kpi/failures/{oldMergedID} lineage + detail + redaction ----
	rawDetail := getRaw(t, env.ServerURL+"/api/v1/kpi/failures/"+sigOld1.String()+"?window=30d")
	for label, body := range map[string]string{"list": rawFailures, "detail": rawDetail} {
		for _, secret := range []string{"s3cretpw", "hunter2", "abc123", "s3cretpass", "s3cretsum", "oncall@example.com"} {
			if strings.Contains(body, secret) {
				t.Fatalf("/kpi/failures %s leaked stored credential %q", label, secret)
			}
		}
	}
	if strings.Contains(rawDetail, "ghp_super_secret_error_context_12345") || strings.Contains(rawDetail, "error_context") {
		t.Fatal("/kpi/failures/{id} leaked error_context")
	}
	var detail kpi.FailureDetailResponse
	if err := json.Unmarshal([]byte(rawDetail), &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if detail.RequestedSignatureID != sigOld1.String() || detail.CanonicalSignatureID != sigCanon.String() {
		t.Fatalf("detail IDs = (%s -> %s), want (%s -> %s)",
			detail.RequestedSignatureID, detail.CanonicalSignatureID, sigOld1, sigCanon)
	}
	if detail.MergedIntoID == nil || *detail.MergedIntoID != sigOld2.String() {
		t.Fatalf("detail merged_into_id = %v, want %s", detail.MergedIntoID, sigOld2)
	}
	if detail.State != kpi.FailureStateActive || detail.OccurrenceCount != 6 || detail.AffectedTestRuns != 300 {
		t.Fatalf("detail metrics = state:%s occ:%d runs:%d", detail.State, detail.OccurrenceCount, detail.AffectedTestRuns)
	}
	if detail.FirstSeen.ReportGroupID == nil || *detail.FirstSeen.ReportGroupID != gFirst.String() ||
		detail.FirstSeen.CommitSHA == nil || *detail.FirstSeen.CommitSHA != "first-seen-sha" ||
		detail.FirstSeen.GHPRNumber == nil || *detail.FirstSeen.GHPRNumber != prFirst {
		t.Fatalf("detail first_seen = %+v", detail.FirstSeen)
	}
	if detail.LatestVerdict == nil || detail.LatestVerdict.Label != "flaky-infra" ||
		detail.LatestVerdict.Model == nil || *detail.LatestVerdict.Model != "claude-sonnet" ||
		detail.LatestVerdict.TriageURL == nil || detail.LatestVerdict.Summary == nil {
		t.Fatalf("detail latest_verdict = %+v", detail.LatestVerdict)
	}
	if len(detail.DailySeries) != 30 {
		t.Fatalf("detail daily_series len = %d, want 30", len(detail.DailySeries))
	}
	if len(detail.AffectedTests) != 1 || detail.AffectedTests[0].TestID != tActive.String() {
		t.Fatalf("detail affected_tests = %+v", detail.AffectedTests)
	}
	if len(detail.AffectedRepos) != 1 || detail.AffectedRepos[0].Repository != "mattermost/mattermost" {
		t.Fatalf("detail affected_repos = %+v", detail.AffectedRepos)
	}

	// ---- Assert 400 and 404 on /kpi/failures/{id} ----
	badResp, err := http.Get(env.ServerURL + "/api/v1/kpi/failures/invalid-uuid") //nolint:gosec
	if err != nil {
		t.Fatalf("GET invalid uuid: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid uuid status = %d, want 400", badResp.StatusCode)
	}

	notFoundResp, err := http.Get(env.ServerURL + "/api/v1/kpi/failures/" + uuid.NewString()) //nolint:gosec
	if err != nil {
		t.Fatalf("GET unknown uuid: %v", err)
	}
	notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown uuid status = %d, want 404", notFoundResp.StatusCode)
	}

	// ---- Assert KPISummaryResponse.recurring_failures & weekly_series[].recurring_failures_count ----
	summary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=30d")
	if summary.RecurringFailures == nil || *summary.RecurringFailures != failResp.Summary {
		t.Fatalf("summary.recurring_failures = %+v, want %+v", summary.RecurringFailures, failResp.Summary)
	}
	mondayOf := func(dayOffset int) string {
		d := today.AddDate(0, 0, dayOffset)
		u := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
		offset := (int(u.Weekday()) + 6) % 7 // Monday = 0, Sunday = 6
		return u.AddDate(0, 0, -offset).Format("2006-01-02")
	}
	wantWeeklyCanon := map[string]map[uuid.UUID]struct{}{}
	for _, seed := range []struct {
		dayOffset int
		canonID   uuid.UUID
	}{
		{-20, sigCanon},
		{-12, sigResurf},
		{-10, sigQuiet},
		{-9, sigLow},
		{-2, sigCanon},
		{-1, sigResurf},
	} {
		wk := mondayOf(seed.dayOffset)
		if wantWeeklyCanon[wk] == nil {
			wantWeeklyCanon[wk] = map[uuid.UUID]struct{}{}
		}
		wantWeeklyCanon[wk][seed.canonID] = struct{}{}
	}
	hasEmptyWeek := false
	hasNonZeroWeek := false
	for _, wp := range summary.WeeklySeries {
		if wp.RecurringFailuresCount == nil {
			t.Fatalf("weekly_series[%s].recurring_failures_count is nil", wp.WeekStart)
		}
		want := len(wantWeeklyCanon[wp.WeekStart])
		if *wp.RecurringFailuresCount != want {
			t.Fatalf("weekly_series[%s].recurring_failures_count = %d, want %d", wp.WeekStart, *wp.RecurringFailuresCount, want)
		}
		if want == 0 {
			hasEmptyWeek = true
		} else {
			hasNonZeroWeek = true
		}
	}
	if !hasEmptyWeek || !hasNonZeroWeek {
		t.Fatalf("expected both an empty week and a non-zero week in weekly_series: %+v", summary.WeeklySeries)
	}
}

func TestKPI_RecurringFailuresCrossScopeFirstSeenAndLassoCycle(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)

	tCross := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:rf-cross", "RF > cross scope")
	tLasso := insertTest(t, ctx, env.Pool, "mattermost/mattermost", "playwright", "h:rf-lasso", "RF > lasso cycle")

	// 1. Cross-scope first_seen_at regression:
	//    sCross occurred on stage='main' at -25d (global first_seen_at = -25d).
	//    On stage='pr', tCross had 600 passing runs at -20d and sCross occurred for the
	//    very first time on stage='pr' at -1d.
	//    Querying ?stage=pr must classify sCross as Active (not Resurfaced) on both /failures and /failures/{id}.
	var sCross uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at
		) VALUES ($1, $2, 'TimeoutError', 'cross scope first seen', 'e2e/cross.spec.ts:10', 'TimeoutError: cross', $3)
		RETURNING id
	`, strings.Repeat("c", 64), errorsig.AlgoVersion, today.AddDate(0, 0, -25)).Scan(&sCross); err != nil {
		t.Fatalf("insert sCross: %v", err)
	}

	insertMetric := func(dayOffset int, stage, lane string, sigID uuid.UUID, occ int, testID uuid.UUID) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_signature_metrics (
				metric_date, repository, app, stage, lane, platform, signature_id,
				occurrence_count, raw_attempt_count, group_count, affected_test_ids, pr_numbers, last_seen_at
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', $2, $3, '', $4, $5, $5, 1, $6, '{}'::integer[], $7)
		`, d, stage, lane, sigID, occ, []uuid.UUID{testID}, d.Add(time.Hour)); err != nil {
			t.Fatalf("insert metric (%d, %s, %s): %v", dayOffset, stage, lane, err)
		}
	}
	insertExec := func(dayOffset int, stage, lane string, testID uuid.UUID, runs, fails int) {
		t.Helper()
		d := today.AddDate(0, 0, dayOffset)
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id,
				run_count, pass_count, fail_count, flaky_count, skip_count
			) VALUES ($1, 'mattermost/mattermost', 'mattermost', $2, $3, '', $4, $5, $6, $7, 0, 0)
		`, d, stage, lane, testID, runs, runs-fails, fails); err != nil {
			t.Fatalf("insert exec (%d, %s, %s): %v", dayOffset, stage, lane, err)
		}
	}

	insertMetric(-25, "main", "e2e-cross-main", sCross, 1, tCross)
	insertExec(-25, "main", "e2e-cross-main", tCross, 10, 1)
	insertExec(-20, "pr", "e2e-cross-pr", tCross, 600, 0)
	insertMetric(-1, "pr", "e2e-cross-pr", sCross, 1, tCross)
	insertExec(-1, "pr", "e2e-cross-pr", tCross, 10, 1)

	prList := getJSON[kpi.FailuresResponse](t, env.ServerURL+"/api/v1/kpi/failures?repo=mattermost/mattermost&stage=pr&window=30d")
	if len(prList.Failures) != 1 || prList.Failures[0].SignatureID != sCross.String() {
		t.Fatalf("prList.Failures = %+v, want 1 row for %s", prList.Failures, sCross)
	}
	if prList.Failures[0].State != kpi.FailureStateActive {
		t.Fatalf("GET /kpi/failures?stage=pr state = %q, want %q", prList.Failures[0].State, kpi.FailureStateActive)
	}
	prDetail := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sCross.String()+"?repo=mattermost/mattermost&stage=pr&window=30d")
	if prDetail.State != kpi.FailureStateActive {
		t.Fatalf("GET /kpi/failures/{id}?stage=pr state = %q, want %q", prDetail.State, kpi.FailureStateActive)
	}

	// Unscoped (global across main + pr): was seen at -25d on main, had 600 runs at -20d, recurred at -1d => Resurfaced.
	unscopedDetail := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sCross.String()+"?window=30d")
	if unscopedDetail.State != kpi.FailureStateResurfaced {
		t.Fatalf("unscoped GET /kpi/failures/{id} state = %q, want %q", unscopedDetail.State, kpi.FailureStateResurfaced)
	}

	// 2. Lasso cycle canonicalization regression:
	//    L1 -> L2 -> L3 -> L2 with L1 < L2 < L3.
	//    Minimum UUID among cycle members {L2, L3} is L2 (not L1).
	l1 := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	l2 := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	l3 := uuid.MustParse("00000000-0000-4000-8000-000000000003")

	for _, sig := range []struct {
		id uuid.UUID
		fp string
	}{
		{l1, strings.Repeat("d", 64)},
		{l2, strings.Repeat("e", 64)},
		{l3, strings.Repeat("f", 64)},
	} {
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO failure_signatures (
				id, fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at
			) VALUES ($1, $2, $3, 'LassoError', 'lasso cycle error', 'e2e/lasso.spec.ts:1', 'LassoError', $4)
		`, sig.id, sig.fp, errorsig.AlgoVersion, today.AddDate(0, 0, -5)); err != nil {
			t.Fatalf("insert lasso sig %s: %v", sig.id, err)
		}
	}
	for _, edge := range []struct {
		from, to uuid.UUID
	}{
		{l1, l2},
		{l2, l3},
		{l3, l2},
	} {
		if _, err := env.Pool.Exec(ctx, `UPDATE failure_signatures SET merged_into_id = $1 WHERE id = $2`, edge.to, edge.from); err != nil {
			t.Fatalf("update merged_into_id %s->%s: %v", edge.from, edge.to, err)
		}
	}

	insertMetric(-1, "pr", "e2e-lasso", l1, 1, tLasso)
	insertMetric(-1, "pr", "e2e-lasso", l2, 2, tLasso)
	insertExec(-1, "pr", "e2e-lasso", tLasso, 100, 3)

	lassoList := getJSON[kpi.FailuresResponse](t, env.ServerURL+"/api/v1/kpi/failures?lane=e2e-lasso&window=30d")
	if lassoList.Summary.TotalSignatures != 1 || lassoList.Summary.TotalOccurrences != 3 || len(lassoList.Failures) != 1 {
		t.Fatalf("lassoList summary/len = (%+v, %d), want 1 sig / 3 occ", lassoList.Summary, len(lassoList.Failures))
	}
	if lassoList.Failures[0].SignatureID != l2.String() || lassoList.Failures[0].OccurrenceCount != 3 || lassoList.Failures[0].AffectedTestRuns != 100 {
		t.Fatalf("lassoList row = %+v, want sig=%s occ=3 runs=100", lassoList.Failures[0], l2)
	}

	for _, reqID := range []uuid.UUID{l1, l2, l3} {
		d := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+reqID.String()+"?lane=e2e-lasso&window=30d")
		if d.CanonicalSignatureID != l2.String() || d.OccurrenceCount != 3 || d.AffectedTestRuns != 100 {
			t.Fatalf("GET /kpi/failures/%s = canon:%s occ:%d runs:%d, want canon:%s occ:3 runs:100",
				reqID, d.CanonicalSignatureID, d.OccurrenceCount, d.AffectedTestRuns, l2)
		}
		if len(d.MergedSignatureIDs) != 2 || d.MergedSignatureIDs[0] != l1.String() || d.MergedSignatureIDs[1] != l3.String() {
			t.Fatalf("GET /kpi/failures/%s merged_signature_ids = %v, want [%s %s]", reqID, d.MergedSignatureIDs, l1, l3)
		}
	}

	lassoSummary := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?lane=e2e-lasso&window=30d")
	if lassoSummary.RecurringFailures == nil ||
		lassoSummary.RecurringFailures.TotalSignatures != 1 ||
		lassoSummary.RecurringFailures.TotalOccurrences != 3 {
		t.Fatalf("lassoSummary.RecurringFailures = %+v, want total_sig=1 total_occ=3", lassoSummary.RecurringFailures)
	}
	weeklyCountSum := 0
	for _, wp := range lassoSummary.WeeklySeries {
		if wp.RecurringFailuresCount != nil {
			weeklyCountSum += *wp.RecurringFailuresCount
		}
	}
	if weeklyCountSum != 1 {
		t.Fatalf("lassoSummary weekly recurring_failures_count sum = %d, want 1", weeklyCountSum)
	}
}

func TestKPI_RecurringFailureGroupCountsAreDistinctPerGroupAndTest(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at)
		VALUES ($1, $2, 'group count signature', $3)
		RETURNING id
	`, strings.Repeat("c", 64), errorsig.AlgoVersion, now.AddDate(0, 0, -3)).Scan(&sigID); err != nil {
		t.Fatalf("insert signature: %v", err)
	}
	const repo = "mattermost/mattermost-mobile"
	tA := insertTest(t, ctx, env.Pool, repo, "detox", "h:gc-a", "GC > a")
	tB := insertTest(t, ctx, env.Pool, repo, "detox", "h:gc-b", "GC > b")

	seed := func(runID string, age int, platforms map[string]uuid.UUID) {
		t.Helper()
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "detox", Name: "detox-pr", Status: "completed", Repo: repo,
			Branch: "pr-" + runID, Commit: "gc-sha-" + runID, RunID: runID, Attempt: "1",
			Stage: "pr", CreatedAt: now.AddDate(0, 0, -age),
		})
		for platform, testID := range platforms {
			rid := insertReport(t, ctx, env.Pool, gid, "detox-"+platform, platform)
			sid := insertSuite(t, ctx, env.Pool, rid, "GC")
			insertCaseWithSig(t, ctx, env.Pool, sid, testID, sigID, "fail", "failed", 0, 0)
		}
		mustRefresh(t, ctx, env.Pool, gid)
	}
	// G1: test A fails on both platforms. G2 (same day, later): test B fails on iOS only.
	seed("gc-1", 1, map[string]uuid.UUID{"ios": tA, "android": tA})
	seed("gc-2", 1, map[string]uuid.UUID{"ios": tB})

	detail := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sigID.String()+"?window=30d&limit=101")
	if detail.GroupCount != 2 {
		t.Fatalf("detail group_count = %d, want 2 (one group per run, not per platform)", detail.GroupCount)
	}
	if len(detail.AffectedTests) != 2 {
		t.Fatalf("affected_tests = %+v, want 2", detail.AffectedTests)
	}
	lastSeen := map[string]time.Time{}
	for _, at := range detail.AffectedTests {
		if at.GroupCount != 1 {
			t.Fatalf("affected test %s group_count = %d, want 1", at.FullTitle, at.GroupCount)
		}
		lastSeen[at.TestID] = at.LastSeenAt
	}
	if !lastSeen[tA.String()].Before(lastSeen[tB.String()]) {
		t.Fatalf("affected test last_seen_at A=%s B=%s, want A before B (per-test, not signature-wide max)", lastSeen[tA.String()], lastSeen[tB.String()])
	}
	list := getJSON[kpi.FailuresResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=30d")
	if len(list.Failures) != 1 || list.Failures[0].GroupCount != 2 {
		t.Fatalf("list failures = %+v, want 1 row with group_count 2", list.Failures)
	}
}
