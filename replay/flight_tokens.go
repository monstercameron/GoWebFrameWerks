package replay

import (
	"strings"
)

func findURLQueryFragmentSpans(s string, p RedactPolicy) []textSpan {
	if strings.IndexByte(s, '=') < 0 {
		return nil
	}
	var spans []textSpan
	for i := 0; i < len(s); i++ {
		if s[i] != '?' && s[i] != '#' {
			continue
		}
		pos := i + 1
		for pos < len(s) {
			if isURLQueryStopChar(s[pos]) || s[pos] == '#' {
				break
			}
			pairStart := pos
			eqPos := -1
			for pos < len(s) && s[pos] != '&' && s[pos] != '#' && !isURLQueryStopChar(s[pos]) {
				if s[pos] == '=' && eqPos < 0 {
					eqPos = pos
				}
				pos++
			}
			if eqPos > pairStart {
				keyRaw := s[pairStart:eqPos]
				valStart := eqPos + 1
				if strings.HasPrefix(s[valStart:], redactedPlaceholder) {
					pos = valStart + len(redactedPlaceholder)
					if pos < len(s) && s[pos] == '&' {
						pos++
						continue
					}
					break
				}
				valEnd := pos
				if valEnd > valStart && isSensitiveKeyName(keyRaw, p) {
					spans = append(spans, textSpan{start: valStart, end: valEnd})
				}
			}
			if pos < len(s) && s[pos] == '&' {
				pos++
				continue
			}
			break
		}
	}
	return spans
}

func isURLQueryStopChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return true
	}
	switch c {
	case '"', '\'', ')', ']', '}', '<', '>', ';', ',':
		return true
	default:
		return false
	}
}

func findKeyValueSecretSpans(s string, p RedactPolicy) []textSpan {
	var spans []textSpan
	for i := 0; i < len(s); {
		// 1. JSON / JS object quoted key-value: "access_token": "secret" or 'access_token': 'secret'
		if s[i] == '"' || s[i] == '\'' {
			quote := s[i]
			kEnd, ok := scanQuotedEnd(s, i, quote)
			if ok && kEnd > i+1 && kEnd-(i+1) <= 64 {
				j := kEnd + 1
				for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
					j++
				}
				if j < len(s) && s[j] == ':' {
					j++
					for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
						j++
					}
					key := s[i+1 : kEnd]
					if j < len(s) && (s[j] == '"' || s[j] == '\'') && isSensitiveKeyName(key, p) {
						vQuote := s[j]
						vEnd, vOK := scanQuotedEnd(s, j, vQuote)
						if vOK {
							if vEnd > j+1 && s[j+1:vEnd] != redactedPlaceholder {
								spans = append(spans, textSpan{start: j + 1, end: vEnd})
							}
							i = vEnd + 1
							continue
						}
					}
				}
			}
			i++
			continue
		}

		// 2. Unquoted key=value / key="value" / key='value'
		if isKeyChar(s[i]) && (i == 0 || !isKeyChar(s[i-1])) {
			kEnd := i
			for kEnd < len(s) && isKeyChar(s[kEnd]) {
				kEnd++
			}
			if kEnd < len(s) && s[kEnd] == '=' && isSensitiveKeyName(s[i:kEnd], p) {
				vStart := kEnd + 1
				if vStart < len(s) && (s[vStart] == '"' || s[vStart] == '\'') {
					vEnd, vOK := scanQuotedEnd(s, vStart, s[vStart])
					if vOK {
						if vEnd > vStart+1 && s[vStart+1:vEnd] != redactedPlaceholder {
							spans = append(spans, textSpan{start: vStart + 1, end: vEnd})
						}
						i = vEnd + 1
						continue
					}
				} else if strings.HasPrefix(s[vStart:], redactedPlaceholder) {
					i = vStart + len(redactedPlaceholder)
					continue
				} else {
					vEnd := vStart
					for vEnd < len(s) && !isKVValueStopChar(s[vEnd]) {
						vEnd++
					}
					if vEnd > vStart {
						spans = append(spans, textSpan{start: vStart, end: vEnd})
					}
					i = vEnd
					continue
				}
			}
			i = kEnd
			continue
		}

		i++
	}
	return spans
}

func scanQuotedEnd(s string, openIdx int, quote byte) (int, bool) {
	for j := openIdx + 1; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == quote {
			return j, true
		}
		if s[j] == '\n' || s[j] == '\r' {
			return 0, false
		}
	}
	return 0, false
}

func isKeyChar(c byte) bool {
	return isAlphaNum(c) || c == '_' || c == '-' || c == '.'
}

func isKVValueStopChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return true
	}
	switch c {
	case '&', '#', ';', ',', ')', ']', '}', '<', '>', '"', '\'':
		return true
	default:
		return false
	}
}

func findTokenSpans(s string) []textSpan {
	var spans []textSpan
	for i := 0; i < len(s); {
		if !atWordBoundary(s, i) {
			i++
			continue
		}

		// 1. Bearer <token> or Basic <token>
		if end, ok := matchAuthSchemeToken(s, i); ok {
			spans = append(spans, textSpan{start: i, end: end})
			i = end
			continue
		}

		// 2. JWT: eyJ<b64url>.<b64url>.<b64url>
		if end, ok := matchJWT(s, i); ok {
			spans = append(spans, textSpan{start: i, end: end})
			i = end
			continue
		}

		// 3. Prefixed API keys/tokens (sk_..., sk-..., rk_..., whsec_..., ghp_..., AKIA..., etc.)
		if end, ok := matchPrefixedToken(s, i); ok {
			spans = append(spans, textSpan{start: i, end: end})
			i = end
			continue
		}

		i++
	}
	return spans
}

func matchAuthSchemeToken(s string, i int) (int, bool) {
	var schemeLen int
	switch {
	case hasFoldPrefix(s[i:], "bearer"):
		schemeLen = 6
	case hasFoldPrefix(s[i:], "basic"):
		schemeLen = 5
	default:
		return 0, false
	}
	j := i + schemeLen
	if j >= len(s) || (s[j] != ' ' && s[j] != '\t') {
		return 0, false
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	tokStart := j
	if strings.HasPrefix(s[tokStart:], redactedPlaceholder) {
		return 0, false
	}
	for j < len(s) && isBearerTokenChar(s[j]) {
		j++
	}
	if j == tokStart {
		return 0, false
	}
	return j, true
}

func matchJWT(s string, i int) (int, bool) {
	if !strings.HasPrefix(s[i:], "eyJ") {
		return 0, false
	}
	j := i + 3
	for j < len(s) && isBase64URLChar(s[j]) {
		j++
	}
	if j >= len(s) || s[j] != '.' {
		return 0, false
	}
	j++
	seg2Start := j
	for j < len(s) && isBase64URLChar(s[j]) {
		j++
	}
	if j == seg2Start || j >= len(s) || s[j] != '.' {
		return 0, false
	}
	j++
	seg3Start := j
	for j < len(s) && isBase64URLChar(s[j]) {
		j++
	}
	if j == seg3Start {
		return 0, false
	}
	return j, true
}

func matchPrefixedToken(s string, i int) (int, bool) {
	rem := s[i:]
	for _, pref := range tokenPrefixes {
		if !strings.HasPrefix(rem, pref) {
			continue
		}
		bodyStart := i + len(pref)
		j := bodyStart
		for j < len(s) && isTokenBodyChar(s[j]) {
			j++
		}
		if j-bodyStart >= 6 {
			return j, true
		}
	}
	return 0, false
}
