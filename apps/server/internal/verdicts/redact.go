// Package verdicts stores and queries AI triage verdicts with error_context
// redaction and failure_signatures merge-lineage lookup.
package verdicts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxErrorContextBytes caps serialized error_context payloads accepted on write.
const MaxErrorContextBytes = 64 * 1024

const redactedPlaceholder = "[REDACTED]"

var (
	// ErrValidation indicates an invalid request payload or unknown reference.
	ErrValidation = errors.New("invalid verdict request")
	// ErrRepoMismatch indicates a referenced entity belongs to a different repository.
	ErrRepoMismatch = errors.New("repository mismatch")
	// ErrNotFound indicates no matching verdict was found.
	ErrNotFound = errors.New("verdict not found")
)

var (
	urlSchemeRE     = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://`)
	urlQueryRE      = regexp.MustCompile(`(?i)\b((?:https?|wss?)://[^\s"<>?#]+)\?`)
	pgURLQueryRE    = regexp.MustCompile(`(?i)\b(postgres(?:ql)?://[^\s"<>?#,;]+)\?`)
	bearerRE        = regexp.MustCompile(`\b((?i:Bearer|Basic)|ApiKey)[ \t]+([A-Za-z0-9._~+/=-]+)`)
	apikeyWordRE    = regexp.MustCompile(`\b(?i:apikey)[ \t]+([A-Za-z0-9._~+/=-]+)`)
	schemeTailRE    = regexp.MustCompile(`^[ \t]+[A-Za-z0-9._~+/=-]`)
	schemePairRE    = regexp.MustCompile(`(?i)^[ \t]+(?:bearer|basic|apikey)[ \t]`)
	ghTokenRE       = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{12,}|github_pat_[A-Za-z0-9_]{12,})`)
	slackTokenRE    = regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)
	skTokenRE       = regexp.MustCompile(`\bsk-(?:ant-|proj-|svcacct-)?[A-Za-z0-9_-]{16,}`)
	awsKeyRE        = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	jwtRE           = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	kvCredPrefixRE  = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:token|password|passwd|passphrase|secrets?|api[_-]?key|apikey|access[_-]?key|private[_-]?key|secret[_-]?key|secretkey|admin[_-]?key|adminkey|client[_-]?secret|authorization|cookies?|credentials?|auth[_-]?headers?|license))((?:\\*["']|[` + "`" + `*_]{1,3}|` + "`+" + `)?[ \t]*[=:][ \t]*)`)
	jsonKeyPrefixRE = regexp.MustCompile(`(\\*["'])((?:[A-Za-z0-9_.-]|\\+u[0-9a-fA-F]{4})+)(\\*["']\s*:\s*)`)
	emailRE         = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
)

var sensitiveNormalizedKeys = map[string]bool{
	"authorization": true,
	"auth":          true,
	"bearer":        true,
	"cookie":        true,
	"cookies":       true,
	"setcookie":     true,
	"xapikey":       true,
	"xadminkey":     true,
	"apikey":        true,
	"accesskey":     true,
	"secretkey":     true,
	"privatekey":    true,
	"clientsecret":  true,
	"secret":        true,
	"secrets":       true,
	"password":      true,
	"passwd":        true,
	"passphrase":    true,
	"token":         true,
	"accesstoken":   true,
	"refreshtoken":  true,
	"idtoken":       true,
	"bearertoken":   true,
	"sessiontoken":  true,
	"csrftoken":     true,
	"credential":    true,
	"credentials":   true,
	"email":         true,
	"useremail":     true,
	"authoremail":   true,
	"license":       true,
	"licensekey":    true,
	"jwt":           true,
}

var sensitiveKeySegments = map[string]bool{
	"authorization": true,
	"auth":          true,
	"password":      true,
	"passwd":        true,
	"passphrase":    true,
	"secret":        true,
	"secrets":       true,
	"token":         true,
	"cookie":        true,
	"cookies":       true,
	"credential":    true,
	"credentials":   true,
	"email":         true,
	"apikey":        true,
	"privatekey":    true,
	"accesskey":     true,
	"secretkey":     true,
	"adminkey":      true,
	"licensekey":    true,
	"clientsecret":  true,
}

var sensitiveTwoSegmentSuffixes = map[string]bool{
	"apikey":       true,
	"accesskey":    true,
	"privatekey":   true,
	"secretkey":    true,
	"adminkey":     true,
	"licensekey":   true,
	"clientsecret": true,
}

var sensitiveContainerKeys = map[string]bool{
	"credentials": true,
	"credential":  true,
	"cookies":     true,
	"secrets":     true,
	"authheaders": true,
}

var metadataNumericKeys = map[string]bool{
	"expiresin":     true,
	"inputtokens":   true,
	"outputtokens":  true,
	"totaltokens":   true,
	"tokencount":    true,
	"secretversion": true,
	"secretcount":   true,
	"maxage":        true,
}

// RedactErrorContext validates, sanitizes UTF-8/NUL bytes, and recursively redacts
// secrets, tokens, credentialed URLs, query strings, and email addresses from a
// JSON error_context payload before storage. Returns nil for empty or null input.
func RedactErrorContext(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) > MaxErrorContextBytes {
		return nil, fmt.Errorf("%w: error_context exceeds %d bytes", ErrValidation, MaxErrorContextBytes)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, fmt.Errorf("%w: invalid error_context JSON", ErrValidation)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("%w: invalid error_context JSON", ErrValidation)
	}
	if val == nil {
		return nil, nil
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: error_context must be a JSON object", ErrValidation)
	}

	redacted := redactValue(obj, false)
	if err := validatePGNumericValues(redacted); err != nil {
		return nil, err
	}
	out, err := json.Marshal(redacted)
	if err != nil {
		return nil, fmt.Errorf("marshal redacted error_context: %w", err)
	}
	return out, nil
}

