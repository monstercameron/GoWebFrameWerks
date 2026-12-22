// Package sanitize provides zero-reflection, zero-regexp URL protocol
// sanitization, unsafe HTML attribute blocking, and allowlist HTML sanitization
// producing typed SafeHTML values for h.RawHTML.
package sanitize

import (
	stdhtml "html"
	"strings"
)

// SafeHTML is a sealed string wrapper representing sanitized HTML safe to
// pass to h.RawHTML. Only sanitize.HTML or sanitize.TrustedHTML can produce it.
type SafeHTML struct {
	html string
}

// String returns the sanitized HTML string.
func (s SafeHTML) String() string { return s.html }

// TrustedHTML wraps a developer-audited HTML string as SafeHTML.
// Flagged for audit by `fw vet`.
func TrustedHTML(raw string) SafeHTML { return SafeHTML{html: raw} }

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

// Policy configures allowlist HTML sanitization.
//
// Naming an attribute in AllowedAttrs lets it through, and its value is
// escaped. A policy built as a literal passes every allowed attribute through
// unchanged, so existing policies keep their behaviour. Only ProsePolicy adds
// value rules, and Clone and With keep them:
//   - id values must match [A-Za-z0-9_:-]+, and any other id is dropped.
//   - class tokens must start with one of classPrefixes, when it is set.
//     A nil slice leaves class unrestricted. A non-nil, empty slice allows
//     no class tokens at all.
type Policy struct {
	AllowedTags  map[string]bool
	AllowedAttrs map[string]bool

	// restrictID applies the id charset rule. Set only by ProsePolicy.
	restrictID bool
	// classPrefixes is nil for an unrestricted class attribute.
	classPrefixes []string
}

// Clone returns a deep copy of p. Changing the maps or rules of the copy never
// changes p, and the reverse holds too. A nil map stays nil, so HTML still
// falls back to DefaultPolicy for a zero Policy.
func (p Policy) Clone() Policy {
	return Policy{
		AllowedTags:   cloneSet(p.AllowedTags),
		AllowedAttrs:  cloneSet(p.AllowedAttrs),
		restrictID:    p.restrictID,
		classPrefixes: cloneStrings(p.classPrefixes),
	}
}

// With returns a copy of p that also allows the given tags and attributes.
// Names are lowercased, as the sanitizer matches them that way, and p is not
// changed. Extend DefaultPolicy or ProsePolicy with With rather than copying
// their maps by hand. On a zero Policy, With creates both maps, so only the
// names given are allowed afterwards. Dangerous names stay blocked whatever
// they are: on* and srcdoc are rejected, style is always dropped, and
// script, iframe and the other forbidden tags are never emitted.
func (p Policy) With(tags, attrs []string) Policy {
	out := p.Clone()
	if out.AllowedTags == nil {
		out.AllowedTags = make(map[string]bool, len(tags))
	}
	if out.AllowedAttrs == nil {
		out.AllowedAttrs = make(map[string]bool, len(attrs))
	}
	for _, tag := range tags {
		out.AllowedTags[strings.ToLower(tag)] = true
	}
	for _, attr := range attrs {
		out.AllowedAttrs[strings.ToLower(attr)] = true
	}
	return out
}

func cloneSet(m map[string]bool) map[string]bool {
	if m == nil {
		return nil
	}
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	return append(make([]string, 0, len(s)), s...)
}

// DefaultPolicy returns a strict safe allowlist policy for prose/rich text.
// Its tags and attributes are fixed; use ProsePolicy or With for more.
func DefaultPolicy() Policy {
	return Policy{
		AllowedTags: map[string]bool{
			"p": true, "br": true, "hr": true, "b": true, "i": true, "strong": true, "em": true,
			"u": true, "s": true, "code": true, "pre": true, "blockquote": true, "mark": true, "small": true,
			"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
			"ul": true, "ol": true, "li": true, "a": true, "span": true, "div": true,
			"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "th": true, "td": true,
			"img": true,
		},
		AllowedAttrs: map[string]bool{
			"href": true, "src": true, "srcset": true, "alt": true, "title": true, "rel": true, "target": true,
			"colspan": true, "rowspan": true, "width": true, "height": true,
		},
	}
}

// ProsePolicy returns the allowlist for long-form rich text, such as HTML that a
// Markdown renderer produced from author content. It is DefaultPolicy plus the
// elements and attributes Markdown output needs, which DefaultPolicy drops:
//
//   - Tags: del, sup, sub, kbd, abbr, figure, figcaption, caption, dl, dt, dd,
//     details, summary, picture, source.
//   - Attributes: id, class, loading and decoding (lazy images), start and
//     reversed (ordered lists), align (table cells), datetime, cite (a URL,
//     sanitized like href), lang, sizes, media, type, and open (details).
//   - id values must match [A-Za-z0-9_:-]+. Anything else drops the attribute.
//     The colon is allowed because goldmark's footnote ids ("fn:1",
//     "fnref:1") contain it, and dropping it would break footnote links.
//   - class tokens must start with language-, lang- or footnote, and may
//     contain only [A-Za-z0-9_+#-]. Other tokens are removed, and the
//     attribute goes when none remain, so highlighters get language-go and
//     language-c++ while arbitrary class names are stripped.
//   - srcset on img and source is sanitized candidate by candidate: a
//     candidate whose URL is unsafe is dropped and the rest are kept.
//
// DOM clobbering: an id also becomes a named property of window and document,
// so an element with id "config" answers window.config when the page never
// declared that global. The policy does not namespace ids, because
// prefixing them would break heading anchors and footnote fragments. Do not
// rely on undeclared globals in a page that renders untrusted HTML. name is
// never allowed, so forms cannot be clobbered through their controls.
func ProsePolicy() Policy {
	p := DefaultPolicy().With(
		[]string{
			"del", "sup", "sub", "kbd", "abbr", "figure", "figcaption", "caption",
			"dl", "dt", "dd", "details", "summary", "picture", "source",
		},
		[]string{
			"id", "class", "loading", "decoding", "start", "reversed", "align",
			"datetime", "cite", "lang", "sizes", "media", "type", "open",
		},
	)
	p.restrictID = true
	p.classPrefixes = []string{"language-", "lang-", "footnote"}
	return p
}

func isVoidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "frame", "hr",
		"img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

// isForbiddenTag reports tags that are never permitted in sanitize.HTML even if
// listed in a custom Policy.AllowedTags. Void tags in this set drop only the
// tag; raw-text and container tags drop their entire body until the matching
// closing tag.
func isForbiddenTag(tag string) bool {
	switch tag {
	case "script", "style", "iframe", "object", "embed",
		"applet", "base", "meta", "frame", "frameset",
		"svg", "math", "template", "textarea", "title",
		"noscript", "xmp", "noembed", "noframes", "plaintext":
		return true
	default:
		return false
	}
}

// isRawTextTag reports HTML5 script-data, RAWTEXT, RCDATA, and PLAINTEXT
// elements whose contents are parsed as raw text until their matching closing
// tag (or EOF for plaintext), preventing nested tags/quotes from confusing
// sanitization.
func isRawTextTag(tag string) bool {
	switch tag {
	case "script", "style", "textarea", "title",
		"xmp", "iframe", "noembed", "noframes", "plaintext":
		return true
	default:
		return false
	}
}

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
