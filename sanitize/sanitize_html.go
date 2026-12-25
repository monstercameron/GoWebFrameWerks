package sanitize

import (
	stdhtml "html"
	"strings"
)

// HTML is a zero-dependency strict safe-subset HTML allowlist sanitizer.
//
// Security boundary: HTML intentionally excludes <svg> and <math> foreign-content
// namespaces—as well as raw-text, RCDATA, plaintext, and dangerous tags (script,
// style, iframe, object, embed, applet, base, meta, frame, frameset, template,
// textarea, title, noscript, xmp, noembed, noframes, plaintext) and inline style
// attributes—to prevent mutation XSS (mXSS) and strict-CSP violations without
// external HTML5 tree-parser dependencies. Applications that need arbitrary full
// HTML5 sanitization can compose golang.org/x/net/html or the browser Sanitizer
// API and wrap audited output with TrustedHTML.
func HTML(raw string, policy Policy) SafeHTML {
	if policy.AllowedTags == nil {
		policy = DefaultPolicy()
	}
	var out strings.Builder
	out.Grow(len(raw))

	var openStack []string
	skipTag := ""
	skipDepth := 0
	i := 0
	n := len(raw)

	for i < n {
		if skipTag != "" && isRawTextTag(skipTag) {
			if skipTag == "plaintext" {
				// Why: HTML5 PLAINTEXT state never closes; all remaining bytes are raw text.
				break
			}
			end := findRawTextEnd(raw, i, skipTag)
			if end < 0 {
				break
			}
			i = end
			skipTag = ""
			skipDepth = 0
			continue
		}

		if raw[i] != '<' {
			next := strings.IndexByte(raw[i:], '<')
			var text string
			if next < 0 {
				text = raw[i:]
				i = n
			} else {
				text = raw[i : i+next]
				i += next
			}
			if skipTag == "" {
				out.WriteString(stdhtml.EscapeString(stdhtml.UnescapeString(text)))
			}
			continue
		}

		// Why: HTML5 tokenizer (§13.2.5.6) only opens markup for '<' followed by
		// an ASCII letter, '/'+letter, '!' or '?'. Any other '<' is literal text
		// and must be escaped so the text around it survives; treating it as a
		// tag start swallowed text up to the next '>' and invented elements.
		if !isMarkupStart(raw, i) {
			if skipTag == "" {
				out.WriteString("&lt;")
			}
			i++
			continue
		}

		// Comment <!-- ... -->: always strip.
		if strings.HasPrefix(raw[i:], "<!--") {
			end := strings.Index(raw[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}

		// Find closing '>' respecting quoted attribute values.
		end := findTagEnd(raw, i+1)
		if end < 0 {
			if skipTag == "" {
				out.WriteString(stdhtml.EscapeString(raw[i:]))
			}
			break
		}
		rawInside := raw[i+1 : end]
		inside := strings.TrimSpace(rawInside)
		i = end + 1
		if inside == "" {
			continue
		}

		isClosing := inside[0] == '/'
		if isClosing {
			inside = strings.TrimSpace(inside[1:])
		}
		tagEnd := 0
		for tagEnd < len(inside) && isASCIIAlphaNum(inside[tagEnd]) {
			tagEnd++
		}
		tagName := strings.ToLower(inside[:tagEnd])
		if tagName == "" {
			continue
		}

		if skipTag != "" {
			if tagName == skipTag {
				if isClosing {
					skipDepth--
					if skipDepth <= 0 {
						skipTag = ""
						skipDepth = 0
					}
				} else if !isVoidTag(tagName) && !isForbiddenSelfClosing(tagName, rawInside, inside[tagEnd:]) {
					skipDepth++
				}
			}
			continue
		}

		if isClosing {
			if !isForbiddenTag(tagName) && policy.AllowedTags[tagName] && !isVoidTag(tagName) {
				// Pop matching open tag if present.
				for k := len(openStack) - 1; k >= 0; k-- {
					if openStack[k] == tagName {
						for m := len(openStack) - 1; m >= k; m-- {
							out.WriteString("</")
							out.WriteString(openStack[m])
							out.WriteByte('>')
						}
						openStack = openStack[:k]
						break
					}
				}
			}
			continue
		}

		if isForbiddenTag(tagName) {
			// Why: HTML5 raw-text, RCDATA, plaintext, and HTML container elements
			// (<script/>, <style/>, <textarea/>, <title/>, <xmp/>, <iframe/>,
			// <noembed/>, <noframes/>, <plaintext/>, <noscript/>, etc.) are never
			// self-closing; treating them as self-closing leaks their raw body.
			if !isVoidTag(tagName) && !isForbiddenSelfClosing(tagName, rawInside, inside[tagEnd:]) {
				skipTag = tagName
				skipDepth = 1
			}
			continue
		}

		if !policy.AllowedTags[tagName] {
			if tagName == "input" && policy.allowTaskCheckbox {
				if ok, checked := isTaskCheckboxInput(inside[tagEnd:]); ok {
					out.WriteString(`<input type="checkbox"`)
					if checked {
						out.WriteString(` checked=""`)
					}
					out.WriteString(` disabled="">`)
				}
			}
			continue
		}

		// Why: per HTML5 §13.2.5.38, '/' inside an unquoted attribute value (e.g.
		// <a href=https://example.com/> or <a href=/>) is part of the value, not
		// a self-closing tag marker. writeSanitizedAttrs already skips stray '/'
		// outside attribute values, so pass attrPart intact.
		attrPart := inside[tagEnd:]

		out.WriteByte('<')
		out.WriteString(tagName)
		writeSanitizedAttrs(&out, attrPart, policy)
		out.WriteByte('>')

		if !isVoidTag(tagName) {
			openStack = append(openStack, tagName)
		}
	}

	for k := len(openStack) - 1; k >= 0; k-- {
		out.WriteString("</")
		out.WriteString(openStack[k])
		out.WriteByte('>')
	}
	return SafeHTML{html: out.String()}
}

func findRawTextEnd(s string, start int, tag string) int {
	n := len(s)
	prefixLen := 2 + len(tag)
	for i := start; i+prefixLen < n; i++ {
		if s[i] != '<' || s[i+1] != '/' {
			continue
		}
		if !strings.EqualFold(s[i+2:i+prefixLen], tag) {
			continue
		}
		next := s[i+prefixLen]
		if !isSpace(next) && next != '/' && next != '>' {
			continue
		}
		gt := strings.IndexByte(s[i+prefixLen:], '>')
		if gt < 0 {
			return -1
		}
		return i + prefixLen + gt + 1
	}
	return -1
}

func findTagEnd(s string, start int) int {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i
		}
	}
	return -1
}

