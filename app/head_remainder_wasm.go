//go:build js && wasm

package app

import (
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// decodeHeadPreloadValue splits the value of a head.Preload directive into its
// as, crossorigin, type and fetchpriority fields. It mirrors the decoder in
// head/head.go, which the server side uses; the head package keeps the encoder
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

// applyPreload upserts a managed <link rel="preload"> for href and as, the
// same key the server collector deduplicates on.
func (hm *headManager) applyPreload(href, value string) {
	safe, _ := sanitize.URL(href)
	if safe == "" {
		return
	}
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return
	}
	as, crossOrigin, mimeType, fetchPriority := decodeHeadPreloadValue(value)
	var link js.Value
	nodes := hm.js.doc.Call("querySelectorAll", `link[rel="preload"][data-fw-head]`)
	n := jsInt(nodes.Get("length"))
	for i := 0; i < n; i++ {
		el := nodes.Index(i)
		if jsString(el.Call("getAttribute", "href")) == safe && jsString(el.Call("getAttribute", "as")) == as {
			link = el
			break
		}
	}
	if jsNil(link) {
		link = hm.js.newElement("link")
		link.Call("setAttribute", "rel", "preload")
		link.Call("setAttribute", "href", safe)
		link.Call("setAttribute", "data-fw-head", "")
		head.Call("appendChild", link)
	}
	setOptionalAttr(link, "as", as)
	setOptionalAttr(link, "crossorigin", crossOrigin)
	setOptionalAttr(link, "type", mimeType)
	setOptionalAttr(link, "fetchpriority", fetchPriority)
}

// applyAlternate upserts a managed <link rel="alternate"> for hreflang. An
// unsafe href becomes about:blank, as sanitize.URL returns it.
func (hm *headManager) applyAlternate(hreflang, href string) {
	if hreflang == "" {
		return
	}
	safe, _ := sanitize.URL(href)
	if safe == "" {
		return
	}
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return
	}
	sel := `link[rel="alternate"][data-fw-head][hreflang="` + escapeAttrSelector(hreflang) + `"]`
	link := hm.js.doc.Call("querySelector", sel)
	if jsNil(link) {
		link = hm.js.newElement("link")
		link.Call("setAttribute", "rel", "alternate")
		link.Call("setAttribute", "hreflang", hreflang)
		link.Call("setAttribute", "data-fw-head", "")
		head.Call("appendChild", link)
	}
	link.Call("setAttribute", "href", safe)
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
