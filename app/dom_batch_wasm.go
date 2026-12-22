//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// domBatch holds element references (either via domBridge batch ID or
// fallback static NodeList/Array) for lazy resolution on reactive updates,
// releasing them once all referencing Owners dispose.
type domBatch struct {
	rt      *wasmRuntime
	id      int32
	els     js.Value
	refs    int
	aborted bool
}

func (b *domBatch) getEl(idx int) js.Value {
	if b == nil {
		return js.Undefined()
	}
	if !jsNil(b.els) {
		return b.els.Index(idx)
	}
	if b.id != 0 && b.rt != nil && b.rt.domBridge.enabled {
		return b.rt.domBridge.getEl.Invoke(b.id, idx)
	}
	return js.Undefined()
}

func (b *domBatch) free() {
	if b == nil {
		return
	}
	b.els = js.Undefined()
	if b.id != 0 {
		if b.rt != nil && b.rt.domBridge.enabled {
			b.rt.domBridge.freeBatch.Invoke(b.id)
		}
		b.id = 0
	}
}

func (b *domBatch) retain(o *rx.Owner) {
	if b == nil || o == nil {
		return
	}
	b.refs++
	o.OnCleanup(func() {
		b.refs--
		if b.refs <= 0 {
			b.free()
		}
	})
}

type textAnchor struct {
	elemIdx      int
	childNodeIdx int
	openPtr      *js.Value
}

// eagerKind classifies bindings that need the DOM Element or child anchor at mount time.
type eagerKind uint8

const (
	eagerEvents eagerKind = iota
	eagerBindValue
	eagerBindChecked
	eagerBindSelect
	eagerBindFiles
	eagerRef
	eagerMountHook
	eagerUnmountHook
	eagerChildControl
	eagerChildRawHTML
)

type eagerItem struct {
	kind         eagerKind
	elemIdx      int
	childNodeIdx int
	ctx          context.Context
	owner        *rx.Owner
	elNode       *view.ElementNode
	handlers     []view.EventHandler
	bindVal      view.BindValueItem
	bindChk      view.BindCheckedItem
	bindSel      view.BindSelectItem
	bindFiles    view.BindFilesItem
	refBind      view.RefBinding
	mountHook    view.MountHook
	unmountHook  view.UnmountHook
	childNode    view.Node
	rawHTML      string
	inSVG        bool
}

type bridgeTextWatcher struct {
	batch   *domBatch
	db      *domBridge
	evalFn  func(view.TrackToken) string
	initB   *htmlBuf
	last    string
	elemIdx int32
}

type bridgeIntWatcher struct {
	batch   *domBatch
	db      *domBridge
	evalFn  func(view.TrackToken) int
	initB   *htmlBuf
	last    int
	elemIdx int32
}

type bridgeClassWatcher struct {
	batch     *domBatch
	db        *domBridge
	evalFn    func(view.TrackToken) string
	initB     *htmlBuf
	baseClass string
	last      string
	elemIdx   int32
}

type bridgeAttrWatcher struct {
	batch     *domBatch
	db        *domBridge
	evalFn    func(view.TrackToken) string
	initB     *htmlBuf
	attrName  string
	keepEmpty bool
	last      string
	elemIdx   int32
	kind      attrKind
}

type initCSSProp struct {
	elemIdx int32
	varName string
	val     string
}

type staticElEntry struct {
	html      string
	elemDelta int
}
