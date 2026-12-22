//go:build !js || !wasm

package fuzzssr

import (
	"fmt"
	stdhtml "html"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type parseOptions struct {
	allowDoctype      bool
	checkHydration    bool
	forbidStyleAttr   bool
	forbidDuplicate   bool
	checkSVGAnimAttrs bool
}

type parsedAttr struct {
	name     string
	value    string
	hasValue bool
}

type parsedElement struct {
	tag   string
	attrs []parsedAttr
}

type parsedDoc struct {
	sawDoctype bool
	elements   []parsedElement
	textParts  []string
	rawTexts   map[string][]string // lower tag -> raw text bodies
	comments   []string
	scriptByID map[string]string
}

func parseStrictHTML(input string, opts parseOptions) (*parsedDoc, error) {
	doc := &parsedDoc{
		rawTexts:   make(map[string][]string),
		scriptByID: make(map[string]string),
	}
	var stack []string
	var markerStack []string
	// A bound value that is the only child of its element has an opening marker
	// alone: sole names it from the marker until the element ends, while nothing
	// but its text has followed.
	var sole string
	afterOpenTag := false

	i := 0
	n := len(input)

	if opts.allowDoctype && strings.HasPrefix(input, "<!DOCTYPE html>") {
		doc.sawDoctype = true
		i = len("<!DOCTYPE html>")
	}

	for i < n {
		if input[i] != '<' {
			start := i
			for i < n && input[i] != '<' {
				if input[i] == '>' {
					return nil, fmt.Errorf("raw '>' outside tag at offset %d in %.120q", i, input[start:])
				}
				i++
			}
			doc.textParts = append(doc.textParts, input[start:i])
			continue
		}

		// HTML comment: <!-- ... -->
		if strings.HasPrefix(input[i:], "<!--") {
			closeRel := strings.Index(input[i+4:], "-->")
			if closeRel < 0 {
				return nil, fmt.Errorf("unclosed HTML comment at offset %d", i)
			}
			body := input[i+4 : i+4+closeRel]
			doc.comments = append(doc.comments, body)
			if opts.checkHydration {
				if err := checkHydrationComment(&markerStack, body, i); err != nil {
					return nil, err
				}
				sole = ""
				if afterOpenTag && strings.HasPrefix(body, "$") {
					sole = body[1:]
				}
				afterOpenTag = false
			}
			i += 4 + closeRel + 3
			continue
		}

		// Closing tag: </tag>
		if i+1 < n && input[i+1] == '/' {
			gt := strings.IndexByte(input[i+2:], '>')
			if gt < 0 {
				return nil, fmt.Errorf("unclosed closing tag at offset %d", i)
			}
			closeTag := input[i+2 : i+2+gt]
			if !isStrictTagName(closeTag) {
				return nil, fmt.Errorf("invalid closing tag name </%q> at offset %d", closeTag, i)
			}
			if len(stack) == 0 {
				return nil, fmt.Errorf("unexpected closing tag </%s> with empty stack at offset %d", closeTag, i)
			}
			top := stack[len(stack)-1]
			if !strings.EqualFold(top, closeTag) {
				return nil, fmt.Errorf("mismatched closing tag </%s>, got top <%s> at offset %d", closeTag, top, i)
			}
			stack = stack[:len(stack)-1]
			if sole != "" && len(markerStack) > 0 && markerStack[len(markerStack)-1] == sole {
				markerStack = markerStack[:len(markerStack)-1]
			}
			sole, afterOpenTag = "", false
			i += 2 + gt + 1
			continue
		}

		// Opening tag: <tag attr="val" boolAttr>
		gt := findStrictTagClose(input, i+1)
		if gt < 0 {
			return nil, fmt.Errorf("unclosed opening tag at offset %d in %.120q", i, input[i:])
		}
		inner := input[i+1 : gt]
		if len(inner) == 0 {
			return nil, fmt.Errorf("empty tag <> at offset %d", i)
		}
		if strings.IndexByte(inner, '<') >= 0 {
			return nil, fmt.Errorf("nested '<' inside tag <%q> at offset %d", inner, i)
		}

		el, err := parseOpenTag(inner, opts)
		if err != nil {
			return nil, fmt.Errorf("offset %d: %w", i, err)
		}
		doc.elements = append(doc.elements, el)
		i = gt + 1
		sole, afterOpenTag = "", false

		lowTag := strings.ToLower(el.tag)
		if isHTMLVoidTag(lowTag) {
			continue
		}

		// RAWTEXT elements (<script>, <style>) scan until matching closing tag.
		if lowTag == "script" || lowTag == "style" {
			closeStart, closeEnd := findRAWTEXTClose(input, i, lowTag)
			if closeStart < 0 {
				return nil, fmt.Errorf("unclosed RAWTEXT element <%s> at offset %d", el.tag, i)
			}
			rawBody := input[i:closeStart]
			if hasRAWTEXTBreakout(rawBody, lowTag) {
				return nil, fmt.Errorf("unescaped </%s breakout inside <%s>", lowTag, el.tag)
			}
			doc.rawTexts[lowTag] = append(doc.rawTexts[lowTag], rawBody)
			if lowTag == "script" {
				for _, a := range el.attrs {
					if strings.EqualFold(a.name, "id") && a.hasValue {
						doc.scriptByID[a.value] = rawBody
					}
				}
			}
			i = closeEnd
			continue
		}

		stack = append(stack, el.tag)
		afterOpenTag = true
	}

	if len(stack) != 0 {
		return nil, fmt.Errorf("unclosed element(s) at EOF: %v", stack)
	}
	if opts.checkHydration && len(markerStack) != 0 {
		return nil, fmt.Errorf("unclosed hydration comment marker(s) at EOF: %v", markerStack)
	}
	return doc, nil
}

func findStrictTagClose(s string, start int) int {
	inQuote := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if c == '<' {
			return -1
		}
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if c == '>' && !inQuote {
			return i
		}
	}
	return -1
}

