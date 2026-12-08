package kpi

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	authapi "github.com/mattermost/mattermost-test-system-io/apps/server/internal/api/auth"
)

// DefaultAllowedPlatforms lists the canonical CI platforms accepted by KPI endpoints.
var DefaultAllowedPlatforms = []string{"web", "ios", "android", "linux", "macos", "windows", "arm64"}

const allAlias = "all"

// AllowlistOptions configures permissive allowlist query parsing for redesigned KPI endpoints.
type AllowlistOptions struct {
	DefaultWindow    string
	AllowedWindows   []string
	DefaultSort      string
	AllowedSorts     []string
	AllowedPlatforms []string
	AllowedStages    []string
	WithPagination   bool
}

// SanitizedQuery holds safe fallback FilterParams, optional opaque cursor, and user-facing
// fallback notices for invalid query parameters (zero HTTP 500s).
type SanitizedQuery struct {
	Filters FilterParams `json:"filters"`
	Cursor  string       `json:"cursor,omitempty"`
	Notices []string     `json:"notices"`
}

// ParseRawQueryPermissive parses rawQuery without failing on malformed percent-escapes,
// preserving valid pairs and emitting notices for dropped segments.
func ParseRawQueryPermissive(rawQuery string) (url.Values, []string) {
	if rawQuery == "" {
		return url.Values{}, nil
	}
	if q, err := url.ParseQuery(rawQuery); err == nil {
		return q, nil
	}
	out := url.Values{}
	var notices []string
	for part := range strings.SplitSeq(rawQuery, "&") {
		if part == "" {
			continue
		}
		parsed, err := url.ParseQuery(part)
		if err != nil {
			notices = append(notices, "ignored malformed query parameter")
			continue
		}
		for k, vals := range parsed {
			for _, v := range vals {
				out.Add(k, v)
			}
		}
	}
	return out, notices
}

// ParseKPIQuery validates query parameters against allowlists, falling back to safe defaults
// and appending human-readable notices instead of failing with HTTP 400/500.
func ParseKPIQuery(q url.Values, now time.Time, opts AllowlistOptions) SanitizedQuery {
	var notices []string
	if q == nil {
		q = url.Values{}
	}

	defaultWindow := opts.DefaultWindow
	if defaultWindow == "" {
		defaultWindow = Window30d
	}
	allowedWindows := opts.AllowedWindows
	if len(allowedWindows) == 0 {
		allowedWindows = []string{Window7d, Window14d, Window30d, Window90d, Window6m}
	}

	window := strings.TrimSpace(q.Get("window"))
	if window == "" {
		window = defaultWindow
	} else if !slices.Contains(allowedWindows, window) {
		notices = append(notices, fmt.Sprintf("invalid window %q; defaulted to %s", window, defaultWindow))
		window = defaultWindow
	}
	days, ok := WindowDays(window)
	if !ok {
		window = defaultWindow
		days, ok = WindowDays(window)
		if !ok {
			window = Window30d
			days = 30
		}
	}

	app := sanitizeTextFilter("app", q.Get("app"), maxAppLen, &notices)
	repo := sanitizeTextFilter("repo", authapi.NormalizeRepository(q.Get("repo")), maxRepoLen, &notices)
	if strings.EqualFold(repo, allAlias) {
		repo = ""
	}
	lane := sanitizeTextFilter("lane", q.Get("lane"), maxLaneLen, &notices)

	stage := strings.TrimSpace(q.Get("stage"))
	if stage != "" {
		validStage := isValidStage(stage)
		if len(opts.AllowedStages) > 0 {
			validStage = slices.Contains(opts.AllowedStages, stage)
		}
		if !validStage {
			notices = append(notices, fmt.Sprintf("invalid stage %q; cleared", stage))
			stage = ""
		}
	}

	platform := sanitizeTextFilter("platform", q.Get("platform"), maxPlatformLen, &notices)
	if strings.EqualFold(platform, allAlias) {
		platform = ""
	}
	// Preserve sanitized platform filters (including case) even outside DefaultAllowedPlatforms
	// so uploaded values like "Linux-ARM64" remain scoped instead of widening to all-platform aggregates.
	_ = opts.AllowedPlatforms

	sortBy := strings.TrimSpace(q.Get("sort"))
	switch {
	case sortBy == "":
		sortBy = opts.DefaultSort
	case len(opts.AllowedSorts) == 0:
		if opts.DefaultSort != "" {
			notices = append(notices, fmt.Sprintf("invalid sort %q; defaulted to %s", sortBy, opts.DefaultSort))
		} else {
			notices = append(notices, fmt.Sprintf("sort %q not supported; cleared", sortBy))
		}
		sortBy = opts.DefaultSort
	case !slices.Contains(opts.AllowedSorts, sortBy):
		if opts.DefaultSort != "" {
			notices = append(notices, fmt.Sprintf("invalid sort %q; defaulted to %s", sortBy, opts.DefaultSort))
		} else {
			notices = append(notices, fmt.Sprintf("invalid sort %q; cleared", sortBy))
		}
		sortBy = opts.DefaultSort
	}

	var limit int
	var cursor string
	if opts.WithPagination {
		limit = DefaultKeysetLimit
		if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
			n, err := strconv.Atoi(rawLimit)
			switch {
			case err != nil || n <= 0:
				notices = append(notices, fmt.Sprintf("invalid limit %q; defaulted to %d", rawLimit, DefaultKeysetLimit))
			case n > MaxKeysetLimit:
				notices = append(notices, fmt.Sprintf("limit %d exceeds max; clamped to %d", n, MaxKeysetLimit))
				limit = MaxKeysetLimit
			default:
				limit = n
			}
		}

		if rawCursor := strings.TrimSpace(q.Get("cursor")); rawCursor != "" {
			if isValidCursorSyntax(rawCursor) {
				cursor = rawCursor
			} else {
				notices = append(notices, "invalid cursor; reset to first page")
			}
		}
	}

	curFrom, curTo, priorFrom, priorTo := WindowBounds(now, days)
	if notices == nil {
		notices = []string{}
	}
	return SanitizedQuery{
		Filters: FilterParams{
			App:           app,
			Repo:          repo,
			Stage:         stage,
			Lane:          lane,
			Platform:      platform,
			Window:        window,
			Sort:          sortBy,
			Limit:         limit,
			WindowDays:    days,
			From:          curFrom,
			To:            now.UTC(),
			CurFromDate:   curFrom,
			CurToDate:     curTo,
			PriorFromDate: priorFrom,
			PriorToDate:   priorTo,
		},
		Cursor:  cursor,
		Notices: notices,
	}
}

