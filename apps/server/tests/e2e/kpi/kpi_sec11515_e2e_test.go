//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/errorsig"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/testutil/oidcmock"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

const (
	secMMRepo      = "mattermost/mattermost"
	secMobRepo     = "mattermost/mattermost-mobile"
	secDeskRepo    = "mattermost/desktop"
	secOtherRepo   = "mattermost/other-repo"
	secPWFramework = "playwright"
	secPWFullLane  = "playwright-full"
	secAppMM       = "mattermost"
)

// TestSEC11515_AuthzMergedLineageAndRedaction verifies:
//   - POST /api/v1/verdicts under TSIO_AUTHZ_MODE=enforce rejects anonymous (401),
//     viewer OIDC (403), and wrong-repo uploader OIDC (403), while accepting matching-repo uploader (200).
//   - merged_into_id lookup traversal across GET /api/v1/verdicts/by-signature/{fp} and kpi.Store.QueryFailureDetail.
//   - error_context redaction in Postgres AND zero leakage (neither raw secrets, nor "error_context",
//     nor "[REDACTED]") across the verdict read APIs and the KPI store reads.
func TestSEC11515_AuthzMergedLineageAndRedaction(t *testing.T) {
	env := testenv.Start(
		t,
		testenv.WithAuthzMode(authapi.AuthzEnforce),
		testenv.WithHTMLView(),
		testenv.WithReaperDisabled(),
	)
	ctx := t.Context()

	env.InsertPolicy(t, "sec11515-uploader", 1, string(policy.RoleUploader), map[string]string{
		"repository_owner": "mattermost",
		"workflow":         "ci",
	})
	env.InsertPolicy(t, "sec11515-viewer", 2, string(policy.RoleViewer), map[string]string{
		"repository_owner": "mattermost",
		"workflow":         "viewer",
	})

	uploaderMM := env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:         "repo:mattermost/mattermost:ref:refs/heads/main",
		Audience:        "tsio",
		Repository:      secMMRepo,
		RepositoryOwner: "mattermost",
		Workflow:        "ci",
		Ref:             "refs/heads/main",
	})
	viewerMM := env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:         "repo:mattermost/mattermost:ref:refs/heads/main",
		Audience:        "tsio",
		Repository:      secMMRepo,
		RepositoryOwner: "mattermost",
		Workflow:        "viewer",
		Ref:             "refs/heads/main",
	})
	uploaderOther := env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:         "repo:mattermost/other-repo:ref:refs/heads/main",
		Audience:        "tsio",
		Repository:      secOtherRepo,
		RepositoryOwner: "mattermost",
		Workflow:        "ci",
		Ref:             "refs/heads/main",
	})

	now := time.Now().UTC().Truncate(time.Second)
	testID := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:sec11515-redact", "Redact > login failure")

	fpCanon := strings.Repeat("a", 64)
	fpMid := strings.Repeat("b", 64)
	fpOld := strings.Repeat("c", 64)

	insertSigWithMerge := func(fp, msg string, mergedInto *uuid.UUID) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (
				fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message,
				first_seen_at, merged_into_id
			) VALUES ($1, $2, 'TimeoutError', $3, 'e2e/redact.spec.ts:12', $3, $4, $5)
			RETURNING id
		`, fp, errorsig.AlgoVersion, msg, now.Add(-48*time.Hour), mergedInto).Scan(&id); err != nil {
			t.Fatalf("insert signature %s: %v", fp, err)
		}
		return id
	}
	sigCanon := insertSigWithMerge(fpCanon, "canonical login button timeout", nil)
	sigMid := insertSigWithMerge(fpMid, "mid login button timeout", &sigCanon)
	sigOld := insertSigWithMerge(fpOld, "old login button timeout", &sigMid)

	prNum := 777
	rgID := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-777", Commit: "sha-redact-777", RunID: "run-redact-777",
		Attempt: "1", PRNum: &prNum, Stage: "pr", CreatedAt: now.Add(-30 * time.Hour),
		DurMs: int64Ptr(45000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-redact-777", RunID: "run-redact-777",
		Name: secPWFullLane, Attempt: "1", Status: "completed", FailCount: 1, StartedAt: now.Add(-30 * time.Hour),
	})
	repID := testenv.InsertReport(t, env.Pool, rgID, secPWFullLane, "")
	suiteID := testenv.InsertSuite(t, env.Pool, repID, "Redact")
	testenv.InsertCaseWithSig(t, env.Pool, suiteID, testID, sigOld, "login failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, rgID)

	const (
		secretAPIToken   = "ghp_Sec11515SentinelPAT9876543210abcd"
		secretAnthropic  = "sk-ant-Sec11515SentinelKey998877665544"
		secretEmail      = "sec11515-audit-user@mattermost.example"
		secretURLPass    = "Sec11515CredURLPass77"
		secretURLSig     = "Sec11515AmzSig66"
		secretRawKeyVal  = "Sec11515RawSecretKeyValue55"
		secretAuthHeader = "Sec11515BearerSecret44"
	)
	sentinels := []string{
		secretAPIToken,
		secretAnthropic,
		secretEmail,
		secretURLPass,
		secretURLSig,
		secretRawKeyVal,
		secretAuthHeader,
	}

	verdictPayload := map[string]any{
		"repository":      secMMRepo,
		"report_group_id": rgID.String(),
		"verdicts": []any{
			map[string]any{
				"test_id":      testID.String(),
				"signature_id": sigOld.String(),
				"label":        "flaky-infra",
				"decided_by":   "llm",
				"rule":         "sig-match",
				"confidence":   0.93,
				"summary":      "Login timeout caused by transient CI proxy drop",
				"model":        "claude-sonnet",
				"triage_url":   "https://github.com/mattermost/mattermost/actions/runs/777",
				"error_context": map[string]any{
					"api_token":      secretAPIToken,
					"anthropic_key":  secretAnthropic,
					"committer":      secretEmail,
					"authorization":  "Bearer " + secretAuthHeader,
					"artifact_url":   "https://ci:" + secretURLPass + "@minio.internal/logs/out.zip?X-Amz-Signature=" + secretURLSig,
					"raw_secret_key": secretRawKeyVal,
					"input_tokens":   321,
				},
			},
		},
	}

	// 1. Authz enforcement checks: 401 anonymous, 403 viewer, 403 wrong repo.
	if code, _ := postJSONStatus(t, env.ServerURL+"/api/v1/verdicts", "", verdictPayload); code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST /verdicts status = %d, want 401", code)
	}
	if code, _ := postJSONStatus(t, env.ServerURL+"/api/v1/verdicts", viewerMM, verdictPayload); code != http.StatusForbidden {
		t.Fatalf("viewer POST /verdicts status = %d, want 403", code)
	}
	if code, _ := postJSONStatus(t, env.ServerURL+"/api/v1/verdicts", uploaderOther, verdictPayload); code != http.StatusForbidden {
		t.Fatalf("wrong-repo POST /verdicts status = %d, want 403", code)
	}
	var rejectedCount int
	if err := env.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM verdicts WHERE report_group_id = $1`, rgID).Scan(&rejectedCount); err != nil {
		t.Fatalf("count verdicts after rejected POSTs: %v", err)
	}
	if rejectedCount != 0 {
		t.Fatalf("rejected POST /verdicts wrote %d rows, want 0", rejectedCount)
	}

	// 2. Authorized uploader succeeds (200) and refreshes KPI rollups.
	code, postBody := postJSONStatus(t, env.ServerURL+"/api/v1/verdicts", uploaderMM, verdictPayload)
	if code != http.StatusOK {
		t.Fatalf("authorized POST /verdicts status = %d: %s", code, postBody)
	}
	assertNoSecretOrContextLeak(t, "POST /api/v1/verdicts", string(postBody), sentinels)

	// 3. Assert redacted DB storage in verdicts.error_context.
	var storedErrCtx string
	if err := env.Pool.QueryRow(ctx, `
		SELECT error_context::text
		  FROM verdicts
		 WHERE report_group_id = $1 AND superseded_at IS NULL
	`, rgID).Scan(&storedErrCtx); err != nil {
		t.Fatalf("query stored verdicts.error_context: %v", err)
	}
	for _, s := range sentinels {
		if strings.Contains(storedErrCtx, s) {
			t.Fatalf("stored DB error_context leaked raw secret %q: %s", s, storedErrCtx)
		}
	}
	if !strings.Contains(storedErrCtx, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in stored error_context, got %s", storedErrCtx)
	}
	dec := json.NewDecoder(strings.NewReader(storedErrCtx))
	dec.UseNumber()
	var ctxMap map[string]any
	if err := dec.Decode(&ctxMap); err != nil {
		t.Fatalf("decode stored error_context: %v", err)
	}
	if tokNum, ok := ctxMap["input_tokens"].(json.Number); !ok || tokNum.String() != "321" {
		t.Fatalf("expected safe numeric field input_tokens=321 preserved in stored error_context, got %#v (%s)", ctxMap["input_tokens"], storedErrCtx)
	}

	// 4. Assert merged_into_id traversal + zero leakage across ALL read APIs.
	bySigBody := getRaw(t, env.ServerURL+"/api/v1/verdicts/by-signature/"+fpOld)
	assertNoSecretOrContextLeak(t, "GET /api/v1/verdicts/by-signature/{fpOld}", bySigBody, sentinels)
	var bySigResp struct {
		Fingerprint string `json:"fingerprint"`
		Label       string `json:"label"`
	}
	if err := json.Unmarshal([]byte(bySigBody), &bySigResp); err != nil {
		t.Fatalf("decode by-signature: %v", err)
	}
	if bySigResp.Fingerprint != fpOld {
		t.Fatalf("unexpected fingerprint in by-signature response: %q, want %q", bySigResp.Fingerprint, fpOld)
	}
	if bySigResp.Label != "flaky-infra" {
		t.Fatalf("by-signature label = %q, want flaky-infra", bySigResp.Label)
	}

	// Also query canonical fingerprint via merged_into_id lineage!
	byCanonBody := getRaw(t, env.ServerURL+"/api/v1/verdicts/by-signature/"+fpCanon)
	assertNoSecretOrContextLeak(t, "GET /api/v1/verdicts/by-signature/{fpCanon}", byCanonBody, sentinels)
	var byCanonResp struct {
		Fingerprint string `json:"fingerprint"`
		Label       string `json:"label"`
	}
	if err := json.Unmarshal([]byte(byCanonBody), &byCanonResp); err != nil {
		t.Fatalf("decode by-signature canonical: %v", err)
	}
	if byCanonResp.Fingerprint != fpOld {
		t.Fatalf("unexpected fingerprint in canonical by-signature response: %q, want %q", byCanonResp.Fingerprint, fpOld)
	}
	if byCanonResp.Label != "flaky-infra" {
		t.Fatalf("canonical by-signature label = %q, want flaky-infra", byCanonResp.Label)
	}

	store := &kpi.Store{Pool: env.Pool}
	detailOld, err := store.QueryFailureDetail(ctx, sigOld, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail(sigOld): %v", err)
	}
	assertNoSecretOrContextLeak(t, "QueryFailureDetail(sigOld)", mustJSON(t, detailOld), sentinels)
	if detailOld.CanonicalSignatureID != sigCanon.String() || detailOld.LatestVerdict == nil || detailOld.LatestVerdict.Label != "flaky-infra" {
		t.Fatalf("unexpected detail for sigOld: canon=%s verdict=%+v", detailOld.CanonicalSignatureID, detailOld.LatestVerdict)
	}

	detailCanon, err := store.QueryFailureDetail(ctx, sigCanon, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail(sigCanon): %v", err)
	}
	assertNoSecretOrContextLeak(t, "QueryFailureDetail(sigCanon)", mustJSON(t, detailCanon), sentinels)

	testState, err := store.QueryTestState(ctx, testID, failureFilters("14d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryTestState: %v", err)
	}
	assertNoSecretOrContextLeak(t, "QueryTestState", mustJSON(t, testState), sentinels)
}

