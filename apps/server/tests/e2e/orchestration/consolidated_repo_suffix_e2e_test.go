//go:build e2e
// +build e2e

package orchestratione2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// TestConsolidatedMatchesByRepositorySuffix is a regression test for the
// repository-matching rewrite in aggregations.go: /reports/consolidated
// replaced a leading-wildcard `repository LIKE '%/' || $1` with
// `split_part(repository, '/', 2) = $1`, backed by a new functional index.
// This proves the trailing-segment match still works — a caller passing
// just "orch-e2e" must still find a report_group stored as the full
// "mattermost/orch-e2e" slug.
func TestConsolidatedMatchesByRepositorySuffix(t *testing.T) {
	env, tok := startEnv(t)

	shortRepo, ok := strings.CutPrefix(defaultRepository, "mattermost/")
	if !ok {
		t.Fatalf("defaultRepository = %q, want a mattermost/... prefix for this test", defaultRepository)
	}

	specPath := "tests/suffix_match.spec.ts"
	ctx := context.Background()

	var groupID string
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO report_groups (framework, name, repository, branch, commit_sha,
		                           gh_run_id, gh_run_attempt)
		VALUES ('playwright', $1, $2, $3, $4, $5, $6)
		ON CONFLICT (repository, commit_sha, gh_run_id, name, gh_run_attempt)
			DO UPDATE SET branch = EXCLUDED.branch, updated_at = now()
		RETURNING id
	`, defaultName, defaultRepository, defaultBranch, defaultCommit,
		defaultGHRunID, defaultRunAttempt).Scan(&groupID); err != nil {
		t.Fatalf("upsert report_group: %v", err)
	}

	var reportID string
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO reports (report_group_id, name, status,
		                     gh_job_id, gh_job_name,
		                     total_suites, total_cases,
		                     passed_cases, failed_cases, skipped_cases, flaky_cases)
		VALUES ($1, $2, 'complete', 'suffix-job-A', 'suffix-shard-A',
		        1, 1, 1, 0, 0, 0)
		RETURNING id
	`, groupID, defaultName).Scan(&reportID); err != nil {
		t.Fatalf("insert reports: %v", err)
	}

	var suiteID string
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO suites (report_id, title, file, ordinal,
		                    total_count, passed_count, failed_count, skipped_count, flaky_count)
		VALUES ($1, $2, $3, 0, 1, 1, 0, 0, 0)
		RETURNING id
	`, reportID, "Suffix Match Suite", specPath).Scan(&suiteID); err != nil {
		t.Fatalf("insert suite: %v", err)
	}

	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO test_cases (suite_id, title, full_title, status, ordinal)
		VALUES ($1, $2, $3, 'passed', 0)
	`, suiteID, "passes", "Suffix Match Suite › passes"); err != nil {
		t.Fatalf("insert test_case: %v", err)
	}

	// Query with the SHORT repo name, not the full "owner/repo" slug stored
	// on the row — this is the branch that used to rely on the leading-
	// wildcard LIKE and now relies on split_part + the new functional index.
	q := url.Values{}
	q.Set("repository", shortRepo)
	q.Set("branch", defaultBranch)
	q.Set("commit", defaultCommit)
	q.Set("name", defaultName)
	resp := getJSON(t, env, tok, "/api/v1/reports/consolidated?"+q.Encode())
	body := expectStatus(t, resp, http.StatusOK)

	specs, ok := body["specs"].([]any)
	if !ok || len(specs) == 0 {
		t.Fatalf("consolidated by short repo %q: specs missing or empty: %v", shortRepo, body)
	}
	var found bool
	for _, sp := range specs {
		m, ok := sp.(map[string]any)
		if !ok {
			continue
		}
		if m["full_title"] == "Suffix Match Suite › passes" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("consolidated by short repo %q did not find the spec; got %v", shortRepo, specs)
	}

	// Adding a second run attempt and filtering by run_attempt=2 must still
	// return available_run_attempts: [1, 2] so the UI attempt selector stays visible.
	var group2ID string
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO report_groups (framework, name, repository, branch, commit_sha,
		                           gh_run_id, gh_run_attempt)
		VALUES ('playwright', $1, $2, $3, $4, $5, '2')
		RETURNING id
	`, defaultName, defaultRepository, defaultBranch, defaultCommit, defaultGHRunID).Scan(&group2ID); err != nil {
		t.Fatalf("insert attempt 2 report_group: %v", err)
	}
	var report2ID string
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO reports (report_group_id, name, status,
		                     gh_job_id, gh_job_name,
		                     total_suites, total_cases,
		                     passed_cases, failed_cases, skipped_cases, flaky_cases)
		VALUES ($1, $2, 'complete', 'suffix-job-B', 'suffix-shard-B',
		        1, 1, 1, 0, 0, 0)
		RETURNING id
	`, group2ID, defaultName).Scan(&report2ID); err != nil {
		t.Fatalf("insert attempt 2 report: %v", err)
	}
	var suite2ID string
	if err := env.Pool.QueryRow(ctx, `
		INSERT INTO suites (report_id, title, file, ordinal,
		                    total_count, passed_count, failed_count, skipped_count, flaky_count)
		VALUES ($1, $2, $3, 0, 1, 1, 0, 0, 0)
		RETURNING id
	`, report2ID, "Suffix Match Suite", specPath).Scan(&suite2ID); err != nil {
		t.Fatalf("insert attempt 2 suite: %v", err)
	}
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO test_cases (suite_id, title, full_title, status, ordinal)
		VALUES ($1, $2, $3, 'passed', 0)
	`, suite2ID, "passes", "Suffix Match Suite › passes"); err != nil {
		t.Fatalf("insert attempt 2 test_case: %v", err)
	}

	q.Set("gh_run_id", defaultGHRunID)
	q.Set("run_attempt", "2")
	resp2 := getJSON(t, env, tok, "/api/v1/reports/consolidated?"+q.Encode())
	body2 := expectStatus(t, resp2, http.StatusOK)
	avail, _ := body2["available_run_attempts"].([]any)
	if len(avail) != 2 || avail[0] != json.Number("1") || avail[1] != json.Number("2") {
		t.Fatalf("available_run_attempts with run_attempt=2 = %v, want [1 2]", body2["available_run_attempts"])
	}
}

func TestConsolidatedAttemptDiscoveryScopedToSelectedRun(t *testing.T) {
	env, tok := startEnv(t)
	ctx := context.Background()
	const scopedName = "attempt-scope-name"
	const scopedCommit = "attemptscope0001"

	seedCommit := scopedCommit
	seed := func(ghRunID, attempt string) {
		t.Helper()
		var groupID, reportID, suiteID string
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO report_groups (framework, name, repository, branch, commit_sha,
			                           gh_run_id, gh_run_attempt)
			VALUES ('playwright', $1, $2, $3, $4, $5, $6)
			RETURNING id
		`, scopedName, defaultRepository, defaultBranch, seedCommit, ghRunID, attempt).Scan(&groupID); err != nil {
			t.Fatalf("insert report_group run=%s attempt=%s: %v", ghRunID, attempt, err)
		}
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO reports (report_group_id, name, status, gh_job_id, gh_job_name,
			                     total_suites, total_cases, passed_cases, failed_cases, skipped_cases, flaky_cases)
			VALUES ($1, $2, 'complete', $3, $3, 1, 1, 1, 0, 0, 0)
			RETURNING id
		`, groupID, scopedName, "job-"+ghRunID+"-"+attempt).Scan(&reportID); err != nil {
			t.Fatalf("insert report: %v", err)
		}
		if err := env.Pool.QueryRow(ctx, `
			INSERT INTO suites (report_id, title, file, ordinal,
			                    total_count, passed_count, failed_count, skipped_count, flaky_count)
			VALUES ($1, 'Scoped Suite', 'tests/scoped.spec.ts', 0, 1, 1, 0, 0, 0)
			RETURNING id
		`, reportID).Scan(&suiteID); err != nil {
			t.Fatalf("insert suite: %v", err)
		}
		if _, err := env.Pool.Exec(ctx, `
			INSERT INTO test_cases (suite_id, title, full_title, status, ordinal)
			VALUES ($1, 'passes', 'Scoped Suite › passes', 'passed', 0)
		`, suiteID); err != nil {
			t.Fatalf("insert test_case: %v", err)
		}
	}
	seed("900100", "3")
	seed("900200", "2")
	seed("900200", "1")

	q := url.Values{}
	q.Set("repository", defaultRepository)
	q.Set("branch", defaultBranch)
	q.Set("commit", scopedCommit)
	q.Set("name", scopedName)
	q.Set("run_attempt", "1")
	body := expectStatus(t, getJSON(t, env, tok, "/api/v1/reports/consolidated?"+q.Encode()), http.StatusOK)
	avail, _ := body["available_run_attempts"].([]any)
	if len(avail) != 2 || avail[0] != json.Number("1") || avail[1] != json.Number("2") {
		t.Fatalf("available_run_attempts = %v, want [1 2] scoped to the selected run", body["available_run_attempts"])
	}
	if body["latest_run_attempt"] != json.Number("2") {
		t.Fatalf("latest_run_attempt = %v, want 2", body["latest_run_attempt"])
	}

	const blankCommit = "attemptscope0002"
	seedCommit = blankCommit
	seed("900300", "2")
	seed("900300", "")

	const mixedCommit = "attemptscope0003"
	seedCommit = mixedCommit
	seed("900400", "1")
	seed("900400", "")

	const begunCommit = "attemptscope0004"
	seedCommit = begunCommit
	seed("900500", "1")
	if _, err := env.Pool.Exec(ctx, `
		INSERT INTO report_groups (framework, name, repository, branch, commit_sha, gh_run_id, gh_run_attempt)
		VALUES ('playwright', $1, $2, $3, $4, '900500', '2')
	`, scopedName, defaultRepository, defaultBranch, begunCommit); err != nil {
		t.Fatalf("insert report_group without results: %v", err)
	}
	q.Set("commit", begunCommit)
	body = expectStatus(t, getJSON(t, env, tok, "/api/v1/reports/consolidated?"+q.Encode()), http.StatusOK)
	avail, _ = body["available_run_attempts"].([]any)
	if len(avail) != 1 || avail[0] != json.Number("1") || body["latest_run_attempt"] != json.Number("1") {
		t.Fatalf("attempts with a rerun that has no results = %v latest %v, want [1] latest 1", avail, body["latest_run_attempt"])
	}

	cases := []struct {
		name, commit, ghRunID, attempt string
		want                           []string
	}{
		{"advertised non-latest attempt", scopedCommit, "", "2", []string{"2"}},
		{"latest attempt", scopedCommit, "", "1", []string{"1"}},
		{"no attempt keeps the latest upload only", scopedCommit, "", "", []string{"1"}},
		{"attempt only in an older run is empty", scopedCommit, "", "3", nil},
		{"explicit older run", scopedCommit, "900100", "3", []string{"3"}},
		{"blank attempt is followed as 1", blankCommit, "", "1", []string{"1"}},
		{"sibling of a blank attempt", blankCommit, "", "2", []string{"2"}},
		{"blank attempt is followed as 1 in a pinned run", blankCommit, "900300", "1", []string{"1"}},
		{"no attempt with a blank latest", blankCommit, "", "", []string{"1"}},
		{"blank and 1 are the same attempt", mixedCommit, "", "", []string{"1", "1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{}
			q.Set("repository", defaultRepository)
			q.Set("branch", defaultBranch)
			q.Set("commit", tc.commit)
			q.Set("name", scopedName)
			if tc.ghRunID != "" {
				q.Set("gh_run_id", tc.ghRunID)
			}
			if tc.attempt != "" {
				q.Set("run_attempt", tc.attempt)
			}
			body := expectStatus(t, getJSON(t, env, tok, "/api/v1/reports/consolidated?"+q.Encode()), http.StatusOK)
			var got []string
			specs, _ := body["specs"].([]any)
			for _, sp := range specs {
				spec, _ := sp.(map[string]any)
				history, _ := spec["history"].([]any)
				for _, h := range history {
					entry, _ := h.(map[string]any)
					got = append(got, fmt.Sprint(entry["run_attempt"]))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("spec run attempts = %v, want %v", got, tc.want)
			}
		})
	}
}
