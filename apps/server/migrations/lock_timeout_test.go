package migrations

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Matches bare, quoted and schema-qualified names (public.test_cases, "public"."test_cases").
var altersTestCases = regexp.MustCompile(`(?i)\bALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?(?:(?:"\w+"|\w+)\.)?(?:"test_cases"|test_cases\b)`)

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
			hasLocal := strings.HasPrefix(sql, "SET LOCAL lock_timeout = '5s';")
			hasSession := strings.HasPrefix(sql, "SET lock_timeout = '5s';") && strings.HasSuffix(sql, "RESET lock_timeout;")
			if !hasLocal && !hasSession {
				t.Errorf("%s must either start with SET LOCAL lock_timeout = '5s'; or bracket statements with SET lock_timeout = '5s'; ... RESET lock_timeout;", name)
			}
		})
	}
}

func TestAltersTestCasesMatcher(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"ALTER TABLE test_cases ADD COLUMN x text;", true},
		{"alter table if exists only test_cases add column x text;", true},
		{"ALTER TABLE public.test_cases ADD COLUMN x text;", true},
		{`ALTER TABLE "test_cases" ADD COLUMN x text;`, true},
		{`ALTER TABLE public."test_cases" ADD COLUMN x text;`, true},
		{`ALTER TABLE ONLY "public"."test_cases" ADD COLUMN x text;`, true},
		{"ALTER TABLE test_cases_archive ADD COLUMN x text;", false},
		{"ALTER TABLE other_test_cases ADD COLUMN x text;", false},
		{"ALTER TABLE public.test_cases_archive ADD COLUMN x text;", false},
		{`ALTER TABLE "test_cases_archive" ADD COLUMN x text;`, false},
		{"ALTER TABLE tests ADD COLUMN x text;", false},
	}
	for _, tc := range cases {
		if got := altersTestCases.MatchString(tc.sql); got != tc.want {
			t.Errorf("altersTestCases.MatchString(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
}
