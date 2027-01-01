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
