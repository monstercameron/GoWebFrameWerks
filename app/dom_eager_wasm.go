//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

//go:noinline
func (st *serializeState) applyInitCSSProps() {
	if len(st.initCSSProps) == 0 || st.batch == nil || st.batch.aborted {
		st.initCSSProps = nil
		return
	}
	if st.rt != nil && st.rt.domBridge.enabled && st.batch.id != 0 {
		for i := range st.initCSSProps {
			p := st.initCSSProps[i]
			st.rt.domBridge.queueOpKV(opSetProp, st.batch.id, p.elemIdx, p.varName, p.val)
		}
		st.rt.flushDOMOps()
		st.initCSSProps = nil
		return
	}
	if !jsNil(st.batch.els) {
		var lastIdx int32 = -1
		var lastStyle js.Value
		for i := range st.initCSSProps {
			p := st.initCSSProps[i]
			if p.elemIdx != lastIdx {
				lastIdx = p.elemIdx
				el := st.batch.els.Index(int(p.elemIdx))
				if jsNil(el) {
					lastStyle = js.Undefined()
				} else {
					lastStyle = el.Get("style")
				}
			}
			if !jsNil(lastStyle) {
				lastStyle.Call("setProperty", p.varName, p.val)
			}
		}
	}
	st.initCSSProps = nil
}

//go:noinline
func (st *serializeState) resolveEager() js.Value {
	if len(st.eager) == 0 && len(st.textAnchors) == 0 {
		return js.Undefined()
	}
	lastIdx := -1
	var lastEl js.Value
	var elem0 js.Value

	getEl := func(idx int) js.Value {
		if idx == lastIdx {
			return lastEl
		}
		lastIdx = idx
		lastEl = st.batch.getEl(idx)
		if idx == 0 {
			elem0 = lastEl
		}
		return lastEl
	}

	// Pass 1: capture all childNodes anchors and Text/TextInt open comment
	// handles BEFORE any child mutation shifts sibling indices.
	var anchors []js.Value
	for i := range st.eager {
		eb := &st.eager[i]
		if (eb.kind == eagerChildControl || eb.kind == eagerChildRawHTML) && eb.childNodeIdx >= 0 {
			if anchors == nil {
				anchors = make([]js.Value, len(st.eager))
			}
			el := getEl(eb.elemIdx)
			anchors[i] = el.Get("childNodes").Index(eb.childNodeIdx)
		}
	}
	for i := range st.textAnchors {
		ta := &st.textAnchors[i]
		el := getEl(ta.elemIdx)
		*ta.openPtr = el.Get("childNodes").Index(ta.childNodeIdx)
	}

	// Pass 2: attach eager bindings, mount child controls/RawHTML, and remove <!--$--> anchors.
	for i := range st.eager {
		eb := &st.eager[i]
		if (st.owner != nil && st.owner.Disposed()) || (eb.owner != nil && eb.owner.Disposed()) {
			return elem0
		}
		el := getEl(eb.elemIdx)

		switch eb.kind {
		case eagerEvents:
			for _, h := range eb.handlers {
				st.rt.events.attachHandler(eb.ctx, el, h)
			}

		case eagerBindValue:
			st.bindValueOnElement(eb.ctx, el, eb.bindVal, false)

		case eagerBindChecked:
			st.bindCheckedOnElement(eb.ctx, el, eb.bindChk, false)

		case eagerBindSelect:
			st.bindSelectOnElement(eb.ctx, el, eb.bindSel, false, st)

		case eagerBindFiles:
			bf := eb.bindFiles
			if bf.OnFiles != nil {
				st.rt.events.attachBindChange(eb.ctx, el, func(target js.Value) {
					bf.OnFiles(target.Get("files"))
				})
			}

		case eagerRef:
			rb := eb.refBind
			elCopy := el
			st.postMount = append(st.postMount, func() {
				rb.Bind(wasmel.New(elCopy))
			})
			if eb.owner != nil {
				eb.owner.OnCleanup(func() {
					rb.Bind(nil)
				})
			}

		case eagerMountHook:
			mh := eb.mountHook
			mCtx := eb.ctx
			elCopy := el
			st.postMount = append(st.postMount, func() {
				mh.Fn(mCtx, wasmel.New(elCopy))
			})

		case eagerUnmountHook:
			uh := eb.unmountHook
			uCtx := eb.ctx
			uOwner := eb.owner
			elCopy := el
			st.postMount = append(st.postMount, func() {
				registerUnmountHook(uCtx, st.rt, uOwner, elCopy, uh)
			})

		case eagerChildRawHTML:
			anchor := anchors[i]
			mountRawHTML(st.rt, el, anchor, eb.rawHTML)
			el.Call("removeChild", anchor)

		case eagerChildControl:
			prevInSVG := st.rt.inSVG
			st.rt.inSVG = eb.inSVG
			switch cn := eb.childNode.(type) {
			case *view.ForNode:
				if eb.childNodeIdx == -1 {
					// Sole child optimization: parent has no other child nodes.
					mountFor(eb.ctx, st.rt, el, js.Undefined(), cn, true)
				} else {
					anchor := anchors[i]
					_, _ = mountNode(eb.ctx, st.rt, el, anchor, cn)
					el.Call("removeChild", anchor)
				}
			default:
				anchor := anchors[i]
				_, _ = mountNode(eb.ctx, st.rt, el, anchor, eb.childNode)
				el.Call("removeChild", anchor)
			}
			st.rt.inSVG = prevInSVG
		}
	}
	return elem0
}