// RedactString normalizes invalid UTF-8 / NUL bytes to spaces and replaces
// credentialed URLs, URL query strings, tokens, key=value secrets, and email
// addresses in s.
func RedactString(s string) string {
	s = sanitizeUTF8ForRedaction(s)
	s = redactURLCredentials(s)
	s = redactURLQueries(s, urlQueryRE, "\"<>)#", true)
	s = redactURLQueries(s, pgURLQueryRE, "\"<>()#,;", false)
	s = ghTokenRE.ReplaceAllString(s, redactedPlaceholder)
	s = slackTokenRE.ReplaceAllString(s, redactedPlaceholder)
	s = skTokenRE.ReplaceAllString(s, redactedPlaceholder)
	s = awsKeyRE.ReplaceAllString(s, redactedPlaceholder)
	s = jwtRE.ReplaceAllString(s, redactedPlaceholder)
	s = redactKeyValues(s)
	s = redactBearerTokens(s)
	s = emailRE.ReplaceAllString(s, redactedPlaceholder)
	// after emailRE: the apikey token class stops at "@", so running first would leave the domain unredacted
	s = redactAPIKeyWords(s)
	return s
}

func redactURLQueries(s string, prefixRE *regexp.Regexp, terminators string, trimWrappingQuote bool) string {
	var b strings.Builder
	cache := &kvScanCache{s: s}
	last, pos := 0, 0
	for pos < len(s) {
		loc := prefixRE.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		matchStart, matchEnd := pos+loc[0], scanURLQueryEnd(s, pos+loc[1], terminators)
		baseEnd := pos + loc[3]
		closeQuote := -1
		// A match can span several URLs, so the query is quoted only if the last quote before it opens a URL.
		from := max(0, matchStart-1)
		if q := strings.LastIndexByte(s[from:baseEnd], '\''); trimWrappingQuote && q >= 0 {
			if scheme := urlSchemeRE.FindStringIndex(s[from+q+1 : baseEnd]); scheme != nil && scheme[0] == 0 {
				closeQuote = strings.IndexByte(s[baseEnd:matchEnd], '\'')
			}
		}
		if closeQuote >= 0 {
			matchEnd = baseEnd + closeQuote
		} else {
			reach := maxKeySuffixBytes
			if s[matchEnd-1] == '=' {
				reach = 0 // an empty parameter (?token= next), not a spaced key
			}
			matchEnd = cache.extendNestedCred(pos+loc[1], matchEnd, reach)
		}
		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:matchStart])
		b.WriteString(s[matchStart:baseEnd])
		b.WriteByte('?')
		b.WriteString(redactedPlaceholder)
		last = matchEnd
		pos = matchEnd
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// scanURLQueryEnd returns the end of the query starting at pos. An unmatched ] ends it only
// where it closes brackets around the URL ([https://host?a=b], next).
func scanURLQueryEnd(s string, pos int, terminators string) int {
	start, depth := pos, 0
	for ; pos < len(s); pos++ {
		switch c := s[pos]; {
		case c == '"':
			// the backslashes of an escaped quote belong to the enclosing JSON
			return start + len(strings.TrimRight(s[start:pos], "\\"))
		case strings.IndexByte(" \t\n\r\f", c) >= 0 || strings.IndexByte(terminators, c) >= 0:
			return pos
		case c == '[':
			depth++
		case c == ']' && depth > 0:
			depth--
		case c == ']' && isClosingBracket(s[pos+1:]):
			return pos
		}
	}
	return pos
}

func isClosingBracket(rest string) bool {
	unescaped := strings.TrimLeft(rest, "\\")
	if len(unescaped) < len(rest) {
		return unescaped != "" && (unescaped[0] == '"' || unescaped[0] == '\'')
	}
	return rest == "" || strings.IndexByte(" \t\n\r\f\"'`*()[]{}<>,.;:!?#", rest[0]) >= 0
}

