//go:build !js || !wasm

package testkit

import (
	"html"
	"slices"

	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// parseHTMLFragment parses an HTML5 fragment into headless domNodes (handling
// void tags, comments, attributes, and text).
func parseHTMLFragment(raw string) []*domNode {
	root := &domNode{kind: kindRoot}
	stack := []*domNode{root}
	i := 0
	n := len(raw)

	appendToTop := func(child *domNode) {
		top := stack[len(stack)-1]
		child.parent = top
		top.children = append(top.children, child)
	}

	for i < n {
		if raw[i] != '<' {
			next := strings.IndexByte(raw[i:], '<')
			if next < 0 {
				text := html.UnescapeString(raw[i:])
				if text != "" {
					appendToTop(&domNode{kind: kindText, text: text})
				}
				break
			}
			if next > 0 {
				text := html.UnescapeString(raw[i : i+next])
				if text != "" {
					appendToTop(&domNode{kind: kindText, text: text})
				}
				i += next
				continue
			}
		}

		// Comment <!-- ... -->
		if strings.HasPrefix(raw[i:], "<!--") {
			end := strings.Index(raw[i+4:], "-->")
			if end < 0 {
				appendToTop(&domNode{kind: kindComment, text: raw[i+4:]})
				break
			}
			appendToTop(&domNode{kind: kindComment, text: raw[i+4 : i+4+end]})
			i += 4 + end + 3
			continue
		}

		// DOCTYPE or processing instruction
		if strings.HasPrefix(raw[i:], "<!") || strings.HasPrefix(raw[i:], "<?") {
			end := strings.IndexByte(raw[i:], '>')
			if end < 0 {
				break
			}
			i += end + 1
			continue
		}

		// Closing tag </tag>
		if strings.HasPrefix(raw[i:], "</") {
			end := strings.IndexByte(raw[i:], '>')
			if end < 0 {
				break
			}
			tag := strings.ToLower(strings.TrimSpace(raw[i+2 : i+end]))
			for idx := len(stack) - 1; idx >= 1; idx-- {
				if stack[idx].tag == tag {
					stack = stack[:idx]
					break
				}
			}
			i += end + 1
			continue
		}

		// Opening tag <tag ...>
		tagEnd := findTagEnd(raw, i+1)
		if tagEnd < 0 {
			break
		}
		tagContent := raw[i+1 : tagEnd]
		selfClosing := false
		if strings.HasSuffix(tagContent, "/") {
			selfClosing = true
			tagContent = strings.TrimSpace(tagContent[:len(tagContent)-1])
		}
		tagName, attrs, bools, classes := parseTagAndAttrs(tagContent)
		i = tagEnd + 1
		if tagName == "" {
			continue
		}

		el := &domNode{
			kind:    kindElement,
			tag:     tagName,
			attrs:   attrs,
			bools:   bools,
			classes: classes,
			cssVars: make(map[string]string),
			events:  make(map[string][]view.EventHandler),
			scope:   attrs["data-fw"],
		}
		if v, ok := attrs["value"]; ok {
			el.value = v
			el.hasValue = true
		}
		if bools["checked"] {
			el.checked = true
		}
		appendToTop(el)

		if selfClosing || isVoidHTMLTag(tagName) {
			continue
		}

		if tagName == "script" || tagName == "style" || tagName == "textarea" || tagName == "title" {
			closeTag := "</" + tagName
			closeIdx := indexCaseInsensitive(raw[i:], closeTag)
			if closeIdx >= 0 {
				content := raw[i : i+closeIdx]
				if tagName == "textarea" || tagName == "title" {
					content = html.UnescapeString(content)
				}
				if content != "" {
					el.children = append(el.children, &domNode{kind: kindText, text: content, parent: el})
					if tagName == "textarea" {
						el.value = content
						el.hasValue = true
					}
				}
				gt := strings.IndexByte(raw[i+closeIdx:], '>')
				if gt >= 0 {
					i += closeIdx + gt + 1
				} else {
					i = n
				}
				continue
			}
		}

		stack = append(stack, el)
	}

	for _, c := range root.children {
		c.parent = nil
	}
	return root.children
}

func findTagEnd(raw string, start int) int {
	var quote byte
	for i := start; i < len(raw); i++ {
		c := raw[i]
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

func indexCaseInsensitive(s, sub string) int {
	if len(sub) == 0 {
		return 0
	}
	// Byte-wise ASCII folding keeps offsets valid for s itself; strings.ToLower
	// can change byte length (U+0130) or rewrite invalid UTF-8.
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			if lowerASCII(s[i+j]) != lowerASCII(sub[j]) {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func parseTagAndAttrs(src string) (tag string, attrs map[string]string, bools map[string]bool, classes []string) {
	attrs = make(map[string]string)
	bools = make(map[string]bool)

	src = strings.TrimSpace(src)
	if src == "" {
		return "", attrs, bools, nil
	}

	i := 0
	for i < len(src) && !isSpace(src[i]) {
		i++
	}
	tag = strings.ToLower(src[:i])

	for i < len(src) {
		for i < len(src) && isSpace(src[i]) {
			i++
		}
		if i >= len(src) {
			break
		}
		kStart := i
		for i < len(src) && !isSpace(src[i]) && src[i] != '=' {
			i++
		}
		name := strings.ToLower(src[kStart:i])
		for i < len(src) && isSpace(src[i]) {
			i++
		}
		if i < len(src) && src[i] == '=' {
			i++
			for i < len(src) && isSpace(src[i]) {
				i++
			}
			var val string
			if i < len(src) && (src[i] == '"' || src[i] == '\'') {
				q := src[i]
				i++
				vStart := i
				for i < len(src) && src[i] != q {
					i++
				}
				val = html.UnescapeString(src[vStart:i])
				if i < len(src) {
					i++
				}
			} else {
				vStart := i
				for i < len(src) && !isSpace(src[i]) {
					i++
				}
				val = html.UnescapeString(src[vStart:i])
			}
			if name == "class" {
				for _, c := range strings.Fields(val) {
					if c != "" && !slices.Contains(classes, c) {
						classes = append(classes, c)
					}
				}
			} else if name != "" {
				attrs[name] = val
			}
		} else if name != "" {
			bools[name] = true
		}
	}
	return tag, attrs, bools, classes
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

// attrKind classifies attributes whose values the SSR renderer sanitises, so
// the harness DOM carries exactly the attribute values a server render emits.
type attrKind uint8

const (
	attrKindPlain  attrKind = iota
	attrKindURL             // href, src, action, ...: sanitize.URL
	attrKindSrcset          // srcset: sanitize.Srcset, dropped when empty
	attrKindAnim            // SVG animation values/to/from/by: unsafe scheme neutralised
)

// attrKindOf returns the sanitisation class of an attribute name.
func attrKindOf(name string) attrKind {
	switch len(name) {
	case 2:
		if strings.EqualFold(name, "to") || strings.EqualFold(name, "by") {
			return attrKindAnim
		}
	case 4:
		if strings.EqualFold(name, "from") {
			return attrKindAnim
		}
	case 6:
		if strings.EqualFold(name, "srcset") {
			return attrKindSrcset
		}
		if strings.EqualFold(name, "values") {
			return attrKindAnim
		}
	}
	if sanitize.IsURLAttr(name) {
		return attrKindURL
	}
	return attrKindPlain
}

// sanitizeAttrValue applies the SSR sanitiser for kind to val. keep is false
// when the attribute must be omitted (an empty sanitised srcset). bypass is
// view.Attr.BypassURLSanitize, which never exempts srcset or animation values.
func sanitizeAttrValue(kind attrKind, name, val string, bypass bool) (out string, keep bool) {
	switch kind {
	case attrKindURL:
		if bypass {
			return val, true
		}
		out, _ = sanitize.URL(val)
		return out, true
	case attrKindSrcset:
		out = sanitize.Srcset(val)
		return out, out != ""
	case attrKindAnim:
		return sanitizeAnimValue(name, val), true
	}
	return val, true
}

// hasUnsafeAnimScheme reports whether candidate starts (ignoring control
// characters and leading spaces, ASCII case-insensitively) with a
// javascript:, vbscript: or data: scheme.
func hasUnsafeAnimScheme(candidate string) bool {
	var buf [11]byte
	n := 0
	started := false
	for i := 0; i < len(candidate) && n < len(buf); i++ {
		c := candidate[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		if !started && c == ' ' {
			continue
		}
		started = true
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[n] = c
		n++
	}
	s := string(buf[:n])
	return strings.HasPrefix(s, "javascript:") || strings.HasPrefix(s, "vbscript:") || strings.HasPrefix(s, "data:")
}

// sanitizeAnimValue mirrors the SSR renderer: an unsafe animation value, or an
// unsafe ';'-separated segment of values, becomes about:blank.
func sanitizeAnimValue(name, val string) string {
	if hasUnsafeAnimScheme(val) {
		return "about:blank"
	}
	if !strings.EqualFold(name, "values") || !strings.ContainsRune(val, ';') {
		return val
	}
	parts := strings.Split(val, ";")
	changed := false
	for i, p := range parts {
		if hasUnsafeAnimScheme(p) {
			parts[i] = "about:blank"
			changed = true
		}
	}
	if !changed {
		return val
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, "; ")
}

// isStyleAttrName reports whether name is the inline style attribute, which
// the strict CSP forbids; the framework styles through css instead.
func isStyleAttrName(name string) bool { return strings.EqualFold(name, "style") }

// isBlockedHarnessAttr reports whether a view attribute is never rendered.
func isBlockedHarnessAttr(name string) bool {
	return sanitize.IsBlockedAttr(name) || isStyleAttrName(name)
}

// foldKey returns the key in m equal to name ignoring ASCII case, so HTML
// attribute names that differ only by case address one entry like in a browser.
func foldKey[V any](m map[string]V, name string) (string, bool) {
	if _, ok := m[name]; ok {
		return name, true
	}
	for k := range m {
		if strings.EqualFold(k, name) {
			return k, true
		}
	}
	return name, false
}

// putAttr stores a value attribute case-insensitively (last writer wins, first
// spelling kept like SSR) and clears a same-named boolean attribute.
func (n *domNode) putAttr(name, val string) {
	if k, ok := foldKey(n.bools, name); ok {
		delete(n.bools, k)
	}
	k, _ := foldKey(n.attrs, name)
	n.attrs[k] = val
}

// putBool sets or clears a boolean attribute case-insensitively and clears a
// same-named value attribute when it turns on.
func (n *domNode) putBool(name string, on bool) {
	if on {
		if k, ok := foldKey(n.attrs, name); ok {
			delete(n.attrs, k)
		}
	}
	k, ok := foldKey(n.bools, name)
	if !on {
		if ok {
			delete(n.bools, k)
		}
		return
	}
	n.bools[k] = true
}

// dropAttr removes a value attribute case-insensitively.
func (n *domNode) dropAttr(name string) {
	if k, ok := foldKey(n.attrs, name); ok {
		delete(n.attrs, k)
	}
}

// laterAttrShadows reports whether a later attribute item in items (after
// index i) has the same name ignoring case, in which case the earlier item is
// skipped so only the last writer reaches the DOM. class merges instead.
func laterAttrShadows(items []view.Item, i int, name string) bool {
	if strings.EqualFold(name, "class") {
		return false
	}
	for j := i + 1; j < len(items); j++ {
		var other string
		switch it := items[j].(type) {
		case view.Attr:
			other = it.Name
		case view.DynamicAttr:
			other = it.Name
		case view.DynamicBoolAttr:
			other = it.Name
		default:
			continue
		}
		if strings.EqualFold(other, name) {
			return true
		}
	}
	return false
}

// isScriptOrStyleTag reports whether tag is script or style, ASCII case-insensitively.
func isScriptOrStyleTag(tag string) bool {
	return strings.EqualFold(tag, "script") || strings.EqualFold(tag, "style")
}

// insideRawTextScript reports whether n or an ancestor is a script or style
// element. SSR never renders a script/style nested in one, because it would end
// the outer raw-text element.
func insideRawTextScript(n *domNode) bool {
	for ; n != nil; n = n.parent {
		if n.kind == kindElement && (n.tag == "script" || n.tag == "style") {
			return true
		}
	}
	return false
}
