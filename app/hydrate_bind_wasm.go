//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (sc *scopeCursor) resolveBindSlot(scope string, kindLabel string, isLast bool) (tn js.Value, lastVal string, err error) {
	wantOpen := "$" + scope
	wantClose := "/" + scope

	if sc.cursorValid {
		sc.skipPendingText()
		if !jsNil(sc.cur) {
			if jsString(sc.cur.Get("nodeValue")) == wantOpen && jsInt(sc.cur.Get("nodeType")) == 8 {
				openC := sc.cur
				sib := openC.Get("nextSibling")
				if jsNil(sib) {
					// An empty slot that is the only child of its element.
					return sc.appendBindText(openC), "", nil
				}
				nv := sib.Get("nodeValue")
				if nv.Type() == js.TypeString {
					s := nv.String()
					if s == wantClose && jsInt(sib.Get("nodeType")) == 8 {
						// Empty SSR slot: <!--$scope--><!--/scope-->
						tn = sc.rt.js.newText("")
						p := sc.parentEl
						if jsNil(p) {
							p = sib.Get("parentNode")
						}
						if !jsNil(p) {
							p.Call("insertBefore", tn, sib)
						}
						if !isLast {
							sc.cur = sib.Get("nextSibling")
						}
						return tn, "", nil
					}
					if (len(s) == 0 || (s[0] != '$' && s[0] != '/')) || jsInt(sib.Get("nodeType")) == 3 {
						if !isLast {
							closeC := sib.Get("nextSibling")
							if !jsNil(closeC) && jsString(closeC.Get("nodeValue")) == wantClose && jsInt(closeC.Get("nodeType")) == 8 {
								sc.cur = closeC.Get("nextSibling")
							} else {
								sc.cursorValid = false
							}
						}
						return sib, s, nil
					}
				}
			}
		}
		sc.cursorValid = false
	}

	idx := sc.sess.ensureIndex()
	openC, ok1 := idx.openMarkers[scope]
	closeC, ok2 := idx.closeMarkers[scope]
	if ok1 && !ok2 {
		// A sole child has no closing marker: after the opening one comes at
		// most its text, and then the element ends. Anything else is a mismatch.
		sib := openC.Get("nextSibling")
		if jsNil(sib) {
			return sc.appendBindText(openC), "", nil
		}
		if jsInt(sib.Get("nodeType")) == 3 && jsNil(sib.Get("nextSibling")) {
			return sib, jsString(sib.Get("nodeValue")), nil
		}
	}
	if !ok1 || !ok2 {
		return js.Undefined(), "", newHydrateMismatch(scope, kindLabel+"-markers", "missing", "missing "+kindLabel+" hydration markers at scope "+scope)
	}

	sib := openC.Get("nextSibling")
	if !jsNil(sib) {
		nv := sib.Get("nodeValue")
		if nv.Type() == js.TypeString {
			s := nv.String()
			if s == wantClose && jsInt(sib.Get("nodeType")) == 8 {
				tn = sc.rt.js.newText("")
				p := closeC.Get("parentNode")
				if !jsNil(p) {
					p.Call("insertBefore", tn, closeC)
				}
				return tn, "", nil
			}
			if (len(s) == 0 || (s[0] != '$' && s[0] != '/')) || jsInt(sib.Get("nodeType")) == 3 {
				return sib, s, nil
			}
		}
	}
	tn = sc.rt.js.newText("")
	p := closeC.Get("parentNode")
	if !jsNil(p) {
		p.Call("insertBefore", tn, closeC)
	}
	return tn, "", nil
}

// appendBindText adds the text node of an empty sole-child slot after openC.
func (sc *scopeCursor) appendBindText(openC js.Value) js.Value {
	tn := sc.rt.js.newText("")
	if p := openC.Get("parentNode"); !jsNil(p) {
		p.Call("appendChild", tn)
	}
	return tn
}

func (sc *scopeCursor) hydrateBindText(ctx context.Context, n *view.BindTextNode, isLast bool) error {
	var target js.Value
	var last, prop string
	if sc.inRawText {
		target = sc.parentEl
		if jsNil(target) {
			return nil
		}
		last = jsString(target.Get("textContent"))
		prop = "textContent"
	} else {
		var err error
		target, last, err = sc.resolveBindSlot(sc.nextScope(), "text", isLast)
		if err != nil {
			return err
		}
		prop = "nodeValue"
	}
	evalFn := n.Eval
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := ""
		if evalFn != nil {
			next = evalFn(t)
		}
		if next == last {
			return
		}
		last = next
		target.Set(prop, next)
		if devhook.Enabled {
			notifyDevDOMUpdate(target, "text")
		}
	})
	return nil
}

