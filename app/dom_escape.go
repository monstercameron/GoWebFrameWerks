package app

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/simdfast"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// isValidFastTag reports whether tag is a safe HTML/SVG element tag name for
// template.innerHTML serialization (^[a-zA-Z][a-zA-Z0-9-]*$ and not a blocked
// raw-text or dangerous element tag).
func isValidFastTag(tag string) bool {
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
	return !isBlockedFastTag(tag)
}

func isBlockedFastTag(tag string) bool {
	if len(tag) < 4 || len(tag) > 8 {
		return false
	}
	var buf [8]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	switch string(buf[:len(tag)]) {
	case "script", "style", "iframe", "object", "embed", "base", "meta", "applet", "frame", "frameset":
		return true
	default:
		return false
	}
}

func isVoidFastTag(tag string) bool {
	if len(tag) < 2 || len(tag) > 6 {
		return false
	}
	var buf [6]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	switch string(buf[:len(tag)]) {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

// isValidFastAttr reports whether name is a safe attribute name for
// template.innerHTML serialization (^[a-zA-Z_:][a-zA-Z0-9_.:-]*$, not blocked
// by sanitize.IsBlockedAttr, and not "style").
func isValidFastAttr(name string) bool {
	if len(name) == 0 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_' || c0 == ':') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '.' && c != ':' && c != '-' {
			return false
		}
	}
	if strings.EqualFold(name, "style") {
		return false
	}
	return !sanitize.IsBlockedAttr(name)
}

// writeFastEscapedText appends s to b with &, <, and > escaped for safe HTML
// text content inside fast-mount template serialization.
func writeFastEscapedText(b *strings.Builder, s string) {
	if len(s) < 16 {
		start := 0
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c > '>' {
				continue
			}
			var esc string
			switch c {
			case '&':
				esc = "&amp;"
			case '<':
				esc = "&lt;"
			case '>':
				esc = "&gt;"
			default:
				continue
			}
			if i > start {
				b.WriteString(s[start:i])
			}
			b.WriteString(esc)
			start = i + 1
		}
		if start == 0 {
			b.WriteString(s)
		} else if start < len(s) {
			b.WriteString(s[start:])
		}
		return
	}
	idx := simdfast.FindHTMLEscapeText(s)
	if idx < 0 {
		b.WriteString(s)
		return
	}
	start := 0
	for {
		i := start + idx
		if i > start {
			b.WriteString(s[start:i])
		}
		switch s[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		}
		start = i + 1
		if start >= len(s) {
			return
		}
		idx = simdfast.FindHTMLEscapeText(s[start:])
		if idx < 0 {
			b.WriteString(s[start:])
			return
		}
	}
}

// writeFastEscapedAttr appends s to b with &, <, >, ", and ' escaped for safe
// double-quoted HTML attribute values inside fast-mount template serialization.
func writeFastEscapedAttr(b *strings.Builder, s string) {
	if len(s) < 16 {
		start := 0
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c > '>' {
				continue
			}
			var esc string
			switch c {
			case '&':
				esc = "&amp;"
			case '<':
				esc = "&lt;"
			case '>':
				esc = "&gt;"
			case '"':
				esc = "&#34;"
			case '\'':
				esc = "&#39;"
			default:
				continue
			}
			if i > start {
				b.WriteString(s[start:i])
			}
			b.WriteString(esc)
			start = i + 1
		}
		if start == 0 {
			b.WriteString(s)
		} else if start < len(s) {
			b.WriteString(s[start:])
		}
		return
	}
	idx := simdfast.FindHTMLEscapeAttr(s)
	if idx < 0 {
		b.WriteString(s)
		return
	}
	start := 0
	for {
		i := start + idx
		if i > start {
			b.WriteString(s[start:i])
		}
		switch s[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&#34;")
		case '\'':
			b.WriteString("&#39;")
		}
		start = i + 1
		if start >= len(s) {
			return
		}
		idx = simdfast.FindHTMLEscapeAttr(s[start:])
		if idx < 0 {
			b.WriteString(s[start:])
			return
		}
	}
}

func isSVGAnimFastAttr(name string) bool {
	return strings.EqualFold(name, "values") ||
		strings.EqualFold(name, "to") ||
		strings.EqualFold(name, "from") ||
		strings.EqualFold(name, "by")
}

func hasUnsafeFastAnimScheme(candidate string) bool {
	var buf [11]byte
	n := 0
	started := false
	for i := 0; i < len(candidate); i++ {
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
		if n == len(buf) {
			break
		}
	}
	s := string(buf[:n])
	return strings.HasPrefix(s, "javascript:") ||
		strings.HasPrefix(s, "vbscript:") ||
		strings.HasPrefix(s, "data:")
}