func redactURLCredentials(s string) string {
	matches := urlSchemeRE.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last, searchFrom := 0, 0
	for _, loc := range matches {
		if loc[0] < searchFrom {
			continue
		}
		authStart := loc[1]
		lastAt := findURLUserinfoEnd(s, authStart)
		if lastAt <= authStart {
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:authStart])
		b.WriteString(redactedPlaceholder)
		last = lastAt
		searchFrom = lastAt + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func findURLUserinfoEnd(s string, authStart int) int {
	lastAt := -1
	validAtThrough := -1
	for i := authStart; i < len(s); i++ {
		if s[i] == '@' {
			lastAt = i
			continue
		}
		if s[i] == ',' || s[i] == ';' || s[i] == '(' || s[i] == ')' {
			if i >= validAtThrough {
				stopOnEquals := lastAt >= 0 || looksLikeHost(s[authStart:i])
				atIdx, ok := separatorHasUserinfoAt(s, i, stopOnEquals)
				if !ok {
					break
				}
				validAtThrough = atIdx
			}
			continue
		}
		if isURLAuthorityStop(s[i]) {
			break
		}
	}
	return lastAt
}

func looksLikeHost(prefix string) bool {
	if prefix == "" {
		return false
	}
	var host, port string
	hasPort := false
	if strings.HasPrefix(prefix, "[") {
		end := strings.IndexByte(prefix, ']')
		if end <= 1 {
			return false
		}
		host = prefix[:end+1]
		if end+1 < len(prefix) {
			if prefix[end+1] != ':' {
				return false
			}
			port = prefix[end+2:]
			hasPort = true
		}
	} else {
		var ok bool
		host, port, ok = strings.Cut(prefix, ":")
		if ok {
			hasPort = true
		} else {
			host = prefix
		}
		if !strings.Contains(host, ".") && host != "localhost" {
			return false
		}
	}
	if hasPort {
		if len(port) == 0 || len(port) > 5 {
			return false
		}
		for i := 0; i < len(port); i++ {
			if port[i] < '0' || port[i] > '9' {
				return false
			}
		}
	}
	return !strings.ContainsAny(host, "/?#@,;() \t\n\r")
}

func separatorHasUserinfoAt(s string, sepIdx int, stopOnEquals bool) (int, bool) {
	for i := sepIdx + 1; i < len(s); i++ {
		b := s[i]
		if b == '@' {
			return i, true
		}
		if (stopOnEquals && b == '=') || isURLAuthorityStop(b) {
			return 0, false
		}
	}
	return 0, false
}

func isURLAuthorityStop(b byte) bool {
	return strings.IndexByte("/?# \t\n\r\f\v\"'`<>[]{}", b) >= 0
}

func redactBearerTokens(s string) string {
	matches := bearerRE.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, loc := range matches {
		if isKVAssignmentToken(s, loc[0], loc[4], loc[5]) {
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:loc[4]])
		b.WriteString(redactedPlaceholder)
		last = loc[5]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// redactAPIKeyWords is a separate pass because bearerRE matches cannot overlap: a lowercase apikey would swallow a following Bearer/Basic scheme word.
func redactAPIKeyWords(s string) string {
	matches := apikeyWordRE.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, loc := range matches {
		scheme := s[loc[0] : loc[0]+len("apikey")]
		tok := s[loc[2]:loc[3]]
		if scheme == "ApiKey" || isSchemeWord(tok) || isAPIKeyConfigValue(s, loc[0]) || isKVAssignmentToken(s, loc[0], loc[2], loc[3]) {
			continue
		}
		b.WriteString(s[last:loc[2]])
		b.WriteString(redactedPlaceholder)
		last = loc[3]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func isSchemeWord(tok string) bool {
	return strings.EqualFold(tok, "bearer") || strings.EqualFold(tok, "basic") || strings.EqualFold(tok, "apikey")
}

// isAPIKeyConfigValue matches unquoted values only (auth_mode=apikey): inside quotes, apikey and the next word are one credential.
func isAPIKeyConfigValue(s string, start int) bool {
	i := start - 1
	for i >= 0 && (s[i] == ' ' || s[i] == '\t') {
		i--
	}
	return i >= 0 && (s[i] == '=' || s[i] == ':')
}

func isKVAssignmentToken(s string, matchStart, pos, end int) bool {
	tok := s[pos:end]
	quoteStart := end
	trimmed := tok
	if end < len(s) && (s[end] == '"' || s[end] == '\'') {
		trimmed = strings.TrimRight(tok, "\\")
		quoteStart = pos + len(trimmed)
	}
	if strings.Contains(strings.TrimRight(trimmed, "="), "=") {
		return true
	}
	if strings.HasSuffix(trimmed, "=") {
		if strings.HasPrefix(s[end:], redactedPlaceholder) {
			return true
		}
		if !strings.HasSuffix(trimmed, "==") && isOpeningQuoteAfterEquals(s, matchStart, quoteStart) {
			return true
		}
	}
	if strings.HasSuffix(trimmed, ":") && (end == len(s) || strings.IndexByte(" \t\r\n\"'", s[end]) >= 0) {
		return true
	}
	if end < len(s) && s[end] == ':' && (end+1 >= len(s) || strings.IndexByte(" \t\r\n\"'\\", s[end+1]) >= 0) {
		return true
	}
	return false
}

func isOpeningQuoteAfterEquals(s string, matchStart, quoteStart int) bool {
	qEnd, isQuoted, ok := scanQuotedCredValue(s, quoteStart)
	if !isQuoted || !ok {
		return false
	}
	nSlash := 0
	for quoteStart+nSlash < len(s) && s[quoteStart+nSlash] == '\\' {
		nSlash++
	}
	qIdx := quoteStart + nSlash
	quote := s[qIdx]
	if hasUnclosedLineQuote(s, matchStart, quote, nSlash) {
		return false
	}
	openContent := qIdx + 1
	if nSlash > 0 && openContent <= qEnd-1-nSlash && hasShallowerQuote(s[openContent:qEnd-1-nSlash], quote, nSlash) {
		return false
	}
	return openContent < qEnd && strings.IndexByte("\n\r\f\v,;}])", s[openContent]) < 0
}

func hasShallowerQuote(s string, quote byte, nSlash int) bool {
	for i := 0; i < len(s); {
		if s[i] == '\\' {
			bs := 0
			for i+bs < len(s) && s[i+bs] == '\\' {
				bs++
			}
			i += bs
			if i < len(s) && s[i] == quote {
				if bs < nSlash || bs%2 == 0 {
					return true
				}
				i++
			}
			continue
		}
		if s[i] == quote {
			return true
		}
		i++
	}
	return false
}

func hasUnclosedLineQuote(s string, pos int, quote byte, nSlash int) bool {
	lineStart := strings.LastIndexAny(s[:pos], "\r\n") + 1
	step := 2 * (nSlash + 1)
	open := false
	for i := lineStart; i < pos; {
		if s[i] == '\\' {
			bs := 0
			for i+bs < pos && s[i+bs] == '\\' {
				bs++
			}
			i += bs
			if i < pos && s[i] == quote {
				if (!open && bs == nSlash) || (open && bs >= nSlash && (bs-nSlash)%step == 0) {
					open = !open
				}
				i++
			}
			continue
		}
		if s[i] == quote && nSlash == 0 {
			open = !open
		}
		i++
	}
	return open
}

func isPasswordKey(key string) bool {
	lower := strings.ToLower(key)
	return strings.HasSuffix(lower, "password") ||
		strings.HasSuffix(lower, "passwd") ||
		strings.HasSuffix(lower, "passphrase")
}

// isCookieKey skips a quoted "cookies" key: cookie values may contain }, which there closes the JSON object.
func isCookieKey(key, prefix string) bool {
	lower := strings.ToLower(key)
	return strings.HasSuffix(lower, "cookie") ||
		(strings.HasSuffix(lower, "cookies") && !strings.ContainsAny(prefix, "\"'"))
}

func decodeEmbeddedJSONKey(raw string) string {
	if !strings.ContainsRune(raw, '\\') {
		return raw
	}
	var norm strings.Builder
	norm.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			norm.WriteByte(raw[i])
			continue
		}
		j := i
		for j < len(raw) && raw[j] == '\\' {
			j++
		}
		if j < len(raw) && raw[j] == 'u' {
			norm.WriteString(`\u`)
			i = j
			continue
		}
		norm.WriteString(raw[i:j])
		i = j - 1
	}
	if decoded, err := strconv.Unquote(`"` + norm.String() + `"`); err == nil {
		return decoded
	}
	return raw
}

type kvCredMatch struct {
	start     int
	prefixEnd int
	key       string
}

func collectKVCredMatches(s string) []kvCredMatch {
	kvLocs := kvCredPrefixRE.FindAllStringSubmatchIndex(s, -1)
	jsonLocs := jsonKeyPrefixRE.FindAllStringSubmatchIndex(s, -1)
	if len(kvLocs) == 0 && len(jsonLocs) == 0 {
		return nil
	}
	matches := make([]kvCredMatch, 0, len(kvLocs)+len(jsonLocs))
	for _, loc := range kvLocs {
		matches = append(matches, kvCredMatch{
			start:     loc[0],
			prefixEnd: loc[1],
			key:       s[loc[2]:loc[3]],
		})
	}
	for _, loc := range jsonLocs {
		openTok := s[loc[2]:loc[3]]
		key := decodeEmbeddedJSONKey(s[loc[4]:loc[5]])
		closeTok := s[loc[6]:loc[7]]
		openSlash := len(openTok) - 1
		openQuote := openTok[openSlash]
		closeSlash := 0
		for closeSlash < len(closeTok) && closeTok[closeSlash] == '\\' {
			closeSlash++
		}
		if openSlash != closeSlash || openQuote != closeTok[closeSlash] {
			continue
		}
		if !isSensitiveKey(key) && !isSensitiveContainerKey(key) {
			continue
		}
		matches = append(matches, kvCredMatch{
			start:     loc[0],
			prefixEnd: loc[1],
			key:       key,
		})
	}
	slices.SortFunc(matches, func(a, b kvCredMatch) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.prefixEnd - b.prefixEnd
	})
	return matches
}

func redactKeyValues(s string) string {
	matches := collectKVCredMatches(s)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	cache := &kvScanCache{s: s}
	last, searchFrom, inner, scanned := 0, 0, 0, 0
	for i, m := range matches {
		if m.start < searchFrom {
			continue
		}
		cache.spanStart = m.prefixEnd
		valEnd, ok := scanCredValue(s, m.prefixEnd, !isPasswordKey(m.key), isCookieKey(m.key, s[m.start:m.prefixEnd]), isSensitiveContainerKey(m.key), cache)
		if !ok {
			searchFrom = m.prefixEnd
			continue
		}
		valEnd = cache.extendNestedCred(m.prefixEnd, valEnd, maxKeySuffixBytes)
		searchFrom = valEnd
		end := cache.extendCredValue(matches, i, &inner, valEnd)
		end = cache.extendInnerCreds(matches, i, &scanned, end)
		if cache.innerExhausted {
			searchFrom = len(s)
		}
		if m.prefixEnd <= last {
			last = max(last, end)
			cache.redacted[len(cache.redacted)-1][1] = last
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:m.prefixEnd])
		b.WriteString(redactedPlaceholder)
		last = end
		cache.redacted = append(cache.redacted, [2]int{m.prefixEnd, end})
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// maxKeySuffixBytes bounds the quote, spacing and separator between a key and its value.
const maxKeySuffixBytes = 64

// extendNestedCred moves the end of the redacted span s[from:end] past the value of a credential
// key the span ran into (cookies=abc; password: x), which the span's own scan cuts at a quote or
// space. That key's separator may lie up to reach bytes past end.
func (c *kvScanCache) extendNestedCred(from, end, reach int) int {
	s := c.s
	for {
		locs := kvCredPrefixRE.FindAllStringSubmatchIndex(s[from:min(end+reach, len(s))], -1)
		for len(locs) > 0 && from+locs[len(locs)-1][0] >= end {
			locs = locs[:len(locs)-1]
		}
		if len(locs) == 0 {
			break
		}
		loc := locs[len(locs)-1]
		keyStart, valStart := from+loc[0], from+loc[1]
		if c.isClosingQuote(valStart) {
			break
		}
		key := s[from+loc[2] : from+loc[3]]
		valEnd, ok := scanCredValue(s, valStart, !isPasswordKey(key), isCookieKey(key, s[keyStart:valStart]), isSensitiveContainerKey(key), c)
		if !ok || valEnd <= end {
			break
		}
		from, end = valStart, valEnd
	}
	return trimSchemeWord(s, from, end)
}

// trimSchemeWord moves end back before an auth scheme word that ends the span s[from:end] but
// belongs to the token after it (a=b;x=Bearer token), so the scheme passes still redact that token.
func trimSchemeWord(s string, from, end int) int {
	k := end
	for k > from && s[k-1]|0x20 >= 'a' && s[k-1]|0x20 <= 'z' {
		k--
	}
	if k > from && isSchemeWord(s[k:end]) && schemeTailRE.MatchString(s[end:]) && !schemePairRE.MatchString(s[end:]) {
		return k
	}
	return end
}

// isClosingQuote reports whether the quote at pos closes a string opened earlier on its line.
func (c *kvScanCache) isClosingQuote(pos int) bool {
	s, qIdx := c.s, pos
	for qIdx < len(s) && s[qIdx] == '\\' {
		qIdx++
	}
	if pos < len(s) && s[pos] == '`' {
		openLen, _ := c.unclosedBacktickLen(pos)
		return openLen > 0 && openLen == countBacktickRun(s, pos)
	}
	if qIdx >= len(s) || (s[qIdx] != '"' && s[qIdx] != '\'') {
		return false
	}
	if s[qIdx] == '"' && qIdx == pos {
		return c.hasUnclosedDoubleQuote(pos)
	}
	// An apostrophe earlier on the line (can't) looks like an open quote, so what follows must fit a
	// closing one. Checking that first also avoids rescanning the line for every opening quote.
	if qIdx+1 < len(s) && strings.IndexByte(" \t\r\n\f\v,;:.}])>\"'\\", s[qIdx+1]) < 0 {
		return false
	}
	return hasUnclosedLineQuote(s, pos, s[qIdx], qIdx-pos)
}

func isASCIIAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b|0x20 >= 'a' && b|0x20 <= 'z'
}

// lineCursor is the quote and code-span state up to a position, kept so a long line is scanned once.
type lineCursor struct {
	ticks       tickScan
	quoteCursor int
	quoteOpen   bool
	bsRun       int
}

type kvScanCache struct {
	s         string
	redacted  [][2]int
	spanStart int // start of the value being redacted, which redacted does not list yet
	lineCursor
	innerCursor          lineCursor // extendInnerCreds looks behind the span end, so it keeps its own place
	innerWork            int        // bytes the inner scans have covered, capped so adversarial input stays linear
	innerExhausted       bool       // the cap was reached: the rest of the input is redacted
	containerEnd         map[int]int
	containerEndUnclosed map[int]int
}

func (c *kvScanCache) extendCredValue(matches []kvCredMatch, i int, inner *int, valEnd int) int {
	s, m := c.s, matches[i]
	end := valEnd
	if valEnd < len(s) && s[valEnd] == '`' {
		if openLen, opener := c.unclosedBacktickLen(valEnd); openLen == countBacktickRun(s, valEnd) && (opener >= c.spanStart || c.isRedacted(opener)) {
			if e, ok := scanUnquotedTickedValue(s, valEnd, isCookieKey(m.key, s[m.start:m.prefixEnd]), 0); ok {
				end = e
			}
		}
	}
	*inner = max(*inner, i)
	for p := m.prefixEnd; end-p > 1 && s[p] == '`' && s[end-1] == '`' && strings.ContainsAny(s[p:end], "\r\n"); {
		for *inner+1 < len(matches) && matches[*inner+1].start < end {
			*inner++
		}
		n := matches[*inner]
		if n.start >= end || n.prefixEnd <= p {
			break
		}
		e, ok := scanCredValue(s, n.prefixEnd, !isPasswordKey(n.key), isCookieKey(n.key, s[n.start:n.prefixEnd]), isSensitiveContainerKey(n.key), c)
		if !ok || e <= end {
			break
		}
		p, end = n.prefixEnd, e
	}
	if end > valEnd {
		end = trimSchemeWord(s, m.prefixEnd, end)
	}
	return end
}

// extendInnerCreds moves the end of the span of matches[i] past the value of every credential that starts
// inside it: a quoted one may close after the span does. scanned is the last match already checked, so each
// is checked once, and covered skips the values whose end an earlier one has already reached.
func (c *kvScanCache) extendInnerCreds(matches []kvCredMatch, i int, scanned *int, end int) int {
	s, spanEnd := c.s, end
	if c.innerExhausted {
		return len(s)
	}
	outer := c.lineCursor
	var covered innerCover
	for *scanned = max(*scanned, i); *scanned+1 < len(matches) && matches[*scanned+1].start < end; {
		*scanned++
		n := matches[*scanned]
		if n.prefixEnd <= matches[i].prefixEnd || n.prefixEnd >= len(s) {
			continue
		}
		c.lineCursor = c.innerCursor
		c.unclosedBacktickLen(n.prefixEnd)
		c.hasUnclosedDoubleQuote(n.prefixEnd)
		c.innerCursor = c.lineCursor
		isCookie := isCookieKey(n.key, s[n.start:n.prefixEnd])
		tick, _ := c.unclosedBacktickLen(n.prefixEnd)
		if covered.contains(c, n, isCookie, tick) {
			continue
		}
		if c.innerWork > innerWorkFactor*len(s)+innerWorkFloor {
			// too many overlapping values to check each: redact the rest, and check nothing more, rather than miss one
			c.innerExhausted, end = true, len(s)
			break
		}
		e, ok := scanCredValue(s, n.prefixEnd, !isPasswordKey(n.key), isCookie, isSensitiveContainerKey(n.key), c)
		c.innerWork += innerScanCost + max(e-n.prefixEnd, 0)
		if !ok || e > end && c.isClosingQuote(n.prefixEnd) {
			continue
		}
		covered.add(s, n.prefixEnd, e, isCookie, tick)
		end = max(end, e)
	}
	c.lineCursor = outer
	if end > spanEnd {
		end = trimSchemeWord(s, matches[i].prefixEnd, end)
	}
	return end
}

// innerWorkFactor and innerWorkFloor bound the bytes extendInnerCreds may cover, as a multiple of the input.
const (
	innerWorkFactor = 8
	innerWorkFloor  = 1 << 16
	innerScanCost   = 64 // charged per scan, so many short ones count too
)

// innerCover is how far the values already checked reach.
type innerCover struct {
	plain int
	// cookieRun is the end of the last bare cookie value and cookieTick its backtick state: another bare cookie
	// value that starts inside the run in the same state is scanned with the same delimiters, so it ends there too.
	cookieRun, cookieTick int
}

func startsAuthScheme(s string, pos int) bool {
	_, scheme, _ := skipAuthSchemePrefix(s, pos)
	return scheme > 0
}

func isBareValueStart(s string, pos int) bool {
	return pos < len(s) && strings.IndexByte("\"'`\\[{", s[pos]) < 0
}

func (v *innerCover) add(s string, start, end int, isCookie bool, tick int) {
	if isCookie {
		// a quote inside the run may pair differently for a scan that starts later, so such a run covers nothing
		if isBareValueStart(s, start) && !strings.ContainsAny(s[start:end], "\"'") {
			v.cookieRun, v.cookieTick = max(v.cookieRun, end), tick
		}
		return
	}
	v.plain = max(v.plain, end)
}

// contains reports whether the value of n ends within the cover. Text attached to a quoted or bracketed
// value ends where the unquoted run around it does, so only the end of the quoted part has to be found.
func (v *innerCover) contains(c *kvScanCache, n kvCredMatch, isCookie bool, tick int) bool {
	s, head, reach := c.s, n.prefixEnd, v.plain
	if isCookie {
		// a cookie value may hold quotes, semicolons and line ends: only a bare one inside an earlier bare run is skipped
		return isBareValueStart(s, head) && head < v.cookieRun && tick == v.cookieTick && !startsAuthScheme(s, head)
	}
	if startsAuthScheme(s, head) {
		return false // an auth scheme starts a credential of its own
	}
	if qEnd, isQuoted, ok := scanQuotedCredValue(s, head); ok {
		head = qEnd
	} else if isQuoted {
		reach = 0
	} else if cEnd, isContainer, ok := c.scanJSONContainerValue(head); ok {
		head = cEnd
	} else if isContainer && isSensitiveContainerKey(n.key) {
		reach = 0
	}
	return head < reach
}

func (c *kvScanCache) isRedacted(pos int) bool {
	_, found := slices.BinarySearchFunc(c.redacted, pos, func(r [2]int, p int) int {
		switch {
		case r[1] <= p:
			return -1
		case r[0] > p:
			return 1
		}
		return 0
	})
	return found
}

func (c *kvScanCache) hasUnclosedDoubleQuote(pos int) bool {
	if c == nil {
		return false
	}
	if pos < c.quoteCursor {
		return hasUnclosedLineQuote(c.s, pos, '"', 0)
	}
	for c.quoteCursor < pos {
		ch := c.s[c.quoteCursor]
		switch ch {
		case '\r', '\n':
			c.quoteOpen = false
			c.bsRun = 0
		case '\\':
			c.bsRun++
		case '"':
			if c.bsRun%2 == 0 {
				c.quoteOpen = !c.quoteOpen
			}
			c.bsRun = 0
		default:
			c.bsRun = 0
		}
		c.quoteCursor++
	}
	return c.quoteOpen
}

func (c *kvScanCache) lookupContainer(pos int, unclosedDouble bool) (end int, known bool) {
	if c == nil {
		return 0, false
	}
	if unclosedDouble {
		if c.containerEndUnclosed != nil {
			if v, ok := c.containerEndUnclosed[pos]; ok {
				return v, true
			}
		}
		if c.containerEnd != nil {
			if v, ok := c.containerEnd[pos]; ok && v < 0 {
				return -1, true
			}
		}
		return 0, false
	}
	if c.containerEnd != nil {
		if v, ok := c.containerEnd[pos]; ok {
			return v, true
		}
	}
	return 0, false
}

func (c *kvScanCache) cacheMap(unclosedDouble bool) map[int]int {
	if unclosedDouble {
		if c.containerEndUnclosed == nil {
			c.containerEndUnclosed = make(map[int]int)
		}
		return c.containerEndUnclosed
	}
	if c.containerEnd == nil {
		c.containerEnd = make(map[int]int)
	}
	return c.containerEnd
}

func scanCredValue(s string, start int, allowAuthScheme, allowSemicolon, allowTruncatedContainer bool, cache *kvScanCache) (int, bool) {
	pos, schemeEnd, isDigest := start, 0, false
	if allowAuthScheme {
		pos, schemeEnd, isDigest = skipAuthSchemePrefix(s, start)
	}
	if pos < len(s) {
		if end, isQuoted, ok := scanQuotedCredValue(s, pos); isQuoted {
			if !ok {
				return scanUnclosedQuotedCredEnd(s, pos), true
			}
			if s[pos] == '`' {
				return cache.scanSuffix(start, end, allowSemicolon), true
			}
			return end, true
		}
		if end, isContainer, ok := cache.scanJSONContainerValue(pos); isContainer {
			if ok {
				return cache.scanSuffix(start, end, allowSemicolon), true
			}
			if allowTruncatedContainer && !cache.hasUnclosedDoubleQuote(pos) {
				return scanLineEnd(s, pos), true
			}
		}
		if isDigest {
			if end, ok := cache.scanDigestAuthValue(pos); ok {
				return end, true
			}
		}
		if end, ok := cache.scanUnquotedCredValue(pos, allowSemicolon); ok {
			if schemeEnd == 0 || allowSemicolon || !isKVAssignmentToken(s, start, pos, end) {
				return end, true
			}
		}
	}
	if schemeEnd > 0 {
		return schemeEnd, true
	}
	return 0, false
}

// scanSuffix covers text attached to a bracketed or backtick-delimited value (password=[abc]tail) whose
// value starts at start. An escaped quote ends it, and so does an escaped newline after an
// escaped JSON key ({\"secrets\":[1]\n}): both belong to the enclosing JSON.
func (c *kvScanCache) scanSuffix(start, end int, allowSemicolon bool) int {
	s := c.s
	rest := strings.TrimLeft(s[end:], "\\")
	if rest != "" && len(rest) < len(s)-end {
		stops := "\"'"
		if hasEscapedKeyQuote(s[:start]) {
			stops = "\"'nrt"
		}
		if strings.IndexByte(stops, rest[0]) >= 0 {
			return end
		}
	}
	if end < len(s) && (s[end] == '}' || s[end] == ']') {
		return end
	}
	openLen, opener := c.unclosedBacktickLen(end)
	if opener >= c.spanStart || c.isRedacted(opener) {
		openLen = 0 // the opener is redacted too, so it delimits nothing
	}
	sufEnd, ok := scanUnquotedTickedValue(s, end, allowSemicolon, openLen)
	if !ok {
		return end
	}
	for i := end; i < sufEnd; i++ {
		if isASCIIAlnum(s[i]) || s[i] >= utf8.RuneSelf {
			return sufEnd
		}
	}
	return end // only punctuation, such as the closing ** or ) around the credential
}

func hasEscapedKeyQuote(prefix string) bool {
	prefix = strings.TrimRight(prefix, " \t\r\n:=")
	n := len(prefix)
	return n >= 2 && (prefix[n-1] == '"' || prefix[n-1] == '\'') && prefix[n-2] == '\\'
}

func scanLineEnd(s string, pos int) int {
	if idx := strings.IndexAny(s[pos:], "\r\n"); idx >= 0 {
		return pos + idx
	}
	return len(s)
}

func (c *kvScanCache) scanJSONContainerValue(pos int) (end int, isContainer, ok bool) {
	s := c.s
	if pos >= len(s) || (s[pos] != '{' && s[pos] != '[') || strings.HasPrefix(s[pos:], redactedPlaceholder) {
		return 0, false, false
	}
	unclosedDouble := c.hasUnclosedDoubleQuote(pos)
	if cached, hit := c.lookupContainer(pos, unclosedDouble); hit {
		if cached > 0 {
			return cached, true, true
		}
		return 0, true, false
	}

	type stackFrame struct {
		ch  byte
		idx int
	}
	target := c.cacheMap(unclosedDouble)
	failStack := func(stack []stackFrame) (int, bool, bool) {
		for _, f := range stack {
			target[f.idx] = -1
		}
		return 0, true, false
	}

	stack := []stackFrame{{ch: s[pos], idx: pos}}
	for i := pos + 1; i < len(s); {
		if s[i] == '"' && unclosedDouble {
			return failStack(stack)
		}
		if s[i] == '"' || s[i] == '\'' || s[i] == '\\' {
			if qEnd, isQuoted, ok := scanQuotedCredValue(s, i); isQuoted {
				if !ok {
					return failStack(stack)
				}
				i = qEnd
				continue
			}
			i++
			continue
		}
		switch s[i] {
		case '{', '[':
			if cached, hit := c.lookupContainer(i, unclosedDouble); hit {
				if cached < 0 {
					return failStack(stack)
				}
				i = cached
				continue
			}
			stack = append(stack, stackFrame{ch: s[i], idx: i})
		case '}':
			top := stack[len(stack)-1]
			if top.ch != '{' {
				return failStack(stack)
			}
			target[top.idx] = i + 1
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return i + 1, true, true
			}
		case ']':
			top := stack[len(stack)-1]
			if top.ch != '[' {
				return failStack(stack)
			}
			target[top.idx] = i + 1
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return i + 1, true, true
			}
		}
		i++
	}
	return failStack(stack)
}

