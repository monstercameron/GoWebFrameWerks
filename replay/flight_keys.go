package replay

import (
	"strings"
)

func percentDecodeWithMap(s string) (decoded string, origStart []int, origEnd []int, changed bool) {
	if strings.IndexByte(s, '%') < 0 {
		return s, nil, nil, false
	}
	var b strings.Builder
	b.Grow(len(s))
	origStart = make([]int, 0, len(s))
	origEnd = make([]int, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] == '%' && i+2 < len(s) {
			if hi, ok1 := fromHexDigit(s[i+1]); ok1 {
				if lo, ok2 := fromHexDigit(s[i+2]); ok2 {
					b.WriteByte((hi << 4) | lo)
					origStart = append(origStart, i)
					origEnd = append(origEnd, i+3)
					i += 3
					changed = true
					continue
				}
			}
		}
		b.WriteByte(s[i])
		origStart = append(origStart, i)
		origEnd = append(origEnd, i+1)
		i++
	}
	if !changed {
		return s, nil, nil, false
	}
	return b.String(), origStart, origEnd, true
}

func percentDecodeSimple(s string) string {
	d, _, _, changed := percentDecodeWithMap(s)
	if !changed {
		return s
	}
	return d
}

func fromHexDigit(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

var tokenPrefixes = []string{
	"sk_",
	"sk-",
	"rk_",
	"whsec_",
	"ghp_",
	"gho_",
	"ghu_",
	"ghs_",
	"ghr_",
	"github_pat_",
	"xoxb-",
	"xoxp-",
	"xoxa-",
	"glpat-",
	"AKIA",
	"ASIA",
	"AIza",
}

var sensitiveKeySubstrings = []string{
	"password",
	"passwd",
	"passphrase",
	"secret",
	"token",
	"api_key",
	"apikey",
	"api-key",
	"private_key",
	"privatekey",
	"private-key",
	"access_key",
	"accesskey",
	"access-key",
	"authorization",
	"credential",
	"jwt",
	"session_id",
	"sessionid",
	"session-id",
}

var sensitiveKeyExactTokens = []string{
	"pwd",
	"auth",
	"pass",
}

func isSensitiveKeyName(key string, p RedactPolicy) bool {
	if key == "" {
		return false
	}
	decoded := percentDecodeSimple(key)
	lower := strings.ToLower(strings.TrimSpace(decoded))
	if lower == "" {
		return false
	}
	if p.RedactTokens {
		for _, sub := range sensitiveKeySubstrings {
			if strings.Contains(lower, sub) {
				return true
			}
		}
		for _, tok := range sensitiveKeyExactTokens {
			if hasKeySegment(lower, tok) {
				return true
			}
		}
	}
	for _, rawPat := range p.RedactSelectors {
		pat := strings.ToLower(strings.TrimSpace(rawPat))
		if pat == "" || pat[0] == '[' || pat[0] == '#' || pat[0] == '.' {
			continue
		}
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func hasKeySegment(s, tok string) bool {
	idx := 0
	for idx <= len(s)-len(tok) {
		rel := strings.Index(s[idx:], tok)
		if rel < 0 {
			return false
		}
		pos := idx + rel
		end := pos + len(tok)
		leftOK := pos == 0 || s[pos-1] == '_' || s[pos-1] == '-' || s[pos-1] == '.'
		rightOK := end == len(s) || s[end] == '_' || s[end] == '-' || s[end] == '.'
		if leftOK && rightOK {
			return true
		}
		idx = pos + 1
	}
	return false
}
