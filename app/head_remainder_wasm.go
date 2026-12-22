//go:build js && wasm

package app

import (
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// decodeHeadPreloadValue splits the value of a head.Preload directive into its
// as, crossorigin, type and fetchpriority fields. It mirrors the decoder in
// head/preload.go, which the server side uses; the head package keeps the encoder
// and a test pins the two together, so the client does not import head.
func decodeHeadPreloadValue(v string) (as, crossOrigin, mimeType, fetchPriority string) {
	parts := strings.SplitN(v, "\x00", 4)
	if len(parts) > 0 {
		as = parts[0]
	}
	if len(parts) > 1 {
		crossOrigin = parts[1]
	}
	if len(parts) > 2 {
		mimeType = parts[2]
	}
	if len(parts) > 3 {
		fetchPriority = parts[3]
	}
	return as, crossOrigin, mimeType, fetchPriority
}

// decodeHeadKeyPair splits the Key of a head.Link or head.MetaMedia directive.
// It mirrors head/link.go, as decodeHeadPreloadValue mirrors head/preload.go.
func decodeHeadKeyPair(k string) (string, string) {
	a, b, _ := strings.Cut(k, "\x00")
	return a, b
}

// decodeHeadLinkValue splits the Value of a head.Link directive into its type,
// title, hreflang, media and sizes fields, in that order.
func decodeHeadLinkValue(v string) [5]string {
	var out [5]string
	for i, f := range strings.SplitN(v, "\x00", len(out)) {
		out[i] = f
	}
	return out
}

// headLinkRelAllowed mirrors the rel allowlist of head.Link. The server side
// enforces it when it collects a directive, so this check only guards a
// directive built by hand on the client.
func headLinkRelAllowed(rel string) bool {
	switch rel {
	case "icon", "apple-touch-icon", "manifest", "mask-icon", "me", "author", "license", "alternate":
		return true
	}
	return false
}

// linkAttr is one attribute of a managed <link>. A slice of them is written in
// order, and the caller keeps href last.
type linkAttr struct {
	name  string
	value string
}

// attrSelector returns the attribute selector [name="value"] with value escaped.
func attrSelector(name, value string) string {
	return `[` + name + `="` + escapeAttrSelector(value) + `"]`
}

// upsertManagedLink makes the document hold one managed <link> that matches
// sel and has exactly attrs. It is never mutated in place: a <link rel=preload>
// starts its fetch as soon as it is connected, so every attribute, including
// as and crossorigin, must be set before appendChild. A node that does not
// match is removed and a complete one is inserted. attrs must end with href.
//
// Every attribute name in attrs is compared, and an empty value means the
// attribute must be absent, so a stale crossorigin or title is replaced too.
// marker, when not empty, is an attribute set with no value on a new node,
// the way the server writes it; sel must select on it too.
func (hm *headManager) upsertManagedLink(sel string, marker string, attrs []linkAttr) {
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return
	}
	nodes := hm.js.doc.Call("querySelectorAll", sel)
	n := jsInt(nodes.Get("length"))
	var stale []js.Value
	for i := 0; i < n; i++ {
		el := nodes.Index(i)
		if linkHasAttrs(el, attrs) {
			return
		}
		stale = append(stale, el)
	}
	for _, el := range stale {
		if p := el.Get("parentNode"); !jsNil(p) {
			p.Call("removeChild", el)
		}
	}
	link := hm.js.newElement("link")
	link.Call("setAttribute", "data-fw-head", "")
	if marker != "" {
		link.Call("setAttribute", marker, "")
	}
	for _, a := range attrs {
		setOptionalAttr(link, a.name, a.value)
	}
	head.Call("appendChild", link)
}

// linkHasAttrs reports whether el carries each attribute in attrs with its
// value, and no value where attrs has "".
func linkHasAttrs(el js.Value, attrs []linkAttr) bool {
	for _, a := range attrs {
		if jsString(el.Call("getAttribute", a.name)) != a.value {
			return false
		}
	}
	return true
}

// applyPreload upserts a managed <link rel="preload"> for href and as, the
// same key the server collector deduplicates on. A preload whose crossorigin,
// type or fetchpriority changed is replaced, not edited.
func (hm *headManager) applyPreload(href, value string) {
	safe, _ := sanitize.URL(href)
	if safe == "" {
		return
	}
	as, crossOrigin, mimeType, fetchPriority := decodeHeadPreloadValue(value)
	hm.upsertManagedLink(`link[rel="preload"][data-fw-head]`+attrSelector("href", safe)+attrSelector("as", as), "", []linkAttr{
		{"rel", "preload"},
		{"as", as},
		{"crossorigin", crossOrigin},
		{"type", mimeType},
		{"fetchpriority", fetchPriority},
		{"href", safe},
	})
}