// TestSEC11515_RealOrchestrationRetestChainAndPRRedState tests end-to-end HTTP
// orchestration (/begin, /checkout, /complete) + stateless upload (/reports/begin, /register, /upload)
// + rollup refresh for:
//   - fresh vs reclaim vs retest leases on main first-attempt pass rate (KPI 1)
//   - gh_run_attempt=1 vs rerun (attempt=2) going green
//   - timed_out lane handling
//   - new-commit fix exclusion
//   - red/green state per PR attempt. The false-red reasons named in the seed comments are not asserted yet:
//     nothing computes them until the attribution code lands.
func TestSEC11515_RealOrchestrationRetestChainAndPRRedState(t *testing.T) {
	env := testenv.Start(
		t,
		testenv.WithAuthzMode(authapi.AuthzEnforce),
		testenv.WithHTMLView(),
		testenv.WithReaperDisabled(),
	)
	ctx := t.Context()

	env.InsertPolicy(t, "sec11515-orch-uploader", 1, string(policy.RoleUploader), map[string]string{
		"repository_owner": "mattermost",
		"workflow":         "ci",
	})
	tok := env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:         "repo:mattermost/mattermost:ref:refs/heads/main",
		Audience:        "tsio",
		Repository:      secMMRepo,
		RepositoryOwner: "mattermost",
		Workflow:        "ci",
		Ref:             "refs/heads/main",
	})

	now := time.Now().UTC().Truncate(time.Second)
	todayMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	settledTime := todayMidnight.AddDate(0, 0, -2).Add(12 * time.Hour)

	const (
		errMainOutage = "TimeoutError: main server gateway 502 after 5000ms"
		errMultiPR    = "Error: shared fixture cdn 503 unavailable"
		errUnique     = "AssertionError: pr407 isolated failure"
	)

	makePWSpecJSON := func(title, status string, retry int, errMsg, stack string) map[string]any {
		res := map[string]any{
			"status":   status,
			"duration": 120,
			"retry":    retry,
		}
		if errMsg != "" {
			res["errors"] = []any{map[string]any{"message": errMsg, "stack": stack}}
		}
		return res
	}
	buildPWPayload := func(specFile, title string, results []map[string]any) string {
		hasFail := false
		hasPass := false
		for _, r := range results {
			if r["status"] == "passed" {
				hasPass = true
			} else if r["status"] == "failed" {
				hasFail = true
			}
		}
		testStatus := "expected"
		if hasFail && hasPass {
			testStatus = "flaky"
		} else if hasFail {
			testStatus = "unexpected"
		}
		b, err := json.Marshal(map[string]any{
			"suites": []any{
				map[string]any{
					"title": specFile,
					"file":  specFile,
					"specs": []any{
						map[string]any{
							"title": title,
							"tests": []any{
								map[string]any{
									"projectName": "chromium",
									"status":      testStatus,
									"results":     results,
								},
							},
						},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("marshal pw payload: %v", err)
		}
		return string(b)
	}

	uploadShard := func(repo, lane, branch, commit, runID, attempt, stage string, prNum *int, jobID, pwJSON string) uuid.UUID {
		t.Helper()
		beginReq := map[string]any{
			"repository":             repo,
			"commit":                 commit,
			"gh_run_id":              runID,
			"gh_run_attempt":         attempt,
			"framework":              secPWFramework,
			"name":                   lane,
			"branch":                 branch,
			"stage":                  stage,
			"total_reports_expected": 1,
		}
		if prNum != nil {
			beginReq["gh_pr_number"] = *prNum
		}
		code, bBody := postJSONStatus(t, env.ServerURL+"/api/v1/reports/begin", tok, beginReq)
		if code != http.StatusOK {
			t.Fatalf("reports/begin %s/%s: %d %s", lane, runID, code, bBody)
		}
		var bResp struct {
			ReportID string `json:"report_id"`
		}
		if err := json.Unmarshal(bBody, &bResp); err != nil {
			t.Fatalf("decode begin: %v", err)
		}
		regReq := map[string]any{
			"repository":     repo,
			"commit":         commit,
			"gh_run_id":      runID,
			"gh_run_attempt": attempt,
			"framework":      secPWFramework,
			"name":           lane,
			"branch":         branch,
			"stage":          stage,
			"gh_job_id":      jobID,
			"gh_job_name":    lane,
			"json_files":     []any{map[string]any{"path": "results.json", "size": len(pwJSON)}},
			"screenshots":    []any{},
		}
		if prNum != nil {
			regReq["gh_pr_number"] = *prNum
		}
		code, rBody := postJSONStatus(t, env.ServerURL+"/api/v1/reports/register", tok, regReq)
		if code != http.StatusOK {
			t.Fatalf("reports/register %s/%s: %d %s", lane, runID, code, rBody)
		}
		var rResp struct {
			ReportID string `json:"report_id"`
			UploadID string `json:"upload_id"`
		}
		if err := json.Unmarshal(rBody, &rResp); err != nil {
			t.Fatalf("decode register: %v", err)
		}

		buf := &bytes.Buffer{}
		mw := multipart.NewWriter(buf)
		part, err := mw.CreateFormFile("files", "results.json")
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := part.Write([]byte(pwJSON)); err != nil {
			t.Fatalf("write multipart: %v", err)
		}
		if err := mw.Close(); err != nil {
			t.Fatalf("close multipart: %v", err)
		}
		upCtx, upCancel := context.WithTimeout(ctx, 30*time.Second)
		defer upCancel()
		upReq, err := http.NewRequestWithContext(upCtx, http.MethodPost,
			fmt.Sprintf("%s/api/v1/reports/upload/%s/%s/json", env.ServerURL, rResp.ReportID, rResp.UploadID),
			buf)
		if err != nil {
			t.Fatalf("new upload req: %v", err)
		}
		upReq.Header.Set("Authorization", "Bearer "+tok)
		upReq.Header.Set("Content-Type", mw.FormDataContentType())
		upResp, err := http.DefaultClient.Do(upReq)
		if err != nil {
			t.Fatalf("upload json: %v", err)
		}
		upBody, readErr := io.ReadAll(upResp.Body)
		upResp.Body.Close()
		if readErr != nil {
			t.Fatalf("read upload response %s/%s: %v", lane, runID, readErr)
		}
		if upResp.StatusCode != http.StatusOK {
			t.Fatalf("upload %s/%s: %d %s", lane, runID, upResp.StatusCode, upBody)
		}

		gid := uuid.MustParse(bResp.ReportID)
		pollCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var lastStatus string
		var lastErr error
		for pollCtx.Err() == nil {
			lastErr = env.Pool.QueryRow(pollCtx, `SELECT status FROM report_groups WHERE id = $1`, gid).Scan(&lastStatus)
			if lastErr == nil && lastStatus == "completed" {
				return gid
			}
			select {
			case <-pollCtx.Done():
			case <-time.After(50 * time.Millisecond):
			}
		}
		t.Fatalf("report_group %s (%s/%s) did not reach completed within 15s (last status=%q, err=%v)", gid, lane, runID, lastStatus, lastErr)
		return uuid.Nil
	}

	beginOrch := func(lane, branch, commit, runID, attempt, stage string, prNum *int, units []string, retest bool) uuid.UUID {
		t.Helper()
		du := make([]map[string]any, 0, len(units))
		for _, u := range units {
			du = append(du, map[string]any{"spec_path": u})
		}
		payload := map[string]any{
			"repository":             secMMRepo,
			"commit_sha":             commit,
			"gh_run_id":              runID,
			"name":                   lane,
			"gh_run_attempt":         attempt,
			"branch":                 branch,
			"framework":              secPWFramework,
			"total_reports_expected": 1,
			"retest_on_fail":         retest,
			"retest_budget":          1,
			"lease_timeout_ms":       60_000,
			"idle_timeout_ms":        60_000,
			"dispatch_units":         du,
		}
		if stage != "" {
			payload["stage"] = stage
		}
		if prNum != nil {
			payload["gh_pr_number"] = *prNum
		}
		code, body := postJSONStatus(t, env.ServerURL+"/api/v1/orchestration/begin", tok, payload)
		if code != http.StatusCreated && code != http.StatusOK {
			t.Fatalf("orchestration/begin %s/%s: %d %s", lane, runID, code, body)
		}
		var out struct {
			RunID uuid.UUID `json:"run_id"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode orch begin: %v", err)
		}
		return out.RunID
	}

	checkoutOrch := func(lane, commit, runID, attempt, jobName, jobID string) map[string]any {
		t.Helper()
		code, body := postJSONStatus(t, env.ServerURL+"/api/v1/orchestration/checkout", tok, map[string]any{
			"repository":     secMMRepo,
			"commit_sha":     commit,
			"gh_run_id":      runID,
			"name":           lane,
			"gh_run_attempt": attempt,
			"gh_job_name":    jobName,
			"gh_job_id":      jobID,
			"batch_size":     1,
		})
		if code != http.StatusOK {
			t.Fatalf("orchestration/checkout %s/%s (%s): %d %s", lane, runID, jobID, code, body)
		}
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode checkout: %v", err)
		}
		return out
	}

	completeOrch := func(lane, commit, runID, attempt, jobName, jobID, specPath, status string) {
		t.Helper()
		code, body := postJSONStatus(t, env.ServerURL+"/api/v1/orchestration/complete", tok, map[string]any{
			"repository":     secMMRepo,
			"commit_sha":     commit,
			"gh_run_id":      runID,
			"name":           lane,
			"gh_run_attempt": attempt,
			"gh_job_name":    jobName,
			"gh_job_id":      jobID,
			"results":        []any{map[string]any{"spec_path": specPath, "status": status}},
		})
		if code != http.StatusOK {
			t.Fatalf("orchestration/complete %s/%s (%s): %d %s", lane, runID, jobID, code, body)
		}
	}

	ageGroupAndOrch := func(gid uuid.UUID, orchRunID *uuid.UUID, ts time.Time) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, `
			UPDATE report_groups SET created_at = $2, updated_at = $2, last_upload_at = $2 WHERE id = $1
		`, gid, ts); err != nil {
			t.Fatalf("age report_group %s: %v", gid, err)
		}
		if orchRunID != nil {
			if _, err := env.Pool.Exec(ctx, `
				UPDATE orchestration_runs SET started_at = $2, last_activity_at = $2, terminal_at = $3 WHERE id = $1
			`, *orchRunID, ts, ts.Add(time.Minute)); err != nil {
				t.Fatalf("age orchestration_run %s: %v", *orchRunID, err)
			}
		}
		mustRefresh(t, ctx, env.Pool, gid)
	}

	// ---- 1. Main KPI 1: fresh + reclaim (NO retest!) vs retest vs timed_out vs attempt=2 ----

	// 1a. Main Lane A ("e2e-main-reclaim", attempt=1):
	//     Unit 0 checked out by job-rec-1 (fresh), lease expires -> reclaimed by job-rec-2 (reclaim) and passes!
	//     Because there is NO failed attempt and NO 'retest' lease, strict lane pass rate MUST be TRUE!
	orchReclaim := beginOrch("e2e-main-reclaim", "main", "sha-main-rec", "run-main-rec", "1", "main", nil, []string{"specs/reclaim.spec.ts"}, true)
	coRec1 := checkoutOrch("e2e-main-reclaim", "sha-main-rec", "run-main-rec", "1", "shard-1", "job-rec-1")
	if coRec1["is_retest"].(bool) {
		t.Fatal("first checkout of reclaim lane must have is_retest=false")
	}
	if _, err := env.Pool.Exec(ctx, `UPDATE leases SET deadline = now() - interval '5 seconds' WHERE gh_job_id = 'job-rec-1'`); err != nil {
		t.Fatalf("expire job-rec-1 lease: %v", err)
	}
	coRec2 := checkoutOrch("e2e-main-reclaim", "sha-main-rec", "run-main-rec", "1", "shard-2", "job-rec-2")
	if coRec2["is_retest"].(bool) {
		t.Fatal("reclaim checkout must have is_retest=false")
	}
	completeOrch("e2e-main-reclaim", "sha-main-rec", "run-main-rec", "1", "shard-2", "job-rec-2", "specs/reclaim.spec.ts", "passed")
	var reclaimLeaseKind string
	if err := env.Pool.QueryRow(ctx, `SELECT kind FROM leases WHERE gh_job_id = 'job-rec-2'`).Scan(&reclaimLeaseKind); err != nil {
		t.Fatalf("query reclaim lease kind: %v", err)
	}
	if reclaimLeaseKind != "reclaim" {
		t.Fatalf("job-rec-2 lease kind = %q, want 'reclaim'", reclaimLeaseKind)
	}
	pwRec := buildPWPayload("specs/reclaim.spec.ts", "reclaimed test passes", []map[string]any{
		makePWSpecJSON("reclaimed test passes", "passed", 0, "", ""),
	})
	gidRec := uploadShard(secMMRepo, "e2e-main-reclaim", "main", "sha-main-rec", "run-main-rec", "1", "main", nil, "job-rec-2", pwRec)
	ageGroupAndOrch(gidRec, &orchReclaim, settledTime)

	// 1b. Main Lane B ("e2e-main-retest", attempt=1):
	//     Unit 0 checked out by job-ret-1 (fresh) -> fails; checked out by job-ret-2 (retest, is_retest=true) -> passes!
	//     Standard lane pass = true (completed_fail_count=0), Strict lane pass = FALSE (has_retried_unit=true)!
	//     Test-level KPI 1: retry 0 failed + retry 1 passed -> first_attempt_passed = false!
	//     Also carries errMainOutage on a separate failing test? No: keep unit 0 passing on retest, and have a dedicated
	//     main outage lane ("e2e-main-outage") failing with errMainOutage so sigMain is on main!
	orchRetest := beginOrch("e2e-main-retest", "main", "sha-main-ret", "run-main-ret", "1", "main", nil, []string{"specs/retest.spec.ts"}, true)
	_ = checkoutOrch("e2e-main-retest", "sha-main-ret", "run-main-ret", "1", "shard-1", "job-ret-1")
	completeOrch("e2e-main-retest", "sha-main-ret", "run-main-ret", "1", "shard-1", "job-ret-1", "specs/retest.spec.ts", "failed")
	coRet2 := checkoutOrch("e2e-main-retest", "sha-main-ret", "run-main-ret", "1", "shard-2", "job-ret-2")
	if !coRet2["is_retest"].(bool) {
		t.Fatal("retest checkout must have is_retest=true")
	}
	completeOrch("e2e-main-retest", "sha-main-ret", "run-main-ret", "1", "shard-2", "job-ret-2", "specs/retest.spec.ts", "passed")
	var retestLeaseKind string
	if err := env.Pool.QueryRow(ctx, `SELECT kind FROM leases WHERE gh_job_id = 'job-ret-2'`).Scan(&retestLeaseKind); err != nil {
		t.Fatalf("query retest lease kind: %v", err)
	}
	if retestLeaseKind != "retest" {
		t.Fatalf("job-ret-2 lease kind = %q, want 'retest'", retestLeaseKind)
	}
	pwRet := buildPWPayload("specs/retest.spec.ts", "retried test passes", []map[string]any{
		makePWSpecJSON("retried test passes", "failed", 0, "Error: flaky button", "Error: flaky button\n    at specs/retest.spec.ts:5:2"),
		makePWSpecJSON("retried test passes", "passed", 1, "", ""),
	})
	gidRet := uploadShard(secMMRepo, "e2e-main-retest", "main", "sha-main-ret", "run-main-ret", "1", "main", nil, "job-ret-2", pwRet)
	ageGroupAndOrch(gidRet, &orchRetest, settledTime)

	// 1c. Main Lane B rerun (attempt=2) -> MUST be ignored by KPI 1!
	pwRetAtt2 := buildPWPayload("specs/retest.spec.ts", "retried test passes", []map[string]any{
		makePWSpecJSON("retried test passes", "passed", 0, "", ""),
	})
	gidRetAtt2 := uploadShard(secMMRepo, "e2e-main-retest", "main", "sha-main-ret", "run-main-ret", "2", "main", nil, "job-ret-att2", pwRetAtt2)
	ageGroupAndOrch(gidRetAtt2, nil, settledTime.Add(time.Hour))

	// 1d. Main Lane C ("e2e-main-timeout", attempt=1): timed_out via MarkRunTimedOut with no upload.
	//     MarkRunTimedOut never touches report_groups, so the group /orchestration/begin seeded stays
	//     in_progress and KPI 1 (completed groups only) excludes this lane.
	orchTO := beginOrch("e2e-main-timeout", "main", "sha-main-to", "run-main-to", "1", "main", nil, []string{"specs/to.spec.ts"}, false)
	_ = checkoutOrch("e2e-main-timeout", "sha-main-to", "run-main-to", "1", "shard-1", "job-to-1")
	if _, err := env.Pool.Exec(ctx, `UPDATE orchestration_runs SET last_activity_at = now() - interval '10 minutes' WHERE id = $1`, orchTO); err != nil {
		t.Fatalf("backdate orchTO: %v", err)
	}
	if timedOut, err := env.Orchestrator.MarkRunTimedOut(ctx, orchTO); err != nil || !timedOut {
		t.Fatalf("MarkRunTimedOut = (%v, %v), want (true, nil)", timedOut, err)
	}
	var gidMainTO uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		SELECT id
		  FROM report_groups
		 WHERE repository = $1 AND commit_sha = 'sha-main-to' AND gh_run_id = 'run-main-to' AND name = 'e2e-main-timeout' AND gh_run_attempt = '1'
	`, secMMRepo).Scan(&gidMainTO); err != nil {
		t.Fatalf("query timed_out main report_group: %v", err)
	}
	ageGroupAndOrch(gidMainTO, &orchTO, settledTime)

	// 1e. Main Lane D ("e2e-main-outage", attempt=1): fails with errMainOutage so sigMain is on main within 24h of settled PRs!
	orchMainOut := beginOrch("e2e-main-outage", "main", "sha-main-out", "run-main-out", "1", "main", nil, []string{"specs/outage.spec.ts"}, false)
	_ = checkoutOrch("e2e-main-outage", "sha-main-out", "run-main-out", "1", "shard-1", "job-out-1")
	completeOrch("e2e-main-outage", "sha-main-out", "run-main-out", "1", "shard-1", "job-out-1", "specs/outage.spec.ts", "failed")
	pwMainOut := buildPWPayload("specs/outage.spec.ts", "main outage check", []map[string]any{
		makePWSpecJSON("main outage check", "failed", 0, errMainOutage, errMainOutage+"\n    at specs/outage.spec.ts:10:4"),
	})
	gidMainOut := uploadShard(secMMRepo, "e2e-main-outage", "main", "sha-main-out", "run-main-out", "1", "main", nil, "job-out-1", pwMainOut)
	ageGroupAndOrch(gidMainOut, &orchMainOut, settledTime)

	// ---- 2. PR False-Red Attribution via real HTTP flows ----
	pr := func(n int) *int { return &n }

	// PR #401: attempt 1 fails with errMainOutage, attempt 2 goes green -> priority MUST choose went_green_on_rerun over failing_elsewhere!
	orch401a1 := beginOrch(secPWFullLane, "pr-401", "sha-pr-401", "run-pr-401", "1", "pr", pr(401), []string{"specs/outage.spec.ts"}, false)
	_ = checkoutOrch(secPWFullLane, "sha-pr-401", "run-pr-401", "1", "shard-1", "job-401-a1")
	completeOrch(secPWFullLane, "sha-pr-401", "run-pr-401", "1", "shard-1", "job-401-a1", "specs/outage.spec.ts", "failed")
	pw401a1 := buildPWPayload("specs/outage.spec.ts", "main outage check", []map[string]any{
		makePWSpecJSON("main outage check", "failed", 0, errMainOutage, errMainOutage+"\n    at specs/outage.spec.ts:10:4"),
	})
	gid401a1 := uploadShard(secMMRepo, secPWFullLane, "pr-401", "sha-pr-401", "run-pr-401", "1", "pr", pr(401), "job-401-a1", pw401a1)
	ageGroupAndOrch(gid401a1, &orch401a1, settledTime)

	orch401a2 := beginOrch(secPWFullLane, "pr-401", "sha-pr-401", "run-pr-401", "2", "pr", pr(401), []string{"specs/outage.spec.ts"}, false)
	_ = checkoutOrch(secPWFullLane, "sha-pr-401", "run-pr-401", "2", "shard-1", "job-401-a2")
	completeOrch(secPWFullLane, "sha-pr-401", "run-pr-401", "2", "shard-1", "job-401-a2", "specs/outage.spec.ts", "passed")
	pw401a2 := buildPWPayload("specs/outage.spec.ts", "main outage check", []map[string]any{
		makePWSpecJSON("main outage check", "passed", 0, "", ""),
	})
	gid401a2 := uploadShard(secMMRepo, secPWFullLane, "pr-401", "sha-pr-401", "run-pr-401", "2", "pr", pr(401), "job-401-a2", pw401a2)
	ageGroupAndOrch(gid401a2, &orch401a2, settledTime.Add(time.Hour))

	// PR #402: fails with errMainOutage (same as main within 24h), no rerun -> failing_elsewhere (failing_on_main=true).
	orch402 := beginOrch(secPWFullLane, "pr-402", "sha-pr-402", "run-pr-402", "1", "pr", pr(402), []string{"specs/outage.spec.ts"}, false)
	_ = checkoutOrch(secPWFullLane, "sha-pr-402", "run-pr-402", "1", "shard-1", "job-402-a1")
	completeOrch(secPWFullLane, "sha-pr-402", "run-pr-402", "1", "shard-1", "job-402-a1", "specs/outage.spec.ts", "failed")
	gid402 := uploadShard(secMMRepo, secPWFullLane, "pr-402", "sha-pr-402", "run-pr-402", "1", "pr", pr(402), "job-402-a1", pw401a1)
	ageGroupAndOrch(gid402, &orch402, settledTime)

	// PRs #403, #404, #405, #406: fail with errMultiPR (>=3 other PRs within 24h, not on main) -> failing_elsewhere (other_prs_count=3).
	pwMultiPR := buildPWPayload("specs/cdn.spec.ts", "cdn asset check", []map[string]any{
		makePWSpecJSON("cdn asset check", "failed", 0, errMultiPR, errMultiPR+"\n    at specs/cdn.spec.ts:22:3"),
	})
	for _, prNum := range []int{403, 404, 405, 406} {
		sha := fmt.Sprintf("sha-pr-%d", prNum)
		rID := fmt.Sprintf("run-pr-%d", prNum)
		jID := fmt.Sprintf("job-%d-a1", prNum)
		oID := beginOrch(secPWFullLane, fmt.Sprintf("pr-%d", prNum), sha, rID, "1", "pr", pr(prNum), []string{"specs/cdn.spec.ts"}, false)
		_ = checkoutOrch(secPWFullLane, sha, rID, "1", "shard-1", jID)
		completeOrch(secPWFullLane, sha, rID, "1", "shard-1", jID, "specs/cdn.spec.ts", "failed")
		gID := uploadShard(secMMRepo, secPWFullLane, fmt.Sprintf("pr-%d", prNum), sha, rID, "1", "pr", pr(prNum), jID, pwMultiPR)
		ageGroupAndOrch(gID, &oID, settledTime)
	}

	// PR #407: fails on sha-pr-407-old with errUnique, then PR #407 pushes sha-pr-407-new which passes ->
	// new-commit fix excluded (went_green_on_rerun=false, reason=other, still_red=false)!
	pwUnique := buildPWPayload("specs/unique.spec.ts", "pr407 check", []map[string]any{
		makePWSpecJSON("pr407 check", "failed", 0, errUnique, errUnique+"\n    at specs/unique.spec.ts:8:1"),
	})
	orch407Old := beginOrch(secPWFullLane, "pr-407", "sha-pr-407-old", "run-pr-407-old", "1", "pr", pr(407), []string{"specs/unique.spec.ts"}, false)
	_ = checkoutOrch(secPWFullLane, "sha-pr-407-old", "run-pr-407-old", "1", "shard-1", "job-407-old")
	completeOrch(secPWFullLane, "sha-pr-407-old", "run-pr-407-old", "1", "shard-1", "job-407-old", "specs/unique.spec.ts", "failed")
	gid407Old := uploadShard(secMMRepo, secPWFullLane, "pr-407", "sha-pr-407-old", "run-pr-407-old", "1", "pr", pr(407), "job-407-old", pwUnique)
	ageGroupAndOrch(gid407Old, &orch407Old, settledTime)

	pw407New := buildPWPayload("specs/unique.spec.ts", "pr407 check", []map[string]any{
		makePWSpecJSON("pr407 check", "passed", 0, "", ""),
	})
	orch407New := beginOrch(secPWFullLane, "pr-407", "sha-pr-407-new", "run-pr-407-new", "1", "pr", pr(407), []string{"specs/unique.spec.ts"}, false)
	_ = checkoutOrch(secPWFullLane, "sha-pr-407-new", "run-pr-407-new", "1", "shard-1", "job-407-new")
	completeOrch(secPWFullLane, "sha-pr-407-new", "run-pr-407-new", "1", "shard-1", "job-407-new", "specs/unique.spec.ts", "passed")
	gid407New := uploadShard(secMMRepo, secPWFullLane, "pr-407", "sha-pr-407-new", "run-pr-407-new", "1", "pr", pr(407), "job-407-new", pw407New)
	ageGroupAndOrch(gid407New, &orch407New, settledTime.Add(2*time.Hour))

	// PR #408: timed_out configured PR E2E lane with 0 signatures -> reason="other", still_red=true.
	orch408TO := beginOrch(secPWFullLane, "pr-408", "sha-pr-408", "run-pr-408", "1", "pr", pr(408), []string{"specs/to-pr.spec.ts"}, false)
	_ = checkoutOrch(secPWFullLane, "sha-pr-408", "run-pr-408", "1", "shard-1", "job-408-to")
	if _, err := env.Pool.Exec(ctx, `UPDATE orchestration_runs SET last_activity_at = now() - interval '10 minutes' WHERE id = $1`, orch408TO); err != nil {
		t.Fatalf("backdate orch408TO: %v", err)
	}
	if timedOut, err := env.Orchestrator.MarkRunTimedOut(ctx, orch408TO); err != nil || !timedOut {
		t.Fatalf("MarkRunTimedOut(408) = (%v, %v), want (true, nil)", timedOut, err)
	}
	var gid408 uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		SELECT id
		  FROM report_groups
		 WHERE repository = $1 AND commit_sha = 'sha-pr-408' AND gh_run_id = 'run-pr-408' AND name = $2 AND gh_run_attempt = '1'
	`, secMMRepo, secPWFullLane).Scan(&gid408); err != nil {
		t.Fatalf("query timed_out pr-408 report_group: %v", err)
	}
	ageGroupAndOrch(gid408, &orch408TO, settledTime)

	laneKPI1 := func(lane string) (lanes, passed, strict, testsRun, firstPass int) {
		t.Helper()
		if err := env.Pool.QueryRow(ctx, `
			SELECT COALESCE(SUM(attempt1_lanes_total), 0), COALESCE(SUM(attempt1_lanes_passed), 0),
			       COALESCE(SUM(attempt1_lanes_strict_pass), 0), COALESCE(SUM(attempt1_tests_run), 0),
			       COALESCE(SUM(attempt1_first_attempt_passed_count), 0)
			  FROM kpi_daily_lane_metrics
			 WHERE repository = $1 AND lane = $2 AND is_all_platforms
		`, secMMRepo, lane).Scan(&lanes, &passed, &strict, &testsRun, &firstPass); err != nil {
			t.Fatalf("query KPI 1 lane metrics %s: %v", lane, err)
		}
		return
	}
	for _, tc := range []struct {
		lane                                       string
		lanes, passed, strict, testsRun, firstPass int
	}{
		{"e2e-main-reclaim", 1, 1, 1, 1, 1},
		{"e2e-main-retest", 1, 1, 0, 1, 0},
		{"e2e-main-timeout", 0, 0, 0, 0, 0},
		{"e2e-main-outage", 1, 0, 0, 1, 0},
	} {
		lanes, passed, strict, testsRun, firstPass := laneKPI1(tc.lane)
		if lanes != tc.lanes || passed != tc.passed || strict != tc.strict || testsRun != tc.testsRun || firstPass != tc.firstPass {
			t.Fatalf("KPI 1 %s = lanes:%d passed:%d strict:%d tests:%d first:%d, want %d/%d/%d/%d/%d",
				tc.lane, lanes, passed, strict, testsRun, firstPass, tc.lanes, tc.passed, tc.strict, tc.testsRun, tc.firstPass)
		}
	}

	for _, tc := range []struct {
		sha, attempt string
		wantRed      bool
	}{
		{"sha-pr-401", "1", true},
		{"sha-pr-401", "2", false},
		{"sha-pr-402", "1", true},
		{"sha-pr-403", "1", true},
		{"sha-pr-407-old", "1", true},
		{"sha-pr-407-new", "1", false},
	} {
		var isRed bool
		if err := env.Pool.QueryRow(ctx, `
			SELECT is_red FROM kpi_group_rollups
			 WHERE repository = $1 AND commit_sha = $2 AND gh_run_attempt = $3 AND is_all_platforms
		`, secMMRepo, tc.sha, tc.attempt).Scan(&isRed); err != nil {
			t.Fatalf("query PR rollup %s attempt %s: %v", tc.sha, tc.attempt, err)
		}
		if isRed != tc.wantRed {
			t.Fatalf("PR rollup %s attempt %s is_red = %v, want %v", tc.sha, tc.attempt, isRed, tc.wantRed)
		}
	}
}

// TestSEC11515_HandComputedUnifiedKPIFixtureSuite seeds a single realistic multi-repo
// (mattermost/mattermost, mattermost/mattermost-mobile, mattermost/desktop), multi-app,
// multi-stage (main, pr), multi-day dataset and verifies kpi.Store.QueryFailureDetail and
// kpi.Store.QueryTestState against the exact same seeded state.
//
// Hand-computed derivations (window=30d, anchor todayMidnight UTC):
//
//	KPI 1 (Main first-attempt pass rate):
//	  - gMain1 (mattermost, e2e-pw-main, -2d, att=1, orch completed fail=1 retried=true):
//	      tMainPass(pass r0 -> first_attempt), tMainFlaky(fail r0 + pass r1 -> flaky), tActiveFail(fail r0)
//	      -> 3 tests run, 1 first-attempt pass; lane_pass=0/1, strict_lane_pass=0/1
//	  - gMain2 (mattermost, e2e-cy-main, -2d, att=1, orch completed fail=0 retried=false):
//	      tMainPass(pass r0) -> 1 test run, 1 first-attempt pass; lane_pass=1/1, strict_lane_pass=1/1
//	  - gMainDesk (desktop, desktop-main, -2d, att=1, upload-only):
//	      tDesktopPass(pass r0) -> 1 test run, 1 first-attempt pass; lane_pass=1/1, upload_only=1
//	  - Current totals: test-level = (1+1+1)/(3+1+1) = 3/5 = 60.0%;
//	      lane-level = 2/3 = 66.666667%; strict = 1/2 = 50.0%; upload_only_lanes = 1.
//	  - Prior 30d (gMainPrior, -35d, att=1, orch fail=1 retried=true): 2 tests, 1 pass => 50.0%;
//	      lane = 0/1 = 0%; strict = 0/1 = 0%.
//	  - Deltas: test = +10.0 pp, lane = +66.666667 pp, strict = +50.0 pp.
//
//	KPI 2 (PR false-red lower bound, configured E2E lanes):
//	  - Current 30d settled (>24h):
//	      gPR101 (playwright-full, -2d, PR #101, failed then attempt=2 passed) -> went_green_on_rerun
//	      gPR102 (playwright-full, -2d, PR #102, sigActive also on main)      -> failing_elsewhere
//	      gPR103TO (playwright-full, -2d, PR #103, orch timed_out)            -> other
//	    -> 3 settled red lanes, 1 false red => "at least 33.333333%" ("at least 33.3%").
//	    -> Reason mix: went_green_on_rerun=1, failing_elsewhere=1, other=1, total=3.
//	  - Current 30d unsettled (<24h): gPR104Unsettled (playwright-full, -3h, PR #104) => 1.
//	  - Prior 30d settled: gPRPrior1 (rerun green) + gPRPrior2 (still red) => 1/2 = 50.0%; delta = -16.666667 pp.
//
//	KPI 3 (Flaky tests, trailing 14d, >=2 mixed commits per (test_id, project, platform)):
//	  - tMainFlaky (mattermost): mixed on sha-main-1 (-2d) and sha-pr-101 (-2d) => 1 flaky in mattermost.
//	  - tMobileAndFlaky (mobile, android): mixed on sha-mob-1 (-2d) and sha-mob-2 (-2d), ios passed => 1 flaky in mobile.
//	  - tMobileSplit (mobile): ios passed, android failed on sha-mob-1 & sha-mob-2 => 0 (NOT flaky across platforms!).
//	  - Total = 2 (mattermost: 1, mobile: 1). Prior 14d baseline: mattermost=0 (gPriorSigActive at -20d -> mattermost prior=0, delta=+1), mobile=0 (gPRMobPrior at -20d -> mobile prior=0, delta=+1) => total prior=0, delta=+2.
//
//	KPI 4 (Recurring failures):
//	  - sigActive: 1 occ (-20d, 200 runs) + 3 occ (-2d, 100 runs) = 4 occ / 300 runs = 13.333333 / 1k (30d);
//	      14d = 3/100 = 30.0 / 1k; prior 14d = 1/200 = 5.0 / 1k; delta = +25.0 / 1k; state = Active.
//	  - sigQuiet: 1 occ (-10d, 1 run) + 500 runs (-3d), 0 occ in 7d => state = Quiet (10d).
//	  - sigLowRuns: 1 occ (-10d, 1 run) + 499 runs (-3d), 0 occ in 7d => state = Not enough runs (10d).
//	  - sigResurf: 1 occ (-20d, 1 run) + 550 runs (-12d, quiet in [-19d..-4d]) + 1 occ (-3h) => state = Resurfaced.
//	  - Summary: total_signatures=4, active=1, resurfaced=1, quiet=1, not_enough_runs=1, total_occurrences=8, triaged_count=2.
//
//	KPI 5 (E2E PR run time, completed orchestrated stage='pr'):
//	  - Current 30d samples (ms): [100000, 200000, 300000, 400000, 600000] (5 samples)
//	    -> p50 = 300000.0 ms (5m 0s), p90 = 400000 + 0.6*(600000-400000) = 520000.0 ms (8m 40s).
//	  - Prior 30d samples (ms): [500000, 500000, 500000] -> prior_p50 = 500000.0 ms, delta_p50 = -200000.0 ms.
//	  - Upload-only PR lane: desktop-pr-upload (excluded from percentiles, listed in lane_coverage.upload_only_lane_names).
//
//	Supporting Triage Metrics (window=30d, 16 total runs in current 30d):
//	  - Completed (non-timed-out): 15 (including gPRMobPrior green mobile baseline), Timed-out: 1 (gPR103TO), Incomplete: 0, In-progress: 0 => completion_rate = 15/16 * 100 = 93.75%.
//	  - Failed runs: 11; Triaged runs: 2 (gPR101, gPR104Unsettled) => run_coverage_rate = 2/11 * 100 = 18.181818%.
//	  - Failed test occurrences: 10; Triaged test occurrences: 2 => test_coverage_rate = 2/10 * 100 = 20.0%.
//	  - Verdicts: 2 total, 1 reused => verdict_reuse_rate = 50.0%. Label mix: flaky-infra (1, 50%), infra (1, 50%).
func TestSEC11515_HandComputedUnifiedKPIFixtureSuite(t *testing.T) {
	env := testenv.Start(
		t,
		testenv.WithAuthzMode(authapi.AuthzEnforce),
		testenv.WithHTMLView(),
		testenv.WithReaperDisabled(),
	)
	ctx := t.Context()
	apiKey := env.IssueAPIKey(t, "sec11515-unified")

	now := time.Now().UTC().Truncate(time.Second)
	todayMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	curDay := todayMidnight.AddDate(0, 0, -2).Add(12 * time.Hour)
	day10 := todayMidnight.AddDate(0, 0, -10).Add(12 * time.Hour)
	day20 := todayMidnight.AddDate(0, 0, -20).Add(12 * time.Hour)
	prior30Day := todayMidnight.AddDate(0, 0, -35).Add(12 * time.Hour)
	unsettledAt := now.Add(-3 * time.Hour)

	prPtr := func(n int) *int { return &n }

	// Seed tests.
	tMainPass := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:u-main-pass", "Main > passes first try")
	tMainFlaky := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:u-main-flaky", "Main > flaky across commits")
	tActiveFail := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:u-active-fail", "Auth > active failure")
	tQuietFail := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:u-quiet-fail", "Search > quiet failure")
	tLowRunsFail := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:u-low-fail", "Admin > low runs failure")
	tResurfFail := testenv.InsertTest(t, env.Pool, secMMRepo, secPWFramework, "h:u-resurf-fail", "Files > resurfaced failure")
	tDesktopPass := testenv.InsertTest(t, env.Pool, secDeskRepo, secPWFramework, "h:u-desk-pass", "Desktop > launch")
	tMobileSplit := testenv.InsertTest(t, env.Pool, secMobRepo, "detox", "h:u-mob-split", "Mobile > platform split")
	tMobileAndFlaky := testenv.InsertTest(t, env.Pool, secMobRepo, "detox", "h:u-mob-flaky", "Mobile > android flaky")

	// Backdate first_seen_at > 14d ago for known/flaky tests; keep tLowRunsFail recent for state="new".
	if _, err := env.Pool.Exec(ctx, `
		UPDATE tests SET first_seen_at = $1 WHERE id IN ($2, $3, $4, $5, $6)
	`, todayMidnight.AddDate(0, 0, -40), tMainFlaky, tDesktopPass, tMobileSplit, tMobileAndFlaky, tMainPass); err != nil {
		t.Fatalf("backdate tests: %v", err)
	}

	// Seed failure signatures.
	insertUnifiedSig := func(fp, errClass, msg, frame string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at)
			VALUES ($1, $2, $3, $4, $5, $4, $6)
			RETURNING id
		`, fp, errorsig.AlgoVersion, errClass, msg, frame, day20).Scan(&id); err != nil {
			t.Fatalf("insert sig %s: %v", msg, err)
		}
		return id
	}
	sigActive := insertUnifiedSig(strings.Repeat("1", 64), "TimeoutError", "waiting for #login-btn", "e2e/login.spec.ts:42")
	sigQuiet := insertUnifiedSig(strings.Repeat("2", 64), "NetworkError", "ECONNRESET search", "e2e/search.spec.ts:19")
	sigLowRuns := insertUnifiedSig(strings.Repeat("3", 64), "AssertionError", "badge count mismatch", "e2e/admin.spec.ts:88")
	sigResurf := insertUnifiedSig(strings.Repeat("4", 64), "ReferenceError", "__MM__ undefined", "e2e/files.spec.ts:15")

	// 1. Main stage runs (KPI 1).
	gMain1 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-pw-main", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sha-main-1", RunID: "u-main-1", Attempt: "1",
		Stage: "main", CreatedAt: curDay,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-main-1", RunID: "u-main-1", Name: "e2e-pw-main",
		Attempt: "1", Status: "completed", FailCount: 1, HasRetriedUnit: true, StartedAt: curDay,
	})
	rM1 := testenv.InsertReport(t, env.Pool, gMain1, "e2e-pw-main", "")
	sM1 := testenv.InsertSuite(t, env.Pool, rM1, "Main")
	testenv.InsertCase(t, env.Pool, sM1, tMainPass, "passes first try", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sM1, tMainFlaky, "flaky across commits", "failed", 0, "", 1)
	testenv.InsertCase(t, env.Pool, sM1, tMainFlaky, "flaky across commits", "passed", 1, "", 2)
	testenv.InsertCaseWithSig(t, env.Pool, sM1, tActiveFail, sigActive, "active failure", "failed", 0, 3)
	mustRefresh(t, ctx, env.Pool, gMain1)

	gMain2 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "cypress", Name: "e2e-cy-main", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sha-main-2", RunID: "u-main-2", Attempt: "1",
		Stage: "main", CreatedAt: curDay,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-main-2", RunID: "u-main-2", Name: "e2e-cy-main",
		Attempt: "1", Status: "completed", FailCount: 0, HasRetriedUnit: false, StartedAt: curDay,
	})
	rM2 := testenv.InsertReport(t, env.Pool, gMain2, "e2e-cy-main", "")
	sM2 := testenv.InsertSuite(t, env.Pool, rM2, "Cypress")
	testenv.InsertCase(t, env.Pool, sM2, tMainPass, "passes first try", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMain2)

	gMainDesk := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "desktop-main", Status: "completed",
		Repo: secDeskRepo, Branch: "main", Commit: "sha-desk-main", RunID: "u-desk-main", Attempt: "1",
		Stage: "main", CreatedAt: curDay,
	})
	rMD := testenv.InsertReport(t, env.Pool, gMainDesk, "desktop-main", "")
	sMD := testenv.InsertSuite(t, env.Pool, rMD, "Desktop")
	testenv.InsertCase(t, env.Pool, sMD, tDesktopPass, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMainDesk)

	gMainPrior := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-pw-main", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sha-main-prior", RunID: "u-main-prior", Attempt: "1",
		Stage: "main", CreatedAt: prior30Day,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-main-prior", RunID: "u-main-prior", Name: "e2e-pw-main",
		Attempt: "1", Status: "completed", FailCount: 1, HasRetriedUnit: true, StartedAt: prior30Day,
	})
	rMP := testenv.InsertReport(t, env.Pool, gMainPrior, "e2e-pw-main", "")
	sMP := testenv.InsertSuite(t, env.Pool, rMP, "MainPrior")
	testenv.InsertCase(t, env.Pool, sMP, tMainPass, "passes first try", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMP, tMainFlaky, "flaky across commits", "failed", 0, "", 1)
	mustRefresh(t, ctx, env.Pool, gMainPrior)

	// 2. PR stage runs (KPI 2 + KPI 5 + KPI 3 + Triage).
	gPR101 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-101", Commit: "sha-pr-101", RunID: "u-pr-101", Attempt: "1",
		PRNum: prPtr(101), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(100000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-101", RunID: "u-pr-101", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: curDay,
	})
	r101 := testenv.InsertReport(t, env.Pool, gPR101, secPWFullLane, "")
	s101 := testenv.InsertSuite(t, env.Pool, r101, "PR101")
	testenv.InsertCaseWithSig(t, env.Pool, s101, tActiveFail, sigActive, "active failure", "failed", 0, 0)
	testenv.InsertCase(t, env.Pool, s101, tMainFlaky, "flaky across commits", "failed", 0, "", 1)
	testenv.InsertCase(t, env.Pool, s101, tMainFlaky, "flaky across commits", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gPR101)

	gPR101Rerun := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-101", Commit: "sha-pr-101", RunID: "u-pr-101", Attempt: "2",
		PRNum: prPtr(101), Stage: "pr", CreatedAt: curDay.Add(time.Hour), DurMs: int64Ptr(200000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-101", RunID: "u-pr-101", Name: secPWFullLane,
		Attempt: "2", Status: "completed", FailCount: 0, StartedAt: curDay.Add(time.Hour),
	})
	r101R := testenv.InsertReport(t, env.Pool, gPR101Rerun, secPWFullLane, "")
	s101R := testenv.InsertSuite(t, env.Pool, r101R, "PR101R")
	testenv.InsertCase(t, env.Pool, s101R, tActiveFail, "active failure", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPR101Rerun)

	gPR102 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-102", Commit: "sha-pr-102", RunID: "u-pr-102", Attempt: "1",
		PRNum: prPtr(102), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(300000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-102", RunID: "u-pr-102", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: curDay,
	})
	r102 := testenv.InsertReport(t, env.Pool, gPR102, secPWFullLane, "")
	s102 := testenv.InsertSuite(t, env.Pool, r102, "PR102")
	testenv.InsertCaseWithSig(t, env.Pool, s102, tActiveFail, sigActive, "active failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPR102)

	gPR103TO := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-103", Commit: "sha-pr-103", RunID: "u-pr-103", Attempt: "1",
		PRNum: prPtr(103), Stage: "pr", CreatedAt: curDay,
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-103", RunID: "u-pr-103", Name: secPWFullLane,
		Attempt: "1", Status: "timed_out", FailCount: 0, StartedAt: curDay,
	})
	mustRefresh(t, ctx, env.Pool, gPR103TO)

	gPR104Unsettled := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-104", Commit: "sha-pr-104", RunID: "u-pr-104", Attempt: "1",
		PRNum: prPtr(104), Stage: "pr", CreatedAt: unsettledAt, DurMs: int64Ptr(400000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-104", RunID: "u-pr-104", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: unsettledAt,
	})
	r104 := testenv.InsertReport(t, env.Pool, gPR104Unsettled, secPWFullLane, "")
	s104 := testenv.InsertSuite(t, env.Pool, r104, "PR104")
	testenv.InsertCaseWithSig(t, env.Pool, s104, tResurfFail, sigResurf, "resurfaced failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPR104Unsettled)

	// Prior 30d PR runs (KPI 2 prior + KPI 5 prior).
	gPRPrior1 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-90", Commit: "sha-pr-90", RunID: "u-pr-90", Attempt: "1",
		PRNum: prPtr(90), Stage: "pr", CreatedAt: prior30Day, DurMs: int64Ptr(500000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-90", RunID: "u-pr-90", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: prior30Day,
	})
	rP1 := testenv.InsertReport(t, env.Pool, gPRPrior1, secPWFullLane, "")
	sP1 := testenv.InsertSuite(t, env.Pool, rP1, "PRP1")
	testenv.InsertCase(t, env.Pool, sP1, tMainPass, "passes first try", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRPrior1)

	gPRPrior1R := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-90", Commit: "sha-pr-90", RunID: "u-pr-90", Attempt: "2",
		PRNum: prPtr(90), Stage: "pr", CreatedAt: prior30Day.Add(time.Hour), DurMs: int64Ptr(500000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-90", RunID: "u-pr-90", Name: secPWFullLane,
		Attempt: "2", Status: "completed", FailCount: 0, StartedAt: prior30Day.Add(time.Hour),
	})
	rP1R := testenv.InsertReport(t, env.Pool, gPRPrior1R, secPWFullLane, "")
	sP1R := testenv.InsertSuite(t, env.Pool, rP1R, "PRP1R")
	testenv.InsertCase(t, env.Pool, sP1R, tMainPass, "passes first try", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRPrior1R)

	gPRPrior2 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-91", Commit: "sha-pr-91", RunID: "u-pr-91", Attempt: "1",
		PRNum: prPtr(91), Stage: "pr", CreatedAt: prior30Day, DurMs: int64Ptr(500000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMMRepo, Commit: "sha-pr-91", RunID: "u-pr-91", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: prior30Day,
	})
	rP2 := testenv.InsertReport(t, env.Pool, gPRPrior2, secPWFullLane, "")
	sP2 := testenv.InsertSuite(t, env.Pool, rP2, "PRP2")
	testenv.InsertCase(t, env.Pool, sP2, tMainPass, "passes first try", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRPrior2)

	// 3. Mobile PR runs (detox-pr: unconfigured for KPI 2, contributes to KPI 3 & KPI 5).
	gPRMob1 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: secMobRepo, Branch: "pr-105", Commit: "sha-mob-1", RunID: "u-mob-1", Attempt: "1",
		PRNum: prPtr(105), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(600000),
	})
	testenv.InsertOrchRun(t, env.Pool, testenv.OrchSeed{
		Repo: secMobRepo, Commit: "sha-mob-1", RunID: "u-mob-1", Name: "detox-pr",
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: curDay,
	})
	rMob1IOS := testenv.InsertReport(t, env.Pool, gPRMob1, "detox-ios", "ios")
	sMob1IOS := testenv.InsertSuite(t, env.Pool, rMob1IOS, "MobIOS")
	testenv.InsertCase(t, env.Pool, sMob1IOS, tMobileSplit, "platform split", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMob1IOS, tMobileAndFlaky, "android flaky", "passed", 0, "", 1)
	rMob1And := testenv.InsertReport(t, env.Pool, gPRMob1, "detox-and", "android")
	sMob1And := testenv.InsertSuite(t, env.Pool, rMob1And, "MobAnd")
	testenv.InsertCase(t, env.Pool, sMob1And, tMobileSplit, "platform split", "failed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMob1And, tMobileAndFlaky, "android flaky", "failed", 0, "", 1)
	testenv.InsertCase(t, env.Pool, sMob1And, tMobileAndFlaky, "android flaky", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gPRMob1)

	gPRMob2 := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: secMobRepo, Branch: "pr-106", Commit: "sha-mob-2", RunID: "u-mob-2", Attempt: "1",
		PRNum: prPtr(106), Stage: "pr", CreatedAt: curDay,
	})
	rMob2IOS := testenv.InsertReport(t, env.Pool, gPRMob2, "detox-ios", "ios")
	sMob2IOS := testenv.InsertSuite(t, env.Pool, rMob2IOS, "MobIOS2")
	testenv.InsertCase(t, env.Pool, sMob2IOS, tMobileSplit, "platform split", "passed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMob2IOS, tMobileAndFlaky, "android flaky", "passed", 0, "", 1)
	rMob2And := testenv.InsertReport(t, env.Pool, gPRMob2, "detox-and", "android")
	sMob2And := testenv.InsertSuite(t, env.Pool, rMob2And, "MobAnd2")
	testenv.InsertCase(t, env.Pool, sMob2And, tMobileSplit, "platform split", "failed", 0, "", 0)
	testenv.InsertCase(t, env.Pool, sMob2And, tMobileAndFlaky, "android flaky", "failed", 0, "", 1)
	testenv.InsertCase(t, env.Pool, sMob2And, tMobileAndFlaky, "android flaky", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gPRMob2)

	// Prior-14d mobile run at -20d gives mobile a prior 14d baseline of 0 flaky tests; passing keeps failed_runs_count unchanged while adding +1 to 30d total_runs (16 total, 15 completed).
	gPRMobPrior := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: secMobRepo, Branch: "pr-89", Commit: "sha-mob-prior", RunID: "u-mob-prior", Attempt: "1",
		PRNum: prPtr(89), Stage: "pr", CreatedAt: day20,
	})
	rMobP := testenv.InsertReport(t, env.Pool, gPRMobPrior, "detox-ios", "ios")
	sMobP := testenv.InsertSuite(t, env.Pool, rMobP, "MobPrior")
	testenv.InsertCase(t, env.Pool, sMobP, tMobileSplit, "platform split", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRMobPrior)

	// 4. Desktop upload-only PR lane (excluded from KPI 5 percentiles, listed in upload_only_lane_names).
	gPRDeskUpload := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "desktop-pr-upload", Status: "completed",
		Repo: secDeskRepo, Branch: "pr-107", Commit: "sha-desk-pr", RunID: "u-desk-pr", Attempt: "1",
		PRNum: prPtr(107), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(999000),
	})
	rDU := testenv.InsertReport(t, env.Pool, gPRDeskUpload, "desktop-pr-upload", "")
	sDU := testenv.InsertSuite(t, env.Pool, rDU, "DeskPR")
	testenv.InsertCase(t, env.Pool, sDU, tDesktopPass, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRDeskUpload)

	// 5. KPI 4 recurring failures supporting groups & test execution volume.
	gPriorSigActive := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-95", Commit: "sha-pr-95", RunID: "u-pr-95", Attempt: "1",
		PRNum: prPtr(95), Stage: "pr", CreatedAt: day20,
	})
	rSA := testenv.InsertReport(t, env.Pool, gPriorSigActive, "e2e-unit-pr", "")
	sSA := testenv.InsertSuite(t, env.Pool, rSA, "SigActivePrior")
	testenv.InsertCaseWithSig(t, env.Pool, sSA, tActiveFail, sigActive, "active failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPriorSigActive)

	gQuiet := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-96", Commit: "sha-pr-96", RunID: "u-pr-96", Attempt: "1",
		PRNum: prPtr(96), Stage: "pr", CreatedAt: day10,
	})
	rQ := testenv.InsertReport(t, env.Pool, gQuiet, "e2e-unit-pr", "")
	sQ := testenv.InsertSuite(t, env.Pool, rQ, "Quiet")
	testenv.InsertCaseWithSig(t, env.Pool, sQ, tQuietFail, sigQuiet, "quiet failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gQuiet)

	gLow := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-97", Commit: "sha-pr-97", RunID: "u-pr-97", Attempt: "1",
		PRNum: prPtr(97), Stage: "pr", CreatedAt: day10,
	})
	rL := testenv.InsertReport(t, env.Pool, gLow, "e2e-unit-pr", "")
	sL := testenv.InsertSuite(t, env.Pool, rL, "LowRuns")
	testenv.InsertCaseWithSig(t, env.Pool, sL, tLowRunsFail, sigLowRuns, "low runs failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gLow)

	gResurfOld := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-98", Commit: "sha-pr-98", RunID: "u-pr-98", Attempt: "1",
		PRNum: prPtr(98), Stage: "pr", CreatedAt: day20,
	})
	rRO := testenv.InsertReport(t, env.Pool, gResurfOld, "e2e-unit-pr", "")
	sRO := testenv.InsertSuite(t, env.Pool, rRO, "ResurfOld")
	testenv.InsertCaseWithSig(t, env.Pool, sRO, tResurfFail, sigResurf, "resurfaced failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gResurfOld)

	// Add execution denominator rows for KPI 4 rates & Quiet/Not-enough-runs/Resurfaced transitions.
	addExecs := func(d time.Time, tid uuid.UUID, addRuns int) {
		t.Helper()
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO kpi_daily_test_executions (
				metric_date, repository, app, stage, lane, platform, test_id, run_count, pass_count
			) VALUES ($1, $2, $3, 'pr', 'e2e-unit-pr', '', $4, $5, $5)
			ON CONFLICT (metric_date, repository, stage, lane, platform, test_id)
			DO UPDATE SET run_count = kpi_daily_test_executions.run_count + EXCLUDED.run_count,
			              pass_count = kpi_daily_test_executions.pass_count + EXCLUDED.pass_count
		`, d.UTC().Format("2006-01-02"), secMMRepo, secAppMM, tid, addRuns); err != nil {
			t.Fatalf("seed execs: %v", err)
		}
	}
	// tActiveFail already has 4 runs at curDay (gMain1, gPR101, gPR101Rerun, gPR102) + 1 run at day20 (gPriorSigActive).
	// Add 96 runs at curDay (-> 100 runs in cur 14d) and 199 runs at day20 (-> 200 runs in prior 14d).
	addExecs(curDay, tActiveFail, 96)
	addExecs(day20, tActiveFail, 199)
	// tQuietFail: 500 runs in trailing 7d (-3d) -> exact >=500 Quiet boundary!
	addExecs(todayMidnight.AddDate(0, 0, -3), tQuietFail, 500)
	// tLowRunsFail: 499 runs in trailing 7d (-3d) -> exact <500 Not enough runs boundary!
	addExecs(todayMidnight.AddDate(0, 0, -3), tLowRunsFail, 499)
	// tResurfFail: 550 runs at -12d (inside quiet window between -20d and -3h) -> Resurfaced!
	addExecs(todayMidnight.AddDate(0, 0, -12), tResurfFail, 550)

	// 6. Seed 2 verdicts via POST /api/v1/verdicts (1 original + 1 reused) with sentinel secrets.
	const unifiedSecret = "ghp_UnifiedFixtureSecretDoNotLeak112233"
	postVerdict := func(rgID, tid, sid uuid.UUID, label string, reusedFrom *uuid.UUID) uuid.UUID {
		t.Helper()
		item := map[string]any{
			"test_id":      tid.String(),
			"signature_id": sid.String(),
			"label":        label,
			"decided_by":   "llm",
			"rule":         "sig-match",
			"confidence":   0.92,
			"summary":      "Unified fixture verdict summary",
			"model":        "claude-sonnet",
			"triage_url":   "https://github.com/mattermost/mattermost/actions/runs/101",
			"error_context": map[string]any{
				"token": unifiedSecret,
			},
		}
		if reusedFrom != nil {
			item["reused_from_id"] = reusedFrom.String()
		}
		c, raw := postJSONWithAuth(t, env.ServerURL+"/api/v1/verdicts", "X-API-Key", apiKey, map[string]any{
			"repository":      secMMRepo,
			"report_group_id": rgID.String(),
			"verdicts":        []any{item},
		})
		if c != http.StatusOK {
			t.Fatalf("POST /verdicts failed: %d %s", c, raw)
		}
		var out struct {
			Verdicts []struct {
				ID uuid.UUID `json:"id"`
			} `json:"verdicts"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || len(out.Verdicts) != 1 {
			t.Fatalf("decode POST /verdicts: %v (%s)", err, raw)
		}
		return out.Verdicts[0].ID
	}
	v101 := postVerdict(gPR101, tActiveFail, sigActive, "flaky-infra", nil)
	_ = postVerdict(gPR104Unsettled, tResurfFail, sigResurf, "infra", &v101)

	store := &kpi.Store{Pool: env.Pool}
	activeDetail, err := store.QueryFailureDetail(ctx, sigActive, failureFilters("30d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryFailureDetail(sigActive): %v", err)
	}
	if activeDetail.State != kpi.FailureStateActive || activeDetail.OccurrenceCount != 4 || activeDetail.AffectedTestRuns != 300 {
		t.Fatalf("sigActive detail = state:%s occ:%d runs:%d, want Active/4/300", activeDetail.State, activeDetail.OccurrenceCount, activeDetail.AffectedTestRuns)
	}
	assertNearPtr(t, "sigActive rate_per_1k", activeDetail.RatePer1k, 4000.0/300.0, 1e-6)
	assertNearPtr(t, "sigActive rate_per_1k_14d", activeDetail.RatePer1k14d, 30.0, 1e-6)
	assertNearPtr(t, "sigActive prior_rate_per_1k_14d", activeDetail.PriorRatePer1k14d, 5.0, 1e-6)
	assertNearPtr(t, "sigActive delta_rate_per_1k", activeDetail.DeltaRatePer1k, 25.0, 1e-6)

	// ---- Verify kpi.Store.QueryTestState (flaky, new, known) ----
	stFlaky, err := store.QueryTestState(ctx, tMainFlaky, failureFilters("14d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryTestState(tMainFlaky): %v", err)
	}
	if stFlaky.State != kpi.TestStateFlaky || !stFlaky.IsFlaky {
		t.Fatalf("tMainFlaky state = %+v, want flaky", stFlaky)
	}
	stNew, err := store.QueryTestState(ctx, tLowRunsFail, failureFilters("14d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryTestState(tLowRunsFail): %v", err)
	}
	if stNew.State != kpi.TestStateNew || stNew.IsFlaky {
		t.Fatalf("tLowRunsFail state = %+v, want new", stNew)
	}
	stKnown, err := store.QueryTestState(ctx, tMobileSplit, failureFilters("14d", "", "", ""))
	if err != nil {
		t.Fatalf("QueryTestState(tMobileSplit): %v", err)
	}
	if stKnown.State != kpi.TestStateKnown || stKnown.IsFlaky {
		t.Fatalf("tMobileSplit state = %+v, want known (not flaky)", stKnown)
	}
}

