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
// It is idempotent: scrubTelemetryText(scrubTelemetryText(s)) == scrubTelemetryText(s).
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
				span := scanSecretSpan(s, valStart, true)
				if span.alreadyRedacted {
					if wrote {
						out.WriteString(s[i:span.end])
					}
					i = span.end
					continue
				}
				if !wrote {
					out.Grow(len(s) + 16)
					out.WriteString(s[:i])
					wrote = true
				}
				out.WriteString(s[i : valStart+span.openQuoteLen])
				out.WriteString(telemetryRedactedPlaceholder)
				if span.closeQuote != 0 {
					out.WriteByte(span.closeQuote)
				}
				i = span.end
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
			span := scanSecretSpan(s, valStart, false)
			if span.end > valStart {
				if span.alreadyRedacted {
					if wrote {
						out.WriteString(s[i:span.end])
					}
					i = span.end
					continue
				}
				if !wrote {
					out.Grow(len(s) + 16)
					out.WriteString(s[:i])
					wrote = true
				}
				out.WriteString(s[i : valStart+span.openQuoteLen])
				out.WriteString(telemetryRedactedPlaceholder)
				if span.closeQuote != 0 {
					out.WriteByte(span.closeQuote)
				}
				i = span.end
				continue
			}
		}

		// 3. Common API key prefixes (case-sensitive at word boundary).
		if isTokenStartBoundary(s, i) {
			if pLen := matchSensitiveKeyPrefix(s, i); pLen > 0 {
				valStart := i + pLen
				span := scanSecretSpan(s, valStart, false)
				if span.end > valStart {
					if span.alreadyRedacted {
						if wrote {
							out.WriteString(s[i:span.end])
						}
						i = span.end
						continue
					}
					if !wrote {
						out.Grow(len(s) + 16)
						out.WriteString(s[:i])
						wrote = true
					}
					out.WriteString(s[i : valStart+span.openQuoteLen])
					out.WriteString(telemetryRedactedPlaceholder)
					if span.closeQuote != 0 {
						out.WriteByte(span.closeQuote)
					}
					i = span.end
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

type secretSpan struct {
	end             int
	openQuoteLen    int
	closeQuote      byte
	alreadyRedacted bool
}

// scanSecretSpan locates the secret value starting at start.
// Quoted values ('...' or "...") are scanned to their matching unescaped
// closing quote so spaces and punctuation inside quoted secrets cannot leak;
// recognizing an existing [REDACTED] placeholder keeps scrubbing idempotent
// despite ']' terminating unquoted values.
func scanSecretSpan(s string, start int, isQuery bool) secretSpan {
	if start < len(s) && (s[start] == '"' || s[start] == '\'') {
		quote := s[start]
		j := start + 1
		for j < len(s) {
			if s[j] == '\\' && j+1 < len(s) && (s[j+1] == quote || s[j+1] == '\\') {
				j += 2
				continue
			}
			if s[j] == quote {
				inner := s[start+1 : j]
				return secretSpan{
					end:             j + 1,
					openQuoteLen:    1,
					closeQuote:      quote,
					alreadyRedacted: inner == "" || inner == telemetryRedactedPlaceholder,
				}
			}
			j++
		}
		// Unclosed quote: redact through end of string so no tail leaks.
		inner := s[start+1:]
		return secretSpan{
			end:             len(s),
			openQuoteLen:    1,
			alreadyRedacted: inner == telemetryRedactedPlaceholder,
		}
	}

	scanFrom := start
	if strings.HasPrefix(s[scanFrom:], telemetryRedactedPlaceholder) {
		after := scanFrom + len(telemetryRedactedPlaceholder)
		if after == len(s) || isSecretValueTerminator(s[after], isQuery) {
			return secretSpan{
				end:             after,
				alreadyRedacted: true,
			}
		}
		// Consume leading [REDACTED] placeholders so trailing unredacted bytes
		// (e.g. "token=[REDACTED]secret") do not stop at the placeholder's ']'.
		for strings.HasPrefix(s[scanFrom:], telemetryRedactedPlaceholder) {
			scanFrom += len(telemetryRedactedPlaceholder)
		}
	}

	return secretSpan{
		end: scanSecretValueEnd(s, scanFrom, isQuery),
	}
}

func isSecretValueTerminator(c byte, isQuery bool) bool {
	if c <= ' ' || c == '"' || c == '\'' || c == ')' || c == ']' || c == '}' || c == '>' || c == ',' || c == ';' {
		return true
	}
	return isQuery && (c == '&' || c == '#')
}

func scanSecretValueEnd(s string, start int, isQuery bool) int {
	i := start
	for i < len(s) {
		if isSecretValueTerminator(s[i], isQuery) {
			break
		}
		i++
	}
	return i
}
