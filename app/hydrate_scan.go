package app

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

var (
	validTagByte = func() [256]uint8 {
		var t [256]uint8
		for c := 'a'; c <= 'z'; c++ {
			t[c] = 3
		}
		for c := 'A'; c <= 'Z'; c++ {
			t[c] = 3
		}
		for c := '0'; c <= '9'; c++ {
			t[c] = 1
		}
		t['-'] = 1
		return t
	}()

	validAttrByte = func() [256]uint8 {
		var t [256]uint8
		for c := 'a'; c <= 'z'; c++ {
			t[c] = 3
		}
		for c := 'A'; c <= 'Z'; c++ {
			t[c] = 3
		}
		for c := '0'; c <= '9'; c++ {
			t[c] = 1
		}
		t['_'] = 3
		t[':'] = 3
		t['.'] = 1
		t['-'] = 1
		return t
	}()
)

func isValidTagASCII(tag string) bool {
	if len(tag) == 0 || validTagByte[tag[0]]&2 == 0 {
		return false
	}
	for i := 1; i < len(tag); i++ {
		if validTagByte[tag[i]] == 0 {
			return false
		}
	}
	return true
}

func isValidAttrASCII(name string) bool {
	if len(name) == 0 || validAttrByte[name[0]]&2 == 0 {
		return false
	}
	for i := 1; i < len(name); i++ {
		if validAttrByte[name[i]] == 0 {
			return false
		}
	}
	return true
}

//go:noinline
func eqFoldASCII(a, lowerB string) bool {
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

//go:noinline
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

func isBlockedAttrFast(name string) bool {
	// Precondition: name passed isValidAttrASCII (len > 0, no spaces/controls).
	c0 := name[0]
	if c0 == 'o' || c0 == 'O' {
		return len(name) >= 2 && (name[1] == 'n' || name[1] == 'N')
	}
	if c0 == 's' || c0 == 'S' {
		return len(name) == 6 && (name == "srcdoc" || eqFoldASCII(name, "srcdoc"))
	}
	return false
}

func isClassAttrFast(name string) bool {
	return len(name) == 5 && (name == "class" || ((name[0] == 'c' || name[0] == 'C') && eqFoldASCII(name, "class")))
}

func isStyleAttrFast(name string) bool {
	return len(name) == 5 && (name == "style" || ((name[0] == 's' || name[0] == 'S') && eqFoldASCII(name, "style")))
}

func hasUpperASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

func isURLAttrLower(name string) bool {
	switch name {
	case "src", "href", "cite", "action", "poster", "xlink:href", "formaction":
		return true
	default:
		return false
	}
}

//go:noinline
func isURLAttrSlow(name string) bool {
	if len(name) > 10 || !hasUpperASCII(name) {
		return false
	}
	var buf [10]byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return isURLAttrLower(string(buf[:len(name)]))
}

func isURLAttrFast(name string) bool {
	if isURLAttrLower(name) {
		return true
	}
	return len(name) >= 3 && len(name) <= 10 && isURLAttrSlow(name)
}

func isVoidHTMLTagLower(tag string) bool {
	switch tag {
	case "br", "hr", "img", "col", "wbr", "meta", "link", "area", "base",
		"input", "embed", "param", "track", "source":
		return true
	default:
		return false
	}
}

//go:noinline
func isVoidHTMLTagSlow(tag string) bool {
	if len(tag) > 6 || !hasUpperASCII(tag) {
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
	return isVoidHTMLTagLower(string(buf[:len(tag)]))
}

func isVoidHTMLTag(tag string) bool {
	if isVoidHTMLTagLower(tag) {
		return true
	}
	return len(tag) >= 2 && len(tag) <= 6 && isVoidHTMLTagSlow(tag)
}

func hydrateIsRCDATAOrRAWTEXTTagLower(tag string) bool {
	switch tag {
	case "title", "style", "option", "script", "textarea":
		return true
	default:
		return false
	}
}

//go:noinline
func hydrateIsRCDATAOrRAWTEXTTagSlow(tag string) bool {
	if len(tag) > 8 || !hasUpperASCII(tag) {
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
	return hydrateIsRCDATAOrRAWTEXTTagLower(string(buf[:len(tag)]))
}

func hydrateIsRCDATAOrRAWTEXTTag(tag string) bool {
	if hydrateIsRCDATAOrRAWTEXTTagLower(tag) {
		return true
	}
	return len(tag) >= 5 && len(tag) <= 8 && hydrateIsRCDATAOrRAWTEXTTagSlow(tag)
}

func hydrateIsVoidTag(tag string) bool {
	return isVoidHTMLTag(tag)
}

func hydrateIsValidHTMLTag(tag string) bool {
	return isValidTagASCII(tag)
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
		// Text, TextInt, Cond, Switch, For, ErrorBoundary, Suspense, Await, Portal.
		return false
	}
}

// hasHydrationBoundaryMarker reports whether el itself marks a hydration skip
// boundary (data-fw-static="1" or a valid data-fw-island="<name>") and has
// zero dynamic bindings, events, refs, mount hooks, or head directives directly
// on its own node. Checking only el.Items is O(len(el.Items)) with zero child
// traversal and zero allocations.
func hasHydrationBoundaryMarker(el *view.ElementNode) bool {
	if el == nil {
		return false
	}
	marked := false
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if it.Set && len(it.Name) == 14 {
				if (it.Name == RenderStaticAttr && it.Value == "1") ||
					(it.Name == IslandAttrName && IsValidIslandName(it.Value)) {
					marked = true
				}
			}
		case view.StyleItem, view.ExternalClassItem, view.Node:
			// Static metadata or child node (skipped in O(1) when marked).
		default:
			// DynamicAttr, DynamicBoolAttr, Bind*, EventHandler,
			// GlobalEventHandler, RefBinding, MountHook, DynamicStyleItem,
			// DynamicCSSVarItem, HeadDirective.
			return false
		}
	}
	return marked
}

