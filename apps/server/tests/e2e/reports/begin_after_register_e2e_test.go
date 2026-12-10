//go:build e2e
// +build e2e

package reportse2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/testutil/oidcmock"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// begin calls /reports/begin on RegisterStatelessUpload's default composite key
// and returns the status code and error code.
func begin(t *testing.T, env *testenv.Env, auth, runGroup string, total int) (int, string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"repository":             defaultRepository,
		"commit":                 "0000000000000000000000000000000000000000",
		"gh_run_id":              "e2e-run",
		"gh_run_attempt":         "1",
		"framework":              "playwright",
		"name":                   "default",
		"run_group":              runGroup,
		"total_reports_expected": total,
	})
	req, err := http.NewRequest(http.MethodPost, env.ServerURL+"/api/v1/reports/begin", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", auth)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Code string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body.Code
}

// groupState returns the group's status and stored total_reports_expected, 0 when NULL (a stored count is > 0).
func groupState(t *testing.T, env *testenv.Env, groupID string) (status string, total int) {
	t.Helper()
	if err := env.Pool.QueryRow(context.Background(),
		`SELECT status, COALESCE(total_reports_expected, 0) FROM report_groups WHERE id = $1`, groupID).Scan(&status, &total); err != nil {
		t.Fatalf("read group: %v", err)
	}
	return status, total
}

// A shard that registers before the controller's /reports/begin creates the
// group with a NULL total_reports_expected. Begin must still store its shard
// count, or the group auto-completes after the first shard. A Begin rejected
// for its run_group must not store its count.
func TestBeginStoresTotalOnGroupRegisterCreated(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	env.InsertPolicy(t, "allow-reports-e2e", 1, string(policy.RoleUploader), map[string]string{
		"repository_owner": defaultRepoOwner,
	})
	auth := "Bearer " + env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:         defaultOIDCSubject,
		Audience:        "tsio",
		Repository:      defaultRepository,
		RepositoryOwner: defaultRepoOwner,
		Workflow:        "ci",
		Ref:             "refs/heads/main",
	})

	reg := env.RegisterStatelessUpload(t, auth, map[string]any{"repository": defaultRepository, "run_group": "a"})
	if reg.StatusCode != http.StatusOK {
		t.Fatalf("register status = %d, want 200 (body=%s)", reg.StatusCode, reg.Body)
	}

	if status, code := begin(t, env, auth, "b", 10); status != http.StatusConflict || code != "RUN_GROUP_MISMATCH" {
		t.Fatalf("begin(b, 10) = %d %s, want 409 RUN_GROUP_MISMATCH", status, code)
	}
	if status, code := begin(t, env, auth, "a", 2); status != http.StatusOK {
		t.Fatalf("begin(a, 2) = %d %s, want 200", status, code)
	}
	if _, stored := groupState(t, env, reg.ReportID); stored != 2 {
		t.Fatalf("total_reports_expected = %d, want 2", stored)
	}

	if status, code := begin(t, env, auth, "a", 3); status != http.StatusConflict || code != "EXPECTED_REPORTS_MISMATCH" {
		t.Fatalf("begin(a, 3) = %d %s, want 409 EXPECTED_REPORTS_MISMATCH", status, code)
	}
}

// A request rejected because of its count cannot claim an unset run_group.
func TestBeginCountConflictLeavesRunGroupUnset(t *testing.T) {
	s := registerShard(t)
	auth := "Bearer " + s.token
	if status, code := begin(t, s.env, auth, "", 2); status != http.StatusOK {
		t.Fatalf("begin(2) = %d %s, want 200", status, code)
	}
	if status, code := begin(t, s.env, auth, "different", 3); status != http.StatusConflict || code != "EXPECTED_REPORTS_MISMATCH" {
		t.Fatalf("begin(different, 3) = %d %s, want 409 EXPECTED_REPORTS_MISMATCH", status, code)
	}
	if status, code := begin(t, s.env, auth, "accepted", 2); status != http.StatusOK {
		t.Fatalf("begin(accepted, 2) = %d %s, want 200", status, code)
	}
}

