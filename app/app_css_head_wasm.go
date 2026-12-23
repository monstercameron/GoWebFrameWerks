//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// cssManager manages the runtime <style data-fw-css> sheet and deduplicated
// CSSOM insertRule calls across SSR hydration and CSR updates.
type cssManager struct {
	js      *jsGlobals
	styleEl js.Value
	sheet   js.Value
	seen    map[string]struct{}
	seeded  bool
}

func newCSSManager(jg *jsGlobals) *cssManager {
	return &cssManager{
		js:   jg,
		seen: make(map[string]struct{}, 64),
	}
}

func (cm *cssManager) seedHashes(hashes []string) {
	for _, h := range hashes {
		if h != "" {
			cm.seen[h] = struct{}{}
		}
	}
}

func (cm *cssManager) init(globals []css.GlobalRule) {
	if jsNil(cm.js.doc) {
		return
	}
	styleEl := cm.js.query("style[data-fw-css]")
	if jsNil(styleEl) {
		styleEl = cm.js.newElement("style")
		styleEl.Call("setAttribute", "data-fw-css", "")
		if nonce := discoverCSPNonce(cm.js.doc); nonce != "" {
			styleEl.Call("setAttribute", "nonce", nonce)
		}
		head := cm.js.doc.Get("head")
		if !jsNil(head) {
			head.Call("appendChild", styleEl)
		}
	}
	cm.styleEl = styleEl
	cm.sheet = styleEl.Get("sheet")

	if !cm.seeded {
		// Why: with WithExternalCSS the server's linked sheet already holds the
		// global rules. Re-adding them here would send every rule twice.
		if !jsNil(cm.js.query("link[data-fw-css-ext]")) {
			globals = nil
		}
		needPrelude := true
		if !jsNil(cm.sheet) {
			rules := cm.sheet.Get("cssRules")
			if !jsNil(rules) && rules.Get("length").Int() > 0 {
				needPrelude = false
			}
		} else if styleEl.Get("textContent").String() != "" {
			needPrelude = false
		}
		if needPrelude {
			// Seeded boot hashes are only true while their rules are in the
			// sheet; an empty sheet means they must be inserted again.
			clear(cm.seen)
			initial := css.LayerPrelude
			if len(globals) > 0 {
				initial += css.RenderGlobalCSS(globals)
			}
			cm.setInitialCSS(initial)
		}
		cm.seeded = true
	}
}

func (cm *cssManager) setInitialCSS(text string) {
	if jsNil(cm.styleEl) {
		return
	}
	func() {
		defer func() {
			_ = recover()
		}()
		cm.styleEl.Set("textContent", text)
		cm.sheet = cm.styleEl.Get("sheet")
	}()
}

func (cm *cssManager) ensureEntries(entries []view.StyleRuleEntry) {
	if len(entries) == 0 {
		return
	}
	for i := range entries {
		e := entries[i]
		if e.Hash == "" || e.CSS == "" {
			continue
		}
		if _, ok := cm.seen[e.Hash]; ok {
			continue
		}
		cm.seen[e.Hash] = struct{}{}
		cm.insertRule(e.Layer, e.CSS)
	}
}

func (cm *cssManager) insertRawRule(hash, layer, rule string) {
	if hash != "" {
		if _, ok := cm.seen[hash]; ok {
			return
		}
		cm.seen[hash] = struct{}{}
	}
	if rule == "" {
		return
	}
	if layer != "" && !strings.HasPrefix(rule, "@layer") {
		cm.insertRule(layer, rule)
		return
	}
	cm.appendSheetRule(rule)
}

func (cm *cssManager) insertRule(layer, cssText string) {
	rule := cssText
	if layer != "" && !strings.HasPrefix(cssText, "@layer") {
		rule = "@layer " + layer + "{" + cssText + "}"
	}
	cm.appendSheetRule(rule)
}

func (cm *cssManager) appendSheetRule(rule string) {
	if !jsNil(cm.sheet) {
		inserted := false
		func() {
			defer func() {
				if recover() != nil {
					inserted = false
				}
			}()
			idx := cm.sheet.Get("cssRules").Get("length").Int()
			cm.sheet.Call("insertRule", rule, idx)
			inserted = true
		}()
		if inserted {
			return
		}
	}
	if !jsNil(cm.styleEl) {
		func() {
			defer func() { _ = recover() }()
			cm.styleEl.Call("appendChild", cm.js.newText(rule))
		}()
	}
}

func (cm *cssManager) clear() {
	if !jsNil(cm.styleEl) {
		cm.styleEl.Set("textContent", "")
	}
	clear(cm.seen)
	cm.seeded = false
}

func discoverCSPNonce(doc js.Value) string {
	el := doc.Call("querySelector", "style[nonce], script[nonce]")
	if jsNil(el) {
		return ""
	}
	if n := el.Get("nonce").String(); n != "" {
		return n
	}
	return el.Call("getAttribute", "nonce").String()
}

