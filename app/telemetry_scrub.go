package app

import "strings"

const telemetryRedactedPlaceholder = "[REDACTED]"

var sensitiveTelemetryQueryKeys = [...]string{
	"access_token=",
	"api_key=",
	"password=",
	"secret=",
	"token=",
	"code=",
}

var sensitiveTelemetryKeyPrefixes = [...]string{
	"sk-",
	"sk_",
	"AKIA",
	"AIza",
	"ghp_",
}

// scrubTelemetryText redacts sensitive URL query parameters and common
// bearer/API-key token patterns from client telemetry beacon strings using
// zero-regex byte scanning (keeping Wasm size tiny and wasm-deps clean).
func scrubTelemetryText(s string) string {
	if s == "" {
		return s
	}
	var out strings.Builder
	wrote := false
	i := 0
	for i < len(s) {
		// 1. Sensitive URL query parameters (case-insensitive key at boundary).
		if isQueryParamBoundary(s, i) {
			if keyLen := matchSensitiveQueryKey(s, i); keyLen > 0 {
				valStart := i + keyLen
				valEnd := scanSecretValueEnd(s, valStart, true)
				if !wrote {
					out.Grow(len(s) + 16)
					out.WriteString(s[:i])
					wrote = true
				}
				out.WriteString(s[i:valStart])
				out.WriteString(telemetryRedactedPlaceholder)
				i = valEnd
				continue
			}
		}

		// 2. Bearer tokens (case-insensitive "Bearer " at word boundary).
		if isTokenStartBoundary(s, i) && hasPrefixFoldASCII(s, i, "bearer ") {
			valStart := i + len("bearer ")
			// Skip extra spaces after Bearer.
			for valStart < len(s) && s[valStart] == ' ' {
				valStart++
			}
			valEnd := scanSecretValueEnd(s, valStart, false)
			if valEnd > valStart {
				if !wrote {
					out.Grow(len(s) + 16)
					out.WriteString(s[:i])
					wrote = true
				}
				out.WriteString(s[i:valStart])
				out.WriteString(telemetryRedactedPlaceholder)
				i = valEnd
				continue
			}
		}

		// 3. Common API key prefixes (case-sensitive at word boundary).
		if isTokenStartBoundary(s, i) {
			if pLen := matchSensitiveKeyPrefix(s, i); pLen > 0 {
				valStart := i + pLen
				valEnd := scanSecretValueEnd(s, valStart, false)
				if valEnd > valStart {
					if !wrote {
						out.Grow(len(s) + 16)
						out.WriteString(s[:i])
						wrote = true
					}
					out.WriteString(s[i:valStart])
					out.WriteString(telemetryRedactedPlaceholder)
					i = valEnd
					continue
				}
			}
		}

		if wrote {
			out.WriteByte(s[i])
		}
		i++
	}
	if !wrote {
		return s
	}
	return out.String()
}

func isQueryParamBoundary(s string, i int) bool {
	if i == 0 {
		return true
	}
	switch s[i-1] {
	case '?', '&', ';', ' ', '\t', '\n', '\r', '"', '\'', '(', '[', '{', '<':
		return true
	default:
		return false
	}
}

func isTokenStartBoundary(s string, i int) bool {
	if i == 0 {
		return true
	}
	c := s[i-1]
	return !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_')
}

func matchSensitiveQueryKey(s string, i int) int {
	for _, key := range sensitiveTelemetryQueryKeys {
		if hasPrefixFoldASCII(s, i, key) {
			return len(key)
		}
	}
	return 0
}

func matchSensitiveKeyPrefix(s string, i int) int {
	rem := s[i:]
	for _, p := range sensitiveTelemetryKeyPrefixes {
		if strings.HasPrefix(rem, p) {
			return len(p)
		}
	}
	return 0
}

func hasPrefixFoldASCII(s string, i int, lowerPrefix string) bool {
	if i+len(lowerPrefix) > len(s) {
		return false
	}
	for j := 0; j < len(lowerPrefix); j++ {
		c := s[i+j]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[j] {
			return false
		}
	}
	return true
}

func scanSecretValueEnd(s string, start int, isQuery bool) int {
	i := start
	for i < len(s) {
		c := s[i]
		if c <= ' ' || c == '"' || c == '\'' || c == ')' || c == ']' || c == '}' || c == '>' || c == ',' || c == ';' {
			break
		}
		if isQuery && (c == '&' || c == '#') {
			break
		}
		i++
	}
	return i
}
