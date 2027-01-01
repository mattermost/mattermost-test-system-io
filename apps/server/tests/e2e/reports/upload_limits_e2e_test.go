//go:build e2e
// +build e2e

package reportse2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/testutil/oidcmock"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestUpload_RequestLimits(t *testing.T) {
	env := testenv.Start(t)
	env.InsertPolicy(t, "allow-reports-e2e", 1, string(policy.RoleUploader), map[string]string{
		"repository_owner": defaultRepoOwner,
	})
	tok := env.Mock.IssueToken(t, oidcmock.Claims{
		Subject:         defaultOIDCSubject,
		Audience:        "tsio",
		Repository:      defaultRepository,
		RepositoryOwner: defaultRepoOwner,
		Workflow:        "ci",
		Ref:             "refs/heads/main",
	})

	tests := []struct {
		name   string
		route  string
		parts  int
		size   int
		status int
	}{
		{"screenshots within limits", "screenshots", 4, 512 << 10, http.StatusOK},
		{"screenshots total over cap", "screenshots", 40, 512 << 10, http.StatusRequestEntityTooLarge},
		{"json parts over cap", "json", 1001, 1, http.StatusRequestEntityTooLarge},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reg := env.RegisterStatelessUpload(t, "Bearer "+tok, map[string]any{
				"repository": defaultRepository,
				"gh_job_id":  fmt.Sprintf("job-limits-%d", i),
				"json_files": []any{map[string]any{"path": "results.json", "size": 2}},
			})
			if reg.StatusCode != http.StatusOK {
				t.Fatalf("register status = %d (body=%s)", reg.StatusCode, reg.Body)
			}
			var ids struct {
				ReportID string `json:"report_id"`
				UploadID string `json:"upload_id"`
			}
			if err := json.Unmarshal(reg.Body, &ids); err != nil {
				t.Fatalf("unmarshal register: %v", err)
			}

			body := &bytes.Buffer{}
			mw := multipart.NewWriter(body)
			payload := bytes.Repeat([]byte("x"), tc.size)
			for n := 0; n < tc.parts; n++ {
				p, err := mw.CreateFormFile("files", fmt.Sprintf("f%d.png", n))
				if err != nil {
					t.Fatalf("create part: %v", err)
				}
				if _, err := p.Write(payload); err != nil {
					t.Fatalf("write part: %v", err)
				}
			}
			if err := mw.Close(); err != nil {
				t.Fatalf("close writer: %v", err)
			}

			url := fmt.Sprintf("%s/api/v1/reports/upload/%s/%s/%s", env.ServerURL, ids.ReportID, ids.UploadID, tc.route)
			req, err := http.NewRequest(http.MethodPost, url, body)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("do: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d (body=%s)", resp.StatusCode, tc.status, b)
			}
		})
	}
}