type headScalarEntry struct {
	seq   uint64
	owner *rx.Owner
	value string
}

type headNodeEntry struct {
	seq   uint64
	owner *rx.Owner
	apply func()
}

// headManager applies reactive and static head.Title / Meta / Property / Canonical
// directives to document.head on CSR mounts and client navigations.
type headManager struct {
	js *jsGlobals
	// baseTitle is the shell's document title; a page without one gets it back.
	baseTitle string
	// titled records that applyTitle wrote document.title, so restoring the base
	// is needed. A title bound to "" after a value must be restored too.
	titled bool
	// docAttrs holds the live html and body attribute bindings, and attrSeq
	// numbers them so a disposal removes exactly its own binding.
	docAttrs map[docAttrKey]*docAttrState
	attrSeq  uint64
	// seq numbers page/layout head directives so disposing an inner page
	// inside a persistent layout removes only its own entry and restores any
	// still-live outer layout entry on the stack.
	seq          uint64
	titleStack   []headScalarEntry
	tmplStack    []headScalarEntry
	nodeStacks   map[string][]headNodeEntry
	jsonldStacks map[string][]uint64
}

func newHeadManager(jg *jsGlobals) *headManager {
	hm := &headManager{js: jg}
	if jg != nil && !jsNil(jg.doc) {
		// A <title> without data-fw-head was written by the document shell, so it
		// is the base. Page-owned titles are rendered with the marker and removed
		// on navigation; with none, the base is "".
		if t := jg.doc.Call("querySelector", "title:not([data-fw-head])"); !jsNil(t) {
			hm.baseTitle = t.Get("textContent").String()
		}
	}
	return hm
}

func (hm *headManager) reset() {
	if hm == nil {
		return
	}
	hm.restoreBaseTitle()
	hm.titleStack = nil
	hm.tmplStack = nil
	clear(hm.nodeStacks)
	clear(hm.jsonldStacks)
	if hm.js == nil || jsNil(hm.js.doc) {
		return
	}
	nodes := hm.js.doc.Call("querySelectorAll", "head [data-fw-head]")
	if jsNil(nodes) {
		return
	}
	n := jsInt(nodes.Get("length"))
	for i := 0; i < n; i++ {
		el := nodes.Index(i)
		if !jsNil(el) {
			p := el.Get("parentNode")
			if !jsNil(p) {
				p.Call("removeChild", el)
			}
		}
	}
}

func topScalarValue(stack []headScalarEntry) string {
	if len(stack) == 0 {
		return ""
	}
	return stack[len(stack)-1].value
}

func upsertScalarEntry(stack *[]headScalarEntry, seq uint64, owner *rx.Owner, val string) {
	s := *stack
	for i := range s {
		if s[i].seq == seq {
			s[i].value = val
			return
		}
	}
	*stack = append(s, headScalarEntry{seq: seq, owner: owner, value: val})
}

func removeScalarEntry(stack *[]headScalarEntry, seq uint64) bool {
	s := *stack
	for i := range s {
		if s[i].seq == seq {
			copy(s[i:], s[i+1:])
			s[len(s)-1] = headScalarEntry{}
			*stack = s[:len(s)-1]
			return true
		}
	}
	return false
}

func (hm *headManager) applyTitle() {
	if jsNil(hm.js.doc) {
		return
	}
	title := topScalarValue(hm.titleStack)
	if title == "" {
		hm.restoreBaseTitle()
		return
	}
	resolved := title
	if tmpl := topScalarValue(hm.tmplStack); tmpl != "" && strings.Contains(tmpl, "%s") {
		resolved = strings.ReplaceAll(tmpl, "%s", title)
	}
	hm.js.doc.Set("title", resolved)
	hm.titled = true
}

// restoreBaseTitle puts back the shell title once the manager has written one.
// It does nothing before the first write, so a document without a title is not
// given an empty <title> element.
func (hm *headManager) restoreBaseTitle() {
	if !hm.titled || hm.js == nil || jsNil(hm.js.doc) {
		return
	}
	hm.js.doc.Set("title", hm.baseTitle)
	hm.titled = false
}

func (hm *headManager) nextSeq() uint64 {
	hm.seq++
	return hm.seq
}

