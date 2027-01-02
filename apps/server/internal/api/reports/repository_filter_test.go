package reports

import (
	"strings"
	"testing"
)

const testMattermostRepo = "mattermost/mattermost"

func TestRepositoryFilterAppendSQL(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RepositoryFilter("").appendSQL(&b, &args, "repository")
	if b.Len() != 0 || len(args) != 0 {
		t.Fatal("inactive filter should not append SQL")
	}

	b.Reset()
	args = args[:0]
	RepositoryFilter("mattermost/mattermost.GIT").appendSQL(&b, &args, "repository")
	got := b.String()
	wantSQL := " AND (repository = $1 OR split_part(repository, '/', 2) = $1)"
	if got != wantSQL {
		t.Fatalf("sql = %q, want %q", got, wantSQL)
	}
	if len(args) != 1 || args[0] != testMattermostRepo {
		t.Fatalf("args = %v", args)
	}

	for _, bad := range []string{"bad\x00repo", "bad\xffrepo", "bad\x1frepo", "bad\x7frepo", strings.Repeat("a", maxReportFilterLen+1)} {
		b.Reset()
		args = args[:0]
		rf := RepositoryFilter(bad)
		if rf.Active() || rf.Value() != "" {
			t.Fatalf("RepositoryFilter(%q) should be inactive/empty, got active=%v val=%q", bad, rf.Active(), rf.Value())
		}
		rf.appendSQL(&b, &args, "repository")
		if b.Len() != 0 || len(args) != 0 {
			t.Fatalf("RepositoryFilter(%q).appendSQL wrote SQL=%q args=%v", bad, b.String(), args)
		}

		var notices []string
		if got := SanitizeRepositoryFilterWithNotice(bad, &notices); got != "" || len(notices) == 0 {
			t.Fatalf("SanitizeRepositoryFilterWithNotice(%q) = (%q, %v), want empty + notice", bad, got, notices)
		}
	}

	var okNotices []string
	if got := SanitizeRepositoryFilterWithNotice(" mattermost/mattermost.git ", &okNotices); got != testMattermostRepo || len(okNotices) != 0 {
		t.Fatalf("valid SanitizeRepositoryFilterWithNotice = (%q, %v)", got, okNotices)
	}
}
