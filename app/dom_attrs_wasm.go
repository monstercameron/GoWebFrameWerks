//go:build js && wasm

package app

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// attrKind classifies attributes whose values need client-side sanitisation
// before reaching the DOM, mirroring the SSR renderer.
type attrKind uint8

const (
	attrKindPlain      attrKind = iota
	attrKindURL                 // href, src, action, ...: sanitize.URL
	attrKindSrcset              // srcset: per-candidate sanitize.Srcset
	attrKindAnim                // SVG animation to/from/by: unsafe scheme replaced by about:blank
	attrKindAnimValues          // SVG animation values: per-segment about:blank replacement
)

// attrKindOf returns the sanitisation class of an attribute name. Names that
// are neither URL-bearing nor an SVG animation value take the cheap
// length-switch exit, so plain attributes cost no more than before.
func attrKindOf(name string) attrKind {
	if isURLAttrFastSafe(name) {
		return attrKindURL
	}
	switch len(name) {
	case 2:
		if eqFoldASCII(name, "to") || eqFoldASCII(name, "by") {
			return attrKindAnim
		}
	case 4:
		if eqFoldASCII(name, "from") {
			return attrKindAnim
		}
	case 6:
		if eqFoldASCII(name, "srcset") {
			return attrKindSrcset
		}
		if eqFoldASCII(name, "values") {
			return attrKindAnimValues
		}
	}
	return attrKindPlain
}

// sanitizeAttrValue applies the sanitiser for kind to val. keep is false only
// for an empty sanitised srcset, which SSR omits. SVG animation values are
// never dropped: sanitizeFastSVGAnimValue, shared with the SSR renderer,
// replaces unsafe values or segments with about:blank, so client and SSR
// output are byte-identical. bypass is the view.Attr.BypassURLSanitize opt-out,
// which never applies to animation attributes.
func sanitizeAttrValue(kind attrKind, val string, bypass bool) (out string, keep bool) {
	switch kind {
	case attrKindURL:
		if bypass || val == "" {
			return val, true
		}
		out, _ = sanitize.URL(val)
		return out, true
	case attrKindSrcset:
		if bypass {
			return val, true
		}
		out = sanitize.Srcset(val)
		return out, out != ""
	case attrKindAnim:
		return sanitizeFastSVGAnimValue("to", val), true
	case attrKindAnimValues:
		return sanitizeFastSVGAnimValue("values", val), true
	}
	return val, true
}

// sanitizedAttrEval wraps a dynamic attribute evaluator so each produced value
// passes through the sanitiser for kind; an omitted value becomes "" (attribute
// removed). Only used for srcset/animation names on the direct-mount path.
func sanitizedAttrEval(eval func(view.TrackToken) string, kind attrKind) func(view.TrackToken) string {
	if eval == nil {
		return nil
	}
	return func(t view.TrackToken) string {
		out, _ := sanitizeAttrValue(kind, eval(t), false)
		return out
	}
}

// attrItemName returns the attribute name carried by an attribute item.
func attrItemName(item view.Item) (string, bool) {
	switch it := item.(type) {
	case view.Attr:
		return it.Name, true
	case view.DynamicAttr:
		return it.Name, true
	case view.DynamicBoolAttr:
		return it.Name, true
	}
	return "", false
}

// attrRenders reports whether SSR's appendAttr would be reached for item, i.e.
// the item is not dropped before it can override an earlier same-name attribute
// (blocked name, raw style, or a srcset that sanitises to empty). Dynamic
// srcset is evaluated untracked, like the SSR snapshot.
func attrRenders(item view.Item) bool {
	switch it := item.(type) {
	case view.Attr:
		if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
			return false
		}
		if !it.BypassURLSanitize && attrKindOf(it.Name) == attrKindSrcset {
			return sanitize.Srcset(it.Value) != ""
		}
		return true
	case view.DynamicAttr:
		if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
			return false
		}
		if attrKindOf(it.Name) == attrKindSrcset {
			return it.Eval != nil && sanitize.Srcset(it.Eval(rx.Untracked())) != ""
		}
		return true
	case view.DynamicBoolAttr:
		return isValidAttrASCII(it.Name) && !isBlockedAttrFast(it.Name) && !isStyleAttrFast(it.Name)
	}
	return false
}

// attrShadowed reports whether a later attribute item in items (after index i)
// has the same name ignoring ASCII case and would itself be rendered. The SSR
// renderer keeps the last rendered writer; the HTML parser keeps the first
// duplicate, so the earlier item must be skipped. A later item that SSR drops
// (blocked, raw style, empty srcset) does not shadow. class merges instead of
// overriding and is never shadowed. Only a same-name match pays for attrRenders.
func attrShadowed(items []view.Item, i int, name string) bool {
	if isClassAttrFast(name) {
		return false
	}
	for j := i + 1; j < len(items); j++ {
		other, ok := attrItemName(items[j])
		if ok && len(other) == len(name) && hydrateEqualFoldASCII(other, name) && attrRenders(items[j]) {
			return true
		}
	}
	return false
}
