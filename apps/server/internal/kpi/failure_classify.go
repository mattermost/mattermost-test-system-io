package kpi

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/verdicts"
)

// FailureCatTimeout and sibling FailureCat* constants match CSS/semantic category identifiers.
const (
	FailureCatTimeout   = "kpi-cat-timeout"
	FailureCatElement   = "kpi-cat-element"
	FailureCatAPI       = "kpi-cat-api"
	FailureCatInfra     = "kpi-cat-infra"
	FailureCatAssertion = "kpi-cat-assertion"
	FailureCatOther     = "kpi-cat-other"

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
	reLastLogLines    = regexp.MustCompile(`(?is)\s*(?:last\s+log\s+lines\s*:.*$)`)
	reDomainToken     = regexp.MustCompile(`(?:[#.][A-Za-z][A-Za-z0-9_-]{2,}|\b[A-Za-z][A-Za-z0-9_]*(?:[._][A-Za-z0-9_]+)+\b|\b(?:[a-z][A-Za-z0-9]*[A-Z]|[A-Z][A-Za-z0-9]*[a-z][A-Za-z0-9]*[A-Z])[A-Za-z0-9]*\b|\b[A-Z]{2,}[0-9_][A-Z0-9_]+\b)`)
)

var stopDomainTokens = map[string]struct{}{
	"timeouterror": {}, "assertionerror": {}, "elementnotfound": {}, "referenceerror": {},
	"typeerror": {}, "networkerror": {}, "error": {}, "failed": {}, "failure": {},
	"timeout": {}, "timed": {}, "waiting": {}, "expect": {}, "expected": {},
	"received": {}, "selector": {}, "locator": {}, "element": {}, "elements": {},
	"button": {}, "remained": {}, "disabled": {}, "enabled": {}, "visible": {},
	"after": {}, "before": {}, "within": {}, "exceeded": {}, "during": {},
	"spec": {}, "test": {}, "tests": {}, "channels": {}, "e2e": {},
	"http": {}, "https": {}, "status": {}, "code": {}, "message": {},
	"upstream": {}, "connect": {}, "connection": {}, "refused": {}, "reset": {},
	"target": {}, "page": {}, "context": {}, "browser": {}, "closed": {},
	"found": {}, "container": {}, "mount": {}, "did": {}, "not": {}, "for": {},
	"with": {}, "from": {}, "that": {}, "this": {}, "have": {}, "been": {},
	"slash": {}, "command": {}, "alias": {}, "legacy": {}, "pattern": {},
	"line": {}, "true": {}, "false": {}, "null": {}, "undefined": {},
	"matcher": {}, "expectation": {}, "properties": {}, "property": {},
	"assert": {}, "assertion": {}, "promise": {}, "object": {}, "string": {},
	"number": {}, "boolean": {}, "array": {}, "function": {}, "value": {},
	"values": {}, "result": {}, "results": {}, "should": {}, "could": {},
	"would": {}, "cannot": {}, "unable": {}, "already": {}, "still": {},
	"never": {}, "always": {}, "every": {}, "exists": {}, "exist": {},
	"missing": {}, "present": {}, "hidden": {}, "clicked": {}, "click": {},
	"press": {}, "typed": {}, "type": {}, "wait": {}, "waited": {},
	"render": {}, "rendered": {}, "mounted": {}, "opened": {}, "open": {},
	"loaded": {}, "load": {}, "server": {}, "client": {}, "retry": {},
	"retried": {}, "retries": {}, "attempt": {}, "attempts": {}, "count": {},
	"state": {}, "index": {}, "length": {}, "width": {}, "height": {},
	"class": {}, "style": {}, "label": {}, "title": {}, "screen": {},
	"helper": {}, "common": {}, "utils": {}, "component": {}, "components": {},
	"last_log_lines": {},
	// Generic API/HTTP/Mattermost AppError and test-framework boilerplate tokens
	"detailed_error": {}, "request_id": {}, "status_code": {}, "app_error": {},
	"is_oauth": {}, "error_id": {}, "error_code": {}, "error_message": {},
	"stack_trace": {}, "status_text": {}, "http_status": {}, "response_body": {},
	"request_body": {}, "content_type": {}, "user_agent": {}, "timeout_exceeded": {},
	"timed_out": {}, "no_elements": {}, "not_found": {}, "internal_server_error": {},
	"bad_request": {}, "unauthorized": {}, "forbidden": {}, "service_unavailable": {},
	"gateway_timeout": {}, "beforeall": {}, "afterall": {}, "beforeeach": {},
	"aftereach": {}, "toexist": {}, "tobevisible": {}, "tohavevalue": {},
	"tohavetext": {}, "tobechecked": {}, "tobeenabled": {}, "tobedisabled": {},
	"waitfor": {}, "test_failed": {}, "strict_mode": {}, "getbyrole": {},
	"getbytestid": {}, "getbytext": {}, "getbylabel": {},
	// Android/Espresso/Detox view matcher boilerplate
	"view.getglobalvisiblerect": {}, "view.gettag": {}, "view.gettext": {},
	"view.getvisibility": {}, "android.widget.textview": {}, "android.widget.edittext": {},
	"android.widget.button": {}, "android.view.view": {}, "android.widget": {},
	"getglobalvisiblerect": {}, "getvisibility": {}, "gettag": {}, "gettext": {},
	"textview": {}, "edittext": {},
	// Generic UI / selector suffix boilerplate (V3)
	"display_name": {}, "user_item": {}, "channel_item": {}, "channel_list": {},
	"integration_selector": {},
}

