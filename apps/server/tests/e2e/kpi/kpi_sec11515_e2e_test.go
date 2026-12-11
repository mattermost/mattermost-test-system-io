//go:build e2e
// +build e2e

package kpie2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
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
	secAppMobile   = "mobile"
)

// TestSEC11515_AuthzMergedLineageAndRedactionAcrossAllAPIsAndSSR verifies:
//   - POST /api/v1/verdicts under TSIO_AUTHZ_MODE=enforce rejects anonymous (401),
//     viewer OIDC (403), and wrong-repo uploader OIDC (403), while accepting matching-repo uploader (200).
//   - merged_into_id lookup traversal across GET /api/v1/verdicts/by-signature/{fp} and /api/v1/kpi/failures*.
//   - error_context redaction in Postgres AND zero leakage (neither raw secrets, nor "error_context",
//     nor "[REDACTED]") across ALL read APIs and ALL SSR HTML pages.
func TestSEC11515_AuthzMergedLineageAndRedactionAcrossAllAPIsAndSSR(t *testing.T) {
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
	testID := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11515-redact", "Redact > login failure")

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
	rgID := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-777", Commit: "sha-redact-777", RunID: "run-redact-777",
		Attempt: "1", PRNum: &prNum, Stage: "pr", CreatedAt: now.Add(-30 * time.Hour),
		DurMs: int64Ptr(45000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-redact-777", RunID: "run-redact-777",
		Name: secPWFullLane, Attempt: "1", Status: "completed", FailCount: 1, StartedAt: now.Add(-30 * time.Hour),
	})
	repID := insertReport(t, ctx, env.Pool, rgID, secPWFullLane, "")
	suiteID := insertSuite(t, ctx, env.Pool, repID, "Redact")
	insertCaseWithSig(t, ctx, env.Pool, suiteID, testID, sigOld, "login failure", "failed", 0, 0)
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

	failuresBody := getRaw(t, env.ServerURL+"/api/v1/kpi/failures?window=30d")
	assertNoSecretOrContextLeak(t, "GET /api/v1/kpi/failures", failuresBody, sentinels)
	var failuresResp kpi.FailuresIndexResponse
	if err := json.Unmarshal([]byte(failuresBody), &failuresResp); err != nil {
		t.Fatalf("decode /kpi/failures: %v", err)
	}
	if len(failuresResp.Page.Items) != 1 || failuresResp.Page.Items[0].SignatureID != sigCanon.String() {
		t.Fatalf("expected /kpi/failures to roll up sigOld into canonical %s, got %+v", sigCanon, failuresResp.Page.Items)
	}

	failOldDetailBody := getRaw(t, env.ServerURL+"/api/v1/kpi/failures/"+sigOld.String()+"?window=30d")
	assertNoSecretOrContextLeak(t, "GET /api/v1/kpi/failures/{sigOld}", failOldDetailBody, sentinels)
	var detailOld kpi.FailureDetailResponse
	if err := json.Unmarshal([]byte(failOldDetailBody), &detailOld); err != nil {
		t.Fatalf("decode /kpi/failures/{sigOld}: %v", err)
	}
	if detailOld.CanonicalSignatureID != sigCanon.String() || detailOld.LatestVerdict == nil || detailOld.LatestVerdict.Label != "flaky-infra" {
		t.Fatalf("unexpected detail for sigOld: canon=%s verdict=%+v", detailOld.CanonicalSignatureID, detailOld.LatestVerdict)
	}

	failCanonDetailBody := getRaw(t, env.ServerURL+"/api/v1/kpi/failures/"+sigCanon.String()+"?window=30d")
	assertNoSecretOrContextLeak(t, "GET /api/v1/kpi/failures/{sigCanon}", failCanonDetailBody, sentinels)

	testStateBody := getRaw(t, env.ServerURL+"/api/v1/tests/"+testID.String()+"/state")
	assertNoSecretOrContextLeak(t, "GET /api/v1/tests/{id}/state", testStateBody, sentinels)

	summaryBody := getRaw(t, env.ServerURL+"/api/v1/kpi/summary?window=30d")
	assertNoSecretOrContextLeak(t, "GET /api/v1/kpi/summary", summaryBody, sentinels)

	prsRedBody := getRaw(t, env.ServerURL+"/api/v1/kpi/prs/red?window=30d")
	assertNoSecretOrContextLeak(t, "GET /api/v1/kpi/prs/red", prsRedBody, sentinels)

	// 5. Assert zero leakage across ALL redesigned KPI JSON endpoints.
	for _, apiPath := range []string{
		"/api/v1/kpi/overview?window=30d",
		"/api/v1/kpi/metrics/main-pass?window=30d",
		"/api/v1/kpi/false-red?window=30d",
		"/api/v1/kpi/triage?window=30d",
		"/api/v1/kpi/triage/" + rgID.String(),
		"/api/v1/kpi/flaky?window=30d",
		"/api/v1/kpi/tests/" + testID.String(),
	} {
		apiBody := getRaw(t, env.ServerURL+apiPath)
		assertNoSecretOrContextLeak(t, "API "+apiPath, apiBody, sentinels)
	}
}

// TestSEC11515_TwoPlatformMobileCase verifies simultaneously across /api/v1/kpi/summary,
// /api/v1/kpi/flaky, /api/v1/tests/{id}/state, and SSR /kpi that:
//   - A shared test_id failing on android and passing on ios on the same commit_sha is NOT flaky across platforms.
//   - Mixed outcomes within the same (test_id, project, platform) across >=2 commits in trailing 14d
//     is flaky strictly for that (test_id, project, platform) tuple.
func TestSEC11515_TwoPlatformMobileCase(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	todayMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day2 := todayMidnight.AddDate(0, 0, -2).Add(12 * time.Hour)
	day3 := todayMidnight.AddDate(0, 0, -3).Add(12 * time.Hour)
	day4 := todayMidnight.AddDate(0, 0, -4).Add(12 * time.Hour)

	tSplit := insertTest(t, ctx, env.Pool, secMobRepo, "detox", "h:mob-split-only", "Mobile > android fail ios pass")
	tAndroidFlaky := insertTest(t, ctx, env.Pool, secMobRepo, "detox", "h:mob-and-flaky", "Mobile > android flaky ios pass")

	// Backdate first_seen_at > 14d ago so tSplit classifies cleanly as "known" (not "new").
	if _, err := env.Pool.Exec(ctx, `
		UPDATE tests SET first_seen_at = $1 WHERE id IN ($2, $3)
	`, todayMidnight.AddDate(0, 0, -25), tSplit, tAndroidFlaky); err != nil {
		t.Fatalf("backdate mobile tests: %v", err)
	}

	// 3 commits in trailing 14d:
	// - tSplit: android=failed, ios=passed on every commit (same commit_sha, different platforms -> NEVER flaky!)
	// - tAndroidFlaky: ios=passed on all 3 commits; android=failed+passed on commits 0 & 1, passed on commit 2 -> flaky ONLY on (tAndroidFlaky, "detox-e2e", "android")!
	commits := []struct {
		sha      string
		day      time.Time
		andMixed bool
	}{
		{"mob-commit-1", day4, true},
		{"mob-commit-2", day3, true},
		{"mob-commit-3", day2, false},
	}

	for idx, c := range commits {
		pr := 500 + idx
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: "detox", Name: "mobile-detox-pr", Status: "completed",
			Repo: secMobRepo, Branch: fmt.Sprintf("pr-%d", pr), Commit: c.sha,
			RunID: fmt.Sprintf("mob-run-%d", idx), Attempt: "1", PRNum: &pr, Stage: "pr", CreatedAt: c.day,
			DurMs: int64Ptr(120000),
		})
		rIOS := insertReport(t, ctx, env.Pool, gid, "detox-ios", "ios")
		sIOS := insertSuite(t, ctx, env.Pool, rIOS, "MobileIOS")
		insertCase(t, ctx, env.Pool, sIOS, tSplit, "android fail ios pass", "passed", 0, "detox-e2e", 0)
		insertCase(t, ctx, env.Pool, sIOS, tAndroidFlaky, "android flaky ios pass", "passed", 0, "detox-e2e", 1)

		rAnd := insertReport(t, ctx, env.Pool, gid, "detox-android", "android")
		sAnd := insertSuite(t, ctx, env.Pool, rAnd, "MobileAndroid")
		insertCase(t, ctx, env.Pool, sAnd, tSplit, "android fail ios pass", "failed", 0, "detox-e2e", 0)
		if c.andMixed {
			insertCase(t, ctx, env.Pool, sAnd, tAndroidFlaky, "android flaky ios pass", "failed", 0, "detox-e2e", 1)
			insertCase(t, ctx, env.Pool, sAnd, tAndroidFlaky, "android flaky ios pass", "passed", 1, "detox-e2e", 2)
		} else {
			insertCase(t, ctx, env.Pool, sAnd, tAndroidFlaky, "android flaky ios pass", "passed", 0, "detox-e2e", 1)
		}
		mustRefresh(t, ctx, env.Pool, gid)
	}

	// 1. GET /api/v1/kpi/summary?app=mobile&window=14d (and platform slices)
	sumAll := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?app=mobile&window=14d")
	if sumAll.FlakyTests.Count != 1 || len(sumAll.FlakyTests.ByApp) != 1 || sumAll.FlakyTests.ByApp[0].App != secAppMobile || sumAll.FlakyTests.ByApp[0].Count != 1 {
		t.Fatalf("mobile summary flaky = %+v, want count=1 for app=mobile", sumAll.FlakyTests)
	}
	sumAnd := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?app=mobile&platform=android&window=14d")
	if sumAnd.FlakyTests.Count != 1 {
		t.Fatalf("mobile android summary flaky count = %d, want 1", sumAnd.FlakyTests.Count)
	}
	sumIOS := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?app=mobile&platform=ios&window=14d")
	if sumIOS.FlakyTests.Count != 0 {
		t.Fatalf("mobile ios summary flaky count = %d, want 0", sumIOS.FlakyTests.Count)
	}

	// 2. GET /api/v1/kpi/flaky?app=mobile&window=14d
	flakyAll := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?app=mobile&window=14d")
	if flakyAll.Summary.FlakyCount != 1 || len(flakyAll.Page.Items) != 1 {
		t.Fatalf("mobile /kpi/flaky = total:%d len:%d, want 1/1", flakyAll.Summary.FlakyCount, len(flakyAll.Page.Items))
	}
	row := flakyAll.Page.Items[0]
	if row.TestID != tAndroidFlaky.String() ||
		row.Platform == nil || *row.Platform != "android" ||
		row.Project == nil || *row.Project != "detox-e2e" ||
		row.FlakyCommitCount != 2 || row.TotalCommitCount != 3 {
		t.Fatalf("unexpected flaky row: %+v", row)
	}
	flakyIOS := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?app=mobile&platform=ios&window=14d")
	if flakyIOS.Summary.FlakyCount != 0 || len(flakyIOS.Page.Items) != 0 {
		t.Fatalf("mobile ios /kpi/flaky = %+v, want 0 rows", flakyIOS)
	}

	// 3. GET /api/v1/tests/{id}/state
	splitState := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tSplit.String()+"/state?app=mobile")
	if splitState.IsFlaky || splitState.FlakyCommitCount14d != 0 || splitState.State != kpi.TestStateKnown {
		t.Fatalf("tSplit state = %+v, want state=known is_flaky=false flaky_14d=0", splitState)
	}
	andFlakyState := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tAndroidFlaky.String()+"/state?app=mobile")
	if !andFlakyState.IsFlaky || andFlakyState.FlakyCommitCount14d != 2 || andFlakyState.State != kpi.TestStateFlaky {
		t.Fatalf("tAndroidFlaky state = %+v, want state=flaky is_flaky=true flaky_14d=2", andFlakyState)
	}
	andFlakyIOSState := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tAndroidFlaky.String()+"/state?app=mobile&platform=ios")
	if andFlakyIOSState.IsFlaky || andFlakyIOSState.FlakyCommitCount14d != 0 || andFlakyIOSState.State != kpi.TestStateKnown {
		t.Fatalf("tAndroidFlaky on ios state = %+v, want state=known is_flaky=false flaky_14d=0", andFlakyIOSState)
	}

	// 4. Overview API GET /api/v1/kpi/overview?app=mobile&window=14d (+ platform=ios)
	mobileOv := getJSON[kpi.OverviewResponse](t, env.ServerURL+"/api/v1/kpi/overview?app=mobile&window=14d")
	if mobileOv.TopFlaky.Data == nil || mobileOv.TopFlaky.Data.TotalCount != 1 {
		t.Fatalf("overview ?app=mobile&window=14d top_flaky = %+v, want total=1", mobileOv.TopFlaky.Data)
	}
	iosOv := getJSON[kpi.OverviewResponse](t, env.ServerURL+"/api/v1/kpi/overview?app=mobile&platform=ios&window=14d")
	if iosOv.TopFlaky.Data == nil || iosOv.TopFlaky.Data.TotalCount != 0 {
		t.Fatalf("overview ?app=mobile&platform=ios&window=14d top_flaky = %+v, want total=0", iosOv.TopFlaky.Data)
	}
}

