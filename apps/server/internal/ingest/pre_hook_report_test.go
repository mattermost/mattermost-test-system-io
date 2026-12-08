package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// testdata/pre_hook_failed holds, byte for byte, the reports dispatch-run's preHookFailedReport
// (.github/actions/test-system-io-dispatch-run/src/hooks.ts) writes for a unit whose pre-unit-command
// failed; its test checks them against the writer. Each spec of the unit is one failed case.
func TestPreHookFailedReports(t *testing.T) {
	const message = "pre-unit-command exited with code 3; the unit did not run"
	for _, tc := range []struct {
		framework, file string
		want            [][2]string // file path, full title
	}{
		{"maestro", "maestro.xml", [][2]string{
			{"flows/account/login.yml", "Test Suite > Login as admin"},
			{"flows/account/logout.yml", "Test Suite > logout"},
		}},
		{"playwright", "playwright.json", [][2]string{
			{"specs/a.spec.ts", "specs/a.spec.ts > pre-unit-command failed"},
			{"specs/b.spec.ts", "specs/b.spec.ts > pre-unit-command failed"},
		}},
		{"cypress", "cypress.json", [][2]string{
			{"e2e/a.cy.ts", "e2e/a.cy.ts > pre-unit-command failed"},
			{"e2e/b.cy.ts", "e2e/b.cy.ts > pre-unit-command failed"},
		}},
		{"detox", "detox.json", [][2]string{
			{"e2e/test/a.e2e.ts", "e2e/test/a.e2e.ts > pre-unit-command failed"},
			{"e2e/test/b.e2e.ts", "e2e/test/b.e2e.ts > pre-unit-command failed"},
		}},
	} {
		t.Run(tc.framework, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("testdata", "pre_hook_failed", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			seq := 0
			suites, _, _ := Extract(tc.framework, body, &seq, teststatus.RuleLegacy)
			var got [][2]string
			for _, s := range suites {
				for _, c := range s.Cases {
					if s.FilePath == nil {
						t.Fatalf("case %q has no file path", c.FullTitle)
					}
					if c.Status != StatusFailed {
						t.Errorf("case %q status = %s, want failed", c.FullTitle, c.Status)
					}
					if c.ErrorMessage == nil || !strings.HasPrefix(*c.ErrorMessage, message) ||
						!strings.Contains(*c.ErrorMessage, "config not writable") {
						t.Errorf("case %q error = %v, want the hook's reason and output", c.FullTitle, c.ErrorMessage)
					}
					got = append(got, [2]string{*s.FilePath, c.FullTitle})
				}
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d cases %v, want %v", len(got), got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("case %d = %v, want %v", i, got[i], tc.want[i])
				}
			}
		})
	}
}
