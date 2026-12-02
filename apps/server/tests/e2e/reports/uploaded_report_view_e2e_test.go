//go:build e2e
// +build e2e

package reportse2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/reports"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/auth/policy"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/htmlpage"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/orchestration"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/testutil/oidcmock"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

const reportViewMarker = "existing-report-view"

// An uploaded report with no dispatch record opens the existing report view, not an empty page.
func TestUploadedReportWithoutDispatchOpensReportView(t *testing.T) {
	s := registerShard(t)
	if code := s.post(t, "json", "results.json", minimalPlaywrightJSON); code != http.StatusOK {
		t.Fatalf("json upload status = %d, want 200", code)
	}
	s.waitComplete(t)

	// The home page row for this run carries its results and its link.
	var run reports.HomeStaticRun
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := reports.LoadHomePageData(context.Background(), s.env.Pool, 50, 0, defaultRepository, "")
		if err != nil {
			t.Fatalf("load home: %v", err)
		}
		if len(data.Static) == 1 && data.Static[0].Total > 0 {
			run = data.Static[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("home rows = %+v, want one run with results", data.Static)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if run.Passed != 1 || run.Total != 1 {
		t.Fatalf("run results = passed %d total %d, want 1/1", run.Passed, run.Total)
	}
	if run.Orch != nil {
		t.Fatalf("run has orchestration %+v, want none", run.Orch)
	}

	h := &htmlpage.Handler{
		Pool: s.env.Pool,
		Orch: &orchestration.Store{Pool: s.env.Pool},
		Fallback: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, reportViewMarker)
		}),
	}
	r := chi.NewRouter()
	r.Get("/reports/{repo}/{branch}/{sha}/{name}", h.ServeRun)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, run.Href, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", run.Href, rec.Code)
	}
	if body := rec.Body.String(); body != reportViewMarker {
		t.Fatalf("GET %s served %q, want the existing report view", run.Href, firstLine(body))
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func TestReportSearch_EscapesWildcards(t *testing.T) {
	const searchJSON = `{
  "suites": [
    {
      "title": "search.spec.ts",
      "file": "search.spec.ts",
      "specs": [
        {
          "title": "100% pass_rate",
          "tests": [
            {
              "projectName": "chrome",
              "status": "expected",
              "results": [{"status": "passed", "duration": 50, "retry": 0, "startTime": "2026-01-01T00:00:00.000Z"}]
            }
          ]
        },
        {
          "title": "1000 passXrate",
          "tests": [
            {
              "projectName": "chrome",
              "status": "expected",
              "results": [{"status": "passed", "duration": 50, "retry": 0, "startTime": "2026-01-01T00:00:00.000Z"}]
            }
          ]
        }
      ]
    }
  ]
}`
	env := testenv.Start(t, testenv.WithStore(testenv.NewFakeStore()), testenv.WithReaperDisabled())
	env.InsertPolicy(t, "allow-reports-search", 1, string(policy.RoleUploader), map[string]string{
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
	reg := env.RegisterStatelessUpload(t, "Bearer "+tok, map[string]any{
		"repository":  defaultRepository,
		"json_files":  []any{map[string]any{"path": "results.json", "size": len(searchJSON)}},
		"screenshots": []any{},
	})
	if reg.StatusCode != http.StatusOK {
		t.Fatalf("register status = %d, want 200 (body=%s)", reg.StatusCode, reg.Body)
	}
	var regResp struct {
		ReportID string `json:"report_id"`
		UploadID string `json:"upload_id"`
	}
	if err := json.Unmarshal(reg.Body, &regResp); err != nil {
		t.Fatalf("unmarshal register: %v", err)
	}
	s := shard{env: env, token: tok, groupID: regResp.ReportID, uploadID: regResp.UploadID}
	if code := s.post(t, "json", "results.json", searchJSON); code != http.StatusOK {
		t.Fatalf("json upload status = %d, want 200", code)
	}
	s.waitComplete(t)

	for _, tc := range []struct {
		query     string
		wantTitle string
	}{
		{"100%", "100% pass_rate"},
		{"pass_rate", "100% pass_rate"},
	} {
		resp, err := http.Get(env.ServerURL + "/api/v1/reports/" + regResp.ReportID + "/search?q=" + url.QueryEscape(tc.query))
		if err != nil {
			t.Fatalf("GET search %q: %v", tc.query, err)
		}
		var payload struct {
			TotalMatches int `json:"total_matches"`
			Results      []struct {
				Matches []struct {
					Title string `json:"title"`
				} `json:"matches"`
			} `json:"results"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			resp.Body.Close()
			t.Fatalf("decode search %q: %v", tc.query, err)
		}
		resp.Body.Close()
		if payload.TotalMatches != 1 || len(payload.Results) != 1 || len(payload.Results[0].Matches) != 1 ||
			payload.Results[0].Matches[0].Title != tc.wantTitle {
			t.Fatalf("search %q = %+v, want single match %q", tc.query, payload, tc.wantTitle)
		}
	}
}
