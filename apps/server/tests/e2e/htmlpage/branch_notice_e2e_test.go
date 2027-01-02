//go:build e2e
// +build e2e

package htmlpagee2e

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

// A repository with only one branch option resolves an invalid branch_filter to that default.
// The request must render the notice itself; a redirect would drop it.
func TestHomeKeepsBranchNoticeWhenResolvingSingleOptionDefault(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())
	if _, err := env.Pool.Exec(t.Context(), `
		INSERT INTO report_groups (framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt, stage)
		VALUES ('playwright', 'e2e', 'completed', 'mattermost/mattermost', 'main', 'sha1', 'run-1', '1', 'main')
	`); err != nil {
		t.Fatalf("seed report group: %v", err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	get := func(query string) (int, string) {
		t.Helper()
		resp, err := client.Get(env.ServerURL + "/?" + query)
		if err != nil {
			t.Fatalf("GET /?%s: %v", query, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read /?%s: %v", query, err)
		}
		return resp.StatusCode, string(body)
	}

	code, body := get("repository=mattermost/mattermost&branch_filter=branch:bad%00branch")
	if code != http.StatusOK || !strings.Contains(body, `class="home-notices"`) {
		t.Fatalf("invalid branch_filter: status=%d, want 200 with home-notices", code)
	}
	if !strings.Contains(body, "invalid branch_filter parameter; cleared") {
		t.Fatalf("invalid branch_filter: body missing cleared notice")
	}
	if !strings.Contains(body, `<option value="branch:main-master" selected>`) {
		t.Fatalf("invalid branch_filter: branch:main-master not the selected option")
	}
	if code, _ := get("repository=mattermost/mattermost&status=bogus"); code != http.StatusSeeOther {
		t.Fatalf("bad status without branch_filter: status=%d, want 303 redirect to the default", code)
	}
	if code, _ := get("repository=mattermost/mattermost"); code != http.StatusSeeOther {
		t.Fatalf("omitted branch_filter: status=%d, want 303 redirect to the default", code)
	}
}