func (sc *scopeCursor) hydrateBindInt(ctx context.Context, n *view.BindIntNode, isLast bool) error {
	var target js.Value
	var lastStr, prop string
	if sc.inRawText {
		target = sc.parentEl
		if jsNil(target) {
			return nil
		}
		lastStr = jsString(target.Get("textContent"))
		prop = "textContent"
	} else {
		var err error
		target, lastStr, err = sc.resolveBindSlot(sc.nextScope(), "int", isLast)
		if err != nil {
			return err
		}
		prop = "nodeValue"
	}
	evalFn := n.Eval
	first := true
	var lastInt int
	rx.WatchSync(ctx, func(t *rx.Track) {
		next := 0
		if evalFn != nil {
			next = evalFn(t)
		}
		if first {
			first = false
			lastInt = next
			if intMatchesASCII(next, lastStr) {
				lastStr = ""
				return
			}
			lastStr = ""
		} else if next == lastInt {
			return
		}
		lastInt = next
		target.Set(prop, intToString(next))
		if devhook.Enabled {
			notifyDevDOMUpdate(target, "int")
		}
	})
	return nil
}

// batchElemRef identifies a DOM element inside a batched For row by element-only
// child indices so hydration requires zero per-row js.Value handles. Depth 0 (row
// root) and depth 1 (direct child cell) allocate zero heap memory.
type batchElemRef struct {
	batch  *domBatch
	rowIdx int
	depth  uint8
	child0 int32
	path   []int32
}

func (ref batchElemRef) resolve() js.Value {
	el := ref.batch.getEl(ref.rowIdx)
	if jsNil(el) {
		return el
	}
	if ref.depth == 0 {
		return el
	}
	if ref.depth == 1 {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		return ch.Index(int(ref.child0))
	}
	for _, idx := range ref.path {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		el = ch.Index(int(idx))
		if jsNil(el) {
			return el
		}
	}
	return el
}

type forHydrateMeta struct {
	rt       *wasmRuntime
	batch    *domBatch
	forScope string
	keys     []string
}

func (m *forHydrateMeta) resolveElem(rowIdx int32, depth uint8, child0 int32, path []int32) js.Value {
	el := m.batch.getEl(int(rowIdx))
	if jsNil(el) {
		return el
	}
	if depth == 0 {
		return el
	}
	if depth == 1 {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		return ch.Index(int(child0))
	}
	for _, idx := range path {
		ch := el.Get("children")
		if jsNil(ch) {
			return js.Undefined()
		}
		el = ch.Index(int(idx))
		if jsNil(el) {
			return el
		}
	}
	return el
}

func (m *forHydrateMeta) resolveBindText(rowIdx int32, depth uint8, child0 int32, path []int32, openChildIdx, scopeIdx int32) js.Value {
	parentEl := m.resolveElem(rowIdx, depth, child0, path)
	if jsNil(parentEl) {
		return js.Undefined()
	}
	keyEsc := ""
	if int(rowIdx) < len(m.keys) {
		keyEsc = escapeQueryKey(m.keys[rowIdx])
	}
	wantOpen := "$" + m.forScope + ":K:" + keyEsc + "." + strconv.Itoa(int(scopeIdx))
	var openC js.Value
	cn := parentEl.Get("childNodes")
	if !jsNil(cn) {
		cand := cn.Index(int(openChildIdx))
		if !jsNil(cand) && jsInt(cand.Get("nodeType")) == 8 && jsString(cand.Get("nodeValue")) == wantOpen {
			openC = cand
		}
	}
	if jsNil(openC) {
		for cur := parentEl.Get("firstChild"); !jsNil(cur); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 8 && jsString(cur.Get("nodeValue")) == wantOpen {
				openC = cur
				break
			}
		}
	}
	if jsNil(openC) {
		return js.Undefined()
	}
	sib := openC.Get("nextSibling")
	if !jsNil(sib) && jsInt(sib.Get("nodeType")) == 3 {
		return sib
	}
	tn := m.rt.js.newText("")
	parentEl.Call("insertBefore", tn, sib)
	return tn
}

//go:noinline
func applyBatchTextNode(meta *forHydrateMeta, rowIdx int32, depth uint8, child0 int32, path []int32, openChildIdx, scopeIdx int32, tn *js.Value, val, label string) {
	if tn.IsUndefined() {
		*tn = meta.resolveBindText(rowIdx, depth, child0, path, openChildIdx, scopeIdx)
	}
	if !jsNil(*tn) {
		tn.Set("nodeValue", val)
		if devhook.Enabled {
			notifyDevDOMUpdate(*tn, label)
		}
	}
}