func sanitizeTextFilter(name, raw string, maxLen int, notices *[]string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if !utf8.ValidString(val) || HasASCIIControlChar(val) {
		*notices = append(*notices, fmt.Sprintf("invalid %s parameter; cleared", name))
		return ""
	}
	if utf8.RuneCountInString(val) > maxLen {
		*notices = append(*notices, fmt.Sprintf("%s exceeds %d characters; cleared", name, maxLen))
		return ""
	}
	return val
}

func isValidCursorSyntax(raw string) bool {
	if len(raw) == 0 || len(raw) > maxCursorLen {
		return false
	}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil
}

// ParseKPIEndpointQuery combines permissive raw-query parsing and allowlist validation,
// returning both the SanitizedQuery (with non-nil Notices) and parsed url.Values for
// endpoint-specific parameter sanitization.
func ParseKPIEndpointQuery(rawQuery string, now time.Time, opts AllowlistOptions) (SanitizedQuery, url.Values) {
	q, rawNotices := ParseRawQueryPermissive(rawQuery)
	sq := ParseKPIQuery(q, now, opts)
	if len(rawNotices) > 0 {
		merged := make([]string, 0, len(rawNotices)+len(sq.Notices))
		for _, n := range rawNotices {
			AppendNoticeUnique(&merged, n)
		}
		for _, n := range sq.Notices {
			AppendNoticeUnique(&merged, n)
		}
		sq.Notices = merged
	}
	if sq.Notices == nil {
		sq.Notices = []string{}
	}
	return sq, q
}

// AppendNoticeUnique appends msg to notices if it is non-empty and not already present.
func AppendNoticeUnique(notices *[]string, msg string) {
	if notices == nil || msg == "" {
		return
	}
	if !slices.Contains(*notices, msg) {
		*notices = append(*notices, msg)
	}
}

// DecodeCursorPermissive decodes an opaque pagination cursor, appending a fallback notice
// and returning (zero, false) when the cursor is malformed or fails validate.
func DecodeCursorPermissive[T any](raw string, validate func(T) bool, notices *[]string) (T, bool) {
	var zero T
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return zero, false
	}
	cur, err := DecodeCursor[T](trimmed)
	if err != nil || (validate != nil && !validate(cur)) {
		AppendNoticeUnique(notices, "invalid cursor; reset to first page")
		return zero, false
	}
	return cur, true
}

// SanitizeEnumParam validates an enum query parameter against allowed values (with optional aliases),
// falling back to defaultVal and appending a notice on unrecognized input.
func SanitizeEnumParam(
	name, raw, defaultVal string,
	allowed []string,
	aliases map[string]string,
	notices *[]string,
) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return defaultVal
	}
	if !utf8.ValidString(val) || strings.ContainsRune(val, 0) {
		AppendNoticeUnique(notices, fmt.Sprintf("invalid %s parameter; defaulted to %s", name, defaultVal))
		return defaultVal
	}
	low := strings.ToLower(val)
	if mapped, ok := aliases[low]; ok {
		val = mapped
		low = strings.ToLower(mapped)
	}
	for _, cand := range allowed {
		if strings.EqualFold(cand, low) {
			return cand
		}
	}
	if defaultVal == "" {
		AppendNoticeUnique(notices, fmt.Sprintf("invalid %s %q; cleared", name, val))
	} else {
		AppendNoticeUnique(notices, fmt.Sprintf("invalid %s %q; defaulted to %s", name, val, defaultVal))
	}
	return defaultVal
}

// SanitizeSearchQuery trims and bounds a search query string (maxLen defaults to 128),
// stripping control characters and appending a notice when invalid or truncated.
func SanitizeSearchQuery(raw string, maxLen int, notices *[]string) string {
	if maxLen <= 0 {
		maxLen = 128
	}
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if !utf8.ValidString(val) || strings.ContainsRune(val, 0) {
		AppendNoticeUnique(notices, "invalid search query; cleared")
		return ""
	}
	removedCtrl := false
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			removedCtrl = true
			return -1
		}
		return r
	}, val)
	cleaned = strings.TrimSpace(cleaned)
	if removedCtrl {
		AppendNoticeUnique(notices, "removed control characters from search query")
	}
	if utf8.RuneCountInString(cleaned) > maxLen {
		runes := []rune(cleaned)
		cleaned = strings.TrimSpace(string(runes[:maxLen]))
		AppendNoticeUnique(notices, fmt.Sprintf("search query truncated to %d characters", maxLen))
	}
	return cleaned
}

// EscapeILIKE escapes SQL LIKE/ILIKE wildcard characters using backslash.
func EscapeILIKE(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