func scanContainsBindOrControl(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
		return n != nil
	case *view.CondNode:
		return n != nil
	case *view.SwitchNode:
		return n != nil
	case *view.ForNode:
		return n != nil
	case *view.ErrorBoundaryNode:
		return n != nil
	case *view.SuspenseNode:
		return n != nil
	case *view.AwaitNode:
		return n != nil
	case *view.FragmentNode:
		if n == nil {
			return false
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok && scanContainsBindOrControl(child) {
				return true
			}
		}
	}
	return false
}

// countSkippedScopes returns how many outer-scope indices (nextChildIdx,
// nextPortalID, nextAwaitIdx) SSR consumed while rendering node, without
// invoking any reactive callbacks or touching the DOM. Keeping these counters
// aligned lets hydration skip data-fw-static="1" and data-fw-island subtrees
// without desynchronizing subsequent sibling scopes.
func countSkippedScopes(node view.Node, inRawText bool) (childScopes, portals, awaits int) {
	if node == nil {
		return 0, 0, 0
	}
	switch n := node.(type) {
	case *view.BindTextNode:
		if n != nil && !inRawText {
			return 1, 0, 0
		}
	case *view.BindIntNode:
		if n != nil && !inRawText {
			return 1, 0, 0
		}
	case *view.CondNode:
		if n != nil {
			return 1, 0, 0
		}
	case *view.SwitchNode:
		if n != nil {
			return 1, 0, 0
		}
	case *view.ForNode:
		if n != nil {
			return 1, 0, 0
		}
	case *view.ErrorBoundaryNode:
		if n != nil {
			return 1, 0, 0
		}
	case *view.SuspenseNode:
		if n != nil {
			return 1, 0, 0
		}
	case *view.PortalNode:
		if n != nil {
			return 1, 1, 0
		}
	case *view.AwaitNode:
		if n != nil && n.Poll != nil {
			return 0, 0, 1
		}
	case *view.FragmentNode:
		if n == nil {
			return 0, 0, 0
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				c, p, a := countSkippedScopes(child, inRawText)
				childScopes += c
				portals += p
				awaits += a
			}
		}
	case *view.ElementNode:
		if n == nil || (!n.SafeTag && !isValidTagASCII(n.Tag)) {
			return 0, 0, 0
		}
		isRaw := hydrateIsRCDATAOrRAWTEXTTag(n.Tag)
		isDynamic := false
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			switch it := item.(type) {
			case view.DynamicAttr, view.DynamicBoolAttr,
				view.BindValueItem, view.BindCheckedItem, view.BindSelectItem,
				view.BindFilesItem, view.EventHandler, view.RefBinding,
				view.MountHook, view.UnmountHook, view.DynamicStyleItem, view.DynamicCSSVarItem:
				isDynamic = true
			case view.Node:
				if isRaw && !isDynamic && scanContainsBindOrControl(it) {
					isDynamic = true
				}
			}
			if isDynamic {
				break
			}
		}
		if isDynamic {
			childScopes++
		}
		if isVoidHTMLTag(n.Tag) {
			return childScopes, 0, 0
		}
		childRaw := inRawText || isRaw
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				c, p, a := countSkippedScopes(child, childRaw)
				childScopes += c
				portals += p
				awaits += a
			}
		}
	}
	return childScopes, portals, awaits
}