// TestKPIHardening_FlakyLastRunURLAndFailureLatestRunURL verifies DB-backed URL resolution for
// FlakyTestRow.LastRunURL (picking only the lane that flaked on the last flaky commit and ignoring
// out-of-window runs) and FailureDetailResponse.LatestRunURL / View latest run SSR link.
func TestKPIHardening_FlakyLastRunURLAndFailureLatestRunURL(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	todayMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day5 := todayMidnight.AddDate(0, 0, -5).Add(12 * time.Hour)
	day2 := todayMidnight.AddDate(0, 0, -2).Add(12 * time.Hour)
	outOfWindowNewer := todayMidnight.AddDate(0, 0, 2).Add(12 * time.Hour)

	tFlaky := insertTest(t, ctx, env.Pool, secMMRepo, "playwright", "h:flaky-lane-pick", "Flaky > lane precision")

	// Future out-of-window run that is NEWER than day2 in lane-b-flaky: without the window upper-bound
	// filter on populateFlakyLastRunURLs, DISTINCT ON ... created_at DESC would wrongly link run 900.
	insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "lane-b-flaky", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "deadbeef1111", RunID: "900", Attempt: "1",
		Stage: "main", CreatedAt: outOfWindowNewer,
	})

	// Commit 1 (day5): mixed in lane-b-flaky, plus failure signature attached for LatestRunURL baseline.
	gidC1 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "lane-b-flaky", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "cafe00001111", RunID: "901", Attempt: "1",
		Stage: "main", CreatedAt: day5,
	})
	var sigID uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, first_seen_at, first_seen_report_group_id
		) VALUES ('fp:latest-run-url-check', 2, 'TimeoutError', 'waiting for latest button', $1, $2)
		RETURNING id
	`, day5, gidC1).Scan(&sigID); err != nil {
		t.Fatalf("insert failure signature: %v", err)
	}
	rC1 := insertReport(t, ctx, env.Pool, gidC1, "shard-1", "")
	sC1 := insertSuite(t, ctx, env.Pool, rC1, "Suite")
	insertCaseWithSig(t, ctx, env.Pool, sC1, tFlaky, sigID, "lane precision", "failed", 0, 0)
	insertCase(t, ctx, env.Pool, sC1, tFlaky, "lane precision", "passed", 1, "", 1)
	mustRefresh(t, ctx, env.Pool, gidC1)

	// Commit 2 (day2): ran in BOTH lane-a-pass (alphabetically first, cleanly passed) and lane-b-flaky (mixed).
	// Also records signature on lane-b-flaky as the latest failing run (run_id=903).
	gidPassA := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "lane-a-pass", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "deadbeef1111", RunID: "902", Attempt: "1",
		Stage: "main", CreatedAt: day2.Add(-time.Hour),
	})
	rPassA := insertReport(t, ctx, env.Pool, gidPassA, "shard-1", "")
	sPassA := insertSuite(t, ctx, env.Pool, rPassA, "Suite")
	insertCase(t, ctx, env.Pool, sPassA, tFlaky, "lane precision", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gidPassA)

	gidFlakyB := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "lane-b-flaky", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "deadbeef1111", RunID: "903", Attempt: "1",
		Stage: "main", CreatedAt: day2,
	})
	rFlakyB := insertReport(t, ctx, env.Pool, gidFlakyB, "shard-1", "")
	sFlakyB := insertSuite(t, ctx, env.Pool, rFlakyB, "Suite")
	insertCaseWithSig(t, ctx, env.Pool, sFlakyB, tFlaky, sigID, "lane precision", "failed", 0, 0)
	insertCase(t, ctx, env.Pool, sFlakyB, tFlaky, "lane precision", "passed", 1, "", 1)
	mustRefresh(t, ctx, env.Pool, gidFlakyB)

	flakyResp := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?repo="+url.QueryEscape(secMMRepo)+"&window=14d")
	if len(flakyResp.Page.Items) != 1 || flakyResp.Page.Items[0].LastRunURL != `/reports/mattermost/main/deadbee/lane-b-flaky?gh_run_id=903&gh_run_attempt=1&gid=`+gidFlakyB.String() {
		t.Fatalf("/kpi/flaky must link the flaky lane (lane-b-flaky, run 903), got %+v", flakyResp.Page.Items)
	}

	detailResp := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sigID.String())
	if detailResp.LatestRunURL != `/reports/mattermost/main/deadbee/lane-b-flaky?gh_run_id=903&gh_run_attempt=1&gid=`+gidFlakyB.String() {
		t.Fatalf("/kpi/failures/{id} latest_run_url = %q, want run 903", detailResp.LatestRunURL)
	}
	if detailResp.FirstSeen.RunURL != `/reports/mattermost/main/cafe000/lane-b-flaky?gh_run_id=901&gh_run_attempt=1&gid=`+gidC1.String() {
		t.Fatalf("/kpi/failures/{id} first_seen.run_url = %q, want run 901", detailResp.FirstSeen.RunURL)
	}

	// Same (repository, commit_sha, name) across two separate report_groups with different platforms:
	// populateFlakyLastRunURLs must pick the android run (904) for the android flaky row rather than the newer ios run (905).
	tPlat := insertTest(t, ctx, env.Pool, secMobRepo, "detox", "h:flaky-plat-pick", "Mobile > platform run precision")
	gidPlatOld := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "lane-plat-shared", Status: "completed",
		Repo: secMobRepo, Branch: "main", Commit: "feed00001111", RunID: "903b", Attempt: "1",
		Stage: "main", CreatedAt: day5,
	})
	rPlatOld := insertReport(t, ctx, env.Pool, gidPlatOld, "detox-android", "android")
	sPlatOld := insertSuite(t, ctx, env.Pool, rPlatOld, "Mob")
	insertCase(t, ctx, env.Pool, sPlatOld, tPlat, "platform run precision", "failed", 0, "detox-e2e", 0)
	insertCase(t, ctx, env.Pool, sPlatOld, tPlat, "platform run precision", "passed", 1, "detox-e2e", 1)
	mustRefresh(t, ctx, env.Pool, gidPlatOld)

	gidPlatAnd := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "lane-plat-shared", Status: "completed",
		Repo: secMobRepo, Branch: "main", Commit: "feedface1111", RunID: "904", Attempt: "1",
		Stage: "main", CreatedAt: day2.Add(-time.Hour),
	})
	rPlatAnd := insertReport(t, ctx, env.Pool, gidPlatAnd, "detox-android", "android")
	sPlatAnd := insertSuite(t, ctx, env.Pool, rPlatAnd, "Mob")
	insertCase(t, ctx, env.Pool, sPlatAnd, tPlat, "platform run precision", "failed", 0, "detox-e2e", 0)
	insertCase(t, ctx, env.Pool, sPlatAnd, tPlat, "platform run precision", "passed", 1, "detox-e2e", 1)
	mustRefresh(t, ctx, env.Pool, gidPlatAnd)

	gidPlatIOS := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "lane-plat-shared", Status: "completed",
		Repo: secMobRepo, Branch: "main", Commit: "feedface1111", RunID: "905", Attempt: "1",
		Stage: "main", CreatedAt: day2,
	})
	rPlatIOS := insertReport(t, ctx, env.Pool, gidPlatIOS, "detox-ios", "ios")
	sPlatIOS := insertSuite(t, ctx, env.Pool, rPlatIOS, "Mob")
	insertCase(t, ctx, env.Pool, sPlatIOS, tPlat, "platform run precision", "passed", 0, "detox-e2e", 0)
	mustRefresh(t, ctx, env.Pool, gidPlatIOS)

	platFlakyResp := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?app=mobile&platform=android&window=14d")
	if len(platFlakyResp.Page.Items) != 1 || platFlakyResp.Page.Items[0].LastRunURL != `/reports/mattermost-mobile/main/feedfac/lane-plat-shared?gh_run_id=904&gh_run_attempt=1&gid=`+gidPlatAnd.String() {
		t.Fatalf("/kpi/flaky android must link android run 904, got %+v", platFlakyResp.Page.Items)
	}
}

// TestSEC11515_RealOrchestrationRetestChainAndPRFalseRedAttribution tests end-to-end HTTP
// orchestration (/begin, /checkout, /complete) + stateless upload (/reports/begin, /register, /upload)
// + rollup refresh for:
//   - fresh vs reclaim vs retest leases on main first-attempt pass rate (KPI 1)
//   - gh_run_attempt=1 vs rerun (attempt=2) going green
//   - timed_out lane handling
//   - new-commit fix exclusion
//   - false-red attribution priority (went_green_on_rerun > failing_elsewhere [main or >=3 PRs in 24h] > other)
//   - verified via /api/v1/kpi/summary, /api/v1/kpi/prs/red, and SSR /kpi/false-red.
func TestSEC11515_RealOrchestrationRetestChainAndPRFalseRedAttribution(t *testing.T) {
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

	// ---- 3. Assert KPI 1 (main) & KPI 2 (PR false-red) via /api/v1/kpi/summary, /api/v1/kpi/prs/red, and SSR /kpi/false-red ----
	sum := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=30d")

	// Main attempt=1 tests:
	//   - e2e-main-reclaim: 1 passed on retry=0 -> first_attempt_passed=true
	//   - e2e-main-retest:  1 flaky (retry=0 failed + retry=1 passed) -> first_attempt_passed=false
	//   - e2e-main-outage:  1 failed -> first_attempt_passed=false
	//   - e2e-main-retest attempt=2 -> IGNORED
	//   Total = 3 tests, FirstAttemptPassed = 1 => 33.333333%
	if sum.MainPassRate.TestLevel.FirstAttemptPassed != 1 || sum.MainPassRate.TestLevel.TotalTests != 3 {
		t.Fatalf("KPI 1 test_level = %d/%d, want 1/3",
			sum.MainPassRate.TestLevel.FirstAttemptPassed, sum.MainPassRate.TestLevel.TotalTests)
	}
	assertNearPtr(t, "KPI 1 test pass_rate", sum.MainPassRate.TestLevel.PassRate, 100.0/3.0, 1e-6)

	// Main attempt=1 completed lanes (3): reclaim (pass, strict pass), retest (pass, strict FAIL), outage (fail, strict fail).
	// The timed-out lane is excluded: its group stays in_progress (no upload), and KPI 1 counts completed groups only.
	//   Standard: 2/3 = 66.666667%
	//   Strict:   1/3 = 33.333333%
	if sum.MainPassRate.LaneLevel.PassedLanes != 2 || sum.MainPassRate.LaneLevel.TotalLanes != 3 {
		t.Fatalf("KPI 1 lane_level = %d/%d, want 2/3",
			sum.MainPassRate.LaneLevel.PassedLanes, sum.MainPassRate.LaneLevel.TotalLanes)
	}
	assertNearPtr(t, "KPI 1 lane pass_rate", sum.MainPassRate.LaneLevel.PassRate, 200.0/3.0, 1e-6)
	if sum.MainPassRate.LaneLevel.StrictPassedLanes != 1 || sum.MainPassRate.LaneLevel.StrictTotalLanes != 3 {
		t.Fatalf("KPI 1 strict = %d/%d, want 1/3",
			sum.MainPassRate.LaneLevel.StrictPassedLanes, sum.MainPassRate.LaneLevel.StrictTotalLanes)
	}
	assertNearPtr(t, "KPI 1 strict_pass_rate", sum.MainPassRate.LaneLevel.StrictPassRate, 100.0/3.0, 1e-6)
	reclaimSum := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=30d&lane=e2e-main-reclaim")
	if reclaimSum.MainPassRate.LaneLevel.PassedLanes != 1 || reclaimSum.MainPassRate.LaneLevel.StrictPassedLanes != 1 || reclaimSum.MainPassRate.LaneLevel.StrictTotalLanes != 1 {
		t.Fatalf("e2e-main-reclaim lane strict = %+v, want passed=1 strict=1/1", reclaimSum.MainPassRate.LaneLevel)
	}
	retestSum := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=30d&lane=e2e-main-retest")
	if retestSum.MainPassRate.LaneLevel.PassedLanes != 1 || retestSum.MainPassRate.LaneLevel.TotalLanes != 1 || retestSum.MainPassRate.LaneLevel.StrictPassedLanes != 0 || retestSum.MainPassRate.LaneLevel.StrictTotalLanes != 1 {
		t.Fatalf("e2e-main-retest lane strict = %+v, want passed=1/1 strict=0/1", retestSum.MainPassRate.LaneLevel)
	}

	// PR false-red (8 settled red lanes: #401 rerun, #402 main, #403-#406 >=3 PRs, #407 new-commit other, #408 timed_out other):
	//   went_green_on_rerun = 1 (#401), failing_elsewhere = 5 (#402-#406), other = 2 (#407, #408) -> 1/8 = 12.5%
	prs := getJSON[kpi.PRRedResponse](t, env.ServerURL+"/api/v1/kpi/prs/red?window=30d")
	if prs.SettledRedLanes != 8 || prs.SettledFalseRedLanes != 1 || prs.UnsettledRedLanes != 0 {
		t.Fatalf("PRsRed counts = settled:%d falseRed:%d unsettled:%d, want 8/1/0",
			prs.SettledRedLanes, prs.SettledFalseRedLanes, prs.UnsettledRedLanes)
	}
	if prs.ReasonMix.WentGreenOnRerun != 1 || prs.ReasonMix.FailingElsewhere != 5 || prs.ReasonMix.Other != 2 {
		t.Fatalf("PRsRed reason_mix = %+v, want 1/5/2", prs.ReasonMix)
	}
	assertNearPtr(t, "PRsRed false_red_rate", prs.FalseRedRate, 12.5, 1e-6)

	byPR := map[int]kpi.RedPRLaneRow{}
	for _, r := range prs.Lanes {
		if _, dup := byPR[r.GHPRNumber]; dup {
			t.Fatalf("PRsRed lanes repeat PR #%d", r.GHPRNumber)
		}
		byPR[r.GHPRNumber] = r
	}
	if len(byPR) != 8 {
		t.Fatalf("PRsRed lanes = %d unique PRs, want 8", len(byPR))
	}
	for pr := 401; pr <= 408; pr++ {
		if _, ok := byPR[pr]; !ok {
			t.Fatalf("PRsRed lanes missing PR #%d", pr)
		}
	}
	if byPR[401].Reason != kpi.ReasonWentGreenOnRerun || !byPR[401].WentGreenOnRerun || byPR[401].StillRed {
		t.Fatalf("PR #401 unexpected: %+v", byPR[401])
	}
	if byPR[402].Reason != kpi.ReasonFailingElsewhere || !byPR[402].FailingOnMain || !byPR[402].StillRed {
		t.Fatalf("PR #402 unexpected: %+v", byPR[402])
	}
	if byPR[403].Reason != kpi.ReasonFailingElsewhere || byPR[403].OtherPRsCount != 3 || byPR[403].FailingOnMain {
		t.Fatalf("PR #403 unexpected: %+v", byPR[403])
	}
	if byPR[407].Reason != kpi.ReasonOther || byPR[407].WentGreenOnRerun || byPR[407].StillRed {
		t.Fatalf("PR #407 (new-commit fix excluded) unexpected: %+v", byPR[407])
	}
	if byPR[408].Reason != kpi.ReasonOther || !byPR[408].StillRed {
		t.Fatalf("PR #408 (timed_out) unexpected: %+v", byPR[408])
	}

	// Redesigned GET /api/v1/kpi/false-red + 301 redirect check
	frRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/false-red")
	var fr kpi.FalseRedResponse
	if err := json.Unmarshal([]byte(frRaw), &fr); err != nil {
		t.Fatalf("unmarshal false-red: %v", err)
	}
	if fr.Hero.FalseRedRate == nil || math.Abs(*fr.Hero.FalseRedRate-12.5) > 0.1 {
		t.Fatalf("false-red rate = %v, want 12.5", fr.Hero.FalseRedRate)
	}
	if fr.ReasonMix.WentGreenOnRerun != 1 || fr.ReasonMix.FailingElsewhere != 5 || fr.ReasonMix.Other != 2 {
		t.Fatalf("false-red reason mix = %+v", fr.ReasonMix)
	}
	if strings.Contains(frRaw, "Blocked") || strings.Contains(frRaw, "Fixed") {
		t.Fatal("/api/v1/kpi/false-red violated copy guardrails ('Blocked' or 'Fixed')")
	}
}

// TestSEC11515_HandComputedUnifiedKPIFixtureSuite seeds a single realistic multi-repo
// (mattermost/mattermost, mattermost/mattermost-mobile, mattermost/desktop), multi-app,
// multi-stage (main, pr), multi-day dataset and verifies EVERY hand-computed KPI (1-5),
// supporting triage metrics, /api/v1/tests/{id}/state, and all 3 SSR routes (/kpi, /kpi/false-red,
// /kpi/failures/{id}) simultaneously against the exact same seeded state.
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
	tMainPass := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:u-main-pass", "Main > passes first try")
	tMainFlaky := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:u-main-flaky", "Main > flaky across commits")
	tActiveFail := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:u-active-fail", "Auth > active failure")
	tQuietFail := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:u-quiet-fail", "Search > quiet failure")
	tLowRunsFail := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:u-low-fail", "Admin > low runs failure")
	tResurfFail := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:u-resurf-fail", "Files > resurfaced failure")
	tDesktopPass := insertTest(t, ctx, env.Pool, secDeskRepo, secPWFramework, "h:u-desk-pass", "Desktop > launch")
	tMobileSplit := insertTest(t, ctx, env.Pool, secMobRepo, "detox", "h:u-mob-split", "Mobile > platform split")
	tMobileAndFlaky := insertTest(t, ctx, env.Pool, secMobRepo, "detox", "h:u-mob-flaky", "Mobile > android flaky")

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
	gMain1 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "e2e-pw-main", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sha-main-1", RunID: "u-main-1", Attempt: "1",
		Stage: "main", CreatedAt: curDay,
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-main-1", RunID: "u-main-1", Name: "e2e-pw-main",
		Attempt: "1", Status: "completed", FailCount: 1, HasRetriedUnit: true, StartedAt: curDay,
	})
	rM1 := insertReport(t, ctx, env.Pool, gMain1, "e2e-pw-main", "")
	sM1 := insertSuite(t, ctx, env.Pool, rM1, "Main")
	insertCase(t, ctx, env.Pool, sM1, tMainPass, "passes first try", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sM1, tMainFlaky, "flaky across commits", "failed", 0, "", 1)
	insertCase(t, ctx, env.Pool, sM1, tMainFlaky, "flaky across commits", "passed", 1, "", 2)
	insertCaseWithSig(t, ctx, env.Pool, sM1, tActiveFail, sigActive, "active failure", "failed", 0, 3)
	mustRefresh(t, ctx, env.Pool, gMain1)

	gMain2 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "cypress", Name: "e2e-cy-main", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sha-main-2", RunID: "u-main-2", Attempt: "1",
		Stage: "main", CreatedAt: curDay,
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-main-2", RunID: "u-main-2", Name: "e2e-cy-main",
		Attempt: "1", Status: "completed", FailCount: 0, HasRetriedUnit: false, StartedAt: curDay,
	})
	rM2 := insertReport(t, ctx, env.Pool, gMain2, "e2e-cy-main", "")
	sM2 := insertSuite(t, ctx, env.Pool, rM2, "Cypress")
	insertCase(t, ctx, env.Pool, sM2, tMainPass, "passes first try", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMain2)

	gMainDesk := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "desktop-main", Status: "completed",
		Repo: secDeskRepo, Branch: "main", Commit: "sha-desk-main", RunID: "u-desk-main", Attempt: "1",
		Stage: "main", CreatedAt: curDay,
	})
	rMD := insertReport(t, ctx, env.Pool, gMainDesk, "desktop-main", "")
	sMD := insertSuite(t, ctx, env.Pool, rMD, "Desktop")
	insertCase(t, ctx, env.Pool, sMD, tDesktopPass, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gMainDesk)

	gMainPrior := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "e2e-pw-main", Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sha-main-prior", RunID: "u-main-prior", Attempt: "1",
		Stage: "main", CreatedAt: prior30Day,
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-main-prior", RunID: "u-main-prior", Name: "e2e-pw-main",
		Attempt: "1", Status: "completed", FailCount: 1, HasRetriedUnit: true, StartedAt: prior30Day,
	})
	rMP := insertReport(t, ctx, env.Pool, gMainPrior, "e2e-pw-main", "")
	sMP := insertSuite(t, ctx, env.Pool, rMP, "MainPrior")
	insertCase(t, ctx, env.Pool, sMP, tMainPass, "passes first try", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMP, tMainFlaky, "flaky across commits", "failed", 0, "", 1)
	mustRefresh(t, ctx, env.Pool, gMainPrior)

	// 2. PR stage runs (KPI 2 + KPI 5 + KPI 3 + Triage).
	gPR101 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-101", Commit: "sha-pr-101", RunID: "u-pr-101", Attempt: "1",
		PRNum: prPtr(101), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(100000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-101", RunID: "u-pr-101", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: curDay,
	})
	r101 := insertReport(t, ctx, env.Pool, gPR101, secPWFullLane, "")
	s101 := insertSuite(t, ctx, env.Pool, r101, "PR101")
	insertCaseWithSig(t, ctx, env.Pool, s101, tActiveFail, sigActive, "active failure", "failed", 0, 0)
	insertCase(t, ctx, env.Pool, s101, tMainFlaky, "flaky across commits", "failed", 0, "", 1)
	insertCase(t, ctx, env.Pool, s101, tMainFlaky, "flaky across commits", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gPR101)

	gPR101Rerun := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-101", Commit: "sha-pr-101", RunID: "u-pr-101", Attempt: "2",
		PRNum: prPtr(101), Stage: "pr", CreatedAt: curDay.Add(time.Hour), DurMs: int64Ptr(200000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-101", RunID: "u-pr-101", Name: secPWFullLane,
		Attempt: "2", Status: "completed", FailCount: 0, StartedAt: curDay.Add(time.Hour),
	})
	r101R := insertReport(t, ctx, env.Pool, gPR101Rerun, secPWFullLane, "")
	s101R := insertSuite(t, ctx, env.Pool, r101R, "PR101R")
	insertCase(t, ctx, env.Pool, s101R, tActiveFail, "active failure", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPR101Rerun)

	gPR102 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-102", Commit: "sha-pr-102", RunID: "u-pr-102", Attempt: "1",
		PRNum: prPtr(102), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(300000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-102", RunID: "u-pr-102", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: curDay,
	})
	r102 := insertReport(t, ctx, env.Pool, gPR102, secPWFullLane, "")
	s102 := insertSuite(t, ctx, env.Pool, r102, "PR102")
	insertCaseWithSig(t, ctx, env.Pool, s102, tActiveFail, sigActive, "active failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPR102)

	gPR103TO := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-103", Commit: "sha-pr-103", RunID: "u-pr-103", Attempt: "1",
		PRNum: prPtr(103), Stage: "pr", CreatedAt: curDay,
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-103", RunID: "u-pr-103", Name: secPWFullLane,
		Attempt: "1", Status: "timed_out", FailCount: 0, StartedAt: curDay,
	})
	mustRefresh(t, ctx, env.Pool, gPR103TO)

	gPR104Unsettled := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-104", Commit: "sha-pr-104", RunID: "u-pr-104", Attempt: "1",
		PRNum: prPtr(104), Stage: "pr", CreatedAt: unsettledAt, DurMs: int64Ptr(400000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-104", RunID: "u-pr-104", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: unsettledAt,
	})
	r104 := insertReport(t, ctx, env.Pool, gPR104Unsettled, secPWFullLane, "")
	s104 := insertSuite(t, ctx, env.Pool, r104, "PR104")
	insertCaseWithSig(t, ctx, env.Pool, s104, tResurfFail, sigResurf, "resurfaced failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPR104Unsettled)

	// Prior 30d PR runs (KPI 2 prior + KPI 5 prior).
	gPRPrior1 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-90", Commit: "sha-pr-90", RunID: "u-pr-90", Attempt: "1",
		PRNum: prPtr(90), Stage: "pr", CreatedAt: prior30Day, DurMs: int64Ptr(500000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-90", RunID: "u-pr-90", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: prior30Day,
	})
	rP1 := insertReport(t, ctx, env.Pool, gPRPrior1, secPWFullLane, "")
	sP1 := insertSuite(t, ctx, env.Pool, rP1, "PRP1")
	insertCase(t, ctx, env.Pool, sP1, tMainPass, "passes first try", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRPrior1)

	gPRPrior1R := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-90", Commit: "sha-pr-90", RunID: "u-pr-90", Attempt: "2",
		PRNum: prPtr(90), Stage: "pr", CreatedAt: prior30Day.Add(time.Hour), DurMs: int64Ptr(500000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-90", RunID: "u-pr-90", Name: secPWFullLane,
		Attempt: "2", Status: "completed", FailCount: 0, StartedAt: prior30Day.Add(time.Hour),
	})
	rP1R := insertReport(t, ctx, env.Pool, gPRPrior1R, secPWFullLane, "")
	sP1R := insertSuite(t, ctx, env.Pool, rP1R, "PRP1R")
	insertCase(t, ctx, env.Pool, sP1R, tMainPass, "passes first try", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRPrior1R)

	gPRPrior2 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-91", Commit: "sha-pr-91", RunID: "u-pr-91", Attempt: "1",
		PRNum: prPtr(91), Stage: "pr", CreatedAt: prior30Day, DurMs: int64Ptr(500000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMMRepo, Commit: "sha-pr-91", RunID: "u-pr-91", Name: secPWFullLane,
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: prior30Day,
	})
	rP2 := insertReport(t, ctx, env.Pool, gPRPrior2, secPWFullLane, "")
	sP2 := insertSuite(t, ctx, env.Pool, rP2, "PRP2")
	insertCase(t, ctx, env.Pool, sP2, tMainPass, "passes first try", "failed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRPrior2)

	// 3. Mobile PR runs (detox-pr: unconfigured for KPI 2, contributes to KPI 3 & KPI 5).
	gPRMob1 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: secMobRepo, Branch: "pr-105", Commit: "sha-mob-1", RunID: "u-mob-1", Attempt: "1",
		PRNum: prPtr(105), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(600000),
	})
	insertOrchRun(t, ctx, env.Pool, orchSeed{
		Repo: secMobRepo, Commit: "sha-mob-1", RunID: "u-mob-1", Name: "detox-pr",
		Attempt: "1", Status: "completed", FailCount: 1, StartedAt: curDay,
	})
	rMob1IOS := insertReport(t, ctx, env.Pool, gPRMob1, "detox-ios", "ios")
	sMob1IOS := insertSuite(t, ctx, env.Pool, rMob1IOS, "MobIOS")
	insertCase(t, ctx, env.Pool, sMob1IOS, tMobileSplit, "platform split", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMob1IOS, tMobileAndFlaky, "android flaky", "passed", 0, "", 1)
	rMob1And := insertReport(t, ctx, env.Pool, gPRMob1, "detox-and", "android")
	sMob1And := insertSuite(t, ctx, env.Pool, rMob1And, "MobAnd")
	insertCase(t, ctx, env.Pool, sMob1And, tMobileSplit, "platform split", "failed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMob1And, tMobileAndFlaky, "android flaky", "failed", 0, "", 1)
	insertCase(t, ctx, env.Pool, sMob1And, tMobileAndFlaky, "android flaky", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gPRMob1)

	gPRMob2 := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: secMobRepo, Branch: "pr-106", Commit: "sha-mob-2", RunID: "u-mob-2", Attempt: "1",
		PRNum: prPtr(106), Stage: "pr", CreatedAt: curDay,
	})
	rMob2IOS := insertReport(t, ctx, env.Pool, gPRMob2, "detox-ios", "ios")
	sMob2IOS := insertSuite(t, ctx, env.Pool, rMob2IOS, "MobIOS2")
	insertCase(t, ctx, env.Pool, sMob2IOS, tMobileSplit, "platform split", "passed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMob2IOS, tMobileAndFlaky, "android flaky", "passed", 0, "", 1)
	rMob2And := insertReport(t, ctx, env.Pool, gPRMob2, "detox-and", "android")
	sMob2And := insertSuite(t, ctx, env.Pool, rMob2And, "MobAnd2")
	insertCase(t, ctx, env.Pool, sMob2And, tMobileSplit, "platform split", "failed", 0, "", 0)
	insertCase(t, ctx, env.Pool, sMob2And, tMobileAndFlaky, "android flaky", "failed", 0, "", 1)
	insertCase(t, ctx, env.Pool, sMob2And, tMobileAndFlaky, "android flaky", "passed", 1, "", 2)
	mustRefresh(t, ctx, env.Pool, gPRMob2)

	// Prior-14d mobile run at -20d gives mobile a prior 14d baseline of 0 flaky tests; passing keeps failed_runs_count unchanged while adding +1 to 30d total_runs (16 total, 15 completed).
	gPRMobPrior := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "detox", Name: "detox-pr", Status: "completed",
		Repo: secMobRepo, Branch: "pr-89", Commit: "sha-mob-prior", RunID: "u-mob-prior", Attempt: "1",
		PRNum: prPtr(89), Stage: "pr", CreatedAt: day20,
	})
	rMobP := insertReport(t, ctx, env.Pool, gPRMobPrior, "detox-ios", "ios")
	sMobP := insertSuite(t, ctx, env.Pool, rMobP, "MobPrior")
	insertCase(t, ctx, env.Pool, sMobP, tMobileSplit, "platform split", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRMobPrior)

	// 4. Desktop upload-only PR lane (excluded from KPI 5 percentiles, listed in upload_only_lane_names).
	gPRDeskUpload := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "desktop-pr-upload", Status: "completed",
		Repo: secDeskRepo, Branch: "pr-107", Commit: "sha-desk-pr", RunID: "u-desk-pr", Attempt: "1",
		PRNum: prPtr(107), Stage: "pr", CreatedAt: curDay, DurMs: int64Ptr(999000),
	})
	rDU := insertReport(t, ctx, env.Pool, gPRDeskUpload, "desktop-pr-upload", "")
	sDU := insertSuite(t, ctx, env.Pool, rDU, "DeskPR")
	insertCase(t, ctx, env.Pool, sDU, tDesktopPass, "launch", "passed", 0, "", 0)
	mustRefresh(t, ctx, env.Pool, gPRDeskUpload)

	// 5. KPI 4 recurring failures supporting groups & test execution volume.
	gPriorSigActive := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-95", Commit: "sha-pr-95", RunID: "u-pr-95", Attempt: "1",
		PRNum: prPtr(95), Stage: "pr", CreatedAt: day20,
	})
	rSA := insertReport(t, ctx, env.Pool, gPriorSigActive, "e2e-unit-pr", "")
	sSA := insertSuite(t, ctx, env.Pool, rSA, "SigActivePrior")
	insertCaseWithSig(t, ctx, env.Pool, sSA, tActiveFail, sigActive, "active failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gPriorSigActive)

	gQuiet := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-96", Commit: "sha-pr-96", RunID: "u-pr-96", Attempt: "1",
		PRNum: prPtr(96), Stage: "pr", CreatedAt: day10,
	})
	rQ := insertReport(t, ctx, env.Pool, gQuiet, "e2e-unit-pr", "")
	sQ := insertSuite(t, ctx, env.Pool, rQ, "Quiet")
	insertCaseWithSig(t, ctx, env.Pool, sQ, tQuietFail, sigQuiet, "quiet failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gQuiet)

	gLow := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-97", Commit: "sha-pr-97", RunID: "u-pr-97", Attempt: "1",
		PRNum: prPtr(97), Stage: "pr", CreatedAt: day10,
	})
	rL := insertReport(t, ctx, env.Pool, gLow, "e2e-unit-pr", "")
	sL := insertSuite(t, ctx, env.Pool, rL, "LowRuns")
	insertCaseWithSig(t, ctx, env.Pool, sL, tLowRunsFail, sigLowRuns, "low runs failure", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gLow)

	gResurfOld := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: "e2e-unit-pr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-98", Commit: "sha-pr-98", RunID: "u-pr-98", Attempt: "1",
		PRNum: prPtr(98), Stage: "pr", CreatedAt: day20,
	})
	rRO := insertReport(t, ctx, env.Pool, gResurfOld, "e2e-unit-pr", "")
	sRO := insertSuite(t, ctx, env.Pool, rRO, "ResurfOld")
	insertCaseWithSig(t, ctx, env.Pool, sRO, tResurfFail, sigResurf, "resurfaced failure", "failed", 0, 0)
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

	// ---- Verify API: GET /api/v1/kpi/summary?window=30d ----
	sumRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/summary?window=30d")
	assertNoSecretOrContextLeak(t, "unified /kpi/summary", sumRaw, []string{unifiedSecret})
	var sum kpi.SummaryResponse
	if err := json.Unmarshal([]byte(sumRaw), &sum); err != nil {
		t.Fatalf("decode summary: %v", err)
	}

	// KPI 1 assertions.
	if sum.MainPassRate.TestLevel.FirstAttemptPassed != 3 || sum.MainPassRate.TestLevel.TotalTests != 5 {
		t.Fatalf("KPI 1 test_level = %d/%d, want 3/5",
			sum.MainPassRate.TestLevel.FirstAttemptPassed, sum.MainPassRate.TestLevel.TotalTests)
	}
	assertNearPtr(t, "KPI 1 test pass_rate", sum.MainPassRate.TestLevel.PassRate, 60.0, 1e-6)
	assertNearPtr(t, "KPI 1 test prior", sum.MainPassRate.TestLevel.PriorPassRate, 50.0, 1e-6)
	assertNearPtr(t, "KPI 1 test delta_pp", sum.MainPassRate.TestLevel.DeltaPP, 10.0, 1e-6)
	if sum.MainPassRate.LaneLevel.PassedLanes != 2 || sum.MainPassRate.LaneLevel.TotalLanes != 3 ||
		sum.MainPassRate.LaneLevel.StrictPassedLanes != 1 || sum.MainPassRate.LaneLevel.StrictTotalLanes != 2 {
		t.Fatalf("KPI 1 lane_level = %+v", sum.MainPassRate.LaneLevel)
	}
	assertNearPtr(t, "KPI 1 lane pass_rate", sum.MainPassRate.LaneLevel.PassRate, 200.0/3.0, 1e-6)
	assertNearPtr(t, "KPI 1 strict pass_rate", sum.MainPassRate.LaneLevel.StrictPassRate, 50.0, 1e-6)
	assertNearPtr(t, "KPI 1 strict delta_pp", sum.MainPassRate.LaneLevel.StrictDeltaPP, 50.0, 1e-6)

	// KPI 2 assertions (on summary + /kpi/prs/red).
	if sum.PRFalseRed == nil || !sum.PRFalseRed.IsLowerBound || sum.PRFalseRed.RateQualifier != "at least" {
		t.Fatalf("KPI 2 metadata = %+v", sum.PRFalseRed)
	}
	if sum.PRFalseRed.SettledRedLanes != 3 || sum.PRFalseRed.SettledFalseRedLanes != 1 || sum.PRFalseRed.UnsettledRedLanes != 1 {
		t.Fatalf("KPI 2 counts = %+v, want 3/1/1", sum.PRFalseRed)
	}
	assertNearPtr(t, "KPI 2 false_red_rate", sum.PRFalseRed.FalseRedRate, 100.0/3.0, 1e-6)
	assertNearPtr(t, "KPI 2 prior_false_red_rate", sum.PRFalseRed.PriorFalseRedRate, 50.0, 1e-6)
	assertNearPtr(t, "KPI 2 delta_pp", sum.PRFalseRed.DeltaPP, 100.0/3.0-50.0, 1e-6)

	prsRed := getJSON[kpi.PRRedResponse](t, env.ServerURL+"/api/v1/kpi/prs/red?window=30d")
	if prsRed.SettledRedLanes != 3 || prsRed.SettledFalseRedLanes != 1 || prsRed.UnsettledRedLanes != 1 ||
		prsRed.ReasonMix.WentGreenOnRerun != 1 || prsRed.ReasonMix.FailingElsewhere != 1 || prsRed.ReasonMix.Other != 1 {
		t.Fatalf("GET /kpi/prs/red mismatch: %+v", prsRed)
	}

	// KPI 3 assertions (on summary?window=30d, summary?window=14d, and /kpi/flaky).
	// On window=30d: mattermost has a prior 30d baseline (priorMain at -35d), while mobile's prior run (-20d) is inside current 30d -> delta=1 across comparable apps.
	if sum.FlakyTests.WindowDays != 30 || sum.FlakyTests.Count != 2 || sum.FlakyTests.PriorCount == nil || *sum.FlakyTests.PriorCount != 0 || sum.FlakyTests.Delta == nil || *sum.FlakyTests.Delta != 1 {
		t.Fatalf("KPI 3 flaky summary (30d) = %+v, want window=30 count=2 prior=0 delta=1", sum.FlakyTests)
	}
	sum14 := getJSON[kpi.SummaryResponse](t, env.ServerURL+"/api/v1/kpi/summary?window=14d")
	if sum14.FlakyTests.WindowDays != 14 || sum14.FlakyTests.Count != 2 || sum14.FlakyTests.PriorCount == nil || *sum14.FlakyTests.PriorCount != 0 || sum14.FlakyTests.Delta == nil || *sum14.FlakyTests.Delta != 2 {
		t.Fatalf("KPI 3 flaky summary (14d) = %+v, want window=14 count=2 prior=0 delta=2", sum14.FlakyTests)
	}
	flakyList := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d")
	if flakyList.Summary.FlakyCount != 2 || len(flakyList.Page.Items) != 2 {
		t.Fatalf("GET /kpi/flaky = %+v, want 2 tests", flakyList)
	}

	// KPI 4 assertions (on summary + /kpi/failures + /kpi/failures/{id}).
	if sum.RecurringFailures == nil ||
		sum.RecurringFailures.TotalSignatures != 4 ||
		sum.RecurringFailures.ActiveCount != 1 ||
		sum.RecurringFailures.ResurfacedCount != 1 ||
		sum.RecurringFailures.QuietCount != 1 ||
		sum.RecurringFailures.NotEnoughRunsCount != 1 ||
		sum.RecurringFailures.TotalOccurrences != 8 ||
		sum.RecurringFailures.TriagedCount != 2 {
		t.Fatalf("KPI 4 summary = %+v, want 4/1/1/1/1/occ=8/triaged=2", sum.RecurringFailures)
	}
	failuresResp := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?state=all&window=30d")
	if failuresResp.Summary.TotalSignatures != sum.RecurringFailures.TotalSignatures ||
		failuresResp.Summary.ActiveCount != sum.RecurringFailures.ActiveCount ||
		failuresResp.Summary.ResurfacedCount != sum.RecurringFailures.ResurfacedCount ||
		failuresResp.Summary.QuietCount != sum.RecurringFailures.QuietCount ||
		failuresResp.Summary.NotEnoughRunsCount != sum.RecurringFailures.NotEnoughRunsCount ||
		failuresResp.Summary.TotalOccurrences != sum.RecurringFailures.TotalOccurrences ||
		failuresResp.Summary.TriagedCount != sum.RecurringFailures.TriagedCount {
		t.Fatalf("/kpi/failures summary %+v != /kpi/summary %+v", failuresResp.Summary, *sum.RecurringFailures)
	}
	stateBySig := make(map[string]string, len(failuresResp.Page.Items))
	for _, f := range failuresResp.Page.Items {
		stateBySig[f.SignatureID] = f.State
	}
	for sig, wantState := range map[uuid.UUID]string{
		sigActive:  kpi.FailureStateActive,
		sigResurf:  kpi.FailureStateResurfaced,
		sigQuiet:   kpi.FailureStateQuiet,
		sigLowRuns: kpi.FailureStateNotEnoughRuns,
	} {
		if got := stateBySig[sig.String()]; got != wantState {
			t.Fatalf("/kpi/failures[%s] state = %q, want %q", sig, got, wantState)
		}
	}
	activeDetail := getJSON[kpi.FailureDetailResponse](t, env.ServerURL+"/api/v1/kpi/failures/"+sigActive.String()+"?window=30d")
	if activeDetail.State != kpi.FailureStateActive || activeDetail.OccurrenceCount != 4 || activeDetail.AffectedTestRuns != 300 {
		t.Fatalf("sigActive detail = state:%s occ:%d runs:%d, want Active/4/300", activeDetail.State, activeDetail.OccurrenceCount, activeDetail.AffectedTestRuns)
	}
	assertNearPtr(t, "sigActive rate_per_1k", activeDetail.RatePer1k, 13.3, 1e-6)
	assertNearPtr(t, "sigActive rate_per_1k_14d", activeDetail.RatePer1k14d, 30.0, 1e-6)
	assertNearPtr(t, "sigActive prior_rate_per_1k_14d", activeDetail.PriorRatePer1k14d, 5.0, 1e-6)
	assertNearPtr(t, "sigActive delta_rate_per_1k", activeDetail.DeltaRatePer1k, 25.0, 1e-6)

	// KPI 5 assertions.
	if sum.E2EDuration.SampleCount != 5 {
		t.Fatalf("KPI 5 sample_count = %d, want 5", sum.E2EDuration.SampleCount)
	}
	assertNearPtr(t, "KPI 5 p50_ms", sum.E2EDuration.P50Ms, 300000.0, 1e-6)
	assertNearPtr(t, "KPI 5 p90_ms", sum.E2EDuration.P90Ms, 520000.0, 1e-6)
	assertNearPtr(t, "KPI 5 prior_p50_ms", sum.E2EDuration.PriorP50Ms, 500000.0, 1e-6)
	assertNearPtr(t, "KPI 5 delta_p50_ms", sum.E2EDuration.DeltaP50Ms, -200000.0, 1e-6)
	wantUploadOnly := []string{"desktop-pr-upload", "e2e-unit-pr"}
	if len(sum.E2EDuration.LaneCoverage.UploadOnlyLaneNames) != len(wantUploadOnly) {
		t.Fatalf("KPI 5 upload-only coverage = %+v, want %v", sum.E2EDuration.LaneCoverage, wantUploadOnly)
	}
	for i, w := range wantUploadOnly {
		if sum.E2EDuration.LaneCoverage.UploadOnlyLaneNames[i] != w {
			t.Fatalf("KPI 5 upload-only[%d] = %q, want %q", i, sum.E2EDuration.LaneCoverage.UploadOnlyLaneNames[i], w)
		}
	}

	// Supporting Triage assertions (16 total runs: 15 non-timed-out completed + 1 timed_out = 16; completion_rate = 15/16 * 100 = 93.75%).
	if sum.Triage == nil {
		t.Fatal("expected non-nil sum.Triage")
	}
	tr := sum.Triage
	if tr.FailedRunsCount != 11 || tr.TriagedRunsCount != 2 || tr.FailedTestOccurrences != 10 || tr.TriagedTestOccurrences != 2 {
		t.Fatalf("triage counts = %+v", tr)
	}
	assertNearPtr(t, "run_coverage_rate", tr.RunCoverageRate, 200.0/11.0, 1e-6)
	assertNearPtr(t, "test_coverage_rate", tr.TestCoverageRate, 20.0, 1e-6)
	assertNearPtr(t, "verdict_reuse_rate", tr.VerdictReuseRate, 50.0, 1e-6)
	if tr.VerdictsTotal != 2 || tr.VerdictsReused != 1 {
		t.Fatalf("verdicts = total=%d reused=%d, want 2 and 1", tr.VerdictsTotal, tr.VerdictsReused)
	}
	wantLabels := map[string]int{"flaky-infra": 1, "infra": 1}
	if len(tr.LabelMix) != len(wantLabels) {
		t.Fatalf("label_mix = %+v, want %v", tr.LabelMix, wantLabels)
	}
	for _, lm := range tr.LabelMix {
		if wantLabels[lm.Label] != lm.Count || lm.Share < 49.99 || lm.Share > 50.01 {
			t.Fatalf("unexpected label_mix entry %+v", lm)
		}
	}
	if tr.RunCompletion.TotalRuns != 16 || tr.RunCompletion.CompletedRuns != 15 || tr.RunCompletion.TimedOutRuns != 1 {
		t.Fatalf("run_completion = %+v, want total=16 completed=15 timed_out=1", tr.RunCompletion)
	}
	assertNearPtr(t, "completion_rate", tr.RunCompletion.CompletionRate, 1500.0/16.0, 1e-6)

	// ---- Verify GET /api/v1/tests/{id}/state (flaky, new, known) ----
	stFlaky := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tMainFlaky.String()+"/state")
	if stFlaky.State != kpi.TestStateFlaky || !stFlaky.IsFlaky {
		t.Fatalf("tMainFlaky state = %+v, want flaky", stFlaky)
	}
	stNew := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tLowRunsFail.String()+"/state")
	if stNew.State != kpi.TestStateNew || stNew.IsFlaky {
		t.Fatalf("tLowRunsFail state = %+v, want new", stNew)
	}
	stKnown := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tMobileSplit.String()+"/state")
	if stKnown.State != kpi.TestStateKnown || stKnown.IsFlaky {
		t.Fatalf("tMobileSplit state = %+v, want known (not flaky)", stKnown)
	}

	// ---- Verify redesigned KPI JSON routes + guardrails + filter handling ----
	ovRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/overview")
	assertNoSecretOrContextLeak(t, "unified /api/v1/kpi/overview", ovRaw, []string{unifiedSecret})
	var ov kpi.OverviewResponse
	if err := json.Unmarshal([]byte(ovRaw), &ov); err != nil {
		t.Fatalf("decode unified overview: %v", err)
	}
	if ov.Scorecard.Data == nil || len(ov.Scorecard.Data.Repos) < 3 {
		t.Fatalf("unified overview scorecard repos = %+v, want >=3", ov.Scorecard.Data)
	}
	if strings.Contains(ovRaw, "Fixed") {
		t.Fatal("unified /api/v1/kpi/overview violated copy guardrails")
	}

	failActive := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?window=30d")
	for _, row := range failActive.Page.Items {
		if row.State != kpi.FailureStateActive && row.State != kpi.FailureStateResurfaced {
			t.Fatalf("unified default active failures tab returned non-active row %+v", row)
		}
	}
	failAll := getJSON[kpi.FailuresIndexResponse](t, env.ServerURL+"/api/v1/kpi/failures?state=all&window=30d")
	if failAll.Summary.ActiveCount != 1 || failAll.Summary.ResurfacedCount != 1 || failAll.Summary.DormantCount != 2 {
		t.Fatalf("unified failures?state=all summary = %+v", failAll.Summary)
	}

	repoOv := getJSON[kpi.OverviewResponse](t, env.ServerURL+"/api/v1/kpi/overview?repo=mattermost/mattermost&window=30d")
	if repoOv.Cards.Data == nil || len(repoOv.Cards.Data.Cards) != 5 || repoOv.Scorecard.Data == nil || len(repoOv.Scorecard.Data.Repos) == 0 {
		t.Fatalf("unified repo overview unexpected: %+v", repoOv)
	}

	frRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/false-red")
	assertNoSecretOrContextLeak(t, "unified /api/v1/kpi/false-red", frRaw, []string{unifiedSecret})
	var fr kpi.FalseRedResponse
	if err := json.Unmarshal([]byte(frRaw), &fr); err != nil {
		t.Fatalf("decode unified false-red: %v", err)
	}
	if fr.Hero.FalseRedRate == nil || math.Abs(*fr.Hero.FalseRedRate-33.3) > 0.2 {
		t.Fatalf("unified false-red rate = %v, want ~33.3", fr.Hero.FalseRedRate)
	}
	if strings.Contains(frRaw, "Blocked") || strings.Contains(frRaw, "Fixed") {
		t.Fatal("unified /api/v1/kpi/false-red violated copy guardrails")
	}

	detailRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/failures/"+sigActive.String())
	assertNoSecretOrContextLeak(t, "unified /api/v1/kpi/failures/{id}", detailRaw, []string{unifiedSecret})
	for _, want := range []string{
		`TimeoutError`,
		`waiting for #login-btn`,
		`flaky-infra`,
		`Unified fixture verdict summary`,
		`Active`,
	} {
		if !strings.Contains(detailRaw, want) {
			t.Fatalf("unified /api/v1/kpi/failures/{id} missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(detailRaw), "blocked") || strings.Contains(detailRaw, "Fixed") {
		t.Fatal("unified /api/v1/kpi/failures/{id} violated copy guardrails")
	}

	// Verify /kpi/prs 301 redirect preserves filter params.
	noRedir := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	redirResp, rerr := noRedir.Get(env.ServerURL + "/kpi/prs?app=mattermost&window=14d") //nolint:gosec
	if rerr != nil {
		t.Fatalf("GET /kpi/prs redirect: %v", rerr)
	}
	_ = redirResp.Body.Close()
	if redirResp.StatusCode != http.StatusMovedPermanently || redirResp.Header.Get("Location") != "/kpi/false-red?app=mattermost&window=14d" {
		t.Fatalf("GET /kpi/prs redirect = (%d, %q)", redirResp.StatusCode, redirResp.Header.Get("Location"))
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
//   - PR AI triage verdicts (`cleared` unblocked + `kept_red` blocked) render counts, reasons, AI analysis,
//     and ?triage=unblocked / ?triage=blocked filters on /kpi and /kpi/false-red without leaking error_context.
func TestKPIHardening_EmptyDispatchFallbackAndPRTriageVerdicts(t *testing.T) {
	const triageSecret = "TRIAGE_SECRET_DO_NOT_LEAK_9911"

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
	gidTerm := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "cypress", Name: "cypress-full-enterprise", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40409", Commit: shaTerm, RunID: "45847818582", Attempt: "1",
		PRNum: &pr40409, Stage: "pr", CreatedAt: day3,
	})
	rTerm := insertReport(t, ctx, env.Pool, gidTerm, "cypress-full-enterprise", "")
	sTerm := insertSuite(t, ctx, env.Pool, rTerm, "Enterprise")
	tTerm := insertTest(t, ctx, env.Pool, secMMRepo, "cypress", "h:term-fallback", "Enterprise > passes")
	insertCase(t, ctx, env.Pool, sTerm, tTerm, "passes", "passed", 0, "", 0)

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

	// 3. AI triage verdicts (cleared unblocked + kept_red blocked) on PR #40217 across upgrade lanes.
	shaTri := "8ef4397d64000000000000000000000000000000"
	pr40217 := 40217
	gidClear := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "playwright-full-enterprise-upgrade-from-release-12.0", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40217", Commit: shaTri, RunID: "44785881637", Attempt: "1",
		PRNum: &pr40217, Stage: "pr", CreatedAt: day3,
	})
	gidKeep := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "playwright-full-enterprise-upgrade-from-release-12.1", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40217", Commit: shaTri, RunID: "44785881637", Attempt: "1",
		PRNum: &pr40217, Stage: "pr", CreatedAt: day3.Add(time.Minute),
	})
	rClear := insertReport(t, ctx, env.Pool, gidClear, "pw-upgrade-12.0", "")
	sClear := insertSuite(t, ctx, env.Pool, rClear, "Upgrade")
	tTri := insertTest(t, ctx, env.Pool, secMMRepo, "playwright", "h:triage-pr", "Upgrade > api check")
	var sigTri uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, first_seen_at, first_seen_report_group_id
		) VALUES ('fp:triage-ui-check', 2, 'AssertionError', 'expected upgrade ready', $1, $2)
		RETURNING id
	`, day3, gidClear).Scan(&sigTri); err != nil {
		t.Fatalf("insert triage failure sig: %v", err)
	}
	insertCaseWithSig(t, ctx, env.Pool, sClear, tTri, sigTri, "api check", "failed", 0, 0)
	rKeep := insertReport(t, ctx, env.Pool, gidKeep, "pw-upgrade-12.1", "")
	sKeep := insertSuite(t, ctx, env.Pool, rKeep, "Upgrade")
	insertCaseWithSig(t, ctx, env.Pool, sKeep, tTri, sigTri, "api check", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gidClear)
	mustRefresh(t, ctx, env.Pool, gidKeep)

	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO verdicts (
			report_group_id, repository, test_id, signature_id, label, decided_by, rule,
			confidence, summary, model, triage_url, error_context
		) VALUES
		($1, $3, $4, $5, 'cleared', 'rules+ai', 'R-04', 0.92, 'Cleared by known upgrade infra rule R-04.', 'claude-sonnet', 'https://github.com/mattermost/mattermost/actions/runs/46067058066', jsonb_build_object('token', $6::text)),
		($2, $3, $4, $5, 'kept_red', 'ai', NULL, 0.87, 'Kept red due to matching PR API regression. Ping oncall@example.com password=s3cretverdict', 'claude-opus', 'https://github.com/mattermost/mattermost/actions/runs/46067058066', jsonb_build_object('token', $6::text))
	`, gidClear, gidKeep, secMMRepo, tTri, sigTri, triageSecret); err != nil {
		t.Fatalf("insert PR verdicts: %v", err)
	}

	ovTriageRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/overview")
	assertNoSecretLeak(t, "triage API /api/v1/kpi/overview", ovTriageRaw, []string{triageSecret})
	var ovTriage kpi.OverviewResponse
	if err := json.Unmarshal([]byte(ovTriageRaw), &ovTriage); err != nil {
		t.Fatalf("decode overview triage: %v", err)
	}
	if ovTriage.TriageSummary.Data == nil || ovTriage.TriageSummary.Data.TotalVerdicts != 2 || ovTriage.TriageSummary.Data.TriagedPRs != 1 {
		t.Fatalf("overview triage_summary = %+v, want 2 verdicts / 1 PR", ovTriage.TriageSummary.Data)
	}

	triageAllRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/triage?repo="+url.QueryEscape(secMMRepo))
	assertNoSecretLeak(t, "triage API /api/v1/kpi/triage", triageAllRaw, []string{triageSecret, "s3cretverdict", "oncall@example.com"})
	for _, want := range []string{
		`Cleared by known upgrade infra rule R-04.`,
		`Kept red due to matching PR API regression.`,
		`R-04`,
		`claude-sonnet`,
		`claude-opus`,
	} {
		if !strings.Contains(triageAllRaw, want) {
			t.Fatalf("API /kpi/triage missing %q", want)
		}
	}

	unblockedIdx := getJSON[kpi.TriageIndexResponse](t, env.ServerURL+"/api/v1/kpi/triage?repo="+url.QueryEscape(secMMRepo)+"&verdict=unblocked")
	if len(unblockedIdx.Page.Items) != 1 || unblockedIdx.Page.Items[0].Summary != "Cleared by known upgrade infra rule R-04." {
		t.Fatalf("/api/v1/kpi/triage?verdict=unblocked page = %+v, want only cleared verdict", unblockedIdx.Page.Items)
	}
	if len(unblockedIdx.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict callout on opposing PR verdicts, got %d", len(unblockedIdx.Conflicts))
	}
	blockedIdx := getJSON[kpi.TriageIndexResponse](t, env.ServerURL+"/api/v1/kpi/triage?repo="+url.QueryEscape(secMMRepo)+"&verdict=blocked")
	if len(blockedIdx.Page.Items) != 1 || !strings.HasPrefix(blockedIdx.Page.Items[0].Summary, "Kept red due to matching PR API regression.") {
		t.Fatalf("/api/v1/kpi/triage?verdict=blocked page = %+v, want only blocked verdict", blockedIdx.Page.Items)
	}

	// 4. Triage detail endpoint (/api/v1/kpi/triage/{id}): with stored redacted Markdown AND fallback without Markdown.
	const summarySecret = "ghp_Sec11515TriageSummaryPAT1234567890"
	gidSummary := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: "playwright", Name: "playwright-full-enterprise-upgrade-from-release-11.7-esr", Status: "completed",
		Repo: secMMRepo, Branch: "pr-40217", Commit: shaTri, RunID: "44785881637", Attempt: "1",
		PRNum: &pr40217, Stage: "pr", CreatedAt: day3.Add(2 * time.Minute),
	})
	rSum := insertReport(t, ctx, env.Pool, gidSummary, "pw-upgrade-11.7", "")
	sSum := insertSuite(t, ctx, env.Pool, rSum, "Upgrade")
	insertCaseWithSig(t, ctx, env.Pool, sSum, tTri, sigTri, "api check", "failed", 0, 0)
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

	triageSummaryRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/triage/"+gidSummary.String())
	assertNoSecretLeak(t, "API /api/v1/kpi/triage/{gidSummary}", triageSummaryRaw, []string{summarySecret})
	var triSumDetail kpi.TriageGroupDetail
	if err := json.Unmarshal([]byte(triageSummaryRaw), &triSumDetail); err != nil {
		t.Fatalf("decode triage detail summary: %v", err)
	}
	if !strings.Contains(triSumDetail.TriageSummary, "## E2E Triage Summary") || len(triSumDetail.Verdicts) != 1 || triSumDetail.Verdicts[0].Label != "flaky" {
		t.Fatalf("unexpected triage detail summary = %+v", triSumDetail)
	}

	triageFallbackRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/triage/"+gidKeep.String())
	assertNoSecretLeak(t, "API /api/v1/kpi/triage/{gidKeep}", triageFallbackRaw, []string{triageSecret, "s3cretverdict", "oncall@example.com"})
	var triKeepDetail kpi.TriageGroupDetail
	if err := json.Unmarshal([]byte(triageFallbackRaw), &triKeepDetail); err != nil {
		t.Fatalf("decode triage fallback detail: %v", err)
	}
	if triKeepDetail.TriageSummary != "" || len(triKeepDetail.Verdicts) == 0 || !strings.HasPrefix(triKeepDetail.Verdicts[0].Summary, "Kept red due to matching PR API regression.") {
		t.Fatalf("unexpected triage fallback detail = %+v", triKeepDetail)
	}

	// 5. DB-backed AI triage keyset pagination (forward, 3 pages, backward, invalid cursor fallback) + HTTP pagination.
	triageQ, _ := kpi.ParseKPIEndpointQuery("repo="+url.QueryEscape(secMMRepo)+"&window=30d&limit=1", now, kpi.AllowlistOptions{
		DefaultWindow:  kpi.Window30d,
		WithPagination: true,
	})
	store := &kpi.Store{Pool: env.Pool}
	triP1, err := store.QueryTriageIndex(ctx, triageQ.Filters, kpi.TriageFilterAll, "")
	if err != nil {
		t.Fatalf("QueryTriageIndex p1: %v", err)
	}
	if len(triP1.Page.Items) != 1 || triP1.Page.TotalCount != 3 || !triP1.Page.HasNext || triP1.Page.NextCursor == nil {
		t.Fatalf("QueryTriageIndex p1 unexpected: %+v", triP1.Page)
	}
	triP2, err := store.QueryTriageIndex(ctx, triageQ.Filters, kpi.TriageFilterAll, *triP1.Page.NextCursor)
	if err != nil {
		t.Fatalf("QueryTriageIndex p2: %v", err)
	}
	if len(triP2.Page.Items) != 1 || !triP2.Page.HasNext || triP2.Page.NextCursor == nil || triP2.Page.PrevCursor == nil ||
		triP2.Page.Items[0].ReportGroupID == triP1.Page.Items[0].ReportGroupID {
		t.Fatalf("QueryTriageIndex p2 unexpected: %+v", triP2.Page)
	}
	triP3, err := store.QueryTriageIndex(ctx, triageQ.Filters, kpi.TriageFilterAll, *triP2.Page.NextCursor)
	if err != nil {
		t.Fatalf("QueryTriageIndex p3: %v", err)
	}
	if len(triP3.Page.Items) != 1 || triP3.Page.HasNext || triP3.Page.NextCursor != nil || triP3.Page.PrevCursor == nil ||
		triP3.Page.Items[0].ReportGroupID == triP2.Page.Items[0].ReportGroupID {
		t.Fatalf("QueryTriageIndex p3 unexpected: %+v", triP3.Page)
	}
	triBack, err := store.QueryTriageIndex(ctx, triageQ.Filters, kpi.TriageFilterAll, *triP3.Page.PrevCursor)
	if err != nil {
		t.Fatalf("QueryTriageIndex backtrack p2: %v", err)
	}
	if len(triBack.Page.Items) != 1 || triBack.Page.Items[0].ReportGroupID != triP2.Page.Items[0].ReportGroupID {
		t.Fatalf("QueryTriageIndex backtrack unexpected: %+v, want %s", triBack.Page, triP2.Page.Items[0].ReportGroupID)
	}
	triBad, err := store.QueryTriageIndex(ctx, triageQ.Filters, kpi.TriageFilterAll, "corrupt-cursor!!!")
	if err != nil {
		t.Fatalf("QueryTriageIndex corrupt cursor: %v", err)
	}
	if len(triBad.Notices) == 0 || len(triBad.Page.Items) != 1 || triBad.Page.Items[0].ReportGroupID != triP1.Page.Items[0].ReportGroupID {
		t.Fatalf("QueryTriageIndex corrupt cursor fallback unexpected: notices=%v page=%+v", triBad.Notices, triBad.Page)
	}

	curP1 := getJSON[kpi.TriageIndexResponse](t, env.ServerURL+"/api/v1/kpi/triage?repo="+url.QueryEscape(secMMRepo)+"&limit=1")
	if len(curP1.Page.Items) != 1 || curP1.Page.TotalCount != 3 || !curP1.Page.HasNext || curP1.Page.NextCursor == nil {
		t.Fatalf("triage keyset p1 = %+v", curP1.Page)
	}
	curP2 := getJSON[kpi.TriageIndexResponse](t, env.ServerURL+"/api/v1/kpi/triage?repo="+url.QueryEscape(secMMRepo)+"&limit=1&cursor="+url.QueryEscape(*curP1.Page.NextCursor))
	if len(curP2.Page.Items) != 1 || curP2.Page.Items[0].ReportGroupID == curP1.Page.Items[0].ReportGroupID {
		t.Fatalf("triage keyset p2 = %+v, p1 = %+v", curP2.Page, curP1.Page)
	}
}