// A group Register created without a count completes after its first shard.
// A later Begin that declares more shards reopens it, so it waits for the rest.
func TestBeginReopensGroupCompletedWithoutCount(t *testing.T) {
	first := registerShard(t)
	auth := "Bearer " + first.token
	if code := first.post(t, "json", "results.json", minimalPlaywrightJSON); code != http.StatusOK {
		t.Fatalf("json upload status = %d, want 200", code)
	}
	first.waitComplete(t)
	if _, err := first.env.Pool.Exec(context.Background(),
		`UPDATE report_groups SET last_upload_at = now() - interval '1 day' WHERE id = $1`, first.groupID); err != nil {
		t.Fatalf("age completed group: %v", err)
	}

	feed, unsubscribe := first.env.Hub.Subscribe(nil, "")
	defer unsubscribe()
	if status, code := begin(t, first.env, auth, "", 2); status != http.StatusOK {
		t.Fatalf("begin(2) = %d %s, want 200", status, code)
	}
	status, total := groupState(t, first.env, first.groupID)
	if status != "in_progress" || total != 2 {
		t.Fatalf("after begin(2): group %q, total %d; want in_progress, 2: only 1 of 2 shards reported", status, total)
	}
	if !groupEventSent(feed, first.groupID, "in_progress") {
		t.Fatalf("no report_updated %q event for group %s", "in_progress", first.groupID)
	}
	var recentlyActive bool
	if err := first.env.Pool.QueryRow(context.Background(),
		`SELECT last_upload_at > now() - interval '1 minute' FROM report_groups WHERE id = $1`,
		first.groupID).Scan(&recentlyActive); err != nil || !recentlyActive {
		t.Fatalf("reopened group should have a new staleness window: recent activity = %t, error = %v", recentlyActive, err)
	}

	second := registerIn(t, first.env, first.token)
	if code := second.post(t, "json", "results.json", minimalPlaywrightJSON); code != http.StatusOK {
		t.Fatalf("second json upload status = %d, want 200", code)
	}
	second.waitComplete(t)

	// The same count re-sent does not reopen it.
	if status, code := begin(t, first.env, auth, "", 2); status != http.StatusOK {
		t.Fatalf("repeat begin(2) = %d %s, want 200", status, code)
	}
	if status, _ := groupState(t, first.env, first.groupID); status != completed {
		t.Fatalf("after repeat begin(2): group %q, want completed", status)
	}
}

// A Begin whose count the finished shards already meet leaves the group completed;
// one rejected for its run_group neither stores its count nor reopens the group.
func TestBeginKeepsGroupCompletedWhenShardsMeetCount(t *testing.T) {
	s := registerShard(t)
	auth := "Bearer " + s.token
	if code := s.post(t, "json", "results.json", minimalPlaywrightJSON); code != http.StatusOK {
		t.Fatalf("json upload status = %d, want 200", code)
	}
	s.waitComplete(t)
	if _, err := s.env.Pool.Exec(context.Background(), `UPDATE report_groups SET run_group = 'a' WHERE id = $1`, s.groupID); err != nil {
		t.Fatalf("set run_group: %v", err)
	}

	if status, code := begin(t, s.env, auth, "b", 2); status != http.StatusConflict || code != "RUN_GROUP_MISMATCH" {
		t.Fatalf("begin(b, 2) = %d %s, want 409 RUN_GROUP_MISMATCH", status, code)
	}
	if status, total := groupState(t, s.env, s.groupID); status != completed || total != 0 {
		t.Fatalf("after begin(b, 2): group %q, total %d; want completed, NULL", status, total)
	}

	feed, unsubscribe := s.env.Hub.Subscribe(nil, "")
	defer unsubscribe()
	if status, code := begin(t, s.env, auth, "a", 1); status != http.StatusOK {
		t.Fatalf("begin(a, 1) = %d %s, want 200", status, code)
	}
	status, total := groupState(t, s.env, s.groupID)
	if status != completed || total != 1 {
		t.Fatalf("after begin(a, 1): group %q, total %d; want completed, 1", status, total)
	}
	if !groupEventSent(feed, s.groupID, completed) {
		t.Fatalf("no report_updated %q event for group %s", completed, s.groupID)
	}
}

// Register first adopts the count and marks the existing shard as processing.
// The shard that is now processing cannot satisfy the adopted count.
func TestRegisterReopensGroupCompletedWithoutCount(t *testing.T) {
	s := registerShard(t)
	if code := s.post(t, "json", "results.json", minimalPlaywrightJSON); code != http.StatusOK {
		t.Fatalf("json upload status = %d, want 200", code)
	}
	s.waitComplete(t)

	var jobID string
	if err := s.env.Pool.QueryRow(context.Background(),
		`SELECT gh_job_id FROM reports WHERE id = $1`, s.uploadID).Scan(&jobID); err != nil {
		t.Fatalf("read shard job ID: %v", err)
	}
	reg := s.env.RegisterStatelessUpload(t, "Bearer "+s.token, map[string]any{
		"repository": defaultRepository, "total_reports_expected": 1, "gh_job_id": jobID,
	})
	if reg.StatusCode != http.StatusOK {
		t.Fatalf("register status = %d, want 200 (body=%s)", reg.StatusCode, reg.Body)
	}
	var body struct {
		UploadID string `json:"upload_id"`
	}
	if err := json.Unmarshal(reg.Body, &body); err != nil || body.UploadID != s.uploadID {
		t.Fatalf("register upload ID = %q, want %s (error=%v)", body.UploadID, s.uploadID, err)
	}
	if status, total := groupState(t, s.env, s.groupID); status != "in_progress" || total != 1 {
		t.Fatalf("after register(1): group %q, total %d; want in_progress, 1", status, total)
	}
}
