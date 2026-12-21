package fwlog

import "strings"

const redactedValue = "[REDACTED]"

// sensitiveKeySubstrings matches attribute keys case-insensitively.
// Top-level correlation metadata fields (requestId, sessionId, route,
// buildHash) are written separately and never passed through this check.
var sensitiveKeySubstrings = [...]string{
	"password",
	"passwd",
	"secret",
	"token",
	"api_key",
	"apikey",
	"authorization",
	"cookie",
	"set-cookie",
	"session_id",
	"credit_card",
	"ssn",
}

// apiKeyPrefixes matches known secret/token prefixes case-sensitively when
// preceded by start-of-string or a non-alphanumeric boundary.
var apiKeyPrefixes = [...]string{
	"pk_live_",
	"whsec_",
	"glpat-",
	"xoxb-",
	"xoxa-",
	"ghp_",
	"AKIA",
	"ASIA",
	"AIza",
	"sk-",
	"sk_",
	"rk_",
}

// sensitiveQueryParams matches URL query parameter names case-insensitively.
var sensitiveQueryParams = [...]string{
	"access_token",
	"refresh_token",
	"id_token",
	"api_key",
	"apikey",
	"password",
	"passwd",
	"secret",
	"token",
	"code",
	"key",
}

const minAPIKeyBodyLen = 4

// isSensitiveKey reports whether key matches any sensitive attribute substring
// (case-insensitive, zero regex).
func isSensitiveKey(key string) bool {
	if key == "" {
		return false
	}
	lower := asciiLower(key)
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// asciiLower lowercases ASCII A-Z without allocating when already lowercase.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			b := make([]byte, len(s))
			copy(b, s[:i])
			for j := i; j < len(s); j++ {
				cj := s[j]
				if cj >= 'A' && cj <= 'Z' {
					cj += 'a' - 'A'
				}
				b[j] = cj
			}
			return string(b)
		}
	}
	return s
}

func isASCIIAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isTokenChar(c byte) bool {
	return isASCIIAlphaNum(c) || c == '-' || c == '_' || c == '.' || c == '+' || c == '/' || c == '=' || c == ':'
}

func isAuthTokenEnd(c byte) bool {
	return c <= ' ' || c == '"' || c == '\'' || c == ',' || c == ';' ||
		c == ')' || c == ']' || c == '}' || c == '<' || c == '>'
}

func isQueryValueEnd(c byte) bool {
	return c <= ' ' || c == '&' || c == '#' || c == '"' || c == '\'' ||
		c == ')' || c == ']' || c == '}' || c == '<' || c == '>'
}

