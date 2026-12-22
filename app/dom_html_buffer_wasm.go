//go:build js && wasm

package app

import (
	"strings"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// htmlBuf is a reusable byte buffer for synchronous template HTML serialization.
// Unlike strings.Builder.Reset() (which discards the backing slice on every reset),
// htmlBuf retains its capacity across mounts and exposes a temporary unsafe.String
// view solely for synchronous syscall/js DOM calls before returning to the free list.
type htmlBuf struct {
	buf []byte
}

func (b *htmlBuf) grow(need int) {
	if cap(b.buf)-len(b.buf) >= need {
		return
	}
	newCap := cap(b.buf)*2 + need
	if newCap < 4096 {
		newCap = 4096
	}
	nb := make([]byte, len(b.buf), newCap)
	copy(nb, b.buf)
	b.buf = nb
}

func (b *htmlBuf) writeByte(c byte) {
	b.buf = append(b.buf, c)
}

func (b *htmlBuf) writeString(s string) {
	b.buf = append(b.buf, s...)
}

func (b *htmlBuf) writeOpenTag(tag string) {
	n := len(b.buf)
	need := n + len(tag) + 1
	if need <= cap(b.buf) {
		buf := b.buf[:need]
		buf[n] = '<'
		copy(buf[n+1:], tag)
		b.buf = buf
		return
	}
	b.buf = append(append(b.buf, '<'), tag...)
}

func (b *htmlBuf) writeCloseTag(tag string) {
	n := len(b.buf)
	need := n + len(tag) + 3
	if need <= cap(b.buf) {
		buf := b.buf[:need]
		buf[n] = '<'
		buf[n+1] = '/'
		copy(buf[n+2:], tag)
		buf[need-1] = '>'
		b.buf = buf
		return
	}
	b.buf = append(append(append(b.buf, '<', '/'), tag...), '>')
}

// closeElement writes the end tag of el, whose start tag ends at openEnd. The
// HTML parser drops the one LF that directly follows <pre> or <listing>, so
// when the first byte of content is LF an extra LF is inserted after the start
// tag; the parsed text then matches the createElement path and SSR. Only that
// first byte is inspected, so the common case is one comparison.
func (b *htmlBuf) closeElement(tag string, openEnd int) {
	if (tag == "pre" || tag == "listing") && len(b.buf) > openEnd && b.buf[openEnd] == '\n' {
		b.buf = append(b.buf, '\n')
		copy(b.buf[openEnd+1:], b.buf[openEnd:])
		b.buf[openEnd] = '\n'
	}
	b.writeCloseTag(tag)
}

func (b *htmlBuf) unsafeString() string {
	if len(b.buf) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b.buf), len(b.buf))
}

func (rt *wasmRuntime) getHTMLBuf() *htmlBuf {
	rt.htmlBufMu.Lock()
	if rt.htmlBufN > 0 {
		rt.htmlBufN--
		b := rt.htmlBufFree[rt.htmlBufN]
		rt.htmlBufFree[rt.htmlBufN] = nil
		rt.htmlBufMu.Unlock()
		b.buf = b.buf[:0]
		return b
	}
	rt.htmlBufMu.Unlock()
	return &htmlBuf{buf: make([]byte, 0, 4096)}
}

func (rt *wasmRuntime) putHTMLBuf(b *htmlBuf) {
	if b == nil || cap(b.buf) > 1<<20 {
		return
	}
	b.buf = b.buf[:0]
	rt.htmlBufMu.Lock()
	if rt.htmlBufN < len(rt.htmlBufFree) {
		rt.htmlBufFree[rt.htmlBufN] = b
		rt.htmlBufN++
	}
	rt.htmlBufMu.Unlock()
}

var htmlEscapeMask = [256]uint8{
	'&':  3,
	'<':  3,
	'>':  3,
	'"':  2,
	'\'': 2,
}

func isSpecialHTMLTagLower(tag string) bool {
	if len(tag) < 3 {
		return false
	}
	switch tag {
	case "html", "head", "body", "style", "title", "script", "template", "noscript", "textarea",
		"xmp", "iframe", "noembed", "noframes", "plaintext":
		// Raw-text and RCDATA elements: their content is not parsed as markup, so
		// serialising child elements into the innerHTML string would let a nested
		// tag terminate the parent early. They always take the createElement path.
		return true
	default:
		return false
	}
}

//go:noinline
func isSpecialHTMLTagSlow(tag string) bool {
	if len(tag) > 9 || !hasUpperASCII(tag) {
		return false
	}
	var buf [9]byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return isSpecialHTMLTagLower(string(buf[:len(tag)]))
}

func isSpecialHTMLTag(tag string) bool {
	if isSpecialHTMLTagLower(tag) {
		return true
	}
	return len(tag) >= 3 && len(tag) <= 9 && isSpecialHTMLTagSlow(tag)
}

func isURLAttrFastSafe(name string) bool {
	if len(name) < 3 || len(name) > 10 {
		return false
	}
	switch name[0] {
	case 's', 'h', 'c', 'a', 'p', 'x', 'f':
		return isURLAttrLower(name)
	case 'S', 'H', 'C', 'A', 'P', 'X', 'F':
		return isURLAttrSlow(name)
	default:
		return false
	}
}

func isTableWithDirectTR(el *view.ElementNode) bool {
	if len(el.Tag) != 5 {
		return false
	}
	if el.Tag != "table" && (el.SafeTag || !eqFoldASCII(el.Tag, "table")) {
		return false
	}
	for _, it := range el.Items {
		if child, ok := it.(*view.ElementNode); ok && len(child.Tag) == 2 && (child.Tag == "tr" || (!child.SafeTag && eqFoldASCII(child.Tag, "tr"))) {
			return true
		}
	}
	return false
}

