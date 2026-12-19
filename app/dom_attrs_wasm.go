//go:build js && wasm

package app

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// attrKind classifies attributes whose values need client-side sanitisation
// before reaching the DOM, mirroring the SSR renderer.
type attrKind uint8

const (
	attrKindPlain  attrKind = iota
	attrKindURL             // href, src, action, ...: sanitize.URL
	attrKindSrcset          // srcset: per-candidate sanitize.Srcset
	attrKindAnim            // SVG animation values/to/from/by: scheme block
)

// attrKindOf returns the sanitisation class of an attribute name. Names that
// are neither URL-bearing nor an SVG animation value take the cheap
// length-switch exit, so plain attributes cost no more than before.
func attrKindOf(name string) attrKind {
	if isURLAttrFast(name) {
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
			return attrKindAnim
		}
	}
	return attrKindPlain
}

// sanitizeAttrValue applies the sanitiser for kind to val. keep is false when
// the attribute must be omitted entirely (an empty sanitised srcset, or an
// animation value with a script-capable scheme). bypass is the
// view.Attr.BypassURLSanitize opt-out, which never applies to animation
// attributes because their values are not URLs the author vouches for.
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
		if animValueSafe(val) {
			return val, true
		}
		return "", false
	}
	return val, true
}

// animValueSafe reports whether every ';'-separated SMIL value is free of a
// javascript:, vbscript: or data: scheme. An animate/set element targeting
// href could otherwise inject such a URL after the href attribute was
// sanitised. Values without ':' (the numeric common case) return immediately.
func animValueSafe(val string) bool {
	if strings.IndexByte(val, ':') < 0 {
		return true
	}
	for len(val) > 0 {
		seg := val
		if i := strings.IndexByte(val, ';'); i >= 0 {
			seg, val = val[:i], val[i+1:]
		} else {
			val = ""
		}
		if unsafeSchemeSegment(seg) {
			return false
		}
	}
	return true
}

func unsafeSchemeSegment(seg string) bool {
	var buf [12]byte
	n := 0
	for i := 0; i < len(seg) && n < len(buf); i++ {
		c := seg[i]
		if c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if n == 0 && c <= ' ' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[n] = c
		n++
	}
	s := string(buf[:n])
	return strings.HasPrefix(s, "javascript:") || strings.HasPrefix(s, "vbscript:") || strings.HasPrefix(s, "data:")
}

// sanitizedAttrEval wraps a dynamic attribute evaluator so each produced value
// passes through the sanitiser for kind; a dropped value becomes "" (attribute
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

// attrShadowed reports whether a later attribute item in items (after index i)
// has the same name ignoring ASCII case. The SSR renderer keeps the last
// writer; the HTML parser keeps the first duplicate, so the earlier item must
// be skipped. class merges instead of overriding and is never shadowed.
func attrShadowed(items []view.Item, i int, name string) bool {
	if isClassAttrFast(name) {
		return false
	}
	for j := i + 1; j < len(items); j++ {
		other, ok := attrItemName(items[j])
		if ok && len(other) == len(name) && hydrateEqualFoldASCII(other, name) {
			return true
		}
	}
	return false
}
