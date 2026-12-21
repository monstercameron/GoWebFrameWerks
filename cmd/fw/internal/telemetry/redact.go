package telemetry

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// Redacted replaces every secret in telemetry output.
const Redacted = "[REDACTED]"

// sensitiveSubstrings names, case-insensitively, keys whose values are secrets.
// It is the union of the fwlog and replay lists plus the extra names that
// show up in HTTP traffic (cookie, csrf, xsrf, signature); redact_drift_test.go
// fails when either source list gains an entry this one lacks.
var sensitiveSubstrings = []string{
	"password", "passwd", "passphrase", "secret", "token",
	"api_key", "apikey", "api-key", "private_key", "privatekey", "private-key",
	"access_key", "accesskey", "access-key",
	"authorization", "credential", "jwt",
	"session_id", "sessionid", "session-id", "credit_card",
	"cookie", "set-cookie", "csrf", "xsrf", "signature", "ssn",
}

// sensitiveExact names keys that are secrets only when they are the whole key.
var sensitiveExact = []string{"pwd", "auth", "pass", "key", "sig", "code", "session", "sid"}

// apiKeyPrefixes begin well-known secret formats (fwlog and replay lists).
var apiKeyPrefixes = []string{
	"pk_live_", "whsec_", "glpat-", "xoxb-", "xoxa-", "xoxp-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_",
	"github_pat_", "AKIA", "ASIA", "AIza", "sk-", "sk_", "rk_",
}

// IsSensitiveName reports whether a header, query parameter or JSON key names a secret.
func IsSensitiveName(name string) bool {
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	for _, s := range sensitiveSubstrings {
		if strings.Contains(lower, s) {
			return true
		}
	}
	for _, s := range sensitiveExact {
		if lower == s {
			return true
		}
	}
	return strings.HasSuffix(lower, "_key") || strings.HasSuffix(lower, "-key")
}

var (
	// bearerRE matches an Authorization scheme and its credential.
	bearerRE = regexp.MustCompile(`(?i)\b(bearer|basic|token|digest|negotiate)\s+[A-Za-z0-9._~+/=:-]{6,}`)
	// jwtRE matches a JSON Web Token.
	jwtRE = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`)
	// prefixRE matches known API-key formats.
	prefixRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9])((?:pk_live_|whsec_|glpat-|xox[abp]-|gh[pousr]_|github_pat_|AKIA|ASIA|AIza|sk-|sk_|rk_)[A-Za-z0-9_-]{4,})`)
	// pairRE matches name=value, name: value and "name":"value" where the name is sensitive.
	pairRE = regexp.MustCompile(`(?i)(["']?)([A-Za-z0-9_.-]*(?:password|passwd|passphrase|secret|token|api[_-]?key|private[_-]?key|access[_-]?key|authorization|credential|jwt|session[_-]?id|cookie|csrf|xsrf|signature)[A-Za-z0-9_.-]*)(["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s&;,"'<>)\]}]+)`)
	// emailRE matches an email address.
	emailRE = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	// cardRE matches a payment-card-like digit run.
	cardRE = regexp.MustCompile(`\b(?:\d[ -]?){13,19}\b`)
)

// RedactText scrubs credentials from free text: authorization schemes, JWTs,
// known API-key formats, values of secret-named pairs and email addresses.
func RedactText(s string) string {
	if s == "" {
		return s
	}
	s = bearerRE.ReplaceAllStringFunc(s, func(m string) string {
		i := strings.IndexAny(m, " \t")
		return m[:i+1] + Redacted
	})
	s = jwtRE.ReplaceAllString(s, Redacted)
	s = prefixRE.ReplaceAllStringFunc(s, func(m string) string {
		sub := prefixRE.FindStringSubmatch(m)
		return strings.Replace(m, sub[1], Redacted, 1)
	})
	s = pairRE.ReplaceAllStringFunc(s, func(m string) string {
		sub := pairRE.FindStringSubmatch(m)
		if strings.HasPrefix(sub[4], Redacted) {
			return m
		}
		quote := ""
		if v := sub[4]; len(v) > 0 && (v[0] == '"' || v[0] == '\'') {
			quote = v[:1]
		}
		return sub[1] + sub[2] + sub[3] + quote + Redacted + quote
	})
	s = emailRE.ReplaceAllString(s, Redacted)
	s = cardRE.ReplaceAllStringFunc(s, func(m string) string {
		if looksLikeCard(m) {
			return Redacted
		}
		return m
	})
	return s
}

