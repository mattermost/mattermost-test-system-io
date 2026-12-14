// Package errorsig implements versioned error message normalization,
// error class and top stack frame extraction, fallback signatures, and
// deterministic SHA-256 failure fingerprinting for TSIO KPI tracking.
//
// It depends only on the Go standard library and internal/teststatus.
package errorsig

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// AlgoVersion is the frozen error signature algorithm version for SEC-11524 / SEC-11519.
const AlgoVersion int16 = 2

const (
	maxNormalizedRunes = 500
	maxSampleRunes     = 1000

	// Raw input is capped at 64 KiB and first line at 16 KiB before regex passes; tokens, the top frame and the first meaningful line past the cap are dropped (e.g. a stack after a huge Received: value).
	maxRawBytes  = 64 << 10
	maxLineBytes = 16 << 10

	phUUID = "<uuid>"
	phHex  = "<hex>"
	phNum  = "<num>"
	phTS   = "<ts>"
	phURL  = "<url>"
	phTmp  = "<tmp>"
	phDur  = "<dur>"
	phRepo = "<repo>/"

	fallbackSpecDidNotRun = "spec-did-not-run"
	fallbackInterrupted   = "interrupted"
	fallbackTimeout       = "timeout"
	unknownToken          = "unknown"
)

// Input holds the raw failure fields extracted from a test case.
type Input struct {
	Framework    string
	Status       string
	ErrorMessage string
	ErrorStack   string
}

// Signature is the deterministic normalized signature for a test failure.
type Signature struct {
	AlgoVersion       int16
	ErrorClass        string
	NormalizedMessage string
	TopFrame          string
	SampleMessage     string
	Fallback          string
	Fingerprint       string
}