func skipAuthSchemePrefix(s string, pos int) (nextPos, schemeEnd int, isDigest bool) {
	for _, scheme := range []string{"bearer", "basic", "digest", "apikey"} {
		n := len(scheme)
		if len(s)-pos >= n+1 && strings.EqualFold(s[pos:pos+n], scheme) && (s[pos+n] == ' ' || s[pos+n] == '\t') {
			schemeEnd = pos + n
			pos += n + 1
			for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
				pos++
			}
			return pos, schemeEnd, scheme == "digest"
		}
	}
	return pos, 0, false
}

func (c *kvScanCache) scanDigestAuthValue(pos int) (int, bool) {
	s := c.s
	p, lastEnd := pos, 0
	for p < len(s) {
		nameStart := p
		for p < len(s) && strings.IndexByte("= \t\r\n,;\"'{}[]", s[p]) < 0 {
			p++
		}
		if p == nameStart {
			break
		}
		for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
			p++
		}
		if p >= len(s) || s[p] != '=' {
			break
		}
		p++
		for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
			p++
		}
		if p >= len(s) {
			break
		}
		if qEnd, isQuoted, ok := scanQuotedCredValue(s, p); isQuoted {
			if !ok {
				return scanUnclosedQuotedCredEnd(s, p), true
			}
			p = qEnd
		} else if uEnd, ok := c.scanUnquotedCredValue(p, false); ok {
			p = uEnd
		} else {
			break
		}
		lastEnd = p
		for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
			p++
		}
		if p < len(s) && s[p] == ',' {
			p++
			for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
				p++
			}
			continue
		}
		break
	}
	if lastEnd > 0 {
		return lastEnd, true
	}
	return 0, false
}