func postJSONStatus(t *testing.T, url, bearer string, body any) (int, []byte) {
	t.Helper()
	if bearer != "" {
		return postJSONWithAuth(t, url, "Authorization", "Bearer "+bearer, body)
	}
	return postJSONWithAuth(t, url, "", "", body)
}

func postJSONWithAuth(t *testing.T, url, headerName, headerValue string, body any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal %s: %v", url, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("new req %s: %v", url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if headerName != "" && headerValue != "" {
		req.Header.Set(headerName, headerValue)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read POST %s: %v", url, err)
	}
	return resp.StatusCode, out
}

func assertNoSecretLeak(t *testing.T, label, body string, sentinels []string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(body, s) {
			t.Fatalf("%s leaked sentinel secret %q", label, s)
		}
	}
	if strings.Contains(body, "error_context") {
		t.Fatalf("%s leaked error_context field/string", label)
	}
}

func assertNoSecretOrContextLeak(t *testing.T, label, body string, sentinels []string) {
	t.Helper()
	assertNoSecretLeak(t, label, body, sentinels)
	if strings.Contains(body, "[REDACTED]") {
		t.Fatalf("%s leaked [REDACTED] error_context placeholder", label)
	}
}

// TestKPIHardening_EmptyDispatchFallbackAndPRTriageVerdicts verifies:
//   - A terminal orchestration run with 0 dispatch units and uploaded reports delegates to SPA fallback
//     instead of rendering "No spec files dispatched", while an in_progress run with 0 units still renders SSR.
func TestKPIHardening_EmptyDispatchFallbackAndPRTriageVerdicts(t *testing.T) {
	env := testenv.Start(
		t,
		testenv.WithHTMLView(),
		testenv.WithReaperDisabled(),
	)
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	todayMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day3 := todayMidnight.AddDate(0, 0, -3).Add(10 * time.Hour)

	// 1. Terminal timed_out orchestration run with 0 dispatch_units + uploaded report -> falls back to SPA.
	shaTerm := "d555a37768e7c14b2fa335fba58e956b3fcf7f23"
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO orchestration_runs (
			repository, commit_sha, gh_run_id, name, gh_run_attempt, branch, framework,
			lease_timeout_ms, idle_timeout_ms, status, abandoned_count, total_units,
			dispatch_units_hash, started_at, last_activity_at, terminal_at, owner_oidc_subject
		) VALUES (
			$1, $2, '45847818582', 'cypress-full-enterprise', '1', 'pr-40409', 'cypress',
			60000, 60000, 'timed_out', 421, 421, '\x00'::bytea, $3, $3, $3, 'test-owner'
		)
	`, secMMRepo, shaTerm, day3); err != nil {
		t.Fatalf("insert terminal empty orchestration run: %v", err)
	}
	pr40409 := 40409
	gidTerm := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "cypress", Name: "cypress-full-enterprise", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40409", Commit: shaTerm, RunID: "45847818582", Attempt: "1",
		PRNum: &pr40409, Stage: "pr", CreatedAt: day3,
	})
	rTerm := testenv.InsertReport(t, env.Pool, gidTerm, "cypress-full-enterprise", "")
	sTerm := testenv.InsertSuite(t, env.Pool, rTerm, "Enterprise")
	tTerm := testenv.InsertTest(t, env.Pool, secMMRepo, "cypress", "h:term-fallback", "Enterprise > passes")
	testenv.InsertCase(t, env.Pool, sTerm, tTerm, "passes", "passed", 0, "", 0)

	// 2. Active in_progress orchestration run with 0 dispatch_units -> keeps SSR live dispatch view.
	shaLive := "aaaa111122223333444455556666777788889999"
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO orchestration_runs (
			repository, commit_sha, gh_run_id, name, gh_run_attempt, branch, framework,
			lease_timeout_ms, idle_timeout_ms, status, pending_count, total_units,
			dispatch_units_hash, started_at, last_activity_at, owner_oidc_subject
		) VALUES (
			$1, $2, '45847818599', 'cypress-live-empty', '1', 'pr-40410', 'cypress',
			60000, 60000, 'in_progress', 10, 10, '\x00'::bytea, $3, $3, 'test-owner'
		)
	`, secMMRepo, shaLive, now.Add(-time.Minute)); err != nil {
		t.Fatalf("insert live empty orchestration run: %v", err)
	}

	termHTML := getRaw(t, env.ServerURL+"/reports/mattermost/pr-40409/d555a37/cypress-full-enterprise?gh_run_id=45847818582&gh_run_attempt=1")
	if !strings.Contains(termHTML, `<div id="root">`) || strings.Contains(termHTML, "No spec files dispatched") {
		t.Fatalf("terminal empty orchestration run with uploaded report must fall back to SPA, got %q", termHTML[:min(len(termHTML), 250)])
	}
	liveHTML := getRaw(t, env.ServerURL+"/reports/mattermost/pr-40410/aaaa111/cypress-live-empty?gh_run_id=45847818599&gh_run_attempt=1")
	if !strings.Contains(liveHTML, "No spec files dispatched") {
		t.Fatal("in_progress orchestration run with 0 dispatch units should keep SSR dispatch view")
	}

	shaTri := "8ef4397d64000000000000000000000000000000"
	pr40217 := 40217
	gidClear := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full-enterprise-upgrade-from-release-12.0", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40217", Commit: shaTri, RunID: "44785881637", Attempt: "1",
		PRNum: &pr40217, Stage: "pr", CreatedAt: day3,
	})
	rClear := testenv.InsertReport(t, env.Pool, gidClear, "pw-upgrade-12.0", "")
	sClear := testenv.InsertSuite(t, env.Pool, rClear, "Upgrade")
	tTri := testenv.InsertTest(t, env.Pool, secMMRepo, "playwright", "h:triage-pr", "Upgrade > api check")
	var sigTri uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, first_seen_at, first_seen_report_group_id
		) VALUES ('fp:triage-ui-check', 2, 'AssertionError', 'expected upgrade ready', $1, $2)
		RETURNING id
	`, day3, gidClear).Scan(&sigTri); err != nil {
		t.Fatalf("insert triage failure sig: %v", err)
	}
	testenv.InsertCaseWithSig(t, env.Pool, sClear, tTri, sigTri, "api check", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gidClear)

	const summarySecret = "ghp_Sec11515TriageSummaryPAT1234567890"
	gidSummary := testenv.InsertGroup(t, env.Pool, testenv.GroupSeed{
		Framework: "playwright", Name: "playwright-full-enterprise-upgrade-from-release-11.7-esr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40217", Commit: shaTri, RunID: "44785881637", Attempt: "1",
		PRNum: &pr40217, Stage: "pr", CreatedAt: day3.Add(2 * time.Minute),
	})
	rSum := testenv.InsertReport(t, env.Pool, gidSummary, "pw-upgrade-11.7", "")
	sSum := testenv.InsertSuite(t, env.Pool, rSum, "Upgrade")
	testenv.InsertCaseWithSig(t, env.Pool, sSum, tTri, sigTri, "api check", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gidSummary)

	triageKey := env.IssueAPIKey(t, "triage-summary-e2e")
	mdSummary := "## E2E Triage Summary\n\n| Test | Label |\n| --- | --- |\n| `Upgrade > api check` | **flaky** |\n\nAuth: " + summarySecret + "\n"
	sumCode, sumResp := postJSONWithAuth(t, env.ServerURL+"/api/v1/verdicts", "X-API-Key", triageKey, map[string]any{
		"repository":      secMMRepo,
		"report_group_id": gidSummary.String(),
		"triage_summary":  mdSummary,
		"verdicts": []any{
			map[string]any{
				"test_id":      tTri.String(),
				"signature_id": sigTri.String(),
				"label":        "flaky",
				"decided_by":   "ai",
				"confidence":   0.95,
				"summary":      "Real prod label flaky triaged during CI.",
				"model":        "claude-sonnet",
				"triage_url":   "https://github.com/mattermost/mattermost/actions/runs/46067058066",
			},
		},
	})
	if sumCode != http.StatusOK {
		t.Fatalf("POST /api/v1/verdicts with triage_summary status = %d: %s", sumCode, sumResp)
	}
	assertNoSecretLeak(t, "POST /api/v1/verdicts (triage_summary)", string(sumResp), []string{summarySecret})

	var storedSummary string
	if err := env.Pool.QueryRow(ctx, `SELECT COALESCE(triage_summary, '') FROM report_groups WHERE id = $1`, gidSummary).Scan(&storedSummary); err != nil {
		t.Fatalf("query stored report_groups.triage_summary: %v", err)
	}
	if !strings.Contains(storedSummary, "## E2E Triage Summary") || strings.Contains(storedSummary, summarySecret) {
		t.Fatalf("stored triage_summary invalid/unredacted: %q", storedSummary)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	return string(b)
}