// looksLikeCard reports whether m is a payment-card number: 13 to 19 digits that
// pass the Luhn check, and either grouped by spaces or dashes or at least 15
// digits long, so a 13-digit millisecond timestamp is left alone.
func looksLikeCard(m string) bool {
	digits := make([]int, 0, len(m))
	grouped := false
	for i := 0; i < len(m); i++ {
		switch c := m[i]; {
		case c >= '0' && c <= '9':
			digits = append(digits, int(c-'0'))
		case c == ' ' || c == '-':
			grouped = true
		}
	}
	if len(digits) < 13 || len(digits) > 19 || (!grouped && len(digits) < 15) {
		return false
	}
	sum := 0
	for i := range digits {
		d := digits[len(digits)-1-i]
		if i%2 == 1 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// RedactURL removes credentials and sensitive query values from a URL. Query
// parameter names stay so a reader can see which ones were sent. A URL that
// does not parse is scrubbed as text.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return RedactText(raw)
	}
	if u.User != nil {
		u.User = nil
	}
	u.Fragment = ""
	if u.RawQuery != "" {
		parts := strings.Split(u.RawQuery, "&")
		for i, p := range parts {
			name, val, hasVal := strings.Cut(p, "=")
			dn, derr := url.QueryUnescape(name)
			if derr != nil {
				dn = name
			}
			switch {
			case !hasVal:
			case IsSensitiveName(dn):
				parts[i] = name + "=" + Redacted
			default:
				dv, verr := url.QueryUnescape(val)
				if verr != nil {
					dv = val
				}
				if red := RedactText(dv); red != dv {
					parts[i] = name + "=" + Redacted
				}
			}
		}
		u.RawQuery = strings.Join(parts, "&")
	}
	return strings.ReplaceAll(u.String(), "%5BREDACTED%5D", Redacted)
}

// RedactHeader returns the value to report for a header: the value itself
// unless the header names a secret or its value contains one.
func RedactHeader(name, value string) string {
	if IsSensitiveName(name) {
		return Redacted
	}
	return RedactText(value)
}

// RedactHeaders returns a copy of h with secrets replaced. Header names are kept.
func RedactHeaders(h map[string]string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = RedactHeader(k, v)
	}
	return out
}

// MaxBodyBytes bounds how much of a request or response body is kept.
const MaxBodyBytes = 8 << 10

// RedactBody scrubs a body and cuts it to MaxBodyBytes. A JSON body is parsed
// so values under secret-named keys are replaced whole; anything else, and a
// JSON body that fails to parse, goes through RedactText.
func RedactBody(body string) string {
	if body == "" {
		return ""
	}
	trimmed := strings.TrimSpace(body)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var v any
		if json.Unmarshal([]byte(trimmed), &v) == nil {
			if out, err := json.Marshal(redactJSON("", v)); err == nil {
				return Truncate(string(out), MaxBodyBytes)
			}
		}
	}
	return Truncate(RedactText(body), MaxBodyBytes)
}

func redactJSON(key string, v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			t[k] = redactJSON(k, child)
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = redactJSON(key, child)
		}
		return t
	case string:
		if IsSensitiveName(key) && key != "code" {
			return Redacted
		}
		return RedactText(t)
	case nil:
		return nil
	default:
		if IsSensitiveName(key) && key != "code" {
			return Redacted
		}
		return v
	}
}
