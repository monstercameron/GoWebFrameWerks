package replay

import (
	"slices"
	"strings"
)

// RedactPolicy controls PII and secret redaction for RedactString and FlightRecorder.
type RedactPolicy struct {
	// RedactSelectors lists case-insensitive selector or key patterns whose
	// non-empty values are completely replaced with "[REDACTED]".
	RedactSelectors []string
	// RedactEmails scrubs email addresses when true.
	RedactEmails bool
	// RedactTokens scrubs Bearer tokens, JWTs (eyJ...), and prefixed API tokens
	// (sk_..., ghp_..., etc.) when true.
	RedactTokens bool
	// RedactCardNumbers scrubs 13-19 digit payment-card sequences (with optional
	// spaces or dashes) when true.
	RedactCardNumbers bool
	// Custom is an optional user-supplied scrubber invoked with the field name
	// (selector, target, meta key, "error", or "") and value.
	Custom func(field, value string) string
}

// DefaultRedactPolicy returns the recommended production privacy redaction policy.
func DefaultRedactPolicy() RedactPolicy {
	return RedactPolicy{
		RedactSelectors: []string{
			`[type="password"]`,
			`[type='password']`,
			`[name="pwd"]`,
			`[name='pwd']`,
			`[data-fw-redact]`,
			`data-fw-redact`,
			`#password`,
			`#pwd`,
			`#token`,
			`#secret`,
			`password`,
			`passwd`,
			`passphrase`,
			`token`,
			`secret`,
		},
		RedactEmails:      true,
		RedactTokens:      true,
		RedactCardNumbers: true,
	}
}

func isZeroPolicy(p RedactPolicy) bool {
	return p.RedactSelectors == nil &&
		!p.RedactEmails &&
		!p.RedactTokens &&
		!p.RedactCardNumbers &&
		p.Custom == nil
}

// RedactString scrubs sensitive patterns from s according to p using pure-Go
// byte scanning with zero regexp dependency.
func RedactString(s string, p RedactPolicy) string {
	return redactField("", s, p)
}

func redactField(field, s string, p RedactPolicy) string {
	if s == "" {
		return ""
	}
	out := s
	// 1. Scrub raw URL query and fragment key=value pairs while '&' and '#'
	//    remain structural delimiters so percent-encoded '&' inside a secret
	//    value cannot truncate redaction.
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		out = applySpans(out, findURLQueryFragmentSpans(out, p))
	}
	// 2. Scrub tokens, key=value / JSON secrets, emails, and card numbers on raw text.
	if p.RedactTokens {
		out = applySpans(out, findTokenSpans(out))
	}
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		out = applySpans(out, findKeyValueSecretSpans(out, p))
	}
	if p.RedactEmails {
		out = applySpans(out, findEmailSpans(out))
	}
	if p.RedactCardNumbers {
		out = applySpans(out, findCardNumberSpans(out))
	}
	// 3. Percent-decode and re-scan when '%' is present, mapping matched decoded
	//    ranges back to original byte spans so encoded PII/secrets (%40, %20, etc.)
	//    are redacted without mangling unrelated percent escapes.
	if strings.IndexByte(out, '%') >= 0 {
		out = scrubPercentDecoded(out, p)
	}
	if p.Custom != nil {
		out = p.Custom(field, out)
	}
	return out
}

func matchesRedactSelector(candidate string, selectors []string) bool {
	if candidate == "" || len(selectors) == 0 {
		return false
	}
	lower := strings.ToLower(candidate)
	for _, rawPat := range selectors {
		pat := strings.ToLower(strings.TrimSpace(rawPat))
		if pat == "" {
			continue
		}
		if strings.Contains(lower, pat) {
			return true
		}
		// Match attribute selectors like [data-fw-redact] against [data-fw-redact="true"].
		if len(pat) > 2 && pat[0] == '[' && pat[len(pat)-1] == ']' && !strings.ContainsRune(pat, '=') {
			if strings.Contains(lower, pat[:len(pat)-1]+"=") {
				return true
			}
		}
	}
	return false
}

type textSpan struct {
	start int
	end   int
}

func applySpans(s string, spans []textSpan) string {
	if len(spans) == 0 {
		return s
	}
	if len(spans) > 1 {
		slices.SortFunc(spans, func(a, b textSpan) int {
			if a.start != b.start {
				if a.start < b.start {
					return -1
				}
				return 1
			}
			if a.end < b.end {
				return -1
			}
			if a.end > b.end {
				return 1
			}
			return 0
		})
	}

	merged := make([]textSpan, 0, len(spans))
	for _, sp := range spans {
		if sp.start < 0 {
			sp.start = 0
		}
		if sp.end > len(s) {
			sp.end = len(s)
		}
		if sp.end <= sp.start {
			continue
		}
		if len(merged) > 0 && sp.start < merged[len(merged)-1].end {
			if sp.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = sp.end
			}
			continue
		}
		merged = append(merged, sp)
	}
	if len(merged) == 0 {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, sp := range merged {
		b.WriteString(s[last:sp.start])
		b.WriteString(redactedPlaceholder)
		last = sp.end
	}
	b.WriteString(s[last:])
	return b.String()
}

func collectDecodedSpans(decoded string, p RedactPolicy) []textSpan {
	var spans []textSpan
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		spans = append(spans, findURLQueryFragmentSpans(decoded, p)...)
	}
	if p.RedactTokens {
		spans = append(spans, findTokenSpans(decoded)...)
	}
	if p.RedactTokens || len(p.RedactSelectors) > 0 {
		spans = append(spans, findKeyValueSecretSpans(decoded, p)...)
	}
	if p.RedactEmails {
		spans = append(spans, findEmailSpans(decoded)...)
	}
	if p.RedactCardNumbers {
		spans = append(spans, findCardNumberSpans(decoded)...)
	}
	return spans
}

func scrubPercentDecoded(s string, p RedactPolicy) string {
	d1, s1, e1, ok1 := percentDecodeWithMap(s)
	if !ok1 {
		return s
	}

	var mapped []textSpan
	for _, sp := range collectDecodedSpans(d1, p) {
		if sp.start >= 0 && sp.end > sp.start && sp.end <= len(s1) {
			mapped = append(mapped, textSpan{start: s1[sp.start], end: e1[sp.end-1]})
		}
	}

	// Support double-encoded URLs (e.g. %2540 or %2520 in nested redirects).
	if strings.IndexByte(d1, '%') >= 0 {
		if d2, s2, e2, ok2 := percentDecodeWithMap(d1); ok2 {
			for _, sp := range collectDecodedSpans(d2, p) {
				if sp.start >= 0 && sp.end > sp.start && sp.end <= len(s2) {
					d1Start := s2[sp.start]
					d1End := e2[sp.end-1]
					if d1Start >= 0 && d1End > d1Start && d1End <= len(s1) {
						mapped = append(mapped, textSpan{start: s1[d1Start], end: e1[d1End-1]})
					}
				}
			}
		}
	}

	return applySpans(s, mapped)
}