// isForbiddenSelfClosing reports whether a forbidden start tag closes itself
// with XML-style '/>'. Only foreign-content root tags (svg, math) honor '/>';
// HTML raw-text, RCDATA, plaintext, and HTML container elements never do.
func isForbiddenSelfClosing(tagName, rawInside, attrPart string) bool {
	if tagName != "svg" && tagName != "math" {
		return false
	}
	if len(rawInside) == 0 || rawInside[len(rawInside)-1] != '/' {
		return false
	}
	return hasSelfClosingSlash(attrPart)
}

// hasSelfClosingSlash reports whether attrPart ends with a '/' outside any
// quoted or unquoted attribute value (matching HTML5 §13.2.5.40).
func hasSelfClosingSlash(attrPart string) bool {
	i := 0
	n := len(attrPart)
	for i < n {
		sawTrailingSlash := false
		for i < n && (isSpace(attrPart[i]) || attrPart[i] == '/') {
			sawTrailingSlash = attrPart[i] == '/'
			i++
		}
		if i >= n {
			return sawTrailingSlash
		}
		for i < n && !isSpace(attrPart[i]) && attrPart[i] != '=' && attrPart[i] != '/' {
			i++
		}
		for i < n && isSpace(attrPart[i]) {
			i++
		}
		if i < n && attrPart[i] == '=' {
			i++
			for i < n && isSpace(attrPart[i]) {
				i++
			}
			if i < n && (attrPart[i] == '"' || attrPart[i] == '\'') {
				q := attrPart[i]
				i++
				for i < n && attrPart[i] != q {
					i++
				}
				if i < n {
					i++
				}
			} else {
				for i < n && !isSpace(attrPart[i]) {
					i++
				}
			}
		}
	}
	return false
}