func hasPrefixFold(s string, pos int, prefix string) bool {
	if pos+len(prefix) > len(s) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[pos+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca := a[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if ca != b[i] {
			return false
		}
	}
	return true
}

func isSensitiveQueryParam(name string) bool {
	for _, p := range sensitiveQueryParams {
		if equalFoldASCII(name, p) {
			return true
		}
	}
	return false
}

// isLikelyBasicToken avoids false positives on lowercase prose like
// "basic auth mode" while catching base64 credentials, header values, and
// capitalized "Basic <token>" schemes.
func isLikelyBasicToken(s string, schemeStart, valStart, valEnd int) bool {
	if s[schemeStart] == 'B' {
		return true
	}
	// Preceded by ':' or '=' (e.g. "authorization: basic abc")
	if schemeStart > 0 {
		j := schemeStart - 1
		for j > 0 && (s[j] == ' ' || s[j] == '\t') {
			j--
		}
		if s[j] == ':' || s[j] == '=' {
			return true
		}
	}
	val := s[valStart:valEnd]
	if len(val) >= 8 {
		return true
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '=' || c == '+' || c == '/' || c == ':' {
			return true
		}
	}
	return false
}

// matchAuthScheme checks for "Bearer <token>" or "Basic <token>" at i.
// Returns (valStart, valEnd, ok) for the token span to replace.
func isAlreadyRedactedAt(s string, valStart int, isEnd func(byte) bool) bool {
	if !strings.HasPrefix(s[valStart:], redactedValue) {
		return false
	}
	after := valStart + len(redactedValue)
	return after == len(s) || isEnd(s[after])
}

func matchAuthScheme(s string, i int) (int, int, bool) {
	if i > 0 {
		prev := s[i-1]
		if isASCIIAlphaNum(prev) || prev == '_' {
			return 0, 0, false
		}
	}
	var schemeLen int
	isBasic := false
	switch {
	case hasPrefixFold(s, i, "bearer"):
		schemeLen = 6
	case hasPrefixFold(s, i, "basic"):
		schemeLen = 5
		isBasic = true
	default:
		return 0, 0, false
	}
	j := i + schemeLen
	if j >= len(s) || (s[j] != ' ' && s[j] != '\t') {
		return 0, 0, false
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	valStart := j
	for j < len(s) && !isAuthTokenEnd(s[j]) {
		j++
	}
	valEnd := j
	if valEnd <= valStart {
		return 0, 0, false
	}
	if isAlreadyRedactedAt(s, valStart, isAuthTokenEnd) {
		return 0, 0, false
	}
	if isBasic && !isLikelyBasicToken(s, i, valStart, valEnd) {
		return 0, 0, false
	}
	return valStart, valEnd, true
}

// matchAPIKeyPrefix checks for a known secret prefix at i followed by at least
// minAPIKeyBodyLen token characters. Returns (end, ok).
func matchAPIKeyPrefix(s string, i int) (int, bool) {
	if i > 0 && isASCIIAlphaNum(s[i-1]) {
		return 0, false
	}
	for _, pfx := range apiKeyPrefixes {
		if len(s)-i < len(pfx)+minAPIKeyBodyLen {
			continue
		}
		if s[i:i+len(pfx)] != pfx {
			continue
		}
		j := i + len(pfx)
		for j < len(s) && isTokenChar(s[j]) {
			j++
		}
		if j-(i+len(pfx)) >= minAPIKeyBodyLen {
			return j, true
		}
	}
	return 0, false
}

// matchSensitiveQueryParam checks for "?name=val" or "&name=val" at i.
// Returns (valStart, valEnd, ok) for the parameter value span to replace.
func matchSensitiveQueryParam(s string, i int) (int, int, bool) {
	c := s[i]
	if c != '?' && c != '&' {
		return 0, 0, false
	}
	nameStart := i + 1
	eq := nameStart
	for eq < len(s) {
		ch := s[eq]
		if ch == '=' {
			break
		}
		if !isASCIIAlphaNum(ch) && ch != '_' && ch != '-' {
			return 0, 0, false
		}
		eq++
	}
	if eq >= len(s) || s[eq] != '=' || eq == nameStart {
		return 0, 0, false
	}
	if !isSensitiveQueryParam(s[nameStart:eq]) {
		return 0, 0, false
	}
	valStart := eq + 1
	valEnd := valStart
	for valEnd < len(s) && !isQueryValueEnd(s[valEnd]) {
		valEnd++
	}
	if valEnd <= valStart || isAlreadyRedactedAt(s, valStart, isQueryValueEnd) {
		return 0, 0, false
	}
	return valStart, valEnd, true
}

// redactString scrubs auth tokens, known API key prefixes, and sensitive URL
// query parameter values from s without using regular expressions.
// It returns s unchanged with zero allocations when no sensitive patterns match.
func redactString(s string) string {
	if len(s) < 6 {
		return s
	}
	var b strings.Builder
	written := 0
	for i := 0; i < len(s); {
		ch := s[i]

		// URL query parameter check.
		if ch == '?' || ch == '&' {
			if vs, ve, ok := matchSensitiveQueryParam(s, i); ok {
				if written == 0 {
					b.Grow(len(s) + len(redactedValue))
				}
				b.WriteString(s[written:vs])
				b.WriteString(redactedValue)
				written = ve
				i = ve
				continue
			}
		}

		// Auth scheme check (Bearer / Basic).
		if ch == 'B' || ch == 'b' {
			if vs, ve, ok := matchAuthScheme(s, i); ok {
				if written == 0 {
					b.Grow(len(s) + len(redactedValue))
				}
				b.WriteString(s[written:vs])
				b.WriteString(redactedValue)
				written = ve
				i = ve
				continue
			}
		}

		// Known API key prefix check.
		if ch == 's' || ch == 'r' || ch == 'p' || ch == 'w' || ch == 'x' || ch == 'g' || ch == 'A' {
			if end, ok := matchAPIKeyPrefix(s, i); ok {
				if written == 0 {
					b.Grow(len(s))
				}
				b.WriteString(s[written:i])
				b.WriteString(redactedValue)
				written = end
				i = end
				continue
			}
		}

		i++
	}
	if written == 0 {
		return s
	}
	b.WriteString(s[written:])
	return b.String()
}

// RedactValue applies the same rules fwlog uses for log attributes to one key and value:
// a value whose key names a secret (password, token, cookie and the like) becomes
// "[REDACTED]", and any other value has bearer tokens, known API-key prefixes and
// sensitive URL query parameters scrubbed. Debug tooling such as devtools.Break uses it
// so a captured field never carries more than a log line would.
func RedactValue(key, value string) string {
	if isSensitiveKey(key) {
		return redactedValue
	}
	return redactString(value)
}
