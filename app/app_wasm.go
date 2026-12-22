//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"unicode/utf8"
	"unsafe"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const svgNamespace = "http://www.w3.org/2000/svg"

func jsNil(v js.Value) bool {
	return v.IsUndefined() || v.IsNull()
}

// jsGlobals caches hot browser objects and bound document factory methods once
// per mounted runtime so DOM operations minimize syscall/js boundary crossings.
type jsGlobals struct {
	global    js.Value
	doc       js.Value
	win       js.Value
	jsonObj   js.Value
	arrayObj  js.Value
	objectObj js.Value

	createElement   js.Value
	createElementNS js.Value
	createTextNode  js.Value
	createComment   js.Value
	createDocFrag   js.Value
	querySelector   js.Value

	canUseTemplateHTML bool

	// ttPolicy and ttHTMLSetter cache this runtime's Trusted Types state: the
	// shared "fw" policy and the native innerHTML setter. They live on the
	// runtime, not in package variables, so runtimes on one page never reuse
	// each other's resolved setter.
	ttPolicy     js.Value
	ttHTMLSetter js.Value
}

func newJSGlobals() *jsGlobals {
	g := js.Global()
	doc := g.Get("document")
	win := g.Get("window")

	jg := &jsGlobals{
		global:    g,
		doc:       doc,
		win:       win,
		jsonObj:   g.Get("JSON"),
		arrayObj:  g.Get("Array"),
		objectObj: g.Get("Object"),
	}

	if !jsNil(doc) {
		jg.createDocFrag = bindDocMethod(doc, "createDocumentFragment")
		jg.querySelector = bindDocMethod(doc, "querySelector")
		jg.canUseTemplateHTML = probeTemplateHTML(jg, doc)
	}
	return jg
}

func bindDocMethod(doc js.Value, name string) js.Value {
	fn := doc.Get(name)
	if fn.Type() == js.TypeFunction {
		return fn.Call("bind", doc)
	}
	return js.Undefined()
}

func probeTemplateHTML(jg *jsGlobals, doc js.Value) bool {
	tpl := doc.Call("createElement", "template")
	if jsNil(tpl) {
		return false
	}
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		setTemplateHTML(jg, tpl, "<span></span>")
		content := tpl.Get("content")
		if !jsNil(content) {
			first := content.Get("firstChild")
			ok = !jsNil(first)
		}
	}()
	return ok
}

func (jg *jsGlobals) callDoc1(cached *js.Value, method, arg string) js.Value {
	if cached.IsUndefined() && !jsNil(jg.doc) {
		*cached = bindDocMethod(jg.doc, method)
	}
	if !cached.IsUndefined() {
		return cached.Invoke(arg)
	}
	return jg.doc.Call(method, arg)
}

func (jg *jsGlobals) newElement(tag string) js.Value {
	return jg.callDoc1(&jg.createElement, "createElement", tag)
}

func (jg *jsGlobals) newElementNS(ns, tag string) js.Value {
	if jg.createElementNS.IsUndefined() && !jsNil(jg.doc) {
		jg.createElementNS = bindDocMethod(jg.doc, "createElementNS")
	}
	if !jg.createElementNS.IsUndefined() {
		return jg.createElementNS.Invoke(ns, tag)
	}
	return jg.doc.Call("createElementNS", ns, tag)
}

func (jg *jsGlobals) newText(s string) js.Value {
	return jg.callDoc1(&jg.createTextNode, "createTextNode", s)
}

func (jg *jsGlobals) newComment(s string) js.Value {
	return jg.callDoc1(&jg.createComment, "createComment", s)
}

func (jg *jsGlobals) query(sel string) js.Value {
	if !jg.querySelector.IsUndefined() {
		return jg.querySelector.Invoke(sel)
	}
	return jg.doc.Call("querySelector", sel)
}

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