func countBacktickRun(s string, pos int) int {
	n := 0
	for pos+n < len(s) && s[pos+n] == '`' {
		n++
	}
	return n
}

// tickScan is the code-span state of a line scanned up to next.
type tickScan struct {
	pos, next, openLen, opener int
}

// unclosedBacktickLen returns the length and position of the backtick run that opens the code span
// around pos on its line, resuming from the previous call so a long line is scanned once.
func (c *kvScanCache) unclosedBacktickLen(pos int) (openLen, opener int) {
	s, t := c.s, c.ticks
	if pos < t.pos {
		lineStart := strings.LastIndexAny(s[:pos], "\r\n") + 1
		t = tickScan{next: lineStart}
	}
	for t.next < pos {
		switch i := t.next; s[i] {
		case '\r', '\n':
			t.openLen = 0
			t.next++
		case '\\':
			t.next++
			// Outside a code span a backslash escapes the next byte, so \` is a literal backtick, not an opener.
			if t.openLen == 0 && t.next < len(s) && s[t.next] != '\r' && s[t.next] != '\n' {
				t.next++
			}
		case '`':
			run := countBacktickRun(s, i)
			switch t.openLen {
			case 0:
				t.openLen, t.opener = run, i
			case run:
				t.openLen = 0
			}
			t.next += run
		default:
			t.next++
		}
	}
	t.pos = pos
	c.ticks = t
	return t.openLen, t.opener
}

