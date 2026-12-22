package sanitize

import (
	"strings"
)

// URL validates a URL attribute value against the safe scheme allowlist
// (http, https, mailto, tel, or relative paths /, ./, ../, #, ?).
// It strips ASCII tab (\t), LF (\n), and CR (\r) anywhere in the candidate
// before scheme inspection (matching WHATWG browser URL preprocessing), trims
// leading/trailing whitespace and ASCII control characters, and rejects any
// remaining control characters (0x00..0x1F, 0x7F) inside the scheme.
// Disallowed schemes (javascript:, vbscript:, data:, etc.) are replaced with
// "about:blank" and ok=false is returned.
func URL(raw string) (safe string, ok bool) {
	if raw == "" {
		return "", true
	}
	// Pure-Go zero-alloc fast-path: findURLSpecialByte locates the first byte <= 0x20, ':', or 0x7f.
	// - If none exist, raw has no leading/trailing space/control, no tabs/newlines,
	//   and no scheme delimiter, so it is a safe relative URL.
	// - If the first special byte is ':' preceded by an allowlisted ASCII scheme
	//   (http, https, mailto, tel) and the remainder has no special bytes, raw is
	//   already clean and safe.
	if idx := findURLSpecialByte(raw); idx < 0 {
		return raw, true
	} else if idx > 0 && raw[idx] == ':' && isSafeURLSchemeASCII(raw[:idx]) && findURLSpecialByte(raw[idx+1:]) < 0 {
		return raw, true
	}

	trimmed := trimASCIIControlAndSpace(raw)
	if trimmed == "" {
		return "", true
	}
	// Browsers strip ASCII tab, LF, and CR anywhere in a URL before parsing
	// the scheme, so "java\tscript:alert(1)" becomes "javascript:alert(1)".
	cleaned := stripURLTabsAndNewlines(trimmed)
	if cleaned == "" {
		return "", true
	}

	// Relative paths (/, ./, ../, #, ?) have no scheme before delimiter.
	if cleaned[0] == '/' || cleaned[0] == '#' || cleaned[0] == '?' {
		return cleaned, true
	}

	// Find first ':' before any '/', '?', or '#'.
	colon := -1
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		if c == ':' {
			colon = i
			break
		}
		if c == '/' || c == '?' || c == '#' {
			// Relative path like "docs/page.html" or "./foo"
			return cleaned, true
		}
	}
	if colon < 0 {
		// Plain relative path like "page.html"
		return cleaned, true
	}

	schemeRaw := cleaned[:colon]
	if hasASCIIControl(schemeRaw) {
		return "about:blank", false
	}

	scheme := strings.ToLower(schemeRaw)
	switch scheme {
	case "http", "https", "mailto", "tel":
		return cleaned, true
	default:
		return "about:blank", false
	}
}

// Srcset parses a comma-separated HTML srcset attribute value ("url [descriptor]"),
// sanitizes each candidate URL via URL, drops unsafe candidates, and rejoins the
// safe candidates with ", ". URL scanning stops at ASCII whitespace or ','
// (URLs with literal commas in srcset must percent-encode them as %2C), except
// for data: URIs whose header/payload comma precedes whitespace so the full
// rejected data: token is consumed and dropped cleanly.
func Srcset(raw string) string {
	n := len(raw)
	i := 0
	var out []string

	for i < n {
		for i < n && (isSpace(raw[i]) || raw[i] == ',') {
			i++
		}
		if i >= n {
			break
		}

		// Collect URL token up to ASCII whitespace or ',' (unless it is a data: URI,
		// whose payload comma precedes whitespace).
		urlStart := i
		if dataEnd, isData := dataSchemeEnd(raw[urlStart:]); isData {
			// Why: browsers strip ASCII tab/LF/CR inside URLs, and startsWith-style
			// detection ignores control bytes. Advance past the obfuscated "data:"
			// scheme and its header/payload comma so embedded \t/\n/\r/\f cannot
			// split the rejected data: URI and emit its payload as a new candidate.
			i = urlStart + dataEnd
			seenComma := false
			payloadSeen := false
			for i < n {
				c := raw[i]
				if c == ' ' {
					break
				}
				if isSpace(c) {
					if seenComma && payloadSeen {
						break
					}
					i++
					continue
				}
				if !seenComma && c == ',' {
					seenComma = true
				} else if seenComma {
					payloadSeen = true
				}
				i++
			}
		} else {
			for i < n && !isSpace(raw[i]) && raw[i] != ',' {
				i++
			}
		}
		url := raw[urlStart:i]

		var desc string
		if i < n && raw[i] == ',' {
			// Comma immediately following URL delimits a candidate with no descriptor.
			i++
		} else if strings.HasSuffix(url, ",") {
			// Trailing comma(s) (possible on data: URIs) delimit a candidate with no descriptor.
			url = strings.TrimRight(url, ",")
		} else {
			for i < n && isSpace(raw[i]) {
				i++
			}
			if i < n && raw[i] != ',' {
				descStart := i
				parenDepth := 0
				for i < n {
					c := raw[i]
					if c == '(' {
						parenDepth++
					} else if c == ')' && parenDepth > 0 {
						parenDepth--
					} else if c == ',' && parenDepth == 0 {
						break
					}
					i++
				}
				desc = trimASCIIControlAndSpace(raw[descStart:i])
			}
			if i < n && raw[i] == ',' {
				i++
			}
		}

		if url == "" {
			continue
		}
		if desc != "" && !isValidSrcsetDesc(desc) {
			continue
		}
		safe, ok := URL(url)
		if !ok || safe == "" {
			continue
		}
		if desc != "" {
			out = append(out, safe+" "+desc)
		} else {
			out = append(out, safe)
		}
	}

	return strings.Join(out, ", ")
}