// applyAlternate upserts a managed <link rel="alternate"> for hreflang. An
// unsafe href becomes about:blank, as sanitize.URL returns it. The selector
// skips head.Link nodes (data-fw-link), so an alternate link with the same
// hreflang is never taken for this one and replaced.
func (hm *headManager) applyAlternate(hreflang, href string) {
	if hreflang == "" {
		return
	}
	safe, _ := sanitize.URL(href)
	if safe == "" {
		return
	}
	hm.upsertManagedLink(`link[rel="alternate"][data-fw-head]:not([data-fw-link])`+attrSelector("hreflang", hreflang), "", []linkAttr{
		{"rel", "alternate"},
		{"hreflang", hreflang},
		{"href", safe},
	})
}

// applyCanonical upserts the managed <link rel="canonical">. There is one per
// page, so a new href replaces the old node.
func (hm *headManager) applyCanonical(href string) {
	safe, _ := sanitize.URL(href)
	if safe == "" {
		return
	}
	hm.upsertManagedLink(`link[rel="canonical"][data-fw-head]`, "", []linkAttr{
		{"rel", "canonical"},
		{"href", safe},
	})
}

// applyLink upserts a managed <link> from a head.Link directive. The rel and
// href identify it, as they do on the server, and the other attributes are
// compared with the directive. The data-fw-link marker keeps it apart from a
// head.Alternate with the same hreflang.
func (hm *headManager) applyLink(key, value string) {
	rel, href := decodeHeadKeyPair(key)
	rel = strings.ToLower(strings.TrimSpace(rel))
	safe, _ := sanitize.URL(href)
	if !headLinkRelAllowed(rel) || safe == "" {
		return
	}
	f := decodeHeadLinkValue(value)
	hm.upsertManagedLink(`link[rel="`+escapeAttrSelector(rel)+`"][data-fw-head][data-fw-link]`+attrSelector("href", safe), "data-fw-link", []linkAttr{
		{"rel", rel},
		{"type", f[0]},
		{"title", f[1]},
		{"hreflang", f[2]},
		{"media", f[3]},
		{"sizes", f[4]},
		{"href", safe},
	})
}

// upsertMetaMedia upserts a managed <meta name> keyed by name and media. An
// empty media selects the plain meta, which must have no media attribute.
func (hm *headManager) upsertMetaMedia(name, media, content string) {
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return
	}
	sel := `meta[name="` + escapeAttrSelector(name) + `"][data-fw-head]`
	if media == "" {
		sel += `:not([media])`
	} else {
		sel += attrSelector("media", media)
	}
	if el := hm.js.doc.Call("querySelector", sel); !jsNil(el) {
		el.Call("setAttribute", "content", content)
		return
	}
	el := hm.js.newElement("meta")
	el.Call("setAttribute", "name", name)
	el.Call("setAttribute", "data-fw-head", "")
	setOptionalAttr(el, "media", media)
	el.Call("setAttribute", "content", content)
	head.Call("appendChild", el)
}

// appendJSONLD appends a managed <script type="application/ld+json">. The value
// arrives already escaped by head.JSONLD, and textContent never re-parses it.
//
// It is idempotent: server-rendered JSON-LD already carries data-fw-head, and
// hydration does not reset the head, so an existing managed script with the
// same text is reused instead of appended again.
func (hm *headManager) appendJSONLD(value string) {
	if value == "" {
		return
	}
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return
	}
	existing := hm.js.doc.Call("querySelectorAll", `head script[type="application/ld+json"][data-fw-head]`)
	if !jsNil(existing) {
		for i, n := 0, jsInt(existing.Get("length")); i < n; i++ {
			if el := existing.Index(i); !jsNil(el) && el.Get("textContent").String() == value {
				return
			}
		}
	}
	script := hm.js.newElement("script")
	script.Call("setAttribute", "type", "application/ld+json")
	script.Call("setAttribute", "data-fw-head", "")
	script.Set("textContent", value)
	head.Call("appendChild", script)
}

// setOptionalAttr sets name when value is non-empty. Empty optional fields are
// left unset, so a fresh node never carries an attribute it was not given.
func setOptionalAttr(el js.Value, name, value string) {
	if value == "" {
		return
	}
	el.Call("setAttribute", name, value)
}
