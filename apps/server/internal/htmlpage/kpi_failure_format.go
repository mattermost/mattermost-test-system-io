package htmlpage

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

const (
	kpiCatTimeout   = "kpi-cat-timeout"
	kpiCatElement   = "kpi-cat-element"
	kpiCatAPI       = "kpi-cat-api"
	kpiCatInfra     = "kpi-cat-infra"
	kpiCatAssertion = "kpi-cat-assertion"
	kpiCatOther     = "kpi-cat-other"

	maxFailureSummaryRunes = 110
)

var (
	reDetoxMatcherID  = regexp.MustCompile(`MATCHER\(\s*id\s*==\s*[“"']([^”"']+)[”"']\s*\)`)
	reDetoxMatcherRaw = regexp.MustCompile(`MATCHER\((.+)\)`)
	reCypressElem     = regexp.MustCompile("Expected to find element:\\s*`([^`]+)`")
	rePWSelector      = regexp.MustCompile(`Timed out waiting for selector\s+[“"']([^”"']+)[”"']`)
	rePWLocator       = regexp.MustCompile(`(?i)(?:TimeoutError:\s*)?([A-Za-z0-9_.]+):\s*Timeout\s+(?:<dur>|\d+(?:\.\d+)?m?s)\s+exceeded\.?`)
	rePWClosed        = regexp.MustCompile(`([A-Za-z0-9_.]+):\s*Target page, context or browser has been closed`)
	reTrailingLineCol = regexp.MustCompile(`:\d+(?::\d+)?$`)
)

func classifyAndSummarizeFailure(errorClass *string, normalizedMsg string) (category, categoryClass, summary string) {
	raw := collapseSpaces(normalizedMsg)
	if raw == "" && errorClass != nil {
		raw = strings.TrimSpace(*errorClass)
	}
	if raw == "" {
		return "Failure", kpiCatOther, "Failure signature"
	}

	category, categoryClass = classifyFailure(errorClass, raw)
	summary = summarizeFailureMessage(raw)
	return category, categoryClass, truncateRunes(summary, maxFailureSummaryRunes)
}

func classifyFailure(errorClass *string, raw string) (string, string) {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "exceeded timeout of") && strings.Contains(low, "for a hook"):
		return "Hook Timeout", kpiCatTimeout
	case strings.Contains(low, "target page, context or browser has been closed"):
		return "Browser Closed", kpiCatInfra
	case containsAny(low, "upstream connect error", "connection refused", "econnrefused", "econnreset", "fetch failed", "server container exited", "docker inspect", "socket hang up", "etimedout"):
		return "Infra", kpiCatInfra
	case (strings.Contains(low, "toexist") && strings.Contains(low, "timeout")) ||
		containsAny(low, "timed out retrying", "timed out waiting for", "timeouterror", "not reachable within") ||
		(strings.Contains(low, "timeout ") && strings.Contains(low, " exceeded")):
		return "UI Timeout", kpiCatTimeout
	case containsAny(low, "no elements found for", "failed expectation:", "expected to find element"):
		return "Element Missing", kpiCatElement
	case containsAny(low, `"app_error"`, `"status_code"`, `"request_id"`, "api.context.", "app.") ||
		(strings.Contains(low, "api") && strings.Contains(raw, "{") && strings.Contains(low, `"message"`)):
		return "API Error", kpiCatAPI
	case (errorClass != nil && strings.EqualFold(strings.TrimSpace(*errorClass), "AssertionError")) ||
		strings.Contains(low, "assertionerror") || strings.Contains(low, "expect("):
		return "Assertion", kpiCatAssertion
	default:
		return "Failure", kpiCatOther
	}
}

func summarizeFailureMessage(raw string) string {
	low := strings.ToLower(raw)
	if strings.Contains(low, "upstream connect error") && strings.Contains(low, "connection refused") {
		return formatPrefix(extractErrorPrefix(raw, "upstream connect error"), "upstream connection refused")
	}
	if strings.Contains(low, "exceeded timeout of") && strings.Contains(low, "for a hook") {
		return "Test hook exceeded timeout"
	}
	if m := rePWClosed.FindStringSubmatch(raw); len(m) == 2 {
		return "Browser or page closed during " + m[1]
	}
	if strings.Contains(low, "target page, context or browser has been closed") {
		return "Browser or page closed"
	}
	if s := summarizeDetoxOrTestTool(raw, low); s != "" {
		return s
	}
	if s := extractJSONErrorMessage(raw); s != "" {
		return s
	}
	s := stripErrorPrefixes(raw)
	s = strings.ReplaceAll(s, " not reachable within <dur>", " not reachable (timed out)")
	s = strings.ReplaceAll(s, " within <dur>", "")
	return s
}

