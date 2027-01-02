package htmlpage

import (
	"path"
	"regexp"
	"strings"
)

var reTrailingLineCol = regexp.MustCompile(`:\d+(?::\d+)?$`)

func shortFrameLocation(topFrame string) string {
	s := strings.TrimSpace(topFrame)
	if s == "" {
		return ""
	}
	if start := strings.LastIndex(s, "("); start >= 0 {
		if end := strings.LastIndex(s, ")"); end > start {
			s = s[start+1 : end]
		}
	}
	s = reTrailingLineCol.ReplaceAllString(strings.TrimSpace(s), "")
	base := path.Base(strings.ReplaceAll(s, "\\", "/"))
	if base == "." || base == "/" {
		return ""
	}
	return base
}
