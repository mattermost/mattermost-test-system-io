package reports

import (
	"fmt"
	"strings"
	"unicode/utf8"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const maxReportFilterLen = 256

func isValidFilterText(val string) bool {
	return val != "" && utf8.ValidString(val) && !kpi.HasASCIIControlChar(val) && utf8.RuneCountInString(val) <= maxReportFilterLen
}

// RepositoryOption is a home repo filter option.
type RepositoryOption struct {
	Repository     string `json:"repository"`
	RepositoryName string `json:"repository_name"`
}

// RepositoryFilter matches a full repo slug or trailing segment.
type RepositoryFilter string

// Active reports whether a filter is set and valid for SQL queries.
func (f RepositoryFilter) Active() bool {
	return isValidFilterText(authapi.NormalizeRepository(string(f)))
}

// Value returns the normalized filter value, or "" if empty or invalid.
func (f RepositoryFilter) Value() string {
	val := authapi.NormalizeRepository(string(f))
	if !isValidFilterText(val) {
		return ""
	}
	return val
}

// SanitizeRepositoryFilterWithNotice normalizes a repository query parameter and clears
// invalid UTF-8, ASCII control characters (including NUL), or >256-rune inputs with a notice.
func SanitizeRepositoryFilterWithNotice(raw string, notices *[]string) string {
	val := authapi.NormalizeRepository(raw)
	if val == "" {
		return ""
	}
	if !utf8.ValidString(val) || kpi.HasASCIIControlChar(val) {
		kpi.AppendNoticeUnique(notices, "invalid repository parameter; cleared")
		return ""
	}
	if utf8.RuneCountInString(val) > maxReportFilterLen {
		kpi.AppendNoticeUnique(notices, fmt.Sprintf("repository exceeds %d characters; cleared", maxReportFilterLen))
		return ""
	}
	return val
}

// SQL AND clause for repository filter.
func (f RepositoryFilter) appendSQL(b *strings.Builder, args *[]any, column string) {
	if !f.Active() {
		return
	}
	ph := fmt.Sprintf("$%d", len(*args)+1)
	b.WriteString(" AND (")
	b.WriteString(column)
	b.WriteString(" = ")
	b.WriteString(ph)
	b.WriteString(" OR split_part(")
	b.WriteString(column)
	b.WriteString(", '/', 2) = ")
	b.WriteString(ph)
	b.WriteString(")")
	*args = append(*args, f.Value())
}