func summarizeDetoxOrTestTool(raw, low string) string {
	if strings.Contains(low, "timed out while waiting for expectation") {
		return "Timed out waiting for " + extractDetoxTarget(raw)
	}
	if strings.Contains(low, "no elements found for") {
		return "Element not found: " + extractDetoxTarget(raw)
	}
	if strings.Contains(low, "failed expectation:") {
		return "Expectation failed: " + extractDetoxTarget(raw)
	}
	if m := reCypressElem.FindStringSubmatch(raw); len(m) == 2 {
		return "Element " + m[1] + " not found"
	}
	if m := rePWSelector.FindStringSubmatch(raw); len(m) == 2 {
		return "Timed out waiting for " + m[1]
	}
	if m := rePWLocator.FindStringSubmatch(raw); len(m) == 2 {
		return m[1] + " timed out"
	}
	return ""
}

func extractDetoxTarget(raw string) string {
	if m := reDetoxMatcherID.FindStringSubmatch(raw); len(m) == 2 {
		return m[1]
	}
	if m := reDetoxMatcherRaw.FindStringSubmatch(raw); len(m) == 2 {
		s := strings.TrimSpace(m[1])
		s = strings.TrimSuffix(s, "”")
		s = strings.TrimSuffix(s, `"`)
		if idx := strings.Index(s, ") TIMEOUT("); idx >= 0 {
			s = s[:idx]
		}
		return strings.TrimSpace(s)
	}
	return stripErrorPrefixes(raw)
}

func extractJSONErrorMessage(raw string) string {
	idx := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if idx < 0 || end <= idx {
		return ""
	}
	jsonPart := strings.NewReplacer(":<num>", ":0", ": <num>", ":0", ":<dur>", ":0", ": <dur>", ":0").Replace(raw[idx : end+1])
	var payload map[string]any
	if err := json.Unmarshal([]byte(jsonPart), &payload); err != nil {
		return ""
	}
	msg, _ := payload["message"].(string)
	msg = collapseSpaces(msg)
	if msg == "" {
		return ""
	}
	prefix := cleanPrefixBeforeJSON(raw[:idx])
	return formatPrefix(prefix, msg)
}

func cleanPrefixBeforeJSON(before string) string {
	p := stripErrorPrefixes(strings.TrimSpace(before))
	p = strings.TrimRight(p, ": ")
	// Drop noisy middle phrases like "fnName: failed to create channel field" -> keep fnName.
	if colon := strings.Index(p, ": "); colon > 0 {
		first := strings.TrimSpace(p[:colon])
		if first != "" && !strings.ContainsAny(first, " \t") {
			return first
		}
	}
	return p
}

func extractErrorPrefix(raw, marker string) string {
	idx := indexFoldASCII(raw, marker)
	if idx <= 0 {
		return ""
	}
	p := stripErrorPrefixes(strings.TrimSpace(raw[:idx]))
	p = strings.TrimRight(p, `:" `)
	if colon := strings.Index(p, ": "); colon > 0 {
		first := strings.TrimSpace(p[:colon])
		if first != "" && !strings.ContainsAny(first, " \t") {
			return first
		}
	}
	return p
}

func formatPrefix(prefix, msg string) string {
	if prefix == "" {
		return msg
	}
	return prefix + ": " + msg
}

func stripErrorPrefixes(s string) string {
	out := strings.TrimSpace(s)
	for {
		trimmed := out
		for _, pfx := range []string{"AssertionError:", "TimeoutError:", "Test Failed:", "Error:"} {
			if len(trimmed) >= len(pfx) && strings.EqualFold(trimmed[:len(pfx)], pfx) {
				trimmed = strings.TrimSpace(trimmed[len(pfx):])
			}
		}
		if trimmed == out {
			break
		}
		out = trimmed
	}
	return out
}

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func hasPrefixFoldASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		if asciiLower(s[i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func indexFoldASCII(s, lowerNeedle string) int {
	if lowerNeedle == "" {
		return 0
	}
	n := len(lowerNeedle)
	if len(s) < n {
		return -1
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if hasPrefixFoldASCII(s[i:], lowerNeedle) {
			return i
		}
	}
	return -1
}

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

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