func (c *kvScanCache) scanUnquotedCredValue(pos int, allowSemicolon bool) (int, bool) {
	openTickLen, _ := c.unclosedBacktickLen(pos)
	return scanUnquotedTickedValue(c.s, pos, allowSemicolon, openTickLen)
}

func scanUnquotedTickedValue(s string, pos int, allowSemicolon bool, openTickLen int) (int, bool) {
	delims := " \t\n\r\f\v\"',;&}]"
	if allowSemicolon {
		// RFC 6265 permits '&', ']', and '}' inside unquoted Cookie/Set-Cookie values.
		delims = " \t\n\r\f\v\"',;"
	}
	end := pos
	for end < len(s) {
		if strings.HasPrefix(s[end:], redactedPlaceholder) {
			end += len(redactedPlaceholder)
			continue
		}
		if allowSemicolon && end > pos && s[end-1] == '=' {
			if qEnd, isQuoted, ok := scanQuotedCredValue(s, end); isQuoted {
				if !ok {
					return scanUnclosedQuotedCredEnd(s, end), true
				}
				end = qEnd
				continue
			}
		}
		if openTickLen > 0 && s[end] == '`' {
			run := countBacktickRun(s, end)
			if run == openTickLen {
				break
			}
			end += run
			continue
		}
		if allowSemicolon && s[end] == ';' {
			next := end + 1
			for next < len(s) && (s[next] == ' ' || s[next] == '\t') {
				next++
			}
			if next < len(s) && strings.IndexByte(delims, s[next]) < 0 {
				end = next
				continue
			}
		}
		if strings.IndexByte(delims, s[end]) >= 0 {
			break
		}
		end++
	}
	if end < len(s) && (s[end] == '"' || s[end] == '\'') {
		// the backslashes of an escaped quote belong to the enclosing string
		end = pos + len(strings.TrimRight(s[pos:end], "\\"))
	}
	if end == pos {
		return 0, false
	}
	switch s[pos:end] {
	case "true", "false", "null":
		return 0, false
	}
	return end, true
}

