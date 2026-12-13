package testenv

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// GroupSeed is one report_groups row for InsertGroup.
type GroupSeed struct {
	Framework string
	Name      string
	Status    string
	Repo      string
	Branch    string
	Commit    string
	RunID     string
	Attempt   string
	PRNum     *int
	Stage     string
	CreatedAt time.Time
	DurMs     *int64
}

// InsertTest inserts a tests row and returns its id.
func InsertTest(t *testing.T, pool *pgxpool.Pool, repo, framework, testKey, fullTitle string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO tests (repository, framework, test_key, file, full_title)
		VALUES ($1, $2, $3, 'e2e/test.spec.ts', $4)
		RETURNING id
	`, repo, framework, testKey, fullTitle).Scan(&id); err != nil {
		t.Fatalf("insert test %s: %v", testKey, err)
	}
	return id
}

// InsertGroup inserts a report_groups row and returns its id.
func InsertGroup(t *testing.T, pool *pgxpool.Pool, s GroupSeed) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, total_duration_ms, created_at, updated_at, last_upload_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12, $12)
		RETURNING id
	`, s.Framework, s.Name, s.Status, s.Repo, s.Branch, s.Commit, s.RunID, s.Attempt,
		s.PRNum, s.Stage, s.DurMs, s.CreatedAt).Scan(&id); err != nil {
		t.Fatalf("insert report_group %s/%s: %v", s.Name, s.Commit, err)
	}
	return id
}

// InsertSignature inserts a failure_signatures row and returns its id.
func InsertSignature(t *testing.T, pool *pgxpool.Pool, fp string, algo int16, mergedInto *uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO failure_signatures (fingerprint, algo_version, normalized_message, first_seen_at, merged_into_id)
		VALUES ($1, $2, 'norm msg', now(), $3)
		RETURNING id
	`, fp, algo, mergedInto).Scan(&id); err != nil {
		t.Fatalf("insert signature: %v", err)
	}
	return id
}

// OrchSeed is one orchestration_runs row for InsertOrchRun.
type OrchSeed struct {
	Repo           string
	Commit         string
	RunID          string
	Name           string
	Attempt        string
	Status         string
	FailCount      int
	HasRetriedUnit bool
	StartedAt      time.Time
}

// InsertGroupRun inserts a report group and its matching orchestration run.
func InsertGroupRun(t *testing.T, pool *pgxpool.Pool, g GroupSeed, failCount int, hasRetriedUnit bool) uuid.UUID {
	t.Helper()
	id := InsertGroup(t, pool, g)
	InsertOrchRun(t, pool, OrchSeed{
		Repo: g.Repo, Commit: g.Commit, RunID: g.RunID, Name: g.Name, Attempt: g.Attempt,
		Status: g.Status, FailCount: failCount, HasRetriedUnit: hasRetriedUnit, StartedAt: g.CreatedAt,
	})
	return id
}

// InsertOrchRun inserts an orchestration_runs row and returns its id.
func InsertOrchRun(t *testing.T, pool *pgxpool.Pool, s OrchSeed) uuid.UUID {
	t.Helper()
	var runID uuid.UUID
	var terminalAt *time.Time
	if s.Status != "in_progress" {
		ts := s.StartedAt.Add(time.Minute)
		terminalAt = &ts
	}
	passCount := 1
	if s.FailCount > 0 {
		passCount = 0
	}
	totalUnits := passCount + s.FailCount
	pendingCount := 0
	if s.Status == "in_progress" {
		pendingCount = 1
		passCount = 0
		totalUnits = 1 + s.FailCount
	}
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO orchestration_runs (
			repository, commit_sha, gh_run_id, name, gh_run_attempt, framework,
			lease_timeout_ms, idle_timeout_ms, status,
			pending_count, completed_pass_count, completed_fail_count, total_units,
			dispatch_units_hash, started_at, last_activity_at, terminal_at, owner_oidc_subject
		) VALUES (
			$1, $2, $3, $4, $5, 'playwright',
			60000, 60000, $6,
			$7, $8, $9, $10,
			'\xdeadbeef'::bytea, $11, $11, $12, 'test-oidc'
		)
		RETURNING id
	`, s.Repo, s.Commit, s.RunID, s.Name, s.Attempt, s.Status,
		pendingCount, passCount, s.FailCount, totalUnits, s.StartedAt, terminalAt).Scan(&runID); err != nil {
		t.Fatalf("insert orchestration_run %s: %v", s.Name, err)
	}
	if s.HasRetriedUnit {
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO dispatch_units (run_id, dispatch_seq, spec_path, state, lease_count, fail_count, outcome_set_at)
			VALUES ($1, 0, 'e2e/retried.spec.ts', 'completed_pass', 2, 1, $2)
		`, runID, s.StartedAt.Add(time.Minute)); err != nil {
			t.Fatalf("insert retried dispatch_unit: %v", err)
		}
	}
	return runID
}

// InsertReport inserts a reports row and returns its id.
func InsertReport(t *testing.T, pool *pgxpool.Pool, groupID uuid.UUID, name, platform string) uuid.UUID {
	t.Helper()
	var plat *string
	if platform != "" {
		plat = &platform
	}
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO reports (report_group_id, name, status, platform)
		VALUES ($1, $2, 'complete', $3)
		RETURNING id
	`, groupID, name, plat).Scan(&id); err != nil {
		t.Fatalf("insert report: %v", err)
	}
	return id
}

// InsertSuite inserts a suites row and returns its id.
func InsertSuite(t *testing.T, pool *pgxpool.Pool, reportID uuid.UUID, title string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO suites (report_id, title, file, ordinal)
		VALUES ($1, $2, 'e2e/test.spec.ts', 0)
		RETURNING id
	`, reportID, title).Scan(&id); err != nil {
		t.Fatalf("insert suite: %v", err)
	}
	return id
}

// InsertReportSuite inserts a report and one suite under it and returns the suite id.
func InsertReportSuite(t *testing.T, pool *pgxpool.Pool, groupID uuid.UUID, name, platform, suiteTitle string) uuid.UUID {
	t.Helper()
	return InsertSuite(t, pool, InsertReport(t, pool, groupID, name, platform), suiteTitle)
}

// InsertCase inserts a test_cases row.
func InsertCase(t *testing.T, pool *pgxpool.Pool, suiteID, testID uuid.UUID, title, status string, retry int, project string, ordinal int) {
	t.Helper()
	var proj *string
	if project != "" {
		proj = &project
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, project, ordinal, test_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, suiteID, title, "Suite > "+title, status, retry, proj, ordinal, testID); err != nil {
		t.Fatalf("insert test_case %s: %v", title, err)
	}
}

// InsertCaseWithSig inserts a test_cases row linked to a failure signature.
func InsertCaseWithSig(t *testing.T, pool *pgxpool.Pool, suiteID, testID, sigID uuid.UUID, title, status string, retry, ordinal int) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, ordinal, test_id, signature_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, suiteID, title, "Suite > "+title, status, retry, ordinal, testID, sigID); err != nil {
		t.Fatalf("insert test_case with sig %s: %v", title, err)
	}
}