func TestSEC11647_TestStateFlaky14dRequiresMixedWithinWindow(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	tid := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-state", "State > fail before window pass inside")

	for i, c := range []struct {
		status string
		day    time.Time
	}{
		{"failed", midnight.AddDate(0, 0, -20).Add(12 * time.Hour)},
		{"passed", midnight.AddDate(0, 0, -3).Add(12 * time.Hour)},
	} {
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: "sec11647-state-sha",
			RunID: fmt.Sprintf("sec11647-state-%d", i), Attempt: "1", Stage: "main", CreatedAt: c.day,
		})
		r := insertReport(t, ctx, env.Pool, gid, "shard-1", "")
		s := insertSuite(t, ctx, env.Pool, r, "State")
		insertCase(t, ctx, env.Pool, s, tid, "fail before window pass inside", c.status, 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gid)
	}

	st := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+tid.String()+"/state")
	if st.FlakyCommitCount14d != 0 || st.IsFlaky {
		t.Fatalf("state = %+v, want flaky_commit_count_14d=0 is_flaky=false (fail was before the 14d boundary)", st)
	}
}

func TestSEC11647_FlakyFixedIgnoresRunsInOtherProject(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	tOther := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-other-proj", "Fixed > later runs only in other project")
	tSame := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-same-proj", "Fixed > later runs in same project")

	seed := func(sha string, day time.Time, tid uuid.UUID, project string, statuses ...string) {
		t.Helper()
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: sha, RunID: "run-" + sha, Attempt: "1", Stage: "main", CreatedAt: day,
		})
		r := insertReport(t, ctx, env.Pool, gid, "shard-1", "")
		s := insertSuite(t, ctx, env.Pool, r, "Fixed")
		for i, st := range statuses {
			insertCase(t, ctx, env.Pool, s, tid, "fixed case", st, i, project, i)
		}
		mustRefresh(t, ctx, env.Pool, gid)
	}

	for _, c := range []struct {
		tid          uuid.UUID
		key          string
		laterProject string
	}{
		{tOther, "other", "project-b"},
		{tSame, "same", "project-a"},
	} {
		seed("sec11647-"+c.key+"-flaky", midnight.AddDate(0, 0, -40).Add(12*time.Hour), c.tid, "project-a", "failed", "passed")
		for i := range 6 {
			seed(fmt.Sprintf("sec11647-%s-later-%d", c.key, i), midnight.AddDate(0, 0, -2-i).Add(12*time.Hour), c.tid, c.laterProject, "passed")
		}
	}

	resp := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=14d&state=fixed")
	byTest := map[string]kpi.FlakyTestRow{}
	for _, row := range resp.Page.Items {
		byTest[row.TestID] = row
	}
	if row, ok := byTest[tSame.String()]; !ok || row.State != kpi.FlakyStateFixed || row.RunsAfterLastFlaky != 6 {
		t.Fatalf("same-project control = %+v (found=%v), want fixed with runs_after_last_flaky=6", row, ok)
	}
	if row, ok := byTest[tOther.String()]; ok {
		t.Fatalf("test with later runs only in another project reported as %+v, want absent", row)
	}

	// The per-test state (test state API and test detail) must agree with the flaky index.
	for _, c := range []struct {
		tid       uuid.UUID
		wantFixed bool
	}{{tSame, true}, {tOther, false}} {
		st := getJSON[kpi.TestStateResponse](t, env.ServerURL+"/api/v1/tests/"+c.tid.String()+"/state")
		if got := st.State == kpi.TestStateFixed; got != c.wantFixed {
			t.Fatalf("test %s state = %q, want fixed=%v", c.tid, st.State, c.wantFixed)
		}
	}
}