func (hm *headManager) pushNodeEntry(ctx context.Context, key, sel string, applyFn func()) {
	if key == "" || sel == "" || applyFn == nil {
		return
	}
	applyFn()
	owner, ok := rx.OwnerFromContext(ctx)
	if !ok || owner == nil {
		return
	}
	mySeq := hm.nextSeq()
	if hm.nodeStacks == nil {
		hm.nodeStacks = make(map[string][]headNodeEntry)
	}
	hm.nodeStacks[key] = append(hm.nodeStacks[key], headNodeEntry{
		seq:   mySeq,
		owner: owner,
		apply: applyFn,
	})
	owner.OnCleanup(func() {
		stack := hm.nodeStacks[key]
		idx := -1
		for i := range stack {
			if stack[i].seq == mySeq {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		wasTop := idx == len(stack)-1
		copy(stack[idx:], stack[idx+1:])
		stack[len(stack)-1] = headNodeEntry{}
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			delete(hm.nodeStacks, key)
			hm.removeHeadNodes(sel)
			return
		}
		hm.nodeStacks[key] = stack
		if wasTop && hm.js != nil && !jsNil(hm.js.doc) {
			stack[len(stack)-1].apply()
		}
	})
}

func (hm *headManager) removeHeadNodes(sel string) {
	if hm.js == nil || jsNil(hm.js.doc) {
		return
	}
	nodes := hm.js.doc.Call("querySelectorAll", sel)
	if jsNil(nodes) {
		return
	}
	for i, n := 0, jsInt(nodes.Get("length")); i < n; i++ {
		if el := nodes.Index(i); !jsNil(el) {
			if p := el.Get("parentNode"); !jsNil(p) {
				p.Call("removeChild", el)
			}
		}
	}
}

func (hm *headManager) apply(ctx context.Context, d view.HeadDirective) {
	if jsNil(hm.js.doc) {
		return
	}
	switch d.Kind {
	case "title":
		mySeq := hm.nextSeq()
		owner, _ := rx.OwnerFromContext(ctx)
		upsertScalarEntry(&hm.titleStack, mySeq, owner, d.Value)
		hm.applyTitle()
		if owner != nil {
			owner.OnCleanup(func() {
				if removeScalarEntry(&hm.titleStack, mySeq) {
					hm.applyTitle()
				}
			})
		}
	case "titleTemplate":
		mySeq := hm.nextSeq()
		owner, _ := rx.OwnerFromContext(ctx)
		upsertScalarEntry(&hm.tmplStack, mySeq, owner, d.Value)
		hm.applyTitle()
		if owner != nil {
			owner.OnCleanup(func() {
				if removeScalarEntry(&hm.tmplStack, mySeq) {
					hm.applyTitle()
				}
			})
		}
	case "bindTitle":
		if d.Eval == nil {
			return
		}
		mySeq := hm.nextSeq()
		owner, _ := rx.OwnerFromContext(ctx)
		rx.WatchSync(ctx, func(t *rx.Track) {
			upsertScalarEntry(&hm.titleStack, mySeq, owner, d.Eval(t))
			hm.applyTitle()
		})
		if owner != nil {
			owner.OnCleanup(func() {
				if removeScalarEntry(&hm.titleStack, mySeq) {
					hm.applyTitle()
				}
			})
		}
	case "meta":
		if d.Key == "" {
			return
		}
		key, val := d.Key, d.Value
		sel := `meta[name="` + escapeAttrSelector(key) + `"][data-fw-head]:not([media])`
		hm.pushNodeEntry(ctx, "meta:"+key, sel, func() {
			hm.upsertMeta("name", key, val)
		})
	case "property":
		if d.Key == "" {
			return
		}
		key, val := d.Key, d.Value
		sel := `meta[property="` + escapeAttrSelector(key) + `"][data-fw-head]:not([media])`
		hm.pushNodeEntry(ctx, "property:"+key, sel, func() {
			hm.upsertMeta("property", key, val)
		})
	case "preload":
		hm.applyPreload(ctx, d.Key, d.Value)
	case "alternate":
		hm.applyAlternate(ctx, d.Key, d.Value)
	case view.HTMLAttrKind, view.BodyAttrKind:
		hm.bindDocAttr(ctx, d)
	case "jsonld":
		hm.appendJSONLD(ctx, d.Value)
	case "canonical":
		hm.applyCanonical(ctx, d.Value)
	case "metaMedia":
		name, media := decodeHeadKeyPair(d.Key)
		if name == "" {
			return
		}
		hm.upsertMetaMedia(ctx, name, media, d.Value)
	case "link":
		hm.applyLink(ctx, d.Key, d.Value)
	}
}

func (hm *headManager) upsertMeta(attr, key, val string) string {
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return ""
	}
	// Scope to managed nodes so a hand-written shell meta is never adopted.
	// :not([media]) keeps a head.MetaMedia node with the same name out of
	// reach, so a plain meta never overwrites the media-scoped one.
	sel := `meta[` + attr + `="` + escapeAttrSelector(key) + `"][data-fw-head]:not([media])`
	el := hm.js.doc.Call("querySelector", sel)
	if jsNil(el) {
		el = hm.js.newElement("meta")
		el.Call("setAttribute", attr, key)
		el.Call("setAttribute", "data-fw-head", "")
		head.Call("appendChild", el)
	}
	el.Call("setAttribute", "content", val)
	return sel
}

func escapeAttrSelector(s string) string {
	if !strings.ContainsAny(s, `\"`) {
		return s
	}
	buf := make([]byte, 0, len(s)+4)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' || c == '\\' {
			buf = append(buf, '\\')
		}
		buf = append(buf, c)
	}
	return string(buf)
}
