//go:build e2e
// +build e2e

package contract

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestKPIContract(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	doc, opts := loadSpec(t)
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatalf("build router: %v", err)
	}
	c := &specClient{env: env, doc: doc, router: router, opts: opts}

	// Empty DB -> 200 conforming to OpenAPI (or 404 on missing path resource).
	exchange(t, c, http.MethodGet, "/api/v1/kpi/overview", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/main-pass", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/first-try", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/run-time", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/main-pass", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/first-try", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/run-time", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/triage", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/false-red", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/search?q=login", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/summary", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/flaky", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/prs/red", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/failures", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/reports/grouped?event=pr&status=failed&cause=flaky_rerun", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/failures/"+uuid.NewString(), "", nil, nil, http.StatusNotFound, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/tests/"+uuid.NewString(), "", nil, nil, http.StatusNotFound, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/triage/"+uuid.NewString(), "", nil, nil, http.StatusNotFound, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/unknown-metric", "", nil, nil, http.StatusNotFound, true)
	exchange(t, c, http.MethodGet, "/api/v1/tests/"+uuid.NewString()+"/state", "", nil, nil, http.StatusNotFound, true)

	// Invalid query params / unknown repo fall back to 200 + notices; invalid UUID path params stay 400.
	for _, u := range []string{
		"/api/v1/kpi/overview?window=99d",
		"/api/v1/kpi/overview?repo=unknown/org",
		"/api/v1/kpi/repos/unknown-repo",
		"/api/v1/kpi/repos/invalid%2Frepo",
		"/api/v1/kpi/summary?window=99d",
		"/api/v1/kpi/summary?stage=invalid",
		"/api/v1/kpi/summary?sort=bogus",
		"/api/v1/kpi/summary?lane=%ZZ",
		"/api/v1/kpi/flaky?window=5d",
		"/api/v1/kpi/flaky?limit=500",
		"/api/v1/kpi/flaky?lane=%ZZ",
		"/api/v1/kpi/triage?verdict=bogus&cursor=bad",
		"/api/v1/kpi/false-red?cursor=bad",
		"/api/v1/kpi/prs/red?window=5d",
		"/api/v1/kpi/prs/red?sort=duration_desc",
		"/api/v1/kpi/prs/red?limit=500",
		"/api/v1/kpi/failures?window=2d",
		"/api/v1/kpi/failures?sort=bogus",
	} {
		raw := exchange(t, c, http.MethodGet, u, "", nil, nil, http.StatusOK, true)
		var noteCheck struct {
			Notices []string `json:"notices"`
		}
		if err := json.Unmarshal(raw, &noteCheck); err != nil {
			t.Fatalf("%s unmarshal notices: %v", u, err)
		}
		if len(noteCheck.Notices) == 0 {
			t.Fatalf("%s expected non-empty notices for invalid query param, got %s", u, string(raw))
		}
	}

	exchange(t, c, http.MethodGet, "/api/v1/kpi/failures/not-a-uuid", "", nil, nil, http.StatusBadRequest, false)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/tests/not-a-uuid", "", nil, nil, http.StatusBadRequest, false)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/triage/not-a-uuid", "", nil, nil, http.StatusBadRequest, false)
	exchange(t, c, http.MethodGet, "/api/v1/tests/not-a-uuid/state", "", nil, nil, http.StatusBadRequest, false)

	// Seed a real flaky test across 2 commits + failure signature + verdict + PR duration + main pass rate + configured PR false-red rerun, refresh rollups, and verify 200 contract.
	ctx := t.Context()
	now := time.Now().UTC()
	var testID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO tests (repository, framework, test_key, file, full_title)
		VALUES ('mattermost/mattermost', 'playwright', 'h:contract-flaky-1', 'e2e/login.spec.ts', 'Login > works')
		RETURNING id
	`).Scan(&testID); err != nil {
		t.Fatalf("insert test: %v", err)
	}
	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at)
		VALUES ('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 2, 'TimeoutError', 'locator timeout', 'e2e/login.spec.ts:10', 'TimeoutError: locator timeout', $1)
		RETURNING id
	`, now.Add(-2*time.Hour)).Scan(&sigID); err != nil {
		t.Fatalf("insert failure_signature: %v", err)
	}
	var mergedOldSigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at, merged_into_id)
		VALUES ('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 1, 'TimeoutError', 'old locator timeout', 'e2e/login.spec.ts:10', 'TimeoutError: old locator timeout', $1, $2)
		RETURNING id
	`, now.Add(-48*time.Hour), sigID).Scan(&mergedOldSigID); err != nil {
		t.Fatalf("insert merged failure_signature: %v", err)
	}

	seedGroup := func(stage, lane, sha, runID, attempt string, prNum *int, durMs *int64, createdAt time.Time, statuses []string, withOrch bool) uuid.UUID {
		var gid, rid, sid uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO report_groups (
				framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
				gh_pr_number, stage, total_duration_ms, created_at, updated_at, last_upload_at
			) VALUES ('playwright', $1, 'completed', 'mattermost/mattermost', 'main', $2, $3, $4, $5, $6, $7, $8, $8, $8)
			RETURNING id
		`, lane, sha, runID, attempt, prNum, stage, durMs, createdAt).Scan(&gid); err != nil {
			t.Fatalf("insert group: %v", err)
		}
		if withOrch {
			if _, err := env.Pool.Exec(ctx, `
				INSERT INTO orchestration_runs (
					repository, commit_sha, gh_run_id, name, gh_run_attempt, framework,
					lease_timeout_ms, idle_timeout_ms, status,
					pending_count, completed_pass_count, total_units,
					dispatch_units_hash, started_at, last_activity_at, terminal_at, owner_oidc_subject
				) VALUES (
					'mattermost/mattermost', $1, $2, $3, $4, 'playwright',
					60000, 60000, 'completed',
					0, 1, 1,
					'\xdeadbeef'::bytea, $5, $5, $5, 'contract-oidc'
				)
			`, sha, runID, lane, attempt, createdAt); err != nil {
				t.Fatalf("insert orchestration_run: %v", err)
			}
		}
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO reports (report_group_id, name, status, created_at, updated_at)
			VALUES ($1, $2, 'complete', $3, $3) RETURNING id
		`, gid, lane, createdAt).Scan(&rid); err != nil {
			t.Fatalf("insert report: %v", err)
		}
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO suites (report_id, title, file, ordinal)
			VALUES ($1, 'Login', 'e2e/login.spec.ts', 0) RETURNING id
		`, rid).Scan(&sid); err != nil {
			t.Fatalf("insert suite: %v", err)
		}
		for i, st := range statuses {
			var sigArg *uuid.UUID
			if st == "failed" {
				sigArg = &sigID
			}
			if _, err := env.Pool.Exec(ctx, `
				INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, ordinal, test_id, signature_id)
				VALUES ($1, 'works', 'Login > works', $2, $3, $3, $4, $5)
			`, sid, st, i, testID, sigArg); err != nil {
				t.Fatalf("insert test_case: %v", err)
			}
		}
		if err := kpi.RefreshGroupRollups(ctx, env.Pool, gid); err != nil {
			t.Fatalf("RefreshGroupRollups: %v", err)
		}
		return gid
	}

	pr := 42
	dur := int64(12345)
	seedGroup("main", "e2e-main", "sha-contract-1", "run-1", "1", nil, nil, now.Add(-2*time.Hour), []string{"failed", "passed"}, false)
	gidPR := seedGroup("pr", "e2e-pr", "sha-contract-2", "run-2", "1", &pr, &dur, now.Add(-2*time.Hour), []string{"failed", "passed"}, true)
	seedGroup("pr", "playwright-full", "sha-contract-pr-red", "run-3", "1", &pr, &dur, now.Add(-30*time.Hour), []string{"failed"}, false)
	seedGroup("pr", "playwright-full", "sha-contract-pr-red", "run-3", "2", &pr, &dur, now.Add(-29*time.Hour), []string{"passed"}, false)
	seedGroup("pr", "playwright-full", "sha-contract-pr-live", "run-4", "1", &pr, &dur, now.Add(-2*time.Hour), []string{"failed"}, false)

	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO verdicts (report_group_id, repository, test_id, signature_id, label, decided_by, summary, model, triage_url, error_context)
		VALUES ($1, 'mattermost/mattermost', $2, $3, 'infra', 'ai', 'transient timeout', 'claude', 'https://example.com/triage/1', '{"secret":"must_not_leak"}'::jsonb)
	`, gidPR, testID, sigID); err != nil {
		t.Fatalf("insert verdict: %v", err)
	}

	rawSummary := exchange(t, c, http.MethodGet, "/api/v1/kpi/summary?app=mattermost&window=30d&sort=lane_asc", "", nil, nil, http.StatusOK, true)
	var summary kpi.SummaryResponse
	if err := json.Unmarshal(rawSummary, &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.E2EDuration.SampleCount != 1 {
		t.Fatalf("e2e_duration.sample_count = %d, want 1", summary.E2EDuration.SampleCount)
	}
	if summary.E2EDuration.P50Ms == nil || *summary.E2EDuration.P50Ms != 12345 {
		t.Fatalf("e2e_duration.p50_ms = %v, want 12345", summary.E2EDuration.P50Ms)
	}
	if summary.E2EDuration.P90Ms == nil || *summary.E2EDuration.P90Ms != 12345 {
		t.Fatalf("e2e_duration.p90_ms = %v, want 12345", summary.E2EDuration.P90Ms)
	}
	exchange(t, c, http.MethodGet, "/api/v1/kpi/overview?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/main-pass?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/first-try?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/metrics/run-time?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/repos/mattermost/mattermost?window=30d", "", nil, nil, http.StatusOK, true)
	rawEscapedRepo := exchange(t, c, http.MethodGet, "/api/v1/kpi/repos/mattermost%2Fmattermost?window=30d", "", nil, nil, http.StatusOK, true)
	var escapedRepoResp kpi.RepoDetailResponse
	if err := json.Unmarshal(rawEscapedRepo, &escapedRepoResp); err != nil {
		t.Fatalf("unmarshal escaped repo detail: %v", err)
	}
	if escapedRepoResp.Repository != "mattermost/mattermost" || len(escapedRepoResp.Notices) != 0 {
		t.Fatalf("escaped repo detail = (repo=%q, notices=%v), want mattermost/mattermost with 0 notices",
			escapedRepoResp.Repository, escapedRepoResp.Notices)
	}
	exchange(t, c, http.MethodGet, "/api/v1/kpi/repos/mattermost?window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/triage?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/triage/"+gidPR.String(), "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/false-red?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/tests/"+testID.String()+"?window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/search?q=login", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/reports/grouped?event=pr&status=failed&cause=flaky_rerun", "", nil, nil, http.StatusOK, true)
	rawGrpBogus := exchange(t, c, http.MethodGet, "/api/v1/reports/grouped?event=bogus&status=bogus&cause=bogus", "", nil, nil, http.StatusOK, true)
	var grpBogusNotes struct {
		Notices []string `json:"notices"`
	}
	if err := json.Unmarshal(rawGrpBogus, &grpBogusNotes); err != nil {
		t.Fatalf("unmarshal bogus grouped notices: %v", err)
	}
	if len(grpBogusNotes.Notices) != 3 {
		t.Fatalf("grouped bogus notices = %v, want 3 notices", grpBogusNotes.Notices)
	}
	exchange(t, c, http.MethodGet, "/api/v1/kpi/summary?app=mattermost&window=7d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/summary?app=mattermost&window=90d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/flaky?app=mattermost&window=14d&sort=flake_rate_desc&page=1&limit=10", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/flaky?app=mattermost&platform=ios&window=14d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/prs/red?app=mattermost&window=30d&sort=created_desc&page=1&limit=10", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/failures?app=mattermost&window=30d&sort=rate_desc&page=1&limit=10", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/failures/"+sigID.String()+"?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/kpi/failures/"+mergedOldSigID.String()+"?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/tests/"+testID.String()+"/state?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	exchange(t, c, http.MethodGet, "/api/v1/tests/"+testID.String()+"/state?app=mattermost&window=7d", "", nil, nil, http.StatusOK, true)
	rawStateWarn := exchange(t, c, http.MethodGet, "/api/v1/tests/"+testID.String()+"/state?window=99d", "", nil, nil, http.StatusOK, true)
	var stateNoteCheck struct {
		Notices []string `json:"notices"`
	}
	if err := json.Unmarshal(rawStateWarn, &stateNoteCheck); err != nil {
		t.Fatalf("unmarshal state notices: %v", err)
	}
	if len(stateNoteCheck.Notices) == 0 {
		t.Fatalf("expected non-empty notices for window=99d on test state")
	}

	// No current verdict -> latest_verdict is null and must still conform.
	if _, err := env.Pool.Exec(ctx, `UPDATE verdicts SET superseded_at = now() WHERE signature_id = $1`, sigID); err != nil {
		t.Fatalf("supersede verdict: %v", err)
	}
	rawDetail := exchange(t, c, http.MethodGet, "/api/v1/kpi/failures/"+sigID.String()+"?app=mattermost&window=30d", "", nil, nil, http.StatusOK, true)
	var detail kpi.FailureDetailResponse
	if err := json.Unmarshal(rawDetail, &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if detail.LatestVerdict != nil {
		t.Fatalf("latest_verdict = %+v, want null", detail.LatestVerdict)
	}
	// Pointer-typed nested objects serialize as null; their schemas must accept it.
	for _, p := range [][2]string{
		{"KPISummaryResponse", "recurring_failures"},
		{"KPISummaryResponse", "triage"},
		{"KPIFailureDetailResponse", "latest_verdict"},
	} {
		if err := doc.Components.Schemas[p[0]].Value.Properties[p[1]].Value.VisitJSON(nil); err != nil {
			t.Errorf("%s.%s rejects null: %v", p[0], p[1], err)
		}
	}
}
