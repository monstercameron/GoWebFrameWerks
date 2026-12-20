//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// docAttrKey identifies one attribute of one document element. Target is the
// directive kind (view.HTMLAttrKind or view.BodyAttrKind).
type docAttrKey struct {
	target string
	name   string
}

// docAttrSlot is one live binding of an attribute. The bindings of one attribute
// form a stack in the order they were applied; the top one is written to the
// element. bound marks a reactive binding, where "" removes the attribute.
type docAttrSlot struct {
	id    uint64
	value string
	bound bool
}

// docAttrState tracks the live bindings of one attribute and the value it had
// before the first of them. Disposing the last binding restores that value, so
// SSR-rendered attributes survive a theme binding that comes and goes.
type docAttrState struct {
	hadOrig bool
	orig    string
	stack   []docAttrSlot
}

// bindDocAttr applies an html or body attribute directive. With an owner in ctx
// the binding is removed when the owner is disposed, which is how a page or a
// mounted component releases its theme; without one it lasts for the document.
func (hm *headManager) bindDocAttr(ctx context.Context, d view.HeadDirective) {
	if d.Key == "" {
		return
	}
	el := hm.docAttrElement(d.Kind)
	if jsNil(el) {
		return
	}
	hm.attrSeq++
	id := hm.attrSeq
	key := docAttrKey{target: d.Kind, name: d.Key}
	if d.Eval == nil {
		hm.setDocAttr(key, el, id, d.Value, false)
	} else {
		rx.WatchSync(ctx, func(t *rx.Track) {
			hm.setDocAttr(key, el, id, d.Eval(t), true)
		})
	}
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(func() { hm.releaseDocAttr(key, el, id) })
	}
}

func (hm *headManager) docAttrElement(kind string) js.Value {
	if hm.js == nil || jsNil(hm.js.doc) {
		return js.Undefined()
	}
	if kind == view.BodyAttrKind {
		return hm.js.doc.Get("body")
	}
	return hm.js.doc.Get("documentElement")
}

// setDocAttr records binding id's value and writes the top of the stack. The
// first write of an attribute captures its prior value for restoration.
func (hm *headManager) setDocAttr(key docAttrKey, el js.Value, id uint64, value string, bound bool) {
	if hm.docAttrs == nil {
		hm.docAttrs = make(map[docAttrKey]*docAttrState)
	}
	st := hm.docAttrs[key]
	if st == nil {
		st = &docAttrState{}
		if el.Call("hasAttribute", key.name).Bool() {
			st.hadOrig = true
			st.orig = el.Call("getAttribute", key.name).String()
		}
		hm.docAttrs[key] = st
	}
	if i := docAttrIndex(st.stack, id); i >= 0 {
		st.stack[i].value = value
		st.stack[i].bound = bound
	} else {
		st.stack = append(st.stack, docAttrSlot{id: id, value: value, bound: bound})
	}
	writeDocAttr(el, key.name, st.stack[len(st.stack)-1])
}

// releaseDocAttr removes binding id. The element shows the next live binding,
// or the value the attribute had before any binding once none remain.
func (hm *headManager) releaseDocAttr(key docAttrKey, el js.Value, id uint64) {
	st := hm.docAttrs[key]
	if st == nil {
		return
	}
	i := docAttrIndex(st.stack, id)
	if i < 0 {
		return
	}
	st.stack = append(st.stack[:i], st.stack[i+1:]...)
	if len(st.stack) > 0 {
		writeDocAttr(el, key.name, st.stack[len(st.stack)-1])
		return
	}
	delete(hm.docAttrs, key)
	if st.hadOrig {
		el.Call("setAttribute", key.name, st.orig)
		return
	}
	el.Call("removeAttribute", key.name)
}

func writeDocAttr(el js.Value, name string, s docAttrSlot) {
	if s.bound && s.value == "" {
		el.Call("removeAttribute", name)
		return
	}
	el.Call("setAttribute", name, s.value)
}

func docAttrIndex(stack []docAttrSlot, id uint64) int {
	for i := range stack {
		if stack[i].id == id {
			return i
		}
	}
	return -1
}