// ClassifyAndSummarizeFailure classifies an error signature into a canonical category,
// CSS/semantic class, and concise <=110-rune summary.
func ClassifyAndSummarizeFailure(errorClass *string, normalizedMsg string) (category, categoryClass, summary string) {
	raw := collapseSpaces(normalizedMsg)
	if raw == "" && errorClass != nil {
		raw = strings.TrimSpace(*errorClass)
	}
	if raw == "" {
		return "Failure", FailureCatOther, "Failure signature"
	}

	category, categoryClass = ClassifyFailure(errorClass, raw)
	// Signature text outlives report deletion; redact before truncation so no secret prefix survives.
	summary = verdicts.RedactString(SummarizeFailureMessage(raw))
	return category, categoryClass, truncateRunes(summary, maxFailureSummaryRunes)
}

// ClassifyFailure maps errorClass and normalized error text to a canonical category label and class.
func ClassifyFailure(errorClass *string, raw string) (string, string) {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "exceeded timeout of") && strings.Contains(low, "for a hook"):
		return "Hook Timeout", FailureCatTimeout
	case strings.Contains(low, "target page, context or browser has been closed"):
		return "Browser Closed", FailureCatInfra
	case containsAny(low, "upstream connect error", "connection refused", "econnrefused", "econnreset", "fetch failed", "server container exited", "docker inspect", "socket hang up", "etimedout"):
		return "Infra", FailureCatInfra
	case (strings.Contains(low, "toexist") && strings.Contains(low, "timeout")) ||
		containsAny(low, "timed out retrying", "timed out waiting for", "timeouterror", "not reachable within") ||
		(strings.Contains(low, "timeout ") && strings.Contains(low, " exceeded")) ||
		(errorClass != nil && strings.EqualFold(strings.TrimSpace(*errorClass), "TimeoutError")):
		return "UI Timeout", FailureCatTimeout
	case containsAny(low, "no elements found for", "failed expectation:", "expected to find element", "did not mount", "elementnotfound") ||
		(errorClass != nil && strings.EqualFold(strings.TrimSpace(*errorClass), "ElementNotFound")):
		return "Element Missing", FailureCatElement
	case containsAny(low, `"app_error"`, `"status_code"`, `"request_id"`, "api.context.", "app.", "api 500", "status 500") ||
		(strings.Contains(low, "api") && strings.Contains(raw, "{") && strings.Contains(low, `"message"`)):
		return "API Error", FailureCatAPI
	case (errorClass != nil && strings.EqualFold(strings.TrimSpace(*errorClass), "AssertionError")) ||
		strings.Contains(low, "assertionerror") || strings.Contains(low, "expect("):
		return "Assertion", FailureCatAssertion
	default:
		return "Failure", FailureCatOther
	}
}

