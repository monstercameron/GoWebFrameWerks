package app

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func hydrateIsRCDATAOrRAWTEXTTag(tag string) bool {
	switch len(tag) {
	case 5:
		return hydrateEqualFoldASCII(tag, "title") || hydrateEqualFoldASCII(tag, "style")
	case 6:
		return hydrateEqualFoldASCII(tag, "option") || hydrateEqualFoldASCII(tag, "script")
	case 8:
		return hydrateEqualFoldASCII(tag, "textarea")
	default:
		return false
	}
}

func hydrateIsVoidTag(tag string) bool {
	switch len(tag) {
	case 2:
		return hydrateEqualFoldASCII(tag, "br") || hydrateEqualFoldASCII(tag, "hr")
	case 3:
		return hydrateEqualFoldASCII(tag, "col") || hydrateEqualFoldASCII(tag, "img") || hydrateEqualFoldASCII(tag, "wbr")
	case 4:
		return hydrateEqualFoldASCII(tag, "area") || hydrateEqualFoldASCII(tag, "base") || hydrateEqualFoldASCII(tag, "link") || hydrateEqualFoldASCII(tag, "meta")
	case 5:
		return hydrateEqualFoldASCII(tag, "embed") || hydrateEqualFoldASCII(tag, "input") || hydrateEqualFoldASCII(tag, "param") || hydrateEqualFoldASCII(tag, "track")
	case 6:
		return hydrateEqualFoldASCII(tag, "source")
	default:
		return false
	}
}

func hydrateIsValidHTMLTag(tag string) bool {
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

func hydrateEqualFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca := a[i]
		cb := b[i]
		if ca == cb {
			continue
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// isStaticSubtree reports whether node and all of its descendants contain zero
// reactive bindings, event handlers, refs, mount hooks, head directives, or
// dynamic control-flow boundaries. Bounded recursion depth ensures strict O(N).
func isStaticSubtree(node view.Node, depth int) bool {
	if node == nil {
		return true
	}
	if depth > 16 {
		return false
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode,
		view.TextNode, *view.TextNode,
		view.RawHTMLNode, *view.RawHTMLNode,
		*view.PortalSlotNode:
		return true
	case *view.FragmentNode:
		if n == nil {
			return true
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if _, ok := item.(view.HeadDirective); ok {
				return false
			}
			if _, ok := item.(view.GlobalEventHandler); ok {
				return false
			}
			if child, ok := item.(view.Node); ok {
				if !isStaticSubtree(child, depth+1) {
					return false
				}
			}
		}
		return true
	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return true
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			switch it := item.(type) {
			case view.Attr, view.StyleItem, view.ExternalClassItem:
				// Static element metadata.
			case view.Node:
				if !isStaticSubtree(it, depth+1) {
					return false
				}
			default:
				// DynamicAttr, DynamicBoolAttr, BindValue/Checked/Select/Files,
				// EventHandler, GlobalEventHandler, RefBinding, MountHook,
				// DynamicStyleItem, DynamicCSSVarItem, HeadDirective.
				return false
			}
		}
		return true
	default:
		// BindText, BindInt, Cond, Switch, For, ErrorBoundary, Suspense, Await, Portal.
		return false
	}
}

func intMatchesASCII(v int, s string) bool {
	if len(s) == 0 {
		return false
	}
	var buf [24]byte
	b := strconv.AppendInt(buf[:0], int64(v), 10)
	if len(b) != len(s) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[i] != s[i] {
			return false
		}
	}
	return true
}

// matchScopeComment verifies html[pos:endPos] starts with
// "<!--" + leadByte + forScope + ":K:" + keyEsc + "." + idx + "-->"
// with zero heap allocations, returning the index immediately after "-->".
func matchScopeComment(html string, pos, endPos int, leadByte byte, forScope, keyEsc string, idx int32) (int, bool) {
	var numBuf [16]byte
	num := strconv.AppendInt(numBuf[:0], int64(idx), 10)
	total := 5 + len(forScope) + 3 + len(keyEsc) + 1 + len(num) + 3
	if pos+total > endPos {
		return 0, false
	}
	if html[pos] != '<' || html[pos+1] != '!' || html[pos+2] != '-' || html[pos+3] != '-' || html[pos+4] != leadByte {
		return 0, false
	}
	p := pos + 5
	if html[p:p+len(forScope)] != forScope {
		return 0, false
	}
	p += len(forScope)
	if html[p] != ':' || html[p+1] != 'K' || html[p+2] != ':' {
		return 0, false
	}
	p += 3
	if html[p:p+len(keyEsc)] != keyEsc {
		return 0, false
	}
	p += len(keyEsc)
	if html[p] != '.' {
		return 0, false
	}
	p++
	for i := 0; i < len(num); i++ {
		if html[p+i] != num[i] {
			return 0, false
		}
	}
	p += len(num)
	if html[p] != '-' || html[p+1] != '-' || html[p+2] != '>' {
		return 0, false
	}
	return p + 3, true
}