func parseOpenTag(inner string, opts parseOptions) (parsedElement, error) {
	sp := 0
	for sp < len(inner) && inner[sp] != ' ' {
		sp++
	}
	tag := inner[:sp]
	if !isStrictTagName(tag) {
		return parsedElement{}, fmt.Errorf("invalid tag name %q", tag)
	}

	el := parsedElement{tag: tag}
	seen := make(map[string]struct{})
	rest := inner[sp:]
	p := 0
	for p < len(rest) {
		if rest[p] != ' ' {
			return parsedElement{}, fmt.Errorf("expected space before attribute in <%s>", inner)
		}
		p++
		if p >= len(rest) {
			return parsedElement{}, fmt.Errorf("trailing space in opening tag <%s>", inner)
		}
		nameStart := p
		for p < len(rest) && rest[p] != '=' && rest[p] != ' ' {
			p++
		}
		name := rest[nameStart:p]
		if !isStrictAttrName(name) {
			return parsedElement{}, fmt.Errorf("invalid attribute name %q in <%s>", name, tag)
		}
		if sanitize.IsBlockedAttr(name) {
			return parsedElement{}, fmt.Errorf("blocked attribute %q emitted in <%s>", name, tag)
		}
		if opts.forbidStyleAttr && strings.EqualFold(name, "style") {
			return parsedElement{}, fmt.Errorf("forbidden style attribute emitted in <%s>", tag)
		}
		lowName := strings.ToLower(name)
		if opts.forbidDuplicate {
			if _, dup := seen[lowName]; dup {
				return parsedElement{}, fmt.Errorf("duplicate attribute %q (case-insensitive) in <%s>", name, tag)
			}
			seen[lowName] = struct{}{}
		}

		attr := parsedAttr{name: name}
		if p < len(rest) && rest[p] == '=' {
			attr.hasValue = true
			p++
			if p >= len(rest) || rest[p] != '"' {
				return parsedElement{}, fmt.Errorf("unquoted or non-double-quoted attribute %q in <%s>", name, tag)
			}
			p++
			valStart := p
			for p < len(rest) && rest[p] != '"' {
				c := rest[p]
				if c == '<' || c == '>' || c == '\'' {
					return parsedElement{}, fmt.Errorf("unescaped %q inside attribute %q value of <%s>", c, name, tag)
				}
				p++
			}
			if p >= len(rest) || rest[p] != '"' {
				return parsedElement{}, fmt.Errorf("unterminated attribute %q in <%s>", name, tag)
			}
			attr.value = rest[valStart:p]
			p++
			if p < len(rest) && rest[p] != ' ' {
				return parsedElement{}, fmt.Errorf("missing space after quoted attribute %q in <%s>", name, tag)
			}
			if err := checkSafeAttrURL(attr.name, attr.value, opts.checkSVGAnimAttrs); err != nil {
				return parsedElement{}, fmt.Errorf("in <%s>: %w", tag, err)
			}
		}
		el.attrs = append(el.attrs, attr)
	}
	return el, nil
}