// headManager applies reactive and static head.Title / Meta / Property / Canonical
// directives to document.head on CSR mounts and client navigations.
type headManager struct {
	js       *jsGlobals
	title    string
	template string
	// baseTitle is the shell's document title; a page without one gets it back.
	baseTitle string
	// titled records that applyTitle wrote document.title, so restoring the base
	// is needed. A title bound to "" after a value must be restored too.
	titled bool
	// docAttrs holds the live html and body attribute bindings, and attrSeq
	// numbers them so a disposal removes exactly its own binding.
	docAttrs map[docAttrKey]*docAttrState
	attrSeq  uint64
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
	hm.title = ""
	hm.template = ""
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

func (hm *headManager) applyTitle() {
	if jsNil(hm.js.doc) {
		return
	}
	if hm.title == "" {
		hm.restoreBaseTitle()
		return
	}
	resolved := hm.title
	if hm.template != "" && strings.Contains(hm.template, "%s") {
		resolved = strings.ReplaceAll(hm.template, "%s", hm.title)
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

func (hm *headManager) apply(ctx context.Context, d view.HeadDirective) {
	if jsNil(hm.js.doc) {
		return
	}
	switch d.Kind {
	case "title":
		hm.title = d.Value
		hm.applyTitle()
	case "titleTemplate":
		hm.template = d.Value
		hm.applyTitle()
	case "bindTitle":
		if d.Eval == nil {
			return
		}
		rx.WatchSync(ctx, func(t *rx.Track) {
			hm.title = d.Eval(t)
			hm.applyTitle()
		})
	case "meta":
		if d.Key == "" {
			return
		}
		hm.upsertMeta("name", d.Key, d.Value)
	case "property":
		if d.Key == "" {
			return
		}
		hm.upsertMeta("property", d.Key, d.Value)
	case "preload":
		hm.applyPreload(d.Key, d.Value)
	case "alternate":
		hm.applyAlternate(d.Key, d.Value)
	case view.HTMLAttrKind, view.BodyAttrKind:
		hm.bindDocAttr(ctx, d)
	case "jsonld":
		hm.appendJSONLD(d.Value)
	case "canonical":
		hm.applyCanonical(d.Value)
	case "metaMedia":
		name, media := decodeHeadKeyPair(d.Key)
		if name == "" {
			return
		}
		hm.upsertMetaMedia(name, media, d.Value)
	case "link":
		hm.applyLink(d.Key, d.Value)
	}
}

func (hm *headManager) upsertMeta(attr, key, val string) {
	head := hm.js.doc.Get("head")
	if jsNil(head) {
		return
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

// wasmRuntime holds all per-mount browser state with zero package-level globals.
type wasmRuntime struct {
	app       *App
	js        *jsGlobals
	rxRT      *rx.Runtime
	rootOwner *rx.Owner
	css       *cssManager
	events    *eventManager
	// chunkHydrators maps a deferred Suspense chunk id to the hydrator that runs
	// when its template arrives. Released by cleanupStreamHydrators.
	chunkHydrators map[string]func()
	head           *headManager
	domBridge      domBridge
	whenPriority   atomic.Int32
	shutdownCh     chan struct{}
	shutdownOnce   sync.Once
	pendingScope   *scopeCursor
	inSVG          bool
	// hydrateChunks counts chunked For lists that still have unbound rows;
	// while it is non-zero acquireWasmReady parks its owner in readyOwner and
	// the last list to settle replays the call (CL-06).
	hydrateChunks int
	readyOwner    *rx.Owner
	htmlBufMu     sync.Mutex
	htmlBufFree   [4]*htmlBuf
	htmlBufN      int
	// attach holds the mount hooks of a tree that is still being built.
	attach attachGate
}

const (
	opSetText        int32 = 1
	opSetClass       int32 = 2
	opSetAttr        int32 = 3
	opRemAttr        int32 = 4
	opToggleClassOn  int32 = 5
	opToggleClassOff int32 = 6
	opSetProp        int32 = 7
	opRemoveEl       int32 = 8
	opFreeBatch      int32 = 9
)

type domBridge struct {
	enabled     bool
	mountHTML   js.Value
	getEl       js.Value
	clearParent js.Value
	freeBatch   js.Value
	removeRow   js.Value
	swapRows    js.Value
	flushOps    js.Value

	jsUint8Array js.Value
	jsOpBuf      js.Value
	jsOpCap      int

	opBuf       []byte
	opCount     int
	strBuf      []byte
	strBufSpare []byte
	strU16Len   int
}

func (rt *wasmRuntime) initDOMBridge() {
	if rt.js == nil || jsNil(rt.js.global) {
		return
	}
	b := rt.js.global.Get("__FW_DOM__")
	if jsNil(b) || b.Type() != js.TypeObject {
		return
	}
	// Every member is checked before the first bind call: a partial loader
	// (version skew, third-party loader) must fall back to syscall/js rather
	// than panic on an undefined member.
	fns := [...]js.Value{
		b.Get("mountHTML"), b.Get("flushOps"), b.Get("getEl"), b.Get("clearParent"),
		b.Get("freeBatch"), b.Get("removeRow"), b.Get("swapRows"),
	}
	for _, f := range fns {
		if f.Type() != js.TypeFunction {
			return
		}
	}
	u8 := rt.js.global.Get("Uint8Array")
	if u8.Type() != js.TypeFunction {
		return
	}
	const initCap = 4096
	rt.domBridge = domBridge{
		enabled:      true,
		mountHTML:    fns[0].Call("bind", b),
		getEl:        fns[2].Call("bind", b),
		clearParent:  fns[3].Call("bind", b),
		freeBatch:    fns[4].Call("bind", b),
		removeRow:    fns[5].Call("bind", b),
		swapRows:     fns[6].Call("bind", b),
		flushOps:     fns[1].Call("bind", b),
		jsUint8Array: u8,
		jsOpBuf:      u8.New(initCap),
		jsOpCap:      initCap,
		opBuf:        make([]byte, 0, initCap),
		strBuf:       make([]byte, 0, initCap),
		strBufSpare:  make([]byte, 0, initCap),
	}
}

func (db *domBridge) queueOp(op, batchID, elemIdx int32, s string) {
	off := int32(db.strU16Len)
	var uLen int32
	if s != "" {
		var n int
		s, n = bridgeText(s)
		db.strBuf = append(db.strBuf, s...)
		uLen = int32(n)
		db.strU16Len += n
	}
	db.appendOpRecord(op, batchID, elemIdx, off, uLen)
}

func (db *domBridge) queueOpRaw(op, batchID, elemIdx int32) {
	db.appendOpRecord(op, batchID, elemIdx, 0, 0)
}

func (db *domBridge) queueOpInt(batchID, elemIdx int32, v int) {
	off := int32(db.strU16Len)
	before := len(db.strBuf)
	db.strBuf = strconv.AppendInt(db.strBuf, int64(v), 10)
	n := len(db.strBuf) - before
	db.strU16Len += n
	db.appendOpRecord(opSetText, batchID, elemIdx, off, int32(n))
}

func (db *domBridge) queueOpKV(op, batchID, elemIdx int32, k, v string) {
	off := int32(db.strU16Len)
	k, kLen := bridgeText(k)
	v, vLen := bridgeText(v)
	db.strBuf = append(db.strBuf, k...)
	db.strBuf = append(db.strBuf, 0)
	db.strBuf = append(db.strBuf, v...)
	n := kLen + 1 + vLen
	db.strU16Len += n
	db.appendOpRecord(op, batchID, elemIdx, off, int32(n))
}

func (db *domBridge) appendOpRecord(op, batchID, elemIdx, off, uLen int32) {
	cur := len(db.opBuf)
	need := cur + 20
	if cap(db.opBuf) < need {
		newCap := cap(db.opBuf) * 2
		if newCap < 4096 {
			newCap = 4096
		}
		if newCap < need {
			newCap = need
		}
		nb := make([]byte, need, newCap)
		copy(nb, db.opBuf)
		db.opBuf = nb
	} else {
		db.opBuf = db.opBuf[:need]
	}
	b := db.opBuf[cur:need]
	putI32LE(b[0:4], op)
	putI32LE(b[4:8], batchID)
	putI32LE(b[8:12], elemIdx)
	putI32LE(b[12:16], off)
	putI32LE(b[16:20], uLen)
	db.opCount++
}

func (rt *wasmRuntime) flushDOMOps() {
	db := &rt.domBridge
	if !db.enabled || db.opCount == 0 {
		return
	}
	need := db.opCount * 20
	if db.jsOpCap < need {
		newCap := db.jsOpCap * 2
		if newCap < 4096 {
			newCap = 4096
		}
		if newCap < need {
			newCap = need
		}
		db.jsOpBuf = db.jsUint8Array.New(newCap)
		db.jsOpCap = newCap
	}
	js.CopyBytesToJS(db.jsOpBuf, db.opBuf[:need])
	curStr := db.strBuf
	var strData string
	if len(curStr) > 0 {
		strData = unsafe.String(unsafe.SliceData(curStr), len(curStr))
	}
	opCount := db.opCount

	db.opBuf = db.opBuf[:0]
	db.opCount = 0
	db.strBuf = db.strBufSpare[:0]
	db.strBufSpare = nil
	db.strU16Len = 0

	db.flushOps.Invoke(db.jsOpBuf, opCount, strData)
	if devhook.Enabled {
		checkDuplicateIDs(js.Global().Get("document"))
	}
	if cap(curStr) <= 1<<20 {
		db.strBufSpare = curStr[:0]
	}
}

func putI32LE(b []byte, v int32) {
	u := uint32(v)
	b[0] = byte(u)
	b[1] = byte(u >> 8)
	b[2] = byte(u >> 16)
	b[3] = byte(u >> 24)
}

// bridgeText returns s as the bridge will carry it and its UTF-16 length. The
// JS side reads the string buffer through the same decoder that converts a Go
// string to a JS value, so a string that is not valid UTF-8 (for example one
// sliced mid-character) has a different length there than its bytes suggest.
// Such a string is converted by that decoder here, so the offsets and the
// carried text match what JS sees. Valid strings, the common case, only take
// the scan and allocate nothing.
func bridgeText(s string) (string, int) {
	n, ok := utf16Units(s)
	if ok {
		return s, n
	}
	// The decoded text is valid UTF-8 with no lone surrogates, so its UTF-16
	// length is the count of the valid form.
	s = js.ValueOf(s).String()
	n, _ = utf16Units(s)
	return s, n
}

func utf16Len(s string) int {
	n, _ := utf16Units(s)
	return n
}

// utf16Units returns the UTF-16 length of s and whether s is valid UTF-8.
func utf16Units(s string) (int, bool) {
	n := len(s)
	i := 0
	for i+8 <= n {
		if (s[i] | s[i+1] | s[i+2] | s[i+3] | s[i+4] | s[i+5] | s[i+6] | s[i+7]) >= 0x80 {
			return utf16UnitsSlow(s, i)
		}
		i += 8
	}
	for ; i < n; i++ {
		if s[i] >= 0x80 {
			return utf16UnitsSlow(s, i)
		}
	}
	return n, true
}

func utf16UnitsSlow(s string, start int) (int, bool) {
	n := start
	valid := true
	for i := start; i < len(s); {
		b := s[i]
		if b < 0x80 {
			n++
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			valid = false
		}
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
		i += sz
	}
	return n, valid
}

func newWasmRuntime(a *App, rootOwner *rx.Owner) *wasmRuntime {
	jg := newJSGlobals()
	cm := newCSSManager(jg)
	rt := &wasmRuntime{
		app:        a,
		js:         jg,
		rxRT:       rootOwner.Runtime(),
		rootOwner:  rootOwner,
		css:        cm,
		head:       newHeadManager(jg),
		shutdownCh: make(chan struct{}),
	}
	rt.initDOMBridge()
	if rt.domBridge.enabled {
		rxinternal.SetAfterFlush(rt.rxRT, rt.flushDOMOps)
	}
	rt.events = newEventManager(rt)
	rootOwner.OnCleanup(func() {
		rt.closeShutdown()
	})
	return rt
}

func (rt *wasmRuntime) closeShutdown() {
	rt.shutdownOnce.Do(func() {
		close(rt.shutdownCh)
	})
}

func (rt *wasmRuntime) reportError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	recordDevtoolsError(err)
	if pe, ok := err.(*PanicError); ok && pe != nil {
		populatePanicContext(pe)
	}
	showDevPanicOverlay(err)
	if rt.app != nil {
		if rt.app.onClientCrash != nil {
			rt.app.onClientCrash(err)
		}
		if rt.app.onError != nil {
			rt.app.onError(ctx, err)
			return
		}
	}
	logUnhandledDev(err)
}

func recoverToPanicError(r any) *PanicError {
	if r == nil {
		return nil
	}
	if pe, ok := r.(*PanicError); ok && pe != nil {
		populatePanicContext(pe)
		return pe
	}
	pe := &PanicError{
		Value: r,
		Stack: captureStack(),
	}
	populatePanicContext(pe)
	return pe
}

// populatePanicContext enriches pe with best-effort browser Route, RequestID,
// and (under -tags fwdev) RecentCauses from the reactive causal ring buffer.
func populatePanicContext(pe *PanicError) {
	if pe == nil {
		return
	}
	defer func() { _ = recover() }()
	if pe.Route == "" || pe.RequestID == "" {
		g := js.Global()
		if !jsNil(g) {
			if pe.Route == "" {
				if loc := g.Get("location"); !jsNil(loc) {
					pe.Route = jsString(loc.Get("pathname"))
				}
			}
			if pe.RequestID == "" {
				if doc := g.Get("document"); !jsNil(doc) {
					if el := doc.Call("querySelector", `meta[name="fw-request-id"]`); !jsNil(el) {
						pe.RequestID = jsString(el.Call("getAttribute", "content"))
					}
				}
			}
		}
	}
	if devhook.Enabled && len(pe.RecentCauses) == 0 {
		events := devhook.CausalSnapshot()
		if len(events) > 0 {
			causes := make([]string, len(events))
			for i, ev := range events {
				s := ev.Kind + ":" + ev.Target
				if ev.Detail != "" {
					s += " (" + ev.Detail + ")"
				}
				causes[i] = s
			}
			pe.RecentCauses = causes
		}
	}
}

const (
	wasmReadyGlobal      = "__FW_WASM_READY__"
	wasmReadyCountGlobal = "__FW_WASM_READY_COUNT__"
)

// acquireWasmReady sets window.__FW_WASM_READY__ = true once the first active
// Wasm mount (app.Mount or app.MountIslands) finishes hydration/mounting and
// flushes its initial post-mount rx.Effect batch. Reference counting stored on
// window ensures the flag is written to true exactly once even when app.Mount
// and app.MountIslands (or multiple Mount calls) are active simultaneously, and
// clears it to false once every active mount is disposed so a later remount can
// hand off cleanly. No inline script or eval is used (Strict-CSP-safe).
//
// While chunked For hydration still has unbound rows the call is parked in
// rt.readyOwner and replayed by the last list to settle, so a ready page never
// has rows without handlers.
func acquireWasmReady(rt *wasmRuntime, owner *rx.Owner) {
	if rt.hydrateChunks > 0 {
		rt.readyOwner = owner
		return
	}
	win := rt.js.win
	if jsNil(win) {
		return
	}
	if owner != nil && owner.Disposed() {
		return
	}
	count := jsInt(win.Get(wasmReadyCountGlobal))
	if count < 0 {
		count = 0
	}
	win.Set(wasmReadyCountGlobal, count+1)
	if !win.Get(wasmReadyGlobal).Truthy() {
		win.Set(wasmReadyGlobal, true)
		dispatchWasmReadyEvent(win)
	}
	if owner == nil {
		return
	}
	var releaseOnce sync.Once
	owner.OnCleanup(func() {
		releaseOnce.Do(func() {
			if jsNil(win) {
				return
			}
			cur := jsInt(win.Get(wasmReadyCountGlobal))
			next := cur - 1
			if next <= 0 {
				win.Set(wasmReadyCountGlobal, 0)
				if win.Get(wasmReadyGlobal).Truthy() {
					win.Set(wasmReadyGlobal, false)
				}
				return
			}
			win.Set(wasmReadyCountGlobal, next)
		})
	})
}

func dispatchWasmReadyEvent(win js.Value) {
	defer func() { _ = recover() }()
	if jsNil(win) {
		return
	}
	dispatchFn := win.Get("dispatchEvent")
	if dispatchFn.Type() != js.TypeFunction {
		return
	}
	g := js.Global()
	for _, name := range [...]string{"CustomEvent", "Event"} {
		if ctor := win.Get(name); ctor.Type() == js.TypeFunction {
			win.Call("dispatchEvent", ctor.New("fw:ready"))
			return
		}
		if ctor := g.Get(name); ctor.Type() == js.TypeFunction {
			win.Call("dispatchEvent", ctor.New("fw:ready"))
			return
		}
	}
}

func isWorkerScope() bool {
	win := js.Global().Get("window")
	return jsNil(win)
}

// Mount mounts or hydrates the application into the DOM element matching selector
// (e.g. "#app"), blocking until disposed by hot-swap or context cancellation.
//
// Mount BLOCKS: it does not return while the app is alive, so any statement
// after it in main (including app.MountIslands) is never reached. Call
// app.MountIslands before Mount, or from a WithOnMount hook:
//
//	dispose := app.MountIslands(ctx, reg) // before Mount
//	defer dispose()
//	if err := a.Mount("#app"); err != nil { panic(err) }
//
// When invoked inside a Web Worker scope, it delegates directly to ParallelRunner.ServeWorker.
func (a *App) Mount(selector string) error {
	return a.MountContext(context.Background(), selector)
}

// MountContext mounts or hydrates the application into selector bound to ctx,
// blocking until ctx is cancelled or __FW_HOTSWAP__.teardown() executes.
//
// Hand-off ordering: window.__FW_WASM_READY__ is set to true once after initial
// mount/hydration and the first synchronous rx.Effect flush (EndMount) complete,
// in the same synchronous JS/Wasm turn and before yielding to the browser event
// loop or running WithOnMount callbacks (such as OnMountReplayBootEvents). This
// guarantees AutoBridgeScript and BoostScript neither drop clicks (Wasm event
// handlers and initial effect state are already ready) nor double-handle clicks
// (no user event can interleave before the flag flips, and replayed boot events
// see the flag set). If mounting fails or ctx is already cancelled, the flag is
// never set; when all active mounts dispose, the flag is cleared to false.
func (a *App) MountContext(ctx context.Context, selector string) error {
	if a == nil {
		return errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Detect Web Worker scope FIRST before touching DOM or router.
	if isWorkerScope() {
		if a.parallel != nil {
			return a.parallel.ServeWorker(ctx)
		}
		g := js.Global()
		if postFn := g.Get("postMessage"); postFn.Type() == js.TypeFunction {
			msg := g.Get("Object").New()
			msg.Set("ready", false)
			msg.Set("code", string(errcode.ParallelNoPool))
			g.Call("postMessage", msg)
		}
		return errcode.New(errcode.ParallelNoPool, "worker booted without an app.ParallelRunner", nil)
	}

	rootCtx, rootOwner := rx.NewRootContext(jsutil.WithDispatchScope(ctx))
	defer rootOwner.Dispose()

	rt := newWasmRuntime(a, rootOwner)
	if jsNil(rt.js.doc) {
		return errcode.New(errcode.HydrateMissingRoot, "document is unavailable", nil)
	}

	mountEl := rt.js.query(selector)
	if jsNil(mountEl) {
		return errcode.New(errcode.HydrateMissingRoot, "mount target not found: "+selector, nil)
	}

	if devhook.Enabled {
		installDevtools(rootCtx)
		devhook.RegisterOwnerDOM(mountEl, devhook.OwnerMeta{
			ID:   1,
			Name: "AppRoot(" + selector + ")",
		})
		rx.OnCleanup(rootCtx, func() {
			devhook.UnregisterOwnerDOM(mountEl)
		})
	}

	rootOwner.SetErrorHandler(func(err error) bool {
		recordDevtoolsError(err)
		showDevPanicOverlay(err)
		if a.onClientCrash != nil {
			a.onClientCrash(err)
		}
		if a.onError != nil {
			a.onError(rootCtx, err)
			return true
		}
		return false
	})

	if a.parallel != nil {
		rootCtx = a.parallel.BindRuntime(rootCtx)
		rootOwner.OnCleanup(func() {
			_ = a.parallel.Close()
		})
	}

	boot, hasBoot := parseBootPayload(rt)
	versionSkew := false
	clientBuild := effectiveClientBuildHash(rt, a.buildHash)
	if hasBoot && boot.build != "" && boot.build != "dev" && clientBuild != "" && clientBuild != "dev" && boot.build != clientBuild {
		versionSkew = true
		rt.reportError(rootCtx, errcode.New(
			errcode.HydrateVersionSkew,
			"SSR build "+boot.build+" differs from Wasm build "+clientBuild,
			nil,
		))
	}

	if hasBoot && !versionSkew {
		rt.css.seedHashes(boot.css)
		for k, raw := range boot.resources {
			rxinternal.SetBootData(rt.rxRT, k, raw)
		}
	}

	if a.bindI18n != nil {
		bootLocale := ""
		if hasBoot {
			bootLocale = boot.locale
		}
		rootCtx = a.bindI18n(rootCtx, bootLocale)
	}
	if a.bindFlags != nil {
		var bootFlags map[string]bool
		if hasBoot {
			bootFlags = boot.flags
		}
		rootCtx = a.bindFlags(rootCtx, bootFlags)
	}
	rootCtx = withDOMPersistBag(rootCtx, rt)
	if a.setupFn != nil {
		if next := a.setupFn(rootCtx); next != nil {
			rootCtx = next
		}
	}
	if a.onClientStart != nil {
		a.onClientStart(rootCtx, clientBuild)
	}

	rt.css.init(a.globalCSS)
	if !versionSkew {
		applyExistingStreamScripts(rt)
	}
	rt.events.install()

	initialURL := currentWindowURL(rt.js.win, a.mux != nil && a.mux.HashMode())

	var (
		pageMu    sync.Mutex
		pageOwner *rx.Owner
	)

	swapPage := func(node h.Node, res *router.MatchResult, hydrate bool) {
		var po *rx.Owner
		if res != nil {
			po = res.PageOwner()
		}
		if po == nil {
			po = rootOwner.NewChild()
		}

		pageMu.Lock()
		prev := pageOwner
		pageOwner = po
		pageMu.Unlock()
		if prev != nil && prev != po {
			prev.Dispose()
		}

		pageCtx := rx.WithOwner(rootCtx, po)
		if res != nil && res.Context != nil {
			pageCtx = router.WithContext(pageCtx, res.Context)
		}

		rxinternal.BeginMount(rt.rxRT)
		defer rxinternal.EndMount(rt.rxRT)

		if hydrate {
			if err := hydrateRoot(pageCtx, rt, mountEl, node); err != nil {
				rt.reportError(pageCtx, err)
				// Clean scoped fallback to CSR mount.
				po.Dispose()
				pageMu.Lock()
				po = rootOwner.NewChild()
				pageOwner = po
				pageMu.Unlock()
				pageCtx = rx.WithOwner(rootCtx, po)
				if res != nil && res.Context != nil {
					pageCtx = router.WithContext(pageCtx, res.Context)
				}
				rt.head.reset()
				mountEl.Set("textContent", "")
				mountEl.Call("removeAttribute", "data-fw-root")
				// Render again under the new owner: nodes built under the
				// disposed owner would leave render-time effects dead.
				if res != nil {
					if fresh, rerr := res.Render(pageCtx); rerr == nil {
						node = fresh
					} else {
						rt.reportError(pageCtx, rerr)
					}
				}
				_, _ = mountRootNode(pageCtx, rt, mountEl, node)
			}
			return
		}

		rt.head.reset()
		mountEl.Set("textContent", "")
		_, _ = mountRootNode(pageCtx, rt, mountEl, node)
	}

	rootOwner.OnCleanup(func() {
		pageMu.Lock()
		po := pageOwner
		pageOwner = nil
		pageMu.Unlock()
		if po != nil {
			po.Dispose()
		}
	})

	onCommit := func(res *router.MatchResult, node h.Node) {
		swapPage(node, res, false)
		if a.mux != nil && a.mux.A11yFocus() {
			moveFocusOnRoute(rt)
		}
	}

	var rc *router.Context
	if a.mux != nil {
		rc = a.mux.Bind(rootCtx, initialURL, onCommit)
		if hasBoot && !versionSkew && len(boot.routeLoaders) > 0 {
			if a.bootCodec != nil {
				rc.SetCodec(a.bootCodec)
			} else if devhook.Enabled {
				a.bootCodecMsg.Do(func() {
					emitIslandDevWarn(js.Global(), errcode.AppInvalidConfig,
						"loader data present but WithBootCodec unset; loaders re-run on hydration")
				})
			}
			rc.SetBootData(boot.routeLoaders)
		}
		rootCtx = router.WithContext(rootCtx, rc)
	}

	var initialNode h.Node = h.None()
	var matchRes *router.MatchResult
	if a.mux != nil {
		res, err := a.mux.Resolve(rootCtx, initialURL)
		if err != nil {
			return err
		}
		matchRes = res
		if res.Redirect != nil && res.Redirect.External {
			rt.js.win.Get("location").Call("replace", res.Redirect.Target)
			return nil
		}
		po := rootOwner.NewChild()
		pageCtx := rx.WithOwner(rootCtx, po)
		var renderErr error
		initialNode, renderErr = res.Render(pageCtx)
		if renderErr != nil {
			rt.reportError(pageCtx, renderErr)
		}
		res.SetPageOwner(po)
		rc.CommitMatch(res)
	}

	hasSSRRoot := !versionSkew && mountEl.Call("hasAttribute", "data-fw-root").Bool()
	var mountStartMs float64
	if devhook.Enabled {
		mountStartMs = devhook.NowMs()
	}
	swapPage(initialNode, matchRes, hasSSRRoot)
	if devhook.Enabled {
		label := "app.Mount"
		if hasSSRRoot {
			label = "app.Hydrate"
		}
		devhook.TraceSpan("DOM", label, "secondary", mountStartMs, selector)
	}

	startStreamObserver(rootCtx, rt)
	restoreHotSwapSignals(rt)

	if ctx.Err() != nil || rootOwner.Disposed() {
		return nil
	}
	// Expose dev hot-swap handle strictly after DOM hydration/mount, event
	// handler attachment, and first effect flush complete — matching the exact
	// readiness boundary of window.__FW_WASM_READY__.
	installHotSwap(rt, rootOwner, mountEl)
	acquireWasmReady(rt, rootOwner)

	if a.onMount != nil {
		a.onMount(rootCtx)
	}
	if devhook.Enabled {
		checkDuplicateIDs(js.Global().Get("document"))
		scheduleUnmountedIslandCheck(rt, rootOwner, mountEl)
	}

	select {
	case <-rt.shutdownCh:
		return nil
	case <-ctx.Done():
		return nil
	}
}

func scheduleUnmountedIslandCheck(rt *wasmRuntime, rootOwner *rx.Owner, mountEl js.Value) {
	if rt == nil || rt.js == nil || jsNil(mountEl) || jsNil(rt.js.win) {
		return
	}
	if !hasUnmountedIslandEl(mountEl) {
		return
	}
	setTimeout := rt.js.win.Get("setTimeout")
	if setTimeout.Type() != js.TypeFunction {
		return
	}
	var (
		done      atomic.Bool
		timerID   js.Value
		cb        js.Func
		releaseMu sync.Mutex
		released  bool
	)
	release := func() {
		releaseMu.Lock()
		defer releaseMu.Unlock()
		if released {
			return
		}
		released = true
		cb.Release()
	}
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		defer release()
		if done.Swap(true) || (rootOwner != nil && rootOwner.Disposed()) {
			return nil
		}
		reportUnmountedIslands(rt.js.global, rootOwner, mountEl)
		return nil
	})
	timerID = rt.js.win.Call("setTimeout", cb, 0)
	if rootOwner != nil {
		rootOwner.OnCleanup(func() {
			if !done.Swap(true) {
				if clearFn := rt.js.win.Get("clearTimeout"); clearFn.Type() == js.TypeFunction && !jsNil(timerID) {
					rt.js.win.Call("clearTimeout", timerID)
				}
				release()
			}
		})
	}
}

func hasUnmountedIslandEl(root js.Value) bool {
	if jsNil(root) {
		return false
	}
	qsa := root.Get("querySelectorAll")
	if qsa.Type() != js.TypeFunction {
		return false
	}
	list := root.Call("querySelectorAll", "["+IslandAttrName+"]")
	if jsNil(list) {
		return false
	}
	n := islandJSInt(list.Get("length"))
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if !jsNil(el) && !el.Get("__fwIslandMounted").Truthy() {
			return true
		}
	}
	return false
}

func reportUnmountedIslands(g js.Value, owner *rx.Owner, root js.Value) {
	if jsNil(root) {
		return
	}
	list := root.Call("querySelectorAll", "["+IslandAttrName+"]")
	if jsNil(list) {
		return
	}
	n := islandJSInt(list.Get("length"))
	for i := 0; i < n; i++ {
		el := list.Index(i)
		if jsNil(el) || el.Get("__fwIslandMounted").Truthy() {
			continue
		}
		name := islandJSString(el.Call("getAttribute", IslandAttrName))
		emitIslandDiagnostic(g, owner, errcode.AppInvalidConfig,
			`island "`+name+`" did not mount after app.Mount: app.Mount blocks until shutdown, so call app.MountIslands before app.Mount or inside app.WithOnMount`,
			nil,
		)
	}
}

func moveFocusOnRoute(rt *wasmRuntime) {
	doc := rt.js.doc
	if jsNil(doc) {
		return
	}
	el := doc.Call("querySelector", "main, [role='main'], h1")
	if !jsNil(el) {
		if !el.Call("hasAttribute", "tabindex").Bool() {
			el.Call("setAttribute", "tabindex", "-1")
		}
		el.Call("focus")
	}
	if title := jsString(doc.Get("title")); title != "" {
		if live := doc.Call("querySelector", `[data-fw-a11y-live="polite"]`); !jsNil(live) {
			live.Set("textContent", title)
		}
	}
}

func currentWindowURL(win js.Value, hashMode bool) string {
	if jsNil(win) {
		return "/"
	}
	loc := win.Get("location")
	if jsNil(loc) {
		return "/"
	}
	if hashMode {
		hash := strings.TrimPrefix(loc.Get("hash").String(), "#")
		if hash == "" {
			return "/"
		}
		return hash
	}
	path := normalizeIndexPath(loc.Get("pathname").String())
	u := path + loc.Get("search").String() + loc.Get("hash").String()
	if u == "" {
		return "/"
	}
	return u
}

func effectiveClientBuildHash(rt *wasmRuntime, explicit string) string {
	if rt != nil && rt.js != nil {
		// When loaded via fw build's hashed Wasm artifact (app.<hash>[.simd].wasm),
		// prefer the loaded artifact's hash to match the server's manifest-first
		// precedence (assets.buildHash overrides App.WithBuildHash). Real version
		// skew between a stale cached Wasm binary and newer SSR HTML is still
		// detected because wasmURL reflects the binary actually instantiated.
		if h := readLoaderWasmHash(rt.js.win); h != "" && h != "dev" {
			return h
		}
		if h := readLoaderWasmHash(rt.js.global); h != "" && h != "dev" {
			return h
		}
	}
	if explicit != "" && explicit != "dev" {
		return explicit
	}
	if rt == nil || rt.js == nil {
		return ""
	}
	if h := readLoaderBuildHash(rt.js.win); h != "" && h != "dev" {
		return h
	}
	if h := readLoaderBuildHash(rt.js.global); h != "" && h != "dev" {
		return h
	}
	if !jsNil(rt.js.doc) {
		if el := rt.js.query("script[data-fw-build]"); !jsNil(el) {
			if v := strings.TrimSpace(jsString(el.Call("getAttribute", "data-fw-build"))); v != "" && v != "dev" {
				return v
			}
		}
		if links := rt.js.doc.Call("querySelectorAll", `link[rel="preload"][as="fetch"][href*="app."]`); !jsNil(links) {
			n := jsInt(links.Get("length"))
			for i := 0; i < n; i++ {
				href := jsString(links.Index(i).Call("getAttribute", "href"))
				if h := extractWasmBuildHash(href); h != "" && h != "dev" {
					return h
				}
			}
		}
	}
	return ""
}

func readLoaderWasmHash(scope js.Value) string {
	if jsNil(scope) {
		return ""
	}
	loader := scope.Get("__FW_LOADER__")
	if jsNil(loader) || loader.Type() != js.TypeObject {
		return ""
	}
	u := loader.Get("wasmURL")
	if u.Type() != js.TypeString {
		return ""
	}
	return extractWasmBuildHash(strings.TrimSpace(u.String()))
}

func readLoaderBuildHash(scope js.Value) string {
	if jsNil(scope) {
		return ""
	}
	loader := scope.Get("__FW_LOADER__")
	if jsNil(loader) || loader.Type() != js.TypeObject {
		return ""
	}
	bh := loader.Get("buildHash")
	if bh.Type() != js.TypeString {
		return ""
	}
	return strings.TrimSpace(bh.String())
}

func extractWasmBuildHash(href string) string {
	if href == "" {
		return ""
	}
	if q := strings.IndexByte(href, '?'); q >= 0 {
		href = href[:q]
	}
	if f := strings.IndexByte(href, '#'); f >= 0 {
		href = href[:f]
	}
	if slash := strings.LastIndexByte(href, '/'); slash >= 0 {
		href = href[slash+1:]
	}
	const prefix = "app."
	const suffix = ".wasm"
	if len(href) <= len(prefix)+len(suffix) {
		return ""
	}
	if !strings.HasPrefix(href, prefix) || !strings.HasSuffix(href, suffix) {
		return ""
	}
	hash := href[len(prefix) : len(href)-len(suffix)]
	hash = strings.TrimSuffix(hash, ".simd")
	if hash == "" {
		return ""
	}
	return hash
}