func (st *serializeState) runPostMount() {
	if st.owner != nil && st.owner.Disposed() {
		st.postMount = nil
		return
	}
	for _, fn := range st.postMount {
		if st.owner != nil && st.owner.Disposed() {
			break
		}
		fn()
	}
	st.postMount = nil
}

func removeBatchRootEl(rt *wasmRuntime, batchID int, rootEl js.Value, needEls bool) {
	if jsNil(rootEl) && needEls && batchID != 0 && rt != nil && rt.domBridge.enabled {
		rootEl = rt.domBridge.getEl.Invoke(batchID, 0)
	}
	if !jsNil(rootEl) {
		if p := rootEl.Get("parentNode"); !jsNil(p) {
			p.Call("removeChild", rootEl)
		}
	}
}

//go:noinline
func (st *serializeState) saveStaticEl(el *view.ElementNode, startOff, startElemIdx int) {
	nBytes := len(st.b.buf) - startOff
	if nBytes <= 0 || nBytes > 1024 {
		return
	}
	if st.staticCache == nil {
		st.staticCache = make(map[*view.ElementNode]staticElEntry, 8)
	}
	st.staticCache[el] = staticElEntry{
		html:      string(st.b.buf[startOff:]),
		elemDelta: st.elemCount - startElemIdx,
	}
}

//go:noinline
func (st *serializeState) serializeElementEager(ctx context.Context, owner *rx.Owner, elemIdx int, items []view.Item, hasHandler, hasBindEager bool) {
	if hasHandler {
		var handlers []view.EventHandler
		for _, item := range items {
			if eh, ok := item.(view.EventHandler); ok {
				handlers = append(handlers, eh)
			}
		}
		if len(handlers) > 0 {
			st.needEls = true
			st.eager = append(st.eager, eagerItem{
				kind:     eagerEvents,
				elemIdx:  elemIdx,
				ctx:      ctx,
				owner:    owner,
				handlers: handlers,
			})
		}
	}
	if hasBindEager {
		for _, item := range items {
			switch it := item.(type) {
			case view.BindValueItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerBindValue,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					bindVal: it,
				})
			case view.BindCheckedItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerBindChecked,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					bindChk: it,
				})
			case view.BindSelectItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerBindSelect,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					bindSel: it,
				})
			case view.BindFilesItem:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:      eagerBindFiles,
					elemIdx:   elemIdx,
					ctx:       ctx,
					owner:     owner,
					bindFiles: it,
				})
			case view.RefBinding:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:    eagerRef,
					elemIdx: elemIdx,
					ctx:     ctx,
					owner:   owner,
					refBind: it,
				})
			case view.MountHook:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:      eagerMountHook,
					elemIdx:   elemIdx,
					ctx:       ctx,
					owner:     owner,
					mountHook: it,
				})
			case view.UnmountHook:
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:        eagerUnmountHook,
					elemIdx:     elemIdx,
					ctx:         ctx,
					owner:       owner,
					unmountHook: it,
				})
			}
		}
	}
}
