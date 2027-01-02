package htmlpage

import (
	"regexp"
	"unicode/utf8"
)

var commitSHAParamRE = regexp.MustCompile(`(?i)^[0-9a-f]{7,40}$`)

const maxRepoSegmentLen = 256

func isSafePathOrQueryText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r <= 0x1f || r == 0x7f {
			return false
		}
	}
	return true
}

// IsSafeRepoSegment reports whether segment is non-empty, valid UTF-8, free of ASCII
// control characters (including NUL), and within maxRepoSegmentLen runes.
func IsSafeRepoSegment(segment string) bool {
	return segment != "" && isSafePathOrQueryText(segment) && utf8.RuneCountInString(segment) <= maxRepoSegmentLen
}

// IsRepoPageSegment reports whether segment is a repo slug (not a commit SHA or reserved path).
func IsRepoPageSegment(segment string) bool {
	if !IsSafeRepoSegment(segment) {
		return false
	}
	switch segment {
	case "r", "g", "c", "fragment":
		return false
	}
	return !commitSHAParamRE.MatchString(segment)
}