// scanQuotedCredValue matches a quoted value with arbitrary backslash-escaping depth
// (e.g., "...", \"...\", \\"...", \\\"...\\\"). At JSON nesting depth m, the delimiter
// uses D = 2^m - 1 backslashes and each literal backslash doubles to 2(D+1) backslashes,
// so a closing quote has k >= D backslashes with (k - D) % (2*(D+1)) == 0.
func scanQuotedCredValue(s string, start int) (end int, isQuoted, ok bool) {
	nSlash := 0
	for start+nSlash < len(s) && s[start+nSlash] == '\\' {
		nSlash++
	}
	qIdx := start + nSlash
	if qIdx >= len(s) || (s[qIdx] != '"' && s[qIdx] != '\'' && (nSlash != 0 || s[qIdx] != '`')) {
		return 0, false, false
	}
	quote := s[qIdx]
	if quote == '`' && nSlash == 0 {
		openLen := countBacktickRun(s, qIdx)
		for i := qIdx + openLen; i < len(s); {
			if s[i] == '`' {
				run := countBacktickRun(s, i)
				if run == openLen {
					return i + run, true, true
				}
				i += run
				continue
			}
			i++
		}
		return 0, true, false
	}
	step := 2 * (nSlash + 1)
	for i := qIdx + 1; i < len(s); {
		if s[i] == '\\' {
			bs := 0
			for i+bs < len(s) && s[i+bs] == '\\' {
				bs++
			}
			i += bs
			if i < len(s) && s[i] == quote {
				if bs >= nSlash && (bs-nSlash)%step == 0 {
					return i + 1, true, true
				}
				i++
			}
			continue
		}
		if s[i] == quote && nSlash == 0 {
			return i + 1, true, true
		}
		i++
	}
	return 0, true, false
}