func TestSEC11647_MetricTopReasonsGroupCountIsDistinctReportGroups(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	insertSig := func(fp, msg string, mergedInto *uuid.UUID) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO failure_signatures (
				fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message,
				first_seen_at, merged_into_id
			) VALUES ($1, $2, 'TimeoutError', $3, 'e2e/reasons.spec.ts:1', $3, $4, $5)
			RETURNING id
		`, fp, errorsig.AlgoVersion, msg, now.Add(-48*time.Hour), mergedInto).Scan(&id); err != nil {
			t.Fatalf("insert signature: %v", err)
		}
		return id
	}
	sigCanon := insertSig(strings.Repeat("d", 64), "reasons canonical timeout", nil)
	sigMerged := insertSig(strings.Repeat("e", 64), "reasons merged timeout", &sigCanon)

	t1 := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-reasons-1", "Reasons > one")
	t2 := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-reasons-2", "Reasons > two")

	gid := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sec11647-reasons-sha", RunID: "sec11647-reasons", Attempt: "1",
		Stage: "main", CreatedAt: now.Add(-6 * time.Hour),
	})
	for _, plat := range []string{"linux", "macos"} {
		r := insertReport(t, ctx, env.Pool, gid, "shard-"+plat, plat)
		s := insertSuite(t, ctx, env.Pool, r, "Reasons")
		insertCaseWithSig(t, ctx, env.Pool, s, t1, sigCanon, "one", "failed", 0, 0)
		insertCaseWithSig(t, ctx, env.Pool, s, t2, sigMerged, "two", "failed", 0, 1)
	}
	mustRefresh(t, ctx, env.Pool, gid)

	md := getJSON[kpi.MetricDetailResponse](t, env.ServerURL+"/api/v1/kpi/metrics/main-pass?window=30d")
	if md.TopReasons.Data == nil || len(*md.TopReasons.Data) != 1 {
		t.Fatalf("top_reasons = %+v, want exactly one merged reason", md.TopReasons)
	}
	if got := (*md.TopReasons.Data)[0].GroupCount; got != 1 {
		t.Fatalf("top reason group_count = %d, want 1 (single report group across 2 platforms and 2 merged signatures)", got)
	}
}

func TestSEC11647_TestDetailRecentRunsScopedToWindow(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	tid := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-detail", "Detail > window scoped runs")

	var inWindow uuid.UUID
	for i, age := range []time.Duration{3 * 24 * time.Hour, 60 * 24 * time.Hour} {
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: "sec11647-detail-sha",
			RunID: fmt.Sprintf("sec11647-detail-%d", i), Attempt: "1", Stage: "main", CreatedAt: now.Add(-age),
		})
		if i == 0 {
			inWindow = gid
		}
		r := insertReport(t, ctx, env.Pool, gid, "shard-1", "")
		s := insertSuite(t, ctx, env.Pool, r, "Detail")
		insertCase(t, ctx, env.Pool, s, tid, "window scoped runs", "passed", 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gid)
	}

	td := getJSON[kpi.TestDetailResponse](t, env.ServerURL+"/api/v1/kpi/tests/"+tid.String()+"?window=14d")
	if len(td.RecentRuns) != 1 || td.RecentRuns[0].ReportGroupID != inWindow.String() {
		t.Fatalf("recent_runs = %+v, want only in-window group %s", td.RecentRuns, inWindow)
	}
}

// Stored signature text reaches test detail (how_it_fails) and triage rows (error_message);
// both must redact credentials. Seeded through real reports so both payloads are non-empty.
func TestSEC11647_TestDetailAndTriageRedactStoredErrorText(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	day := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -2)
	secrets := []string{"s3cretpw", "hunter2", "abc123", "s3cretpass"}
	msg := "login timeout password=s3cretpw at https://u:hunter2@api.example.com/x?token=abc123"
	frame := "e2e/login.spec.ts:7 at https://user:s3cretpass@host/bundle.js:1:2"

	pr := 41001
	gid := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "pr-41001", Commit: "sec11647-redact-sha", RunID: "sec11647-redact-run", Attempt: "1",
		PRNum: &pr, Stage: "pr", CreatedAt: day,
	})
	tid := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-redact", "Redact > login")
	var sig uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, top_frame, sample_message, first_seen_at, first_seen_report_group_id
		) VALUES ('fp:sec11647-redact', 2, 'TimeoutError', $1, $4, $1, $2, $3)
		RETURNING id
	`, msg, day, gid, frame).Scan(&sig); err != nil {
		t.Fatalf("insert signature: %v", err)
	}
	s := insertSuite(t, ctx, env.Pool, insertReport(t, ctx, env.Pool, gid, "shard-1", ""), "Redact")
	insertCaseWithSig(t, ctx, env.Pool, s, tid, sig, "login", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gid)
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO verdicts (report_group_id, repository, test_id, signature_id, label, decided_by, confidence, summary, model)
		VALUES ($1, $2, $3, $4, 'kept_red', 'ai', 0.9, 'Kept red.', 'claude-opus')
	`, gid, secMMRepo, tid, sig); err != nil {
		t.Fatalf("insert verdict: %v", err)
	}

	assertRedacted := func(label, raw string) {
		t.Helper()
		assertNoSecretLeak(t, label, raw, secrets)
		if !strings.Contains(raw, "login timeout") {
			t.Fatalf("%s does not carry the stored message, so the redaction check is vacuous: %s", label, raw)
		}
	}

	detailRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/tests/"+tid.String()+"?window=14d")
	var detail kpi.TestDetailResponse
	if err := json.Unmarshal([]byte(detailRaw), &detail); err != nil {
		t.Fatalf("decode test detail: %v", err)
	}
	if len(detail.HowItFails) == 0 {
		t.Fatalf("test detail how_it_fails is empty: %s", detailRaw)
	}
	if detail.HowItFails[0].TopFrame == nil || !strings.Contains(*detail.HowItFails[0].TopFrame, "e2e/login.spec.ts:7") {
		t.Fatalf("test detail how_it_fails top_frame missing, so the redaction check is vacuous: %s", detailRaw)
	}
	assertRedacted("/api/v1/kpi/tests/{id}", detailRaw)

	triageRaw := getRaw(t, env.ServerURL+"/api/v1/kpi/triage?repo="+url.QueryEscape(secMMRepo))
	var triage kpi.TriageIndexResponse
	if err := json.Unmarshal([]byte(triageRaw), &triage); err != nil {
		t.Fatalf("decode triage: %v", err)
	}
	if len(triage.Page.Items) == 0 {
		t.Fatalf("triage page is empty: %s", triageRaw)
	}
	assertRedacted("/api/v1/kpi/triage", triageRaw)
}

// A commit that passed first try on day -10 and only failed on day -3 became flaky on day -3;
// first_flaky_at must not point at the earlier passing run.
func TestSEC11647_TestDetailFirstFlakyIsWhenCommitBecameMixed(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	tid := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-first-flaky", "Detail > first flaky")

	mixedDay := midnight.AddDate(0, 0, -3)
	for i, c := range []struct {
		status string
		day    time.Time
	}{
		{"passed", midnight.AddDate(0, 0, -10)},
		{"failed", mixedDay},
	} {
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: "sec11647-first-flaky-sha",
			RunID: fmt.Sprintf("sec11647-first-flaky-%d", i), Attempt: "1", Stage: "main", CreatedAt: c.day.Add(12 * time.Hour),
		})
		s := insertSuite(t, ctx, env.Pool, insertReport(t, ctx, env.Pool, gid, "shard-1", ""), "Detail")
		insertCase(t, ctx, env.Pool, s, tid, "first flaky", c.status, 0, "", 0)
		mustRefresh(t, ctx, env.Pool, gid)
	}

	td := getJSON[kpi.TestDetailResponse](t, env.ServerURL+"/api/v1/kpi/tests/"+tid.String()+"?window=30d")
	if td.Summary.FlakyCommits != 1 || td.Summary.FirstFlakyAt == nil {
		t.Fatalf("summary = %+v, want 1 flaky commit with first_flaky_at set", td.Summary)
	}
	if got := td.Summary.FirstFlakyAt.UTC().Format(time.DateOnly); got != mixedDay.Format(time.DateOnly) {
		t.Fatalf("first_flaky_at = %s, want %s (the day the commit first had both a pass and a fail)", got, mixedDay.Format(time.DateOnly))
	}
}

// A commit that passed on day -20 and only failed on day -5 became flaky on day -5, inside the
// 14d state window; with a second mixed commit on day -3 the test is "new", not "ongoing".
func TestSEC11647_FlakyNewUsesDayCommitBecameMixed(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	tid := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-flaky-new", "Flaky > new once mixed")

	for i, c := range []struct {
		sha      string
		day      int
		statuses []string
	}{
		{"sec11647-flaky-new-a", -20, []string{"passed"}},
		{"sec11647-flaky-new-a", -5, []string{"failed"}},
		{"sec11647-flaky-new-b", -3, []string{"failed", "passed"}},
	} {
		gid := insertGroup(t, ctx, env.Pool, groupSeed{
			Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
			Repo: secMMRepo, Branch: "main", Commit: c.sha, RunID: fmt.Sprintf("sec11647-flaky-new-%d", i), Attempt: "1",
			Stage: "main", CreatedAt: midnight.AddDate(0, 0, c.day).Add(12 * time.Hour),
		})
		s := insertSuite(t, ctx, env.Pool, insertReport(t, ctx, env.Pool, gid, "shard-1", ""), "Flaky")
		for j, st := range c.statuses {
			insertCase(t, ctx, env.Pool, s, tid, "new once mixed", st, j, "", j)
		}
		mustRefresh(t, ctx, env.Pool, gid)
	}

	resp := getJSON[kpi.FlakyIndexResponse](t, env.ServerURL+"/api/v1/kpi/flaky?window=30d")
	var row *kpi.FlakyTestRow
	for i := range resp.Page.Items {
		if resp.Page.Items[i].TestID == tid.String() {
			row = &resp.Page.Items[i]
		}
	}
	if row == nil || row.FlakyCommitCount != 2 {
		t.Fatalf("flaky row = %+v, want 2 flaky commits in the window", row)
	}
	if row.State != kpi.FlakyStateNew {
		t.Fatalf("flaky state = %q, want %q (first commit turned mixed on day -5, inside the 14d state window)", row.State, kpi.FlakyStateNew)
	}
}

// Failure detail must read occurrence counts and distinct group counts from one snapshot.
// A rollup refresh is forced between the two reads: the writer holds an exclusive lock on
// kpi_group_signature_rollups, so the detail query reads the daily metrics and then blocks
// on the group read; the writer then deletes the group rows and commits.
func TestSEC11647_FailureDetailCountsShareOneSnapshot(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	day := time.Now().UTC().Truncate(time.Second).AddDate(0, 0, -2)
	gid := insertGroup(t, ctx, env.Pool, groupSeed{
		Framework: secPWFramework, Name: secPWFullLane, Status: "completed",
		Repo: secMMRepo, Branch: "main", Commit: "sec11647-snapshot-sha", RunID: "sec11647-snapshot", Attempt: "1",
		Stage: "main", CreatedAt: day,
	})
	tid := insertTest(t, ctx, env.Pool, secMMRepo, secPWFramework, "h:sec11647-snapshot", "Snapshot > fails")
	var sig uuid.UUID
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (
			fingerprint, algo_version, error_class, normalized_message, sample_message, first_seen_at, first_seen_report_group_id
		) VALUES ('fp:sec11647-snapshot', 2, 'TimeoutError', 'snapshot timeout', 'snapshot timeout', $1, $2)
		RETURNING id
	`, day, gid).Scan(&sig); err != nil {
		t.Fatalf("insert signature: %v", err)
	}
	s := insertSuite(t, ctx, env.Pool, insertReport(t, ctx, env.Pool, gid, "shard-1", ""), "Snapshot")
	insertCaseWithSig(t, ctx, env.Pool, s, tid, sig, "fails", "failed", 0, 0)
	mustRefresh(t, ctx, env.Pool, gid)

	store := &kpi.Store{Pool: env.Pool, CacheDisabled: true}
	// Same parse the failure-detail handler uses (ParseFailureDetailParams is removed with the SSR pages).
	f := kpi.ParseKPIQuery(url.Values{"window": {"30d"}}, time.Now(), kpi.AllowlistOptions{
		DefaultWindow: kpi.Window30d,
	}).Filters
	before, err := store.QueryFailureDetail(ctx, sig, f)
	if err != nil {
		t.Fatalf("baseline failure detail: %v", err)
	}
	if before.OccurrenceCount == 0 || before.GroupCount != 1 {
		t.Fatalf("baseline occurrence_count=%d group_count=%d, want >0 and 1", before.OccurrenceCount, before.GroupCount)
	}

	writer, err := env.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire writer: %v", err)
	}
	defer writer.Release()
	wtx, err := writer.Begin(ctx)
	if err != nil {
		t.Fatalf("begin writer: %v", err)
	}
	defer func() { _ = wtx.Rollback(ctx) }()
	var writerPID int32
	if err := wtx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&writerPID); err != nil {
		t.Fatalf("writer pid: %v", err)
	}
	if _, err := wtx.Exec(ctx, `LOCK TABLE kpi_group_signature_rollups IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatalf("lock group rollups: %v", err)
	}

	type result struct {
		resp kpi.FailureDetailResponse
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := store.QueryFailureDetail(ctx, sig, f)
		done <- result{resp, err}
	}()

	// Wait (by condition, not time) until the detail query is blocked on the writer's lock,
	// i.e. it has already read the daily metrics.
	deadline := time.Now().Add(30 * time.Second)
	for blocked := false; !blocked; {
		if time.Now().After(deadline) {
			t.Fatal("failure detail never blocked on kpi_group_signature_rollups")
		}
		select {
		case r := <-done:
			t.Fatalf("failure detail finished before reading group rollups: %+v, %v", r.resp, r.err)
		default:
		}
		if err := env.Pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::integer = ANY(pg_blocking_pids(pid)))`,
			writerPID).Scan(&blocked); err != nil {
			t.Fatalf("poll blocked backends: %v", err)
		}
	}

	if _, err := wtx.Exec(ctx, `DELETE FROM kpi_group_signature_rollups WHERE signature_id = $1`, sig); err != nil {
		t.Fatalf("delete group rollups: %v", err)
	}
	if err := wtx.Commit(ctx); err != nil {
		t.Fatalf("commit writer: %v", err)
	}

	r := <-done
	if r.err != nil {
		t.Fatalf("failure detail: %v", r.err)
	}
	if r.resp.OccurrenceCount != before.OccurrenceCount || r.resp.GroupCount != before.GroupCount {
		t.Fatalf("occurrence_count=%d group_count=%d, want %d and %d from the same snapshot",
			r.resp.OccurrenceCount, r.resp.GroupCount, before.OccurrenceCount, before.GroupCount)
	}
}