// parserOpen records which parser-sensitive elements are open around a node
// while a subtree is serialised. The HTML parser closes an open p when it meets a
// block start tag, and it closes an open a, button, form or li when it meets the
// same tag again, even through inline elements in between.
type parserOpen struct {
	p, a, button, form, li bool
}

// enter returns the open set for the children of an element named tag.
func (o parserOpen) enter(tag string) parserOpen {
	switch {
	case eqFoldASCII(tag, "p"):
		o.p = true
	case eqFoldASCII(tag, "a"):
		o.a = true
	case eqFoldASCII(tag, "button"):
		o.button = true
	case eqFoldASCII(tag, "form"):
		o.form = true
	case eqFoldASCII(tag, "li"):
		o.li = true
	}
	return o
}

// parserRestructures reports whether a child element named child, placed
// directly under parent, would be moved or dropped by the HTML parser when the
// subtree is serialised into one markup string. It covers the table insertion
// rules (foster parenting, implied tbody, dropped table parts) and select.
func parserRestructures(parent, child string) bool {
	switch {
	case eqFoldASCII(parent, "select"):
		return !(eqFoldASCII(child, "option") || eqFoldASCII(child, "optgroup") ||
			eqFoldASCII(child, "script") || eqFoldASCII(child, "template"))
	case eqFoldASCII(parent, "table"):
		return !(eqFoldASCII(child, "caption") || eqFoldASCII(child, "colgroup") ||
			eqFoldASCII(child, "tbody") || eqFoldASCII(child, "thead") ||
			eqFoldASCII(child, "tfoot") || eqFoldASCII(child, "script") ||
			eqFoldASCII(child, "template") || eqFoldASCII(child, "style"))
	case eqFoldASCII(parent, "tbody"), eqFoldASCII(parent, "thead"), eqFoldASCII(parent, "tfoot"):
		return !(eqFoldASCII(child, "tr") || eqFoldASCII(child, "script") ||
			eqFoldASCII(child, "template") || eqFoldASCII(child, "style"))
	case eqFoldASCII(parent, "tr"):
		return !(eqFoldASCII(child, "td") || eqFoldASCII(child, "th") ||
			eqFoldASCII(child, "script") || eqFoldASCII(child, "template") || eqFoldASCII(child, "style"))
	case eqFoldASCII(parent, "colgroup"):
		return !(eqFoldASCII(child, "col") || eqFoldASCII(child, "template"))
	}
	// Table parts outside a table context are dropped or foster-parented.
	switch strings.ToLower(child) {
	case "tr", "tbody", "thead", "tfoot", "caption", "colgroup", "col", "td", "th":
		return true
	}
	return false
}

// parserClosesOpen reports whether child, nested under open, makes the HTML
// parser close or rebuild an element that is still open.
func parserClosesOpen(open parserOpen, child string) bool {
	switch strings.ToLower(child) {
	case "address", "article", "aside", "blockquote", "details", "dialog", "dd", "div",
		"dl", "dt", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4",
		"h5", "h6", "header", "hgroup", "hr", "li", "main", "menu", "nav", "ol", "p",
		"pre", "section", "table", "ul":
		if open.p {
			return true
		}
	}
	switch {
	case open.a && eqFoldASCII(child, "a"):
		return true
	case open.button && eqFoldASCII(child, "button"):
		return true
	case open.form && eqFoldASCII(child, "form"):
		return true
	case open.li && eqFoldASCII(child, "li"):
		return true
	}
	return false
}

// parserFostersText reports whether the HTML parser moves non-whitespace text
// placed directly under an element named tag out in front of the table.
func parserFostersText(tag string) bool {
	return eqFoldASCII(tag, "table") || eqFoldASCII(tag, "tbody") || eqFoldASCII(tag, "thead") ||
		eqFoldASCII(tag, "tfoot") || eqFoldASCII(tag, "tr")
}

// hasNonSpace reports whether s holds a character other than the five ASCII
// whitespace characters the parser keeps in place inside table contexts.
func hasNonSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\f', '\r':
		default:
			return true
		}
	}
	return false
}

// parserSafeItems reports whether the children items of an element named
// parentTag, with the parser-sensitive elements in open already open, survive
// the HTML parser unchanged. Fragments are looked through because their children
// are serialised inline under parentTag.
func parserSafeItems(parentTag string, open parserOpen, items []view.Item) bool {
	for _, it := range items {
		switch c := it.(type) {
		case *view.ElementNode:
			if c == nil || c.Tag == "" {
				continue
			}
			if parserRestructures(parentTag, c.Tag) || parserClosesOpen(open, c.Tag) {
				return false
			}
			if !parserSafeItems(c.Tag, open.enter(c.Tag), c.Items) {
				return false
			}
		case *view.FragmentNode:
			if c == nil {
				continue
			}
			if !parserSafeItems(parentTag, open, c.Items) {
				return false
			}
		case view.TextNode:
			if parserFostersText(parentTag) && hasNonSpace(c.Content) {
				return false
			}
		case *view.TextNode:
			if c != nil && parserFostersText(parentTag) && hasNonSpace(c.Content) {
				return false
			}
		}
	}
	return true
}

// parserSafeSubtree reports whether serialising el into markup keeps every
// element where it was built. Callers use it before the string-based mount path.
func parserSafeSubtree(el *view.ElementNode) bool {
	var open parserOpen
	return parserSafeItems(el.Tag, open.enter(el.Tag), el.Items)
}