func dataSchemeEnd(s string) (int, bool) {
	var buf [5]byte
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[n] = c
		n++
		if n == 5 {
			return i + 1, string(buf[:]) == "data:"
		}
	}
	return 0, false
}

func isValidSrcsetDesc(desc string) bool {
	i := 0
	n := len(desc)
	tokens := 0
	for i < n {
		for i < n && isSpace(desc[i]) {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && !isSpace(desc[i]) {
			i++
		}
		tok := desc[start:i]
		if !isValidSrcsetDescToken(tok) {
			return false
		}
		tokens++
	}
	return tokens > 0
}

func isValidSrcsetDescToken(tok string) bool {
	if len(tok) < 2 {
		return false
	}
	unit := tok[len(tok)-1]
	body := tok[:len(tok)-1]
	switch unit {
	case 'w', 'W', 'h', 'H':
		for i := 0; i < len(body); i++ {
			if body[i] < '0' || body[i] > '9' {
				return false
			}
		}
		return true
	case 'x', 'X':
		dots := 0
		digits := 0
		for i := 0; i < len(body); i++ {
			c := body[i]
			if c >= '0' && c <= '9' {
				digits++
			} else if c == '.' {
				dots++
				if dots > 1 {
					return false
				}
			} else {
				return false
			}
		}
		return digits > 0
	default:
		return false
	}
}

// IsURLAttr reports whether attrName is an HTML/SVG attribute that accepts URLs.
func IsURLAttr(attrName string) bool {
	switch strings.ToLower(stripASCIIControls(strings.TrimSpace(attrName))) {
	case "href", "xlink:href", "src", "action", "formaction", "poster", "cite":
		return true
	default:
		return false
	}
}

// IsBlockedAttr reports whether attrName is forbidden in generic h.Attr/BindAttr
// (inline event handlers on* and iframe srcdoc).
func IsBlockedAttr(attrName string) bool {
	low := strings.ToLower(stripASCIIControls(strings.TrimSpace(attrName)))
	if low == "" || low == "srcdoc" {
		return true
	}
	return len(low) >= 2 && low[0] == 'o' && low[1] == 'n'
}

func findURLSpecialByte(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == ':' || c == 0x7f {
			return i
		}
	}
	return -1
}

func isSafeURLSchemeASCII(s string) bool {
	switch len(s) {
	case 3:
		return (s[0]|0x20) == 't' && (s[1]|0x20) == 'e' && (s[2]|0x20) == 'l'
	case 4:
		return (s[0]|0x20) == 'h' && (s[1]|0x20) == 't' && (s[2]|0x20) == 't' && (s[3]|0x20) == 'p'
	case 5:
		return (s[0]|0x20) == 'h' && (s[1]|0x20) == 't' && (s[2]|0x20) == 't' && (s[3]|0x20) == 'p' && (s[4]|0x20) == 's'
	case 6:
		return (s[0]|0x20) == 'm' && (s[1]|0x20) == 'a' && (s[2]|0x20) == 'i' && (s[3]|0x20) == 'l' && (s[4]|0x20) == 't' && (s[5]|0x20) == 'o'
	default:
		return false
	}
}

func trimASCIIControlAndSpace(s string) string {
	start := 0
	for start < len(s) && (s[start] <= 0x20 || s[start] == 0x7f) {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] <= 0x20 || s[end-1] == 0x7f) {
		end--
	}
	return s[start:end]
}

func stripURLTabsAndNewlines(s string) string {
	hasTabOrNL := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\t' || s[i] == '\n' || s[i] == '\r' {
			hasTabOrNL = true
			break
		}
	}
	if !hasTabOrNL {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func stripASCIIControls(s string) string {
	hasCtrl := false
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			hasCtrl = true
			break
		}
	}
	if !hasCtrl {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x20 && s[i] != 0x7f {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