func scanUnclosedQuotedCredEnd(s string, pos int) int {
	nSlash := 0
	for pos+nSlash < len(s) && s[pos+nSlash] == '\\' {
		nSlash++
	}
	qIdx := pos + nSlash
	quote := s[qIdx]
	for i := qIdx + 1; i < len(s); {
		if s[i] == '\r' || s[i] == '\n' {
			return i
		}
		if nSlash > 0 && s[i] == '\\' {
			bs := 0
			for i+bs < len(s) && s[i+bs] == '\\' {
				bs++
			}
			if i+bs < len(s) && s[i+bs] == quote && (bs < nSlash || bs%2 == 0) {
				if bs%2 == 1 {
					return i + bs - 1
				}
				return i + bs
			}
			i += bs
			continue
		}
		if nSlash > 0 && s[i] == quote {
			return i
		}
		i++
	}
	return len(s)
}

func redactValue(v any, forceRedact bool) any {
	switch x := v.(type) {
	case string:
		if forceRedact {
			return redactedPlaceholder
		}
		return RedactString(x)
	case json.Number:
		if forceRedact {
			return redactedPlaceholder
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = redactValue(elem, forceRedact)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			cleanKey := sanitizeUTF8(k)
			redactedKey := RedactString(cleanKey)
			if _, exists := out[redactedKey]; exists {
				continue
			}
			if num, isNum := x[k].(json.Number); isNum {
				if !isMetadataNumericKey(cleanKey) && (forceRedact || isSensitiveKey(cleanKey)) {
					out[redactedKey] = redactedPlaceholder
				} else {
					out[redactedKey] = num
				}
				continue
			}
			childForce := forceRedact || isSensitiveContainerKey(cleanKey) || isSensitiveKey(cleanKey)
			out[redactedKey] = redactValue(x[k], childForce)
		}
		return out
	default:
		return v
	}
}

func isMetadataNumericKey(key string) bool {
	joined, _ := splitKey(key)
	return metadataNumericKeys[joined]
}

func isSensitiveKey(key string) bool {
	joined, segs := splitKey(key)
	if sensitiveNormalizedKeys[joined] {
		return true
	}
	n := len(segs)
	if n == 0 {
		return false
	}
	if sensitiveKeySegments[segs[n-1]] {
		return true
	}
	if n >= 2 && sensitiveTwoSegmentSuffixes[segs[n-2]+segs[n-1]] {
		return true
	}
	return false
}

func isSensitiveContainerKey(key string) bool {
	joined, _ := splitKey(key)
	return sensitiveContainerKeys[joined]
}

func splitKey(key string) (joined string, segments []string) {
	var buf strings.Builder
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			s := cur.String()
			segments = append(segments, s)
			buf.WriteString(s)
			cur.Reset()
		}
	}
	var prevLower bool
	for _, r := range key {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			prevLower = false
			continue
		}
		if unicode.IsUpper(r) && prevLower {
			flush()
		}
		cur.WriteRune(unicode.ToLower(r))
		prevLower = unicode.IsLower(r) || unicode.IsDigit(r)
	}
	flush()
	return buf.String(), segments
}

func sanitizeUTF8(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}

func sanitizeUTF8ForRedaction(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, " "), "\x00", " ")
}

func sanitizeUTF8Ptr(p *string) *string {
	if p == nil {
		return nil
	}
	s := sanitizeUTF8(*p)
	return &s
}

const (
	pgNumericMaxIntDigits = 131072
	pgNumericMaxScale     = 16383
)

func validatePGNumericValues(v any) error {
	switch x := v.(type) {
	case json.Number:
		if !fitsPGNumeric(x) {
			return fmt.Errorf("%w: error_context numeric value out of range", ErrValidation)
		}
	case []any:
		for _, elem := range x {
			if err := validatePGNumericValues(elem); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, elem := range x {
			if err := validatePGNumericValues(elem); err != nil {
				return err
			}
		}
	}
	return nil
}

func fitsPGNumeric(n json.Number) bool {
	s, _ := strings.CutPrefix(string(n), "-")
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	intPart, rest := s[:i], s[i:]
	frac := ""
	if strings.HasPrefix(rest, ".") {
		j := 1
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		frac, rest = rest[1:j], rest[j:]
	}
	var exp int64
	if rest != "" {
		if rest[0] != 'e' && rest[0] != 'E' {
			return false
		}
		var err error
		if exp, err = strconv.ParseInt(rest[1:], 10, 64); err != nil {
			return false
		}
	}
	if intPart == "" || exp > math.MaxInt32/2 || exp < -math.MaxInt32/2 || int64(len(frac))-exp > pgNumericMaxScale {
		return false
	}
	digit := func(k int) byte {
		if k < len(intPart) {
			return intPart[k]
		}
		return frac[k-len(intPart)]
	}
	total := len(intPart) + len(frac)
	first := 0
	for first < total && digit(first) == '0' {
		first++
	}
	if first == total {
		return true
	}
	sigExp := int64(len(intPart)-1-first) + exp
	return sigExp+1 <= pgNumericMaxIntDigits
}