// isTaskCheckboxInput reports whether attrPart on an <input> element
// specifies type="checkbox" (case-insensitive) and whether checked is present.
// All other attributes are ignored so callers emit a canonical read-only checkbox.
func isTaskCheckboxInput(s string) (ok bool, checked bool) {
	i := 0
	n := len(s)
	seenType := false
	for i < n {
		for i < n && (isSpace(s[i]) || s[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !isSpace(s[i]) && s[i] != '=' && s[i] != '/' {
			i++
		}
		name := strings.ToLower(stripASCIIControls(s[nameStart:i]))
		for i < n && isSpace(s[i]) {
			i++
		}
		var val string
		hasVal := false
		if i < n && s[i] == '=' {
			hasVal = true
			i++
			for i < n && isSpace(s[i]) {
				i++
			}
			if i < n && (s[i] == '"' || s[i] == '\'') {
				q := s[i]
				i++
				valStart := i
				for i < n && s[i] != q {
					i++
				}
				val = s[valStart:i]
				if i < n {
					i++
				}
			} else {
				valStart := i
				for i < n && !isSpace(s[i]) {
					i++
				}
				val = s[valStart:i]
			}
		}
		if name == "type" && !seenType {
			seenType = true
			ok = hasVal && strings.EqualFold(stdhtml.UnescapeString(val), "checkbox")
		} else if name == "checked" {
			checked = true
		}
	}
	return ok, checked
}

func writeSanitizedAttrs(out *strings.Builder, s string, policy Policy) {
	i := 0
	n := len(s)
	for i < n {
		for i < n && (isSpace(s[i]) || s[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !isSpace(s[i]) && s[i] != '=' && s[i] != '/' {
			i++
		}
		name := strings.ToLower(stripASCIIControls(s[nameStart:i]))
		for i < n && isSpace(s[i]) {
			i++
		}
		var val string
		hasVal := false
		if i < n && s[i] == '=' {
			hasVal = true
			i++
			for i < n && isSpace(s[i]) {
				i++
			}
			if i < n && (s[i] == '"' || s[i] == '\'') {
				q := s[i]
				i++
				valStart := i
				for i < n && s[i] != q {
					i++
				}
				val = s[valStart:i]
				if i < n {
					i++
				}
			} else {
				valStart := i
				for i < n && !isSpace(s[i]) {
					i++
				}
				val = s[valStart:i]
			}
		}

		if name == "" || name == "style" || IsBlockedAttr(name) || !policy.AllowedAttrs[name] {
			continue
		}
		if hasVal {
			val = stdhtml.UnescapeString(val)
			switch {
			case name == "srcset":
				safeSrcset := Srcset(val)
				if safeSrcset == "" {
					continue
				}
				val = safeSrcset
			case name == "id" && policy.restrictID:
				// Checked after unescaping, so &#x22; cannot smuggle a quote in.
				if !isValidID(val) {
					continue
				}
			case name == "class" && policy.classPrefixes != nil:
				val = keepClassTokens(val, policy.classPrefixes)
				if val == "" {
					continue
				}
			case IsURLAttr(name):
				safe, _ := URL(val)
				val = safe
			}
			out.WriteByte(' ')
			out.WriteString(name)
			out.WriteString(`="`)
			out.WriteString(stdhtml.EscapeString(val))
			out.WriteByte('"')
		} else {
			// A bare id names nothing and a bare restricted class has no
			// tokens, so neither is written.
			if (name == "id" && policy.restrictID) || (name == "class" && policy.classPrefixes != nil) {
				continue
			}
			out.WriteByte(' ')
			out.WriteString(name)
		}
	}
}

// isValidID reports whether s is a non-empty id made only of ASCII letters,
// digits, '_', ':' and '-'. Those characters keep #fragment links working and
// keep the value free of quotes, spaces and markup.
func isValidID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isASCIIAlphaNum(c) && c != '_' && c != ':' {
			return false
		}
	}
	return true
}

// keepClassTokens returns the class tokens of s that start with one of prefixes
// and contain only [A-Za-z0-9_+#-], joined by single spaces. Other tokens are
// dropped, so the result is empty when none survive.
func keepClassTokens(s string, prefixes []string) string {
	var b strings.Builder
	for _, tok := range strings.FieldsFunc(s, isClassSpace) {
		if !hasAnyPrefix(tok, prefixes) || !isClassToken(tok) {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(tok)
	}
	return b.String()
}

func isClassSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func isClassToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isASCIIAlphaNum(c) && c != '_' && c != '+' && c != '#' {
			return false
		}
	}
	return true
}

// isMarkupStart reports whether the '<' at s[i] opens markup under the HTML5
// tokenizer rules: a start tag, an end tag ('/' immediately followed by a
// letter), a comment or doctype ('!'), or a bogus comment ('?').
func isMarkupStart(s string, i int) bool {
	if i+1 >= len(s) {
		return false
	}
	c := s[i+1]
	switch {
	case isASCIILetter(c), c == '!', c == '?':
		return true
	case c == '/':
		return i+2 < len(s) && isASCIILetter(s[i+2])
	}
	return false
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-'
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}