// StripLastLogLines removes trailing "Last log lines: ..." variable log tails from failure text.
func StripLastLogLines(s string) string {
	cleaned := reLastLogLines.ReplaceAllString(s, "")
	cleaned = strings.TrimSpace(cleaned)
	cleaned = strings.TrimRight(cleaned, ".;:-")
	return strings.TrimSpace(cleaned)
}

// CoreSignatureKey returns a canonical grouping key with variable "Last log lines:" tails stripped.
func CoreSignatureKey(errorClass *string, raw string) string {
	core := strings.ToLower(collapseSpaces(StripLastLogLines(raw)))
	if core == "" && errorClass != nil {
		core = strings.ToLower(strings.TrimSpace(*errorClass))
	}
	return core
}

// SummarizeFailureMessage produces a concise human-readable failure message from a normalized message.
func SummarizeFailureMessage(raw string) string {
	raw = StripLastLogLines(raw)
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

// ShortFrameLocation extracts the filename from a stack frame string without line/col numbers.
func ShortFrameLocation(topFrame string) string {
	s := strings.TrimSpace(topFrame)
	s = strings.TrimSpace(strings.TrimPrefix(s, "at "))
	if s == "" {
		return ""
	}
	if start := strings.LastIndex(s, "("); start >= 0 {
		if end := strings.LastIndex(s, ")"); end > start {
			s = s[start+1 : end]
		}
	}
	s = strings.TrimRight(strings.TrimSpace(s), ")")
	s = reTrailingLineCol.ReplaceAllString(s, "")
	base := path.Base(strings.ReplaceAll(s, "\\", "/"))
	if base == "." || base == "/" {
		return ""
	}
	return strings.TrimRight(base, ")")
}

// ExtractDomainTokens extracts normalized identifier-like domain tokens (such as "interactive_dialog",
// "interactive_dialog.screen", "apiSetChannelAttributeField", ".react-select__option") from a failure
// signature's normalized message for root-cause grouping. Test filenames in topFrame are excluded so
// unrelated errors in the same spec file are not grouped as a shared root cause.
func ExtractDomainTokens(normalizedMsg string, _ *string) []string {
	seen := map[string]struct{}{}
	addSource := func(src string) {
		for _, tok := range reDomainToken.FindAllString(src, -1) {
			low := strings.ToLower(strings.Trim(tok, ".#"))
			if len(low) < 4 {
				continue
			}
			if _, stop := stopDomainTokens[low]; stop {
				continue
			}
			if strings.HasSuffix(low, ".e2e") || strings.HasSuffix(low, ".spec") || strings.HasSuffix(low, ".test") || strings.HasSuffix(low, ".cy") {
				continue
			}
			// Also skip dotted tokens where every segment is generic/too short (e.g. "expect.to")
			if strings.Contains(low, ".") {
				parts := strings.Split(low, ".")
				allGeneric := true
				for _, p := range parts {
					if len(p) >= 4 {
						if _, stop := stopDomainTokens[p]; !stop {
							allGeneric = false
							break
						}
					}
				}
				if allGeneric {
					continue
				}
			}
			seen[low] = struct{}{}
		}
	}
	addSource(StripLastLogLines(normalizedMsg))
	out := make([]string, 0, len(seen))
	for tok := range seen {
		out = append(out, tok)
	}
	sort.Slice(out, func(i, j int) bool {
		// Prefer underscore-separated domain tokens first, then longer tokens, then alpha.
		ui := strings.Contains(out[i], "_")
		uj := strings.Contains(out[j], "_")
		if ui != uj {
			return ui
		}
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func summarizeDetoxOrTestTool(raw, low string) string {
	if strings.Contains(low, "timed out while waiting for expectation") {
		if strings.Contains(low, "not toexist") || strings.Contains(low, "not tobevisible") {
			return "Timed out waiting for " + extractDetoxTarget(raw) + " to disappear"
		}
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
	if colon := strings.Index(p, ": "); colon > 0 {
		first := strings.TrimSpace(p[:colon])
		if first != "" && !strings.ContainsAny(first, " \t") {
			return first
		}
	}
	return p
}

func extractErrorPrefix(raw, marker string) string {
	idx := strings.Index(strings.ToLower(raw), marker)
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
