package kpi

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// ErrValidation indicates an invalid KPI query parameter.
var ErrValidation = errors.New("invalid KPI query parameter")

// ErrNotFound indicates a requested KPI resource (such as a signature ID) does not exist.
var ErrNotFound = errors.New("kpi resource not found")

// ErrOverloaded indicates the KPI read concurrency bulkhead rejected or timed out the request.
var ErrOverloaded = errors.New("kpi store overloaded")

const (
	maxAppLen      = 64
	maxRepoLen     = 256
	maxLaneLen     = 256
	maxPlatformLen = 64
)

func validatePaginationParams(f FilterParams) error {
	if f.Page < 1 || f.Limit < 1 || f.Page-1 > math.MaxInt/f.Limit {
		return fmt.Errorf("%w: invalid pagination page=%d limit=%d", ErrValidation, f.Page, f.Limit)
	}
	return nil
}

// WindowDays returns the number of UTC days in a window literal.
func WindowDays(w string) (int, bool) {
	switch w {
	case Window7d:
		return 7, true
	case Window14d:
		return 14, true
	case Window30d:
		return 30, true
	case Window90d:
		return 90, true
	case Window6m:
		return 180, true
	default:
		return 0, false
	}
}

// WindowBounds returns inclusive UTC date bounds (midnight UTC) for the
// current window of length days ending on today(now) and the immediately
// preceding non-overlapping window of equal length.
func WindowBounds(now time.Time, days int) (curFrom, curTo, priorFrom, priorTo time.Time) {
	u := now.UTC()
	today := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	curTo = today
	curFrom = today.AddDate(0, 0, -(days - 1))
	priorTo = curFrom.AddDate(0, 0, -1)
	priorFrom = curFrom.AddDate(0, 0, -days)
	return curFrom, curTo, priorFrom, priorTo
}

// HasASCIIControlChar reports whether s contains any ASCII control character (0x00-0x1f or 0x7f).
func HasASCIIControlChar(s string) bool {
	for _, r := range s {
		if r <= 0x1f || r == 0x7f {
			return true
		}
	}
	return false
}

// IsValidRepoSlug reports whether raw (after NormalizeRepository) is non-empty,
// valid UTF-8, free of ASCII control characters (0x00-0x1f, 0x7f), and <= maxRepoLen runes.
func IsValidRepoSlug(raw string) bool {
	norm := authapi.NormalizeRepository(raw)
	return norm != "" && utf8.ValidString(norm) && !HasASCIIControlChar(norm) && utf8.RuneCountInString(norm) <= maxRepoLen
}

func isValidStage(s string) bool {
	switch s {
	case "pr", "main", "release", "nightly", "manual", "other":
		return true
	default:
		return false
	}
}

// sqlFilterBuilder helps construct parameterized WHERE clauses cleanly.
type sqlFilterBuilder struct {
	args []any
}

func (b *sqlFilterBuilder) add(val any) string {
	b.args = append(b.args, val)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *sqlFilterBuilder) appendCommonFilters(alias string, f FilterParams, includeStage bool) string {
	var sb strings.Builder
	if f.App != "" {
		ph := b.add(f.App)
		fmt.Fprintf(&sb, " AND %s.app = %s", alias, ph)
	}
	if f.Repo != "" {
		ph := b.add(f.Repo)
		if strings.Contains(f.Repo, "/") {
			fmt.Fprintf(&sb, " AND %s.repository = %s", alias, ph)
		} else {
			fmt.Fprintf(&sb, " AND (%s.repository = %s OR split_part(%s.repository, '/', 2) = %s)", alias, ph, alias, ph)
		}
	}
	if includeStage && f.Stage != "" {
		ph := b.add(f.Stage)
		fmt.Fprintf(&sb, " AND %s.stage = %s", alias, ph)
	}
	if f.Lane != "" {
		ph := b.add(f.Lane)
		fmt.Fprintf(&sb, " AND %s.lane = %s", alias, ph)
	}
	return sb.String()
}

func (b *sqlFilterBuilder) appendSignatureExecFilters(alias string, f FilterParams) string {
	var sb strings.Builder
	sb.WriteString(b.appendCommonFilters(alias, f, true))
	if f.Platform != "" {
		ph := b.add(f.Platform)
		fmt.Fprintf(&sb, " AND %s.platform = %s", alias, ph)
	}
	return sb.String()
}

func appendCommitFilters(b *sqlFilterBuilder, alias string, f FilterParams) string {
	var sb strings.Builder
	sb.WriteString(b.appendCommonFilters(alias, f, true))
	if f.Platform != "" {
		ph := b.add(f.Platform)
		fmt.Fprintf(&sb, " AND %s.platform = %s", alias, ph)
	}
	return sb.String()
}