// parseHydrationScopeKey parses an SSR hydration marker key (such as "2",
// "0.3", "eb:1.4", or "sus:5") into its scopePrefix and starting child index.
// Non-indexed markers (portal:, aw:, p:, and keyed For rows :K:) return ok=false.
func parseHydrationScopeKey(raw string) (prefix string, idx int, ok bool) {
	if raw == "" {
		return "", 0, false
	}
	if strings.HasPrefix(raw, "eb:") {
		raw = raw[3:]
	} else if strings.HasPrefix(raw, "sus:") {
		raw = raw[4:]
	}
	if raw == "" ||
		strings.HasPrefix(raw, "portal:") ||
		strings.HasPrefix(raw, "aw:") ||
		strings.HasPrefix(raw, "p:") ||
		strings.Contains(raw, ":K:") {
		return "", 0, false
	}
	dot := strings.LastIndexByte(raw, '.')
	numStr := raw
	if dot == 0 {
		return "", 0, false
	}
	if dot > 0 {
		prefix = raw[:dot]
		numStr = raw[dot+1:]
	}
	if len(numStr) == 0 || len(numStr) > 9 {
		return "", 0, false
	}
	n := 0
	for i := 0; i < len(numStr); i++ {
		c := numStr[i]
		if c < '0' || c > '9' {
			return "", 0, false
		}
		n = n*10 + int(c-'0')
	}
	return prefix, n, true
}

