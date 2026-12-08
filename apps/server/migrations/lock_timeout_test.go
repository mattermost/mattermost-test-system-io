package migrations

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

var altersTestCases = regexp.MustCompile(`(?i)\bALTER\s+TABLE\s+(IF\s+EXISTS\s+)?(ONLY\s+)?test_cases\b`)

// Every migration that alters test_cases (hot table) must bound its lock wait
// so a long reader can't queue all ingest behind it at boot.
func TestTestCasesAlteringMigrationsBoundLockWait(t *testing.T) {
	names, err := fs.Glob(FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		b, err := FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !altersTestCases.Match(b) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			sql := strings.TrimSpace(string(b))
			if !strings.HasPrefix(sql, "SET lock_timeout = '5s';") {
				t.Errorf("%s must start with SET lock_timeout = '5s';", name)
			}
			if !strings.HasSuffix(sql, "RESET lock_timeout;") {
				t.Errorf("%s must end with RESET lock_timeout;", name)
			}
		})
	}
}