var (
	ansiCSIRE = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	ansiOSCRE = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiESCRE = regexp.MustCompile(`\x1b[@-Z\\-_]`)

	decorLineRE = regexp.MustCompile(`^[\s─\-=*~│+^_]+$`)

	errClassRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_.]*):(?:\s|$)`)

	uuidRE         = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	isoTSRE        = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	urlRE          = regexp.MustCompile(`(?:https?|wss?)://(?:\[[0-9a-fA-F:]+\]` + urlPathChar + `*|` + urlPathChar + `+)`)
	winTmpRE       = regexp.MustCompile(`[A-Za-z]:\\Users\\[^\\\r\n]+\\AppData\\Local\\Temp\\[^\s"')]+`)
	unixTmpRE      = regexp.MustCompile(`(?:/private)?/tmp/[^\s"')]+|/var/folders/[^\s"')]+`)
	ghWorkRE       = regexp.MustCompile(`(?:/home/runner|/Users/runner)/work/[^/\s]+/[^/\s]+/|/github/workspace/`)
	winWorkRE      = regexp.MustCompile(`[A-Za-z]:\\a\\[^\\\s]+\\[^\\\s]+\\`)
	prefixedHex    = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b`)
	longHexRE      = regexp.MustCompile(`\b[0-9a-fA-F]{16,}\b`)
	sepHexRE       = regexp.MustCompile(`([-_.])([0-9a-fA-F]{6,15})(?:$|[^0-9a-zA-Z])`)
	mmIDRE         = regexp.MustCompile(`\b[a-z0-9]{26}\b`)
	durRE          = regexp.MustCompile(`\b(?:\d+(?:\.\d+)?\s*(?:ms|us|µs|ns|h|m|s))+\b`)
	numRE          = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
	wsRE           = regexp.MustCompile(`\s+`)
	frameLineColRE = regexp.MustCompile(`:\d+(?::\d+)?(\)?)$`)

	// Selector patterns protected before replacing numbers/hex so stable test IDs,
	// roles, CSS IDs/classes, and nth selectors remain intact.
	attrSelectorRE          = regexp.MustCompile(`\[[A-Za-z_:][A-Za-z0-9_.:-]*(?:[~|^$*]?=(?:"[^"]*"|'[^']*'|[^\]]*))?\]`)
	dataAttrRE              = regexp.MustCompile(`(^|[^A-Za-z0-9_-])((?:(?:data-(?:testid|cy|test|qa)|testID|accessibilityLabel)\s*[:=]|id\s*=)\s*(?:"[^"]*"|'[^']*'))`)
	locatorCallRE           = regexp.MustCompile(`\b(?:getByTestId|getByRole|getByText|getByLabel|getByPlaceholder|locator|by\.id|by\.text|by\.label)\((?:[^()'"]|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\((?:[^()'"]|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')*\))*\)`)
	nthSelectorRE           = regexp.MustCompile(`(?::nth-(?:child|of-type)|\.nth)\(\d+\)`)
	cssIdentTokenRE         = regexp.MustCompile(`(^|[\s(,:'">+~\x00])((?:(?:a|abbr|article|aside|button|canvas|code|dd|details|dialog|div|dl|dt|em|fieldset|figure|footer|form|h[1-6]|header|i|iframe|img|input|label|li|main|nav|ol|optgroup|option|p|pre|section|select|small|span|strong|summary|svg|table|tbody|td|textarea|tfoot|th|thead|tr|ul|video))?(?:[#.][A-Za-z_-][A-Za-z0-9_-]*)+)`)
	selectorMarkerRE        = regexp.MustCompile(`\x00SEL([0-9]+)\x00`)
	syntheticPromiseFrameRE = regexp.MustCompile(`^at\s+(?:async\s+)?Promise\.[A-Za-z0-9_$]+\s+\(index\s+\d+\)$`)
	atParenLocRE            = regexp.MustCompile(`(?:^(?:node:.*|.*[./\\>].*):\d+(?::\d+)?$|^(?:Unknown Source|Native Method|native|index \d+|<anonymous>)$)`)
	nodeFrameLocRE          = regexp.MustCompile(`^node:\S+:\d+(?::\d+)?$`)
	calleeAliasRE           = regexp.MustCompile(`\s+\[as [^\]]+\]$`)
	nodeModulesPathRE       = regexp.MustCompile(`(?:^|[/\\(\s])node_modules[/\\]`)

	frameSuffixRE     = regexp.MustCompile(`\.(?:[cm]?[jt]sx?|ya?ml|kt|java|go):\d+(?::\d+)?$`)
	bareSimpleFrameRE = regexp.MustCompile(`^(?:webpack://[^/\s]*/|https?://[^\s/]+/)?[^/\\\s(:*][^\s(:]*$`)
	copyNumberBaseRE  = regexp.MustCompile(`^[^ ()]+ \(\d+\)(?:\.[^ ()]+)+$`)
	frameWorkRE       = regexp.MustCompile(`^(?:(?:/?[A-Za-z]:)?(?:/home/runner|/Users/runner)/work/[^/\s]+/[^/\s]+/|/?[A-Za-z]:/a/[^/\s]+/[^/\s]+/|/github/workspace/)`)
	unparenRootRE     = regexp.MustCompile(` (?:<repo>/|file://|[A-Za-z]:/|/|webpack://|https?://)`)
	frameCalleeRE     = regexp.MustCompile(`^(?:[A-Za-z_$][\w$.<>]*\s+)+`)
	webpackPrefixRE   = regexp.MustCompile(`webpack://[^/]*/(?:\./)?`)
	cypressProxyRE    = regexp.MustCompile(`https?://[^/]+/__cypress/tests\?p=`)
)

// urlPathChar matches one URL character, a parenthesized group nested at most
// two deep (e.g. "run(1)", "run((1))"), or a lone "(" so an unmatched ")"
// after the URL stays outside the match.
const urlPathChar = `(?:[^\s"'<>()\]]|\((?:[^\s"'<>()\]]|\([^\s"'<>()\]]*\))*\)|\()`

var runtimeFrameSubstrings = []string{
	"node:internal/",
	"(internal/",
	"webpack/bootstrap",
	"playwright-core/",
	"@playwright/test/",
	"__cypress/runner/",
}

var runtimeCalleePrefixes = []string{
	"maestro.orchestra.",
	"maestro.cli.",
	"java.lang.",
	"java.util.",
	"kotlin.",
	"io.grpc.",
	"okhttp3.",
}

// Compute returns the frozen algo_version=2 failure signature.
// TopFrame is always extracted and populated on the returned Signature,
// while Fingerprint hashes (AlgoVersion, ErrorClass, NormalizedMessage, frameFile(TopFrame)).
func Compute(in Input) Signature {
	return computeWithOptions(in, false)
}

// computeWithOptions computes a failure signature, optionally including
// TopFrame inside the SHA-256 fingerprint for split/merge evaluation.
func computeWithOptions(in Input, includeTopFrame bool) Signature {
	topFrame := ExtractTopFrame(in.ErrorStack, in.ErrorMessage)
	firstLine := capBytes(firstMeaningfulLine(in.ErrorMessage, true), maxLineBytes)
	norm := NormalizeMessage(firstLine)
	if norm == "" {
		firstLine = capBytes(firstMeaningfulLine(in.ErrorStack, true), maxLineBytes)
		norm = NormalizeMessage(firstLine)
	}

	if strings.EqualFold(firstLine, fallbackSpecDidNotRun) {
		sig := Signature{
			AlgoVersion:       AlgoVersion,
			NormalizedMessage: fallbackSpecDidNotRun,
			TopFrame:          topFrame,
			SampleMessage:     truncateRunes(firstLine, maxSampleRunes),
			Fallback:          fallbackSpecDidNotRun,
		}
		sig.Fingerprint = hashSignature(sig, includeTopFrame)
		return sig
	}

	if norm == "" {
		fb := fallbackForEmpty(in.Status, in.Framework)
		sig := Signature{
			AlgoVersion:       AlgoVersion,
			NormalizedMessage: fb,
			TopFrame:          topFrame,
			Fallback:          fb,
		}
		sig.Fingerprint = hashSignature(sig, includeTopFrame)
		return sig
	}

	errClass := ExtractErrorClass(firstLine)

	sig := Signature{
		AlgoVersion:       AlgoVersion,
		ErrorClass:        errClass,
		NormalizedMessage: norm,
		TopFrame:          topFrame,
		SampleMessage:     truncateRunes(firstLine, maxSampleRunes),
	}
	sig.Fingerprint = hashSignature(sig, includeTopFrame)
	return sig
}

// NormalizeMessage strips ANSI codes, extracts the first meaningful line,
// normalizes dynamic tokens while keeping stable selectors, collapses
// whitespace, and truncates to 500 UTF-8 runes.
func NormalizeMessage(raw string) string {
	line := capBytes(firstMeaningfulLine(raw, true), maxLineBytes)
	if line == "" {
		return ""
	}
	if strings.EqualFold(line, fallbackSpecDidNotRun) {
		return fallbackSpecDidNotRun
	}

	var selectors []string
	protect := func(match string) string {
		idx := len(selectors)
		selectors = append(selectors, match)
		return "\x00SEL" + strconv.Itoa(idx) + "\x00"
	}

	s := locatorCallRE.ReplaceAllStringFunc(line, protect)
	s = attrSelectorRE.ReplaceAllStringFunc(s, protect)
	s = dataAttrRE.ReplaceAllStringFunc(s, func(m string) string {
		parts := dataAttrRE.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		return parts[1] + protect(parts[2])
	})
	s = nthSelectorRE.ReplaceAllStringFunc(s, protect)
	s = cssIdentTokenRE.ReplaceAllStringFunc(s, func(m string) string {
		parts := cssIdentTokenRE.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		return parts[1] + protect(parts[2])
	})

	s = urlRE.ReplaceAllString(s, phURL)
	s = uuidRE.ReplaceAllString(s, phUUID)
	s = isoTSRE.ReplaceAllString(s, phTS)
	s = winTmpRE.ReplaceAllString(s, phTmp)
	s = unixTmpRE.ReplaceAllString(s, phTmp)
	s = ghWorkRE.ReplaceAllString(s, phRepo)
	s = winWorkRE.ReplaceAllString(s, phRepo)
	s = prefixedHex.ReplaceAllString(s, phHex)
	s = longHexRE.ReplaceAllString(s, phHex)
	s = replaceSepHex(s)
	s = mmIDRE.ReplaceAllStringFunc(s, func(tok string) string {
		if hasDigit(tok) {
			return phHex
		}
		return tok
	})
	s = durRE.ReplaceAllString(s, phDur)
	s = numRE.ReplaceAllString(s, phNum)

	s = strings.TrimSpace(wsRE.ReplaceAllString(s, " "))
	if len(selectors) > 0 {
		expand := func(limit int) func(string) string {
			return func(marker string) string {
				idxStr := marker[4 : len(marker)-1]
				idx, err := strconv.Atoi(idxStr)
				if err != nil || idx < 0 || idx >= limit {
					return marker
				}
				return selectors[idx]
			}
		}
		// Resolve nested markers bottom-up (selectors[i] can only reference < i),
		// then restore all markers in s in a single scan.
		for i := range selectors {
			if strings.Contains(selectors[i], "\x00SEL") {
				selectors[i] = selectorMarkerRE.ReplaceAllStringFunc(selectors[i], expand(i))
			}
		}
		s = selectorMarkerRE.ReplaceAllStringFunc(s, expand(len(selectors)))
	}

	return truncateRunes(s, maxNormalizedRunes)
}

// ExtractErrorClass returns the leading error class name from a stripped
// first error line (e.g. "TimeoutError", "AssertionError"), or "".
func ExtractErrorClass(firstLine string) string {
	s := strings.TrimSpace(stripANSI(firstLine))
	if s == "" || strings.Contains(s, "://") && strings.Index(s, "://") == strings.Index(s, ":") {
		return ""
	}
	m := errClassRE.FindStringSubmatch(s)
	if len(m) != 2 {
		return ""
	}
	cls := m[1]
	// Require either an uppercase start (Error, TimeoutError) or dotted class (io.grpc.StatusRuntimeException).
	if !unicode.IsUpper(rune(cls[0])) && !strings.Contains(cls, ".") {
		return ""
	}
	return cls
}

// ExtractTopFrame finds the first non-runtime application stack frame from
// stack, falling back to msg lines (including frame-only messages) and only
// using native callbacks when neither contains an application frame.
func ExtractTopFrame(stack, msg string) string {
	stackApp, stackNative := scanLinesForFrame(stack)
	if stackApp != "" {
		return stackApp
	}
	msgApp, msgNative := scanLinesForFrame(msg)
	if msgApp != "" {
		return msgApp
	}
	if stackNative != "" {
		return stackNative
	}
	return msgNative
}

func scanLinesForFrame(raw string) (appFrame, nativeFrame string) {
	if raw == "" {
		return "", ""
	}
	cleaned := strings.ReplaceAll(stripANSI(raw), "\r\n", "\n")
	if strings.TrimSpace(cleaned) == "" {
		return "", ""
	}
	lines := strings.Split(cleaned, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || isRuntimeFrame(line) {
			continue
		}
		ok, isNative := classifyFrame(line)
		if !ok {
			continue
		}
		if isNative {
			if nativeFrame == "" {
				nativeFrame = normalizeFrame(line)
			}
			continue
		}
		return normalizeFrame(line), ""
	}
	return "", nativeFrame
}

func isFrameLine(line string) bool {
	ok, _ := classifyFrame(line)
	return ok
}

func isNativeLoc(loc string) bool {
	return loc == "<anonymous>" || loc == "Native Method" || loc == "native"
}

func classifyFrame(line string) (isFrame, isNative bool) {
	if strings.HasPrefix(line, "at ") {
		rest := strings.TrimSpace(strings.TrimPrefix(line, "at "))
		if isAtBareFrame(rest) || nodeFrameLocRE.MatchString(rest) {
			return true, false
		}
		prefix, loc, suffix := splitFrame(rest)
		normLoc := strings.ReplaceAll(loc, `\`, "/")
		if suffix == ")" {
			callee := strings.TrimSpace(strings.TrimSuffix(prefix, "("))
			if !isValidAtCallee(callee) {
				return false, false
			}
			if isNativeLoc(loc) {
				return true, true
			}
			return isBareFrame(loc) || isBareFrame(normLoc) || atParenLocRE.MatchString(loc), false
		}
		if prefix != "" {
			return isValidAtCallee(strings.TrimSpace(prefix)) && (isBareFrame(loc) || isBareFrame(normLoc)), false
		}
		return loc != rest && (isBareFrame(loc) || isBareFrame(normLoc)), false
	}
	return isBareFrame(line), false
}

func isValidAtCallee(callee string) bool {
	callee = strings.TrimSpace(callee)
	if callee == "" {
		return false
	}
	callee = strings.TrimSpace(strings.TrimPrefix(callee, "async "))
	callee = strings.TrimSpace(strings.TrimPrefix(callee, "new "))
	callee = calleeAliasRE.ReplaceAllString(callee, "")
	return callee != "" && !strings.ContainsAny(callee, " \t")
}

func isBareFrame(line string) bool {
	return isBareFrameWith(line, false)
}

// isAtBareFrame accepts multiword basenames in absolute paths, because the
// explicit "at " marker already distinguishes the frame from prose.
func isAtBareFrame(line string) bool {
	return isBareFrameWith(line, true)
}

func isBareFrameWith(line string, multiwordBase bool) bool {
	loc := frameSuffixRE.FindStringIndex(line)
	if loc == nil {
		return false
	}
	colon := strings.IndexByte(line[loc[0]:], ':')
	pathPart := line[:loc[0]+colon]
	return isBareOSPath(pathPart, multiwordBase) || bareSimpleFrameRE.MatchString(pathPart)
}

func isBareOSPath(p string, multiwordBase bool) bool {
	if strings.HasPrefix(p, "file://") {
		if !strings.HasPrefix(p, "file:///") {
			return false
		}
		p = p[len("file://"):]
		if len(p) >= 4 && hasWinDrivePrefix(p[1:]) {
			p = p[1:]
		}
	}
	var sep byte
	var rest string
	switch {
	case len(p) >= 4 && isASCIIAlpha(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/'):
		sep, rest = p[2], p[3:]
	case len(p) >= 2 && p[0] == '/' && p[1] != '/' && p[1] != '*':
		sep, rest = '/', p[1:]
	default:
		return false
	}
	otherSep := byte('\\')
	if sep == '\\' {
		otherSep = '/'
	}
	if strings.IndexByte(rest, otherSep) >= 0 || strings.ContainsAny(rest, "\t\r\n:*") {
		return false
	}
	hasSpace := strings.IndexByte(rest, ' ') >= 0
	parts := strings.Split(rest, string(sep))
	base := parts[len(parts)-1]
	if !isValidBareBase(base, multiwordBase) {
		return false
	}
	for _, seg := range parts[:len(parts)-1] {
		if !isValidDirSegment(seg, hasSpace) {
			return false
		}
	}
	return true
}

func isValidBareBase(base string, multiword bool) bool {
	if base == "" {
		return false
	}
	if strings.ContainsAny(base, "()") {
		return copyNumberBaseRE.MatchString(base)
	}
	if strings.IndexByte(base, ' ') < 0 {
		return true
	}
	return base[0] != ' ' && base[len(base)-1] != ' ' &&
		!strings.Contains(base, "  ") && (multiword || strings.Count(base, " ") == 1)
}

func isValidDirSegment(seg string, pathHasSpace bool) bool {
	if seg == "" || seg[0] == ' ' || seg[len(seg)-1] == ' ' ||
		(pathHasSpace && (seg == "." || seg == "..")) ||
		strings.Contains(seg, "  ") || strings.Contains(seg, "->") {
		return false
	}
	depth, parenStart, outWords, inWords, inWord := 0, -1, 0, 0, false
	for i := 0; i < len(seg); i++ {
		switch seg[i] {
		case '(':
			if depth > 0 {
				return false
			}
			depth, parenStart, inWord = 1, i, false
		case ')':
			if depth == 0 || i == parenStart+1 {
				return false
			}
			depth, inWord = 0, false
		case ' ':
			inWord = false
		default:
			if !inWord {
				inWord = true
				if depth == 0 {
					outWords++
				} else {
					inWords++
				}
			}
		}
	}
	return depth == 0 && (strings.IndexByte(seg, ' ') < 0 || (outWords <= 2 && inWords <= 2))
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isRuntimeFrame(line string) bool {
	if syntheticPromiseFrameRE.MatchString(line) {
		return true
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(line, "at "))
	if strings.HasPrefix(trimmed, "internal/") || strings.HasPrefix(trimmed, `internal\`) {
		return true
	}
	if nodeModulesPathRE.MatchString(line) {
		return true
	}
	for _, sub := range runtimeFrameSubstrings {
		if strings.Contains(line, sub) {
			return true
		}
	}
	callee := strings.TrimSpace(strings.TrimPrefix(trimmed, "async "))
	for _, pref := range runtimeCalleePrefixes {
		if strings.HasPrefix(callee, pref) {
			return true
		}
	}
	return false
}

func normalizeFrame(line string) string {
	f := strings.TrimSpace(strings.TrimPrefix(line, "at "))
	prefix, loc, suffix := splitFrame(f)
	loc = strings.ReplaceAll(loc, `\`, "/")
	hadFileURI := strings.HasPrefix(loc, "file://")
	loc = strings.TrimPrefix(loc, "file://")
	loc = cypressProxyRE.ReplaceAllString(loc, "")
	loc = webpackPrefixRE.ReplaceAllString(loc, "")
	if frameWorkRE.MatchString(loc) {
		loc = frameWorkRE.ReplaceAllString(loc, phRepo)
	} else if hadFileURI || strings.HasPrefix(loc, "/") || hasWinDrivePrefix(loc) {
		if idx := strings.Index(loc, "/work/"); idx >= 0 {
			rest := loc[idx+len("/work/"):]
			parts := strings.SplitN(rest, "/", 3)
			if len(parts) == 3 && parts[0] == parts[1] && parts[2] != "" {
				loc = phRepo + parts[2]
			}
		}
	}
	return truncateRunes(strings.TrimSpace(wsRE.ReplaceAllString(prefix+loc+suffix, " ")), maxNormalizedRunes)
}

func splitFrame(f string) (prefix, loc, suffix string) {
	if strings.HasSuffix(f, ")") {
		p, l, s, depth := splitTrailingParen(f)
		if depth == 0 {
			return p, l, s
		}
		// Strip only the unmatched trailing ')' characters (e.g. "interactive_dialog_plugin_helper.ts:224:78)").
		for trimmed := 0; trimmed < depth && strings.HasSuffix(f, ")"); trimmed++ {
			f = f[:len(f)-1]
		}
		if strings.HasSuffix(f, ")") {
			p, l, s, depth2 := splitTrailingParen(f)
			if depth2 == 0 {
				return p, l, s
			}
		}
	}
	norm := strings.ReplaceAll(f, `\`, "/")
	if !isFrameRoot(norm) {
		if matches := unparenRootRE.FindAllStringIndex(norm, -1); len(matches) > 0 {
			start := matches[len(matches)-1][0] + 1
			return f[:start], f[start:], ""
		}
	}
	return "", f, ""
}

func splitTrailingParen(f string) (prefix, loc, suffix string, excess int) {
	depth := 0
	for i := len(f) - 1; i >= 0; i-- {
		switch f[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return f[:i+1], f[i+1 : len(f)-1], ")", 0
			}
		}
	}
	return "", "", "", depth
}

func isFrameRoot(s string) bool {
	return strings.HasPrefix(s, "/") ||
		hasWinDrivePrefix(s) ||
		strings.HasPrefix(s, "file://") ||
		strings.HasPrefix(s, "webpack://") ||
		strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "https://")
}

func hasWinDrivePrefix(s string) bool {
	return len(s) >= 3 && isASCIIAlpha(s[0]) && s[1] == ':' && s[2] == '/'
}

func fallbackForEmpty(status, framework string) string {
	normStatus := strings.TrimSpace(status)
	switch {
	case normStatus == teststatus.Interrupted || strings.EqualFold(normStatus, fallbackInterrupted):
		return fallbackInterrupted
	case normStatus == teststatus.TimedOut || strings.EqualFold(normStatus, "timedout") || strings.EqualFold(normStatus, fallbackTimeout):
		return fallbackTimeout
	default:
		fw := strings.ToLower(strings.TrimSpace(framework))
		if fw == "" {
			fw = unknownToken
		}
		return "no-error:" + unknownToken + ":" + fw
	}
}

func frameFile(topFrame string) string {
	_, loc, _ := splitFrame(topFrame)
	loc = frameCalleeRE.ReplaceAllString(loc, "") // callee left on a relative loc, e.g. "async e2e/x.js"
	return strings.TrimPrefix(frameLineColRE.ReplaceAllString(loc, "$1"), phRepo)
}

func hashSignature(sig Signature, includeTopFrame bool) string {
	frame := sig.TopFrame
	if !includeTopFrame {
		frame = frameFile(frame)
	}
	ver := strconv.Itoa(int(sig.AlgoVersion))
	payload := strconv.Itoa(len(ver)) + ":" + ver + "|" +
		strconv.Itoa(len(sig.ErrorClass)) + ":" + sig.ErrorClass + "|" +
		strconv.Itoa(len(sig.NormalizedMessage)) + ":" + sig.NormalizedMessage + "|" +
		strconv.Itoa(len(frame)) + ":" + frame
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func capBytes(s string, limit int) string {
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

func stripANSI(s string) string {
	s = strings.ToValidUTF8(capBytes(s, maxRawBytes), "")
	s = strings.ReplaceAll(s, "\x00", "")
	s = ansiOSCRE.ReplaceAllString(s, "")
	s = ansiCSIRE.ReplaceAllString(s, "")
	s = ansiESCRE.ReplaceAllString(s, "")
	return s
}

func firstMeaningfulLine(raw string, skipFrames bool) string {
	if raw == "" {
		return ""
	}
	cleaned := strings.ReplaceAll(stripANSI(raw), "\r\n", "\n")
	if strings.TrimSpace(cleaned) == "" {
		return ""
	}
	lines := strings.Split(cleaned, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || decorLineRE.MatchString(trimmed) {
			continue
		}
		if skipFrames && isFrameLine(trimmed) {
			continue
		}
		if isBareErrorHeader(trimmed) {
			for j := i + 1; j < len(lines); j++ {
				next := strings.TrimSpace(lines[j])
				if next == "" || decorLineRE.MatchString(next) {
					continue
				}
				if isFrameLine(next) {
					break
				}
				return strings.TrimSuffix(trimmed, ":") + ": " + next
			}
		}
		return trimmed
	}
	return ""
}

func isBareErrorHeader(trimmed string) bool {
	if strings.EqualFold(trimmed, "error") {
		return true
	}
	cls := ExtractErrorClass(trimmed)
	if cls != "" && strings.TrimSuffix(trimmed, ":") == cls {
		return true
	}
	cls = ExtractErrorClass(trimmed + ":")
	if cls != trimmed {
		return false
	}
	last := cls[strings.LastIndex(cls, ".")+1:]
	return strings.HasSuffix(last, "Error") || strings.HasSuffix(last, "Exception") || strings.HasSuffix(last, "Failure")
}

func hasDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}

func hasHexLetter(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] >= 'a' && s[i] <= 'f') || (s[i] >= 'A' && s[i] <= 'F') {
			return true
		}
	}
	return false
}

func replaceSepHex(s string) string {
	var b strings.Builder
	pos := 0
	for pos < len(s) {
		loc := sepHexRE.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		tokStart, tokEnd := pos+loc[4], pos+loc[5]
		if tok := s[tokStart:tokEnd]; hasDigit(tok) && hasHexLetter(tok) {
			b.WriteString(s[pos : pos+loc[3]])
			b.WriteString(phHex)
		} else {
			b.WriteString(s[pos:tokEnd])
		}
		pos = tokEnd
	}
	if b.Len() == 0 {
		return s
	}
	b.WriteString(s[pos:])
	return b.String()
}

func truncateRunes(s string, limit int) string {
	s = strings.ToValidUTF8(s, "")
	if limit <= 0 || len(s) <= limit {
		return s
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}