func equalsScopeParts(val, forScope, keyEsc string, idx int32) bool {
	var numBuf [16]byte
	num := strconv.AppendInt(numBuf[:0], int64(idx), 10)
	if len(val) != len(forScope)+3+len(keyEsc)+1+len(num) {
		return false
	}
	p := 0
	if val[p:p+len(forScope)] != forScope {
		return false
	}
	p += len(forScope)
	if val[p] != ':' || val[p+1] != 'K' || val[p+2] != ':' {
		return false
	}
	p += 3
	if val[p:p+len(keyEsc)] != keyEsc {
		return false
	}
	p += len(keyEsc)
	if val[p] != '.' {
		return false
	}
	p++
	for i := 0; i < len(num); i++ {
		if val[p+i] != num[i] {
			return false
		}
	}
	return true
}

// matchOpenTag verifies html[pos:endPos] begins with <tag ...> (case-insensitive),
// returns the attribute span and index immediately after '>', or ok=false on mismatch.
func matchOpenTag(html string, pos, endPos int, wantTag string) (attrStart, attrEnd, after int, ok bool) {
	if pos >= endPos || html[pos] != '<' {
		return 0, 0, 0, false
	}
	i := pos + 1
	tlen := len(wantTag)
	if i+tlen > endPos || !hydrateEqualFoldASCII(html[i:i+tlen], wantTag) {
		return 0, 0, 0, false
	}
	i += tlen
	if i >= endPos {
		return 0, 0, 0, false
	}
	c := html[i]
	if c == '>' {
		return i, i, i + 1, true
	}
	if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '/' {
		return 0, 0, 0, false
	}
	aStart := i
	var quote byte
	for i < endPos {
		ch := html[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if ch == '>' {
			return aStart, i, i + 1, true
		}
		i++
	}
	return 0, 0, 0, false
}

// attrSpanHasDataFWParts checks whether an HTML open tag's attribute span contains
// data-fw="<forScope>:K:<keyEsc>.<idx>" outside quoted attribute values with zero allocations.
func attrSpanHasDataFWParts(attrSpan, forScope, keyEsc string, idx int32) bool {
	n := len(attrSpan)
	i := 0
	for i < n {
		for i < n && (attrSpan[i] == ' ' || attrSpan[i] == '\t' || attrSpan[i] == '\n' || attrSpan[i] == '\r' || attrSpan[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && attrSpan[i] != '=' && attrSpan[i] != ' ' && attrSpan[i] != '\t' && attrSpan[i] != '\n' && attrSpan[i] != '\r' {
			i++
		}
		name := attrSpan[nameStart:i]
		for i < n && (attrSpan[i] == ' ' || attrSpan[i] == '\t' || attrSpan[i] == '\n' || attrSpan[i] == '\r') {
			i++
		}
		if i < n && attrSpan[i] == '=' {
			i++
			for i < n && (attrSpan[i] == ' ' || attrSpan[i] == '\t' || attrSpan[i] == '\n' || attrSpan[i] == '\r') {
				i++
			}
			if i >= n {
				break
			}
			var val string
			if attrSpan[i] == '"' || attrSpan[i] == '\'' {
				q := attrSpan[i]
				i++
				vStart := i
				for i < n && attrSpan[i] != q {
					i++
				}
				val = attrSpan[vStart:i]
				if i < n {
					i++
				}
			} else {
				vStart := i
				for i < n && attrSpan[i] != ' ' && attrSpan[i] != '\t' && attrSpan[i] != '\n' && attrSpan[i] != '\r' {
					i++
				}
				val = attrSpan[vStart:i]
			}
			if name == "data-fw" && equalsScopeParts(val, forScope, keyEsc, idx) {
				return true
			}
		}
	}
	return false
}

// matchCloseTag verifies html[pos:endPos] begins with </tag> and returns the index after '>'.
func matchCloseTag(html string, pos, endPos int, wantTag string) (int, bool) {
	if pos+2 >= endPos || html[pos] != '<' || html[pos+1] != '/' {
		return 0, false
	}
	i := pos + 2
	tlen := len(wantTag)
	if i+tlen >= endPos || !hydrateEqualFoldASCII(html[i:i+tlen], wantTag) {
		return 0, false
	}
	i += tlen
	for i < endPos && (html[i] == ' ' || html[i] == '\t' || html[i] == '\n' || html[i] == '\r') {
		i++
	}
	if i >= endPos || html[i] != '>' {
		return 0, false
	}
	return i + 1, true
}

// skipToClosingTag advances past the interior of a static element until its
// matching closing </targetTag>, properly handling nested same-name tags, void
// tags, comments, and quoted attributes.
func skipToClosingTag(html string, pos, endPos int, targetTag string) int {
	depth := 1
	for pos < endPos {
		rel := strings.IndexByte(html[pos:endPos], '<')
		if rel < 0 {
			return -1
		}
		pos += rel
		if pos+4 <= endPos && html[pos+1] == '!' && html[pos+2] == '-' && html[pos+3] == '-' {
			endC := strings.Index(html[pos+4:endPos], "-->")
			if endC < 0 {
				return -1
			}
			pos = pos + 4 + endC + 3
			continue
		}
		if pos+1 < endPos && html[pos+1] == '/' {
			i := pos + 2
			tStart := i
			for i < endPos && html[i] != '>' && html[i] != ' ' && html[i] != '\t' && html[i] != '\n' && html[i] != '\r' {
				i++
			}
			closeTag := html[tStart:i]
			gt := strings.IndexByte(html[i:endPos], '>')
			if gt < 0 {
				return -1
			}
			pos = i + gt + 1
			if hydrateEqualFoldASCII(closeTag, targetTag) {
				depth--
				if depth == 0 {
					return pos
				}
			}
			continue
		}
		// Opening tag
		i := pos + 1
		tStart := i
		for i < endPos && html[i] != '>' && html[i] != ' ' && html[i] != '\t' && html[i] != '\n' && html[i] != '\r' && html[i] != '/' {
			i++
		}
		openTag := html[tStart:i]
		var quote byte
		for i < endPos {
			ch := html[i]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				i++
				continue
			}
			if ch == '>' {
				i++
				break
			}
			i++
		}
		pos = i
		if hydrateEqualFoldASCII(openTag, targetTag) && !hydrateIsVoidTag(openTag) {
			depth++
		}
	}
	return -1
}

// unescapeInnerHTMLText decodes HTML entities emitted by Element.innerHTML text
// serialization, using a zero-allocation fast path when no '&' is present.
func unescapeInnerHTMLText(s string) string {
	firstAmp := strings.IndexByte(s, '&')
	if firstAmp < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:firstAmp])
	i := firstAmp
	for i < len(s) {
		if s[i] != '&' {
			next := strings.IndexByte(s[i:], '&')
			if next < 0 {
				b.WriteString(s[i:])
				break
			}
			b.WriteString(s[i : i+next])
			i += next
			continue
		}
		semi := strings.IndexByte(s[i:], ';')
		if semi > 1 && semi <= 10 {
			ent := s[i+1 : i+semi]
			switch ent {
			case "amp":
				b.WriteByte('&')
				i += semi + 1
				continue
			case "lt":
				b.WriteByte('<')
				i += semi + 1
				continue
			case "gt":
				b.WriteByte('>')
				i += semi + 1
				continue
			case "quot":
				b.WriteByte('"')
				i += semi + 1
				continue
			case "apos", "#39", "#x27", "#X27":
				b.WriteByte('\'')
				i += semi + 1
				continue
			case "nbsp":
				b.WriteString("\u00a0")
				i += semi + 1
				continue
			}
			if len(ent) > 1 && ent[0] == '#' {
				var code uint64
				var err error
				if len(ent) > 2 && (ent[1] == 'x' || ent[1] == 'X') {
					code, err = strconv.ParseUint(ent[2:], 16, 32)
				} else {
					code, err = strconv.ParseUint(ent[1:], 10, 32)
				}
				if err == nil && code > 0 && code <= 0x10FFFF {
					b.WriteRune(rune(code))
					i += semi + 1
					continue
				}
			}
		}
		b.WriteByte('&')
		i++
	}
	return b.String()
}

// escapeQueryKey matches net/url.QueryEscape encoding for hydration key lookup
// without importing net/url. Uses a zero-allocation fast path for safe ASCII keys.
func escapeQueryKey(s string) string {
	needsEscape := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~') {
			needsEscape = true
			break
		}
	}
	if !needsEscape {
		return s
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		if c == ' ' {
			b.WriteByte('+')
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}
