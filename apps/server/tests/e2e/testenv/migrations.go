package testenv

import (
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/migrations"
)

// MustExec runs sql (typically a migration read via ReadMigration), failing the test on error.
func (e *Env) MustExec(t *testing.T, sql string) {
	t.Helper()
	if _, err := e.Pool.Exec(t.Context(), sql); err != nil {
		t.Fatalf("exec sql: %v", err)
	}
}

// ReadMigration returns the embedded migration file's SQL, failing the test on error.
func ReadMigration(t *testing.T, name string) string {
	t.Helper()
	b, err := migrations.FS.ReadFile(name)
	if err != nil {
		t.Fatalf("read migration %s: %v", name, err)
	}
	return string(b)
}
