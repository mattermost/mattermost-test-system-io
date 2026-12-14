//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/session"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestMigration000039_UpDownAndNoConcurrentOrTestCasesIndex(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	down40SQL := testenv.ReadMigration(t, "000040_kpi_e2e_lanes.down.sql")
	up40SQL := testenv.ReadMigration(t, "000040_kpi_e2e_lanes.up.sql")
	upSQL := testenv.ReadMigration(t, "000039_kpi_rollups.up.sql")
	downSQL := testenv.ReadMigration(t, "000039_kpi_rollups.down.sql")
	if strings.Contains(strings.ToUpper(upSQL+downSQL), "CONCURRENTLY") {
		t.Fatal("000039 migration must not contain CREATE/DROP INDEX CONCURRENTLY")
	}

	// 000039 must add no index to test_cases or suites: compare their index inventory without and with it.
	rawIndexes := func() []string {
		t.Helper()
		rows, err := env.Pool.Query(ctx, `
			SELECT indexdef FROM pg_indexes
			 WHERE tablename IN ('test_cases', 'suites')
			 ORDER BY indexdef
		`)
		if err != nil {
			t.Fatalf("query pg_indexes: %v", err)
		}
		defs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("collect pg_indexes: %v", err)
		}
		return defs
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

	env.MustExec(t, down40SQL)
	env.MustExec(t, downSQL)
	assertRegclass(false)
	without := rawIndexes()

	env.MustExec(t, upSQL)
	env.MustExec(t, up40SQL)
	assertRegclass(true)
	if with := rawIndexes(); !slices.Equal(without, with) {
		t.Fatalf("000039 changed test_cases/suites indexes:\nwithout: %v\nwith:    %v", without, with)
	}
	for _, def := range rawIndexes() {
		for _, banned := range []string{"kpi", "test_id", "signature_id"} {
			if strings.Contains(def, banned) {
				t.Fatalf("test_cases/suites index must not reference %q: %s", banned, def)
			}
		}
	}

	tx, err := env.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin explain tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
		t.Fatalf("disable seqscan: %v", err)
	}
	planRows, err := tx.Query(ctx, "EXPLAIN DELETE FROM kpi_test_commit_outcomes WHERE repository = 'r' AND commit_sha = 'c'")
	if err != nil {
		t.Fatalf("explain per-commit delete: %v", err)
	}
	plan, err := pgx.CollectRows(planRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect delete plan: %v", err)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "kpi_test_commit_outcomes_commit_idx") {
		t.Fatalf("per-commit delete does not use kpi_test_commit_outcomes_commit_idx:\n%s", strings.Join(plan, "\n"))
	}
}

func TestKPI_IncrementalRefreshIdempotencyConcurrencySweepVerdictDeleteAndPrune(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	now := time.Now().UTC()

	apiKey := env.IssueAPIKey(t, "kpi-lifecycle")
	adminTok := adminSession(t, env)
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
	// Also confirm secret error_context is never stored in kpi_group_rollups / kpi_daily_lane_metrics.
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
	var affectedProjects []string
	if err := env.Pool.QueryRow(ctx, "SELECT affected_test_projects FROM kpi_group_signature_rollups WHERE report_group_id = $1 AND signature_id = $2", gid, sigID).Scan(&affectedProjects); err != nil {
		t.Fatalf("query affected_test_projects: %v", err)
	}
	if len(affectedProjects) != 1 || affectedProjects[0] != tFail.String()+":" {
		t.Fatalf("affected_test_projects = %v, want [%s:]", affectedProjects, tFail)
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
	if status := doDelete(t, ctx, env.ServerURL+"/api/v1/reports/"+gid.String(), adminTok); status != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", status)
	}

	remDaily := countRows(t, ctx, env.Pool, "kpi_daily_lane_metrics")
	remCommit := countRows(t, ctx, env.Pool, "kpi_test_commit_outcomes")
	remExec := countRows(t, ctx, env.Pool, "kpi_daily_test_executions")
	if remDaily != 0 || remCommit != 0 || remExec != 0 {
		t.Fatalf("expected 0 remaining rollups after group delete, got daily=%d commit=%d exec=%d", remDaily, remCommit, remExec)
	}

	// Deleting a missing group returns 404.
	if status := doDelete(t, ctx, env.ServerURL+"/api/v1/reports/"+uuid.NewString(), adminTok); status != http.StatusNotFound {
		t.Fatalf("delete missing status = %d, want 404", status)
	}
}

func TestKPI_ConcurrentDeleteVsVerdictRefreshLeavesZeroOrphans(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()
	client := &http.Client{Timeout: 30 * time.Second}
	now := time.Now().UTC()
	apiKey := env.IssueAPIKey(t, "kpi-delete-race")
	adminTok := adminSession(t, env)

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
	if status := doDelete(t, ctx, env.ServerURL+"/api/v1/reports/"+detGID.String(), adminTok); status != http.StatusNoContent {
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
			req.AddCookie(&http.Cookie{Name: session.CookieName, Value: adminTok})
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

// adminSession inserts an admin user with a live session and returns its token; API keys cannot delete reports.
func adminSession(t *testing.T, env *testenv.Env) string {
	t.Helper()
	var uid uuid.UUID
	if err := env.Pool.QueryRow(context.Background(),
		`INSERT INTO users (github_id, github_login, role) VALUES ($1, $2, 'admin') RETURNING id`,
		time.Now().UnixNano(), "kpi-admin-"+uuid.NewString()[:8]).Scan(&uid); err != nil {
		t.Fatalf("insert admin user: %v", err)
	}
	tok := session.TokenPrefix + uuid.NewString()
	sum := sha256.Sum256([]byte(tok))
	if _, err := env.Pool.Exec(context.Background(),
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`,
		hex.EncodeToString(sum[:]), uid); err != nil {
		t.Fatalf("insert admin session: %v", err)
	}
	return tok
}

func doDelete(t *testing.T, ctx context.Context, url, sessionTok string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
	if err != nil {
		t.Fatalf("new DELETE %s: %v", url, err)
	}
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: sessionTok})
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("DELETE %s: %v", url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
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
