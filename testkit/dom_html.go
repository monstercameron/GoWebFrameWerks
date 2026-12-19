//go:build !js || !wasm

package testkit

import (
	"html"
	"slices"

	"strings"
)

func nodeText(n *domNode) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	writeNodeText(n, &b)
	return b.String()
}

func writeNodeText(n *domNode, b *strings.Builder) {
	if n == nil {
		return
	}
	switch n.kind {
	case kindText:
		b.WriteString(n.text)
	case kindElement, kindRoot, kindAnchor:
		for _, c := range n.children {
			writeNodeText(c, b)
		}
	}
}

func isVoidHTMLTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

// writeNodeHTMLRaw serialises n. Text under script and style is written raw,
// like app/ssr.go writeSafeRAWTEXT, so HTML() matches the server bytes; rawTag
// is the enclosing RAWTEXT element tag ("script" or "style"), or "" outside one.
func writeNodeHTMLRaw(n *domNode, b *strings.Builder, rawTag string) {
	if n == nil {
		return
	}
	switch n.kind {
	case kindText:
		if rawTag != "" {
			writeRawTextBody(b, n.text, rawTag)
			return
		}
		b.WriteString(html.EscapeString(n.text))
	case kindComment:
		b.WriteString("<!--")
		b.WriteString(n.text)
		b.WriteString("-->")
	case kindRoot, kindAnchor:
		for _, c := range n.children {
			writeNodeHTMLRaw(c, b, rawTag)
		}
	case kindElement:
		b.WriteByte('<')
		b.WriteString(n.tag)
		if len(n.classes) > 0 {
			b.WriteString(` class="`)
			b.WriteString(html.EscapeString(strings.Join(n.classes, " ")))
			b.WriteByte('"')
		}
		if len(n.attrs) > 0 {
			keys := make([]string, 0, len(n.attrs))
			for k := range n.attrs {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				b.WriteByte(' ')
				b.WriteString(k)
				b.WriteString(`="`)
				b.WriteString(html.EscapeString(n.attrs[k]))
				b.WriteByte('"')
			}
		}
		if len(n.bools) > 0 {
			keys := make([]string, 0, len(n.bools))
			for k, on := range n.bools {
				if on {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			for _, k := range keys {
				b.WriteByte(' ')
				b.WriteString(k)
			}
		}
		b.WriteByte('>')
		if isVoidHTMLTag(n.tag) {
			return
		}
		childRaw := ""
		if n.tag == "script" || n.tag == "style" {
			childRaw = n.tag
		}
		for _, c := range n.children {
			writeNodeHTMLRaw(c, b, childRaw)
		}
		if n.tag == "textarea" && n.hasValue && len(n.children) == 0 {
			b.WriteString(html.EscapeString(n.value))
		}
		b.WriteString("</")
		b.WriteString(n.tag)
		b.WriteByte('>')
	}
}

// writeRawTextBody writes script/style text without entity escaping, turning a
// "</tag" breakout into "<\/tag" exactly as app/ssr.go writeSafeRAWTEXT does.
func writeRawTextBody(b *strings.Builder, s, tag string) {
	start := 0
	for i := 0; i+2+len(tag) <= len(s); i++ {
		if s[i] == '<' && s[i+1] == '/' && strings.EqualFold(s[i+2:i+2+len(tag)], tag) {
			b.WriteString(s[start : i+1])
			b.WriteByte('\\')
			start = i + 1
			i += 1 + len(tag)
		}
	}
	b.WriteString(s[start:])
}

// HTML returns the serialized inner HTML of the mounted headless DOM.
func (d *TestDOM) HTML() string {
	if d == nil {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var b strings.Builder
	writeNodeHTMLRaw(d.root, &b, "")
	return b.String()
}

// Text returns the concatenated text content of the mounted headless DOM.
func (d *TestDOM) Text() string {
	if d == nil {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return nodeText(d.root)
}

func implicitRole(n *domNode) string {
	if n == nil || n.kind != kindElement {
		return ""
	}
	if r, ok := n.attrs["role"]; ok && r != "" {
		return r
	}
	switch n.tag {
	case "button":
		return "button"
	case "a":
		if _, hasHref := n.attrs["href"]; hasHref {
			return "link"
		}
	case "input":
		typ := strings.ToLower(n.attrs["type"])
		switch typ {
		case "", "text", "email", "password", "search", "tel", "url":
			return "textbox"
		case "checkbox":
			return "checkbox"
		case "radio":
			return "radio"
		case "number":
			return "spinbutton"
		case "range":
			return "slider"
		case "submit", "button", "reset":
			return "button"
		}
	case "textarea":
		return "textbox"
	case "select":
		return "combobox"
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return "heading"
	case "main":
		return "main"
	case "nav":
		return "navigation"
	case "dialog":
		return "dialog"
	case "ul", "ol":
		return "list"
	case "li":
		return "listitem"
	case "form":
		return "form"
	case "img":
		return "img"
	}
	return ""
}

func accessibleNameLocked(root, n *domNode) string {
	if n == nil {
		return ""
	}
	if lbl := strings.TrimSpace(n.attrs["aria-label"]); lbl != "" {
		return lbl
	}
	if id := n.attrs["id"]; id != "" && root != nil {
		lblNode := findNodeDFS(root, func(cand *domNode) bool {
			return cand.kind == kindElement && cand.tag == "label" && cand.attrs["for"] == id
		})
		if lblNode != nil {
			return strings.TrimSpace(nodeText(lblNode))
		}
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "label" {
			return strings.TrimSpace(nodeText(p))
		}
	}
	if n.tag == "img" {
		return strings.TrimSpace(n.attrs["alt"])
	}
	return strings.TrimSpace(nodeText(n))
}