type batchTextWatcher struct {
	meta         *forHydrateMeta
	evalFn       func(view.TrackToken) string
	last         string
	tn           js.Value
	path         []int32
	postOps      *[]func()
	rowIdx       int32
	child0       int32
	openChildIdx int32
	scopeIdx     int32
	depth        uint8
	doneFirst    bool
}

func (w *batchTextWatcher) run(t *rx.Track) {
	next := ""
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		if next == w.last {
			// Replace substring of innerHTML with app's own string so innerHTML can be GC'd.
			w.last = next
			w.postOps = nil
			return
		}
		w.last = next
		val := next
		if w.postOps != nil {
			*w.postOps = append(*w.postOps, func() {
				applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, val, "text")
			})
			w.postOps = nil
			return
		}
	} else if next == w.last {
		return
	}
	w.last = next
	applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, next, "text")
}

type batchIntWatcher struct {
	meta         *forHydrateMeta
	evalFn       func(view.TrackToken) int
	initRaw      string
	tn           js.Value
	path         []int32
	postOps      *[]func()
	last         int
	rowIdx       int32
	child0       int32
	openChildIdx int32
	scopeIdx     int32
	depth        uint8
	doneFirst    bool
}

func (w *batchIntWatcher) run(t *rx.Track) {
	next := 0
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = next
		if intMatchesASCII(next, w.initRaw) {
			w.initRaw = ""
			w.postOps = nil
			return
		}
		w.initRaw = ""
		val := intToString(next)
		if w.postOps != nil {
			*w.postOps = append(*w.postOps, func() {
				applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, val, "int")
			})
			w.postOps = nil
			return
		}
	} else if next == w.last {
		return
	}
	w.last = next
	applyBatchTextNode(w.meta, w.rowIdx, w.depth, w.child0, w.path, w.openChildIdx, w.scopeIdx, &w.tn, intToString(next), "int")
}

type batchAttrWatcher struct {
	meta      *forHydrateMeta
	evalFn    func(view.TrackToken) string
	attrName  string
	last      string
	el        js.Value
	path      []int32
	rowIdx    int32
	child0    int32
	depth     uint8
	kind      attrKind
	doneFirst bool
}

func (w *batchAttrWatcher) run(t *rx.Track) {
	next := ""
	if w.evalFn != nil {
		next = w.evalFn(t)
	}
	if w.kind != attrKindPlain && next != "" {
		next, _ = sanitizeAttrValue(w.kind, next, false)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = next
		return
	}
	if next == w.last {
		return
	}
	w.last = next
	if jsNil(w.el) {
		w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
		if jsNil(w.el) {
			return
		}
	}
	if next == "" {
		w.el.Call("removeAttribute", w.attrName)
	} else {
		w.el.Call("setAttribute", w.attrName, next)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(w.el, "attr:"+w.attrName)
	}
}

type batchWhenWatcher struct {
	meta      *forHydrateMeta
	whenFn    func(view.TrackToken) bool
	cls       string
	el        js.Value
	cl        js.Value
	path      []int32
	rowIdx    int32
	child0    int32
	depth     uint8
	last      bool
	doneFirst bool
}

func (w *batchWhenWatcher) run(t *rx.Track) {
	on := false
	if w.whenFn != nil {
		on = w.whenFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = on
		return
	}
	if on == w.last {
		return
	}
	w.last = on
	if w.cls == "" {
		return
	}
	if w.cl.IsUndefined() {
		if jsNil(w.el) {
			w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
			if jsNil(w.el) {
				return
			}
		}
		w.cl = w.el.Get("classList")
	}
	w.cl.Call("toggle", w.cls, on)
	if devhook.Enabled {
		notifyDevDOMUpdate(w.el, "class")
	}
}

type batchBoolWatcher struct {
	meta      *forHydrateMeta
	evalFn    func(view.TrackToken) bool
	attrName  string
	el        js.Value
	path      []int32
	rowIdx    int32
	child0    int32
	depth     uint8
	last      bool
	doneFirst bool
}

func (w *batchBoolWatcher) run(t *rx.Track) {
	on := false
	if w.evalFn != nil {
		on = w.evalFn(t)
	}
	if !w.doneFirst {
		w.doneFirst = true
		w.last = on
		return
	}
	if on == w.last {
		return
	}
	w.last = on
	if jsNil(w.el) {
		w.el = w.meta.resolveElem(w.rowIdx, w.depth, w.child0, w.path)
		if jsNil(w.el) {
			return
		}
	}
	setBoolDOMAttr(w.el, w.attrName, on)
	if devhook.Enabled {
		notifyDevDOMUpdate(w.el, "attr:"+w.attrName)
	}
}