func sanitizeFastSVGAnimValue(name, val string) string {
	if hasUnsafeFastAnimScheme(val) {
		return "about:blank"
	}
	if !strings.EqualFold(name, "values") || !strings.ContainsRune(val, ';') {
		return val
	}
	parts := strings.Split(val, ";")
	changed := false
	for i, p := range parts {
		if hasUnsafeFastAnimScheme(p) {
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

func sanitizeFastAttrValue(name, val string, bypassURL bool) (string, bool) {
	if strings.EqualFold(name, "srcset") {
		safe := sanitize.Srcset(val)
		if safe == "" {
			return "", false
		}
		return safe, true
	}
	if !bypassURL && sanitize.IsURLAttr(name) {
		safe, _ := sanitize.URL(val)
		return safe, true
	}
	if isSVGAnimFastAttr(name) {
		return sanitizeFastSVGAnimValue(name, val), true
	}
	return val, true
}

// serializeFastElementHTML serializes el into HTML using the fast-mount
// escaping and sanitization boundary rules: strict ASCII tag/attr validation,
// blocked dangerous tags/attrs (script/style/iframe/object/embed/base/meta/
// applet/frame/frameset, on*, srcdoc, style), URL and srcset sanitization, and
// escaped text and attribute values.
func serializeFastElementHTML(el *view.ElementNode) string {
	if el == nil || !isValidFastTag(el.Tag) {
		return ""
	}
	var b strings.Builder
	b.Grow(128)
	writeFastElement(&b, el)
	return b.String()
}

func writeFastElement(b *strings.Builder, el *view.ElementNode) {
	if el == nil || !isValidFastTag(el.Tag) {
		return
	}
	b.WriteByte('<')
	b.WriteString(el.Tag)

	var classStr string
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && strings.EqualFold(it.Name, "class") && it.Value != "" {
				classStr = appendFastSpaceToken(classStr, it.Value)
			}
		case view.DynamicAttr:
			if strings.EqualFold(it.Name, "class") && it.Eval != nil {
				if v := it.Eval(rx.Untracked()); v != "" {
					classStr = appendFastSpaceToken(classStr, v)
				}
			}
		case view.StyleItem:
			if cls := it.StyleClassName(); cls != "" {
				classStr = appendFastSpaceToken(classStr, cls)
			}
		case view.ExternalClassItem:
			if it.ClassName != "" {
				classStr = appendFastSpaceToken(classStr, it.ClassName)
			}
		}
	}
	if classStr != "" {
		b.WriteString(` class="`)
		writeFastEscapedAttr(b, classStr)
		b.WriteByte('"')
	}

	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if !it.Set || strings.EqualFold(it.Name, "class") || !isValidFastAttr(it.Name) {
				continue
			}
			if it.Bool {
				b.WriteByte(' ')
				b.WriteString(it.Name)
				continue
			}
			val, ok := sanitizeFastAttrValue(it.Name, it.Value, it.BypassURLSanitize)
			if !ok {
				continue
			}
			b.WriteByte(' ')
			b.WriteString(it.Name)
			b.WriteString(`="`)
			writeFastEscapedAttr(b, val)
			b.WriteByte('"')

		case view.DynamicAttr:
			if strings.EqualFold(it.Name, "class") || !isValidFastAttr(it.Name) {
				continue
			}
			var val string
			if it.Eval != nil {
				val = it.Eval(rx.Untracked())
			}
			val, ok := sanitizeFastAttrValue(it.Name, val, false)
			if !ok || (val == "" && !it.KeepEmpty) {
				continue
			}
			b.WriteByte(' ')
			b.WriteString(it.Name)
			b.WriteString(`="`)
			writeFastEscapedAttr(b, val)
			b.WriteByte('"')

		case view.DynamicBoolAttr:
			if !isValidFastAttr(it.Name) {
				continue
			}
			if it.Eval != nil && it.Eval(rx.Untracked()) {
				b.WriteByte(' ')
				b.WriteString(it.Name)
			}
		}
	}

	b.WriteByte('>')
	if isVoidFastTag(el.Tag) {
		return
	}
	if fastTagIgnoresLeadingLF(el.Tag, el.Items) {
		b.WriteByte('\n')
	}

	for _, item := range el.Items {
		if cn, ok := item.(view.Node); ok {
			writeFastChildNode(b, cn)
		}
	}

	b.WriteString("</")
	b.WriteString(el.Tag)
	b.WriteByte('>')
}

func fastTagIgnoresLeadingLF(tag string, items []view.Item) bool {
	if !strings.EqualFold(tag, "pre") && !strings.EqualFold(tag, "listing") {
		return false
	}
	for _, item := range items {
		n, ok := item.(view.Node)
		if !ok || n == nil {
			continue
		}
		switch node := n.(type) {
		case view.TextNode:
			return strings.HasPrefix(node.Content, "\n")
		case *view.TextNode:
			return node != nil && strings.HasPrefix(node.Content, "\n")
		case *view.BindTextNode:
			return node != nil && node.Eval != nil && strings.HasPrefix(node.Eval(rx.Untracked()), "\n")
		default:
			return false
		}
	}
	return false
}

func writeFastChildNode(b *strings.Builder, n view.Node) {
	if n == nil {
		return
	}
	switch cn := n.(type) {
	case view.NoneNode, *view.NoneNode:
		return
	case view.TextNode:
		writeFastEscapedText(b, cn.Content)
	case *view.TextNode:
		if cn != nil {
			writeFastEscapedText(b, cn.Content)
		}
	case *view.BindTextNode:
		if cn != nil && cn.Eval != nil {
			writeFastEscapedText(b, cn.Eval(rx.Untracked()))
		}
	case *view.BindIntNode:
		if cn != nil && cn.Eval != nil {
			var buf [24]byte
			b.Write(strconv.AppendInt(buf[:0], int64(cn.Eval(rx.Untracked())), 10))
		}
	case *view.FragmentNode:
		if cn == nil {
			return
		}
		for _, item := range cn.Items {
			if sub, ok := item.(view.Node); ok {
				writeFastChildNode(b, sub)
			}
		}
	case *view.ElementNode:
		writeFastElement(b, cn)
	case view.RawHTMLNode, *view.RawHTMLNode,
		*view.CondNode, *view.SwitchNode, *view.ForNode,
		*view.AwaitNode, *view.SuspenseNode, *view.ErrorBoundaryNode, *view.PortalNode:
		b.WriteString("<!--$-->")
	}
}

func appendFastSpaceToken(base, tok string) string {
	if base == "" {
		return tok
	}
	return base + " " + tok
}