func checkSafeAttrURL(name, rawEscaped string, checkAnim bool) error {
	low := strings.ToLower(name)
	decoded := stdhtml.UnescapeString(rawEscaped)

	switch {
	case sanitize.IsURLAttr(low):
		if hasDangerousScheme(decoded) {
			return fmt.Errorf("unsafe URL scheme in %s=%q (decoded %q)", name, rawEscaped, decoded)
		}
	case low == "srcset":
		for _, cand := range splitSrcsetCandidates(decoded) {
			if hasDangerousScheme(cand) {
				return fmt.Errorf("unsafe srcset URL candidate in %s=%q (candidate %q)", name, rawEscaped, cand)
			}
		}
	case checkAnim && (low == "values" || low == "to" || low == "from" || low == "by"):
		if low == "values" {
			for _, part := range strings.Split(decoded, ";") {
				if hasDangerousScheme(part) {
					return fmt.Errorf("unsafe SVG animation scheme in %s=%q (part %q)", name, rawEscaped, part)
				}
			}
		} else if hasDangerousScheme(decoded) {
			return fmt.Errorf("unsafe SVG animation scheme in %s=%q", name, rawEscaped)
		}
	}
	return nil
}

func hasDangerousScheme(raw string) bool {
	var b strings.Builder
	b.Grow(len(raw))
	started := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		// Browsers strip ASCII tab, LF, CR anywhere in URLs, and trim leading controls/spaces.
		if c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if !started && (c <= 0x20 || c == 0x7f) {
			continue
		}
		started = true
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	s := b.String()
	// Also strip remaining ASCII controls before checking scheme prefix to detect
	// obfuscated javascript:/vbscript:/data: attempts.
	var noCtrl strings.Builder
	noCtrl.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		noCtrl.WriteByte(c)
	}
	norm := noCtrl.String()
	for _, prefix := range []string{"javascript:", "vbscript:", "data:"} {
		if strings.HasPrefix(norm, prefix) {
			return true
		}
	}
	return false
}

func splitSrcsetCandidates(s string) []string {
	var out []string
	i := 0
	n := len(s)
	for i < n {
		for i < n && (isASCIIWS(s[i]) || s[i] == ',') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && !isASCIIWS(s[i]) && s[i] != ',' {
			i++
		}
		if i > start {
			out = append(out, s[start:i])
		}
		// Skip optional descriptor until comma.
		for i < n && s[i] != ',' {
			i++
		}
	}
	return out
}

func checkHydrationComment(stack *[]string, body string, offset int) error {
	if strings.HasPrefix(body, "$portal:") {
		// Portal anchor comments are self-closing markers.
		return nil
	}
	if strings.HasPrefix(body, "$") {
		*stack = append(*stack, body[1:])
		return nil
	}
	if strings.HasPrefix(body, "/") {
		closeName := body[1:]
		if len(*stack) == 0 {
			return fmt.Errorf("unexpected closing hydration comment <!--/%s--> at offset %d", closeName, offset)
		}
		openName := (*stack)[len(*stack)-1]
		// Control flow markers pair <!--$scope--> with <!--/scope-->, while
		// boundary/portal/suspense/await markers pair <!--$kind:scope--> with
		// <!--/$kind:scope-->. ForNode opens with "<scope>:K:<escKey>" and
		// closes with "<scope>:K".
		matched := openName == closeName ||
			"$"+openName == closeName ||
			(strings.HasSuffix(closeName, ":K") && strings.HasPrefix(openName, closeName+":"))
		if !matched {
			return fmt.Errorf("mismatched hydration comment <!--/%s-->, want <!--/%s--> at offset %d", closeName, openName, offset)
		}
		*stack = (*stack)[:len(*stack)-1]
	}
	return nil
}

func findRAWTEXTClose(s string, start int, lowerTag string) (closeStart, closeEnd int) {
	prefix := "</" + lowerTag
	plen := len(prefix)
	for i := start; i+plen < len(s); i++ {
		if s[i] == '<' && s[i+1] == '/' && equalFoldASCII(s[i+2:i+plen], lowerTag) {
			next := s[i+plen]
			if next == '>' || isASCIIWS(next) {
				gt := strings.IndexByte(s[i+plen:], '>')
				if gt >= 0 {
					return i, i + plen + gt + 1
				}
				return -1, -1
			}
		}
	}
	return -1, -1
}

func hasRAWTEXTBreakout(body, lowerTag string) bool {
	prefixLen := 2 + len(lowerTag)
	for i := 0; i+prefixLen <= len(body); i++ {
		if body[i] == '<' && body[i+1] == '/' && equalFoldASCII(body[i+2:i+prefixLen], lowerTag) {
			return true
		}
	}
	return false
}

func equalFoldASCII(a, lowerB string) bool {
	if len(a) != len(lowerB) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerB[i] {
			return false
		}
	}
	return true
}

func isStrictTagName(tag string) bool {
	if len(tag) == 0 {
		return false
	}
	c0 := tag[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i < len(tag); i++ {
		c := tag[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func isStrictAttrName(name string) bool {
	if len(name) == 0 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_' || c0 == ':') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}

func isHTMLVoidTag(low string) bool {
	switch low {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

func isASCIIWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}