func intMatchesASCII(v int, s string) bool {
	if len(s) == 0 {
		return false
	}
	if v >= 0 && v < 10 {
		return len(s) == 1 && s[0] == byte('0'+v)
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

func appendScopePrefix(dst []byte, forScope, keyEsc string) []byte {
	dst = append(dst[:0], forScope...)
	dst = append(dst, ':', 'K', ':')
	dst = append(dst, keyEsc...)
	dst = append(dst, '.')
	return dst
}

func matchDigitsAt(s string, pos int, idx int32) (int, bool) {
	if idx >= 0 && idx < 10 {
		if pos < len(s) && s[pos] == byte('0'+idx) {
			return pos + 1, true
		}
		return 0, false
	}
	var numBuf [16]byte
	num := strconv.AppendInt(numBuf[:0], int64(idx), 10)
	if pos+len(num) > len(s) {
		return 0, false
	}
	for i := 0; i < len(num); i++ {
		if s[pos+i] != num[i] {
			return 0, false
		}
	}
	return pos + len(num), true
}

// matchScopeCommentPrefix verifies html[pos:endPos] starts with
// "<!--" + leadByte + rowPrefix + idx + "-->" with zero heap allocations.
func matchScopeCommentPrefix(html string, pos, endPos int, leadByte byte, rowPrefix string, idx int32) (int, bool) {
	pLen := len(rowPrefix)
	if pos+5+pLen+4 > endPos {
		return 0, false
	}
	if html[pos] != '<' || html[pos+1] != '!' || html[pos+2] != '-' || html[pos+3] != '-' || html[pos+4] != leadByte {
		return 0, false
	}
	p := pos + 5
	if html[p:p+pLen] != rowPrefix {
		return 0, false
	}
	p += pLen
	p, ok := matchDigitsAt(html[:endPos], p, idx)
	if !ok || p+3 > endPos {
		return 0, false
	}
	if html[p] != '-' || html[p+1] != '-' || html[p+2] != '>' {
		return 0, false
	}
	return p + 3, true
}

func equalsScopePrefix(val, rowPrefix string, idx int32) bool {
	pLen := len(rowPrefix)
	if len(val) <= pLen || val[:pLen] != rowPrefix {
		return false
	}
	end, ok := matchDigitsAt(val, pLen, idx)
	return ok && end == len(val)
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
	if i+tlen > endPos {
		return 0, 0, 0, false
	}
	gotTag := html[i : i+tlen]
	if gotTag != wantTag && !hydrateEqualFoldASCII(gotTag, wantTag) {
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

// findAttrValue returns the value of an attribute matching wantName in attrSpan
// (outside quoted values), with zero allocations.
func findAttrValue(attrSpan, wantName string) (string, bool) {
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
			if name == wantName {
				return val, true
			}
		}
	}
	return "", false
}

// attrSpanHasDataFWPrefix checks whether an HTML open tag's attribute span contains
// data-fw="<rowPrefix><idx>" outside quoted attribute values with zero allocations.
func attrSpanHasDataFWPrefix(attrSpan, rowPrefix string, idx int32) bool {
	val, ok := findAttrValue(attrSpan, "data-fw")
	return ok && equalsScopePrefix(val, rowPrefix, idx)
}

// attrSpanHasDataFWParts checks whether an HTML open tag's attribute span contains
// data-fw="<forScope>:K:<keyEsc>.<idx>" outside quoted attribute values with zero allocations.
func attrSpanHasDataFWParts(attrSpan, forScope, keyEsc string, idx int32) bool {
	val, ok := findAttrValue(attrSpan, "data-fw")
	return ok && equalsScopeParts(val, forScope, keyEsc, idx)
}

// matchCloseTag verifies html[pos:endPos] begins with </tag> and returns the index after '>'.
func matchCloseTag(html string, pos, endPos int, wantTag string) (int, bool) {
	if pos+2 >= endPos || html[pos] != '<' || html[pos+1] != '/' {
		return 0, false
	}
	i := pos + 2
	tlen := len(wantTag)
	if i+tlen >= endPos {
		return 0, false
	}
	gotTag := html[i : i+tlen]
	if gotTag != wantTag && !hydrateEqualFoldASCII(gotTag, wantTag) {
		return 0, false
	}
	i += tlen
	if html[i] == '>' {
		return i + 1, true
	}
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
			if closeTag == targetTag || hydrateEqualFoldASCII(closeTag, targetTag) {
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
		if (openTag == targetTag || hydrateEqualFoldASCII(openTag, targetTag)) && !isVoidHTMLTag(openTag) {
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
	return unescapeInnerHTMLTextSlow(s, firstAmp)
}

//go:noinline
func unescapeInnerHTMLTextSlow(s string, firstAmp int) string {
	buf := make([]byte, 0, len(s))
	buf = append(buf, s[:firstAmp]...)
	i := firstAmp
	for i < len(s) {
		if s[i] != '&' {
			next := strings.IndexByte(s[i:], '&')
			if next < 0 {
				buf = append(buf, s[i:]...)
				break
			}
			buf = append(buf, s[i:i+next]...)
			i += next
			continue
		}
		semi := strings.IndexByte(s[i:], ';')
		if semi > 1 && semi <= 10 {
			ent := s[i+1 : i+semi]
			var repl byte
			switch ent {
			case "amp":
				repl = '&'
			case "lt":
				repl = '<'
			case "gt":
				repl = '>'
			case "quot":
				repl = '"'
			case "apos", "#39", "#x27", "#X27":
				repl = '\''
			case "nbsp":
				buf = append(buf, "\u00a0"...)
				i += semi + 1
				continue
			}
			if repl != 0 {
				buf = append(buf, repl)
				i += semi + 1
				continue
			}
			if len(ent) > 1 && ent[0] == '#' {
				base := uint32(10)
				numStr := ent[1:]
				if len(ent) > 2 && (ent[1] == 'x' || ent[1] == 'X') {
					base = 16
					numStr = ent[2:]
				}
				if code, ok := parseEntityCodePoint(numStr, base); ok && code > 0 && code <= 0x10FFFF {
					buf = utf8.AppendRune(buf, rune(code))
					i += semi + 1
					continue
				}
			}
		}
		buf = append(buf, '&')
		i++
	}
	return string(buf)
}

// parseEntityCodePoint parses the digits of a numeric character reference in
// base 10 or 16. It rejects empty input, signs, underscores and any value above
// 0x10FFFF, matching strconv.ParseUint(s, base, 32) for every value the caller
// accepts. Avoiding strconv.ParseUint keeps *strconv.NumError and its quoting
// machinery out of minimal Wasm bundles.
func parseEntityCodePoint(s string, base uint32) (uint32, bool) {
	if s == "" {
		return 0, false
	}
	var n uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return 0, false
		}
		if d >= base {
			return 0, false
		}
		n = n*base + d
		if n > 0x10FFFF {
			return 0, false
		}
	}
	return n, true
}

func isUnescapedQueryByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

// escapeQueryKey matches net/url.QueryEscape encoding for hydration key lookup
// without importing net/url. Uses a zero-allocation fast path for safe ASCII keys.
func escapeQueryKey(s string) string {
	for i := 0; i < len(s); i++ {
		if !isUnescapedQueryByte(s[i]) {
			return escapeQueryKeySlow(s, i)
		}
	}
	return s
}

//go:noinline
func escapeQueryKeySlow(s string, first int) string {
	const hex = "0123456789ABCDEF"
	buf := make([]byte, 0, len(s)+8)
	buf = append(buf, s[:first]...)
	for i := first; i < len(s); i++ {
		c := s[i]
		if isUnescapedQueryByte(c) {
			buf = append(buf, c)
		} else if c == ' ' {
			buf = append(buf, '+')
		} else {
			buf = append(buf, '%', hex[c>>4], hex[c&0x0f])
		}
	}
	return string(buf)
}
