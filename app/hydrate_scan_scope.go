package app

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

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
		if n != nil && !n.Outlet {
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
