//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (st *serializeState) serializeSoleBindText(ctx context.Context, owner *rx.Owner, elemIdx int, sole *view.BindTextNode) {
	evalFn := sole.Eval
	if evalFn == nil {
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocTextWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			writeEscapedText(w.initB, next)
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			w.db.queueOp(opSetText, w.batch.id, w.elemIdx, next)
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "text")
			}
			return
		}
		applyFallbackBatchText(w.batch, w.elemIdx, next, "text")
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeSoleBindInt(ctx context.Context, owner *rx.Owner, elemIdx int, sole *view.BindIntNode) {
	evalFn := sole.Eval
	if evalFn == nil {
		st.b.writeByte('0')
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocIntWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			writeIntBuf(w.initB, next)
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			w.db.queueOpInt(w.batch.id, w.elemIdx, next)
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "int")
			}
			return
		}
		applyFallbackBatchText(w.batch, w.elemIdx, intToString(next), "int")
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeDynClassOnly(ctx context.Context, owner *rx.Owner, elemIdx int, evalFn func(view.TrackToken) string) {
	if evalFn == nil {
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocClassWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			if next != "" {
				w.initB.writeString(` class="`)
				writeEscapedAttr(w.initB, next)
				w.initB.writeByte('"')
			}
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			if next == "" {
				w.db.queueOp(opRemAttr, w.batch.id, w.elemIdx, "class")
			} else {
				w.db.queueOp(opSetClass, w.batch.id, w.elemIdx, next)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "class")
			}
			return
		}
		applyFallbackBatchClass(w.batch, w.elemIdx, next)
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeDynClassWithBase(ctx context.Context, owner *rx.Owner, elemIdx int, baseClass string, evalFn func(view.TrackToken) string) {
	if baseClass == "" {
		st.serializeDynClassOnly(ctx, owner, elemIdx, evalFn)
		return
	}
	if evalFn == nil {
		st.b.writeString(` class="`)
		writeEscapedAttr(st.b, baseClass)
		st.b.writeByte('"')
		return
	}
	st.sideEffects++
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocClassWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.baseClass = baseClass
	w.elemIdx = int32(elemIdx)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.initB != nil {
			w.last = next
			combined := joinNonEmpty(w.baseClass, next)
			if combined != "" {
				w.initB.writeString(` class="`)
				writeEscapedAttr(w.initB, combined)
				w.initB.writeByte('"')
			}
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		combined := joinNonEmpty(w.baseClass, next)
		if w.db != nil {
			if combined == "" {
				w.db.queueOp(opRemAttr, w.batch.id, w.elemIdx, "class")
			} else {
				w.db.queueOp(opSetClass, w.batch.id, w.elemIdx, combined)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "class")
			}
			return
		}
		applyFallbackBatchClass(w.batch, w.elemIdx, combined)
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func (st *serializeState) serializeSingleDynAttr(ctx context.Context, owner *rx.Owner, elemIdx int, da view.DynamicAttr) {
	evalFn := da.Eval
	if evalFn == nil {
		return
	}
	st.needEls = true
	if !st.batchManaged {
		st.retainOwner(owner)
	}
	w := st.allocAttrWatcher()
	w.batch = st.batch
	if st.rt.domBridge.enabled {
		w.db = &st.rt.domBridge
	}
	w.evalFn = evalFn
	w.initB = st.b
	w.attrName = da.Name
	w.keepEmpty = da.KeepEmpty
	w.elemIdx = int32(elemIdx)
	w.kind = attrKindOf(da.Name)
	fn := func(t *rx.Track) {
		next := w.evalFn(t)
		if w.kind != attrKindPlain && next != "" {
			next, _ = sanitizeAttrValue(w.kind, next, false)
		}
		if w.initB != nil {
			w.last = next
			if next != "" || w.keepEmpty {
				w.initB.writeByte(' ')
				w.initB.writeString(w.attrName)
				w.initB.writeString(`="`)
				writeEscapedAttr(w.initB, next)
				w.initB.writeByte('"')
			}
			w.initB = nil
			return
		}
		if w.batch.aborted || next == w.last {
			return
		}
		w.last = next
		if w.db != nil {
			if next == "" && !w.keepEmpty {
				w.db.queueOp(opRemAttr, w.batch.id, w.elemIdx, w.attrName)
			} else {
				w.db.queueOpKV(opSetAttr, w.batch.id, w.elemIdx, w.attrName, next)
			}
			if devhook.Enabled {
				notifyDevDOMUpdate(w.batch.getEl(int(w.elemIdx)), "attr:"+w.attrName)
			}
			return
		}
		applyFallbackBatchAttr(w.batch, w.elemIdx, w.attrName, next, w.keepEmpty)
	}
	if owner != nil {
		rxinternal.WatchWithOwner(owner, fn)
	} else {
		rx.WatchSync(ctx, fn)
	}
}

func applyBatchClass(rt *wasmRuntime, batch *domBatch, elemIdx32 int32, cached *js.Value, combined string) {
	if rt.domBridge.enabled {
		if combined == "" {
			rt.domBridge.queueOp(opRemAttr, batch.id, elemIdx32, "class")
		} else {
			rt.domBridge.queueOp(opSetClass, batch.id, elemIdx32, combined)
		}
		if devhook.Enabled {
			notifyDevDOMUpdate(batch.getEl(int(elemIdx32)), "class")
		}
		return
	}
	if cached.IsUndefined() {
		if jsNil(batch.els) {
			return
		}
		*cached = batch.els.Index(int(elemIdx32))
	}
	if combined == "" {
		cached.Call("removeAttribute", "class")
	} else {
		setElementClass(*cached, combined)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(*cached, "class")
	}
}

func toggleBatchClass(rt *wasmRuntime, batch *domBatch, elemIdx32 int32, cached *js.Value, cls string, on bool) {
	if rt.domBridge.enabled {
		if on {
			rt.domBridge.queueOp(opToggleClassOn, batch.id, elemIdx32, cls)
		} else {
			rt.domBridge.queueOp(opToggleClassOff, batch.id, elemIdx32, cls)
		}
		if devhook.Enabled {
			notifyDevDOMUpdate(batch.getEl(int(elemIdx32)), "class")
		}
		return
	}
	if cached.IsUndefined() {
		if jsNil(batch.els) {
			return
		}
		*cached = batch.els.Index(int(elemIdx32))
	}
	cached.Get("classList").Call("toggle", cls, on)
	if devhook.Enabled {
		notifyDevDOMUpdate(*cached, "class")
	}
}

//go:noinline
func (st *serializeState) serializeElementClasses(
	ctx context.Context,
	owner *rx.Owner,
	elemIdx int,
	items []view.Item,
	baseClassStr string,
	hasDynClass bool,
	dynClassItem view.DynamicAttr,
	hasDynStyle bool,
) {
	rt := st.rt
	batch := st.batch
	elemIdx32 := int32(elemIdx)

	if hasDynClass {
		if !hasDynStyle {
			st.serializeDynClassWithBase(ctx, owner, elemIdx, baseClassStr, dynClassItem.Eval)
			return
		}
		st.needEls = true
		if !st.batchManaged {
			st.retainOwner(owner)
		}
		evalFn := dynClassItem.Eval
		var dynStyles []view.DynamicStyleItem
		for _, item := range items {
			if ds, ok := item.(view.DynamicStyleItem); ok {
				dynStyles = append(dynStyles, ds)
			}
		}
		var (
			mounted bool
			lastDyn string
			cached  js.Value
			initB   = st.b
		)
		whenFlags := make([]bool, len(dynStyles))
		whenClasses := make([]string, len(dynStyles))
		for idx := range dynStyles {
			ds := dynStyles[idx]
			entries := css.WithWhenSublayer(ds.Entries, idx)
			rt.css.ensureEntries(entries)
			whenClasses[idx] = ds.ClassName
		}
		computeCombined := func(dyn string) string {
			all := joinNonEmpty(baseClassStr, dyn)
			for i, on := range whenFlags {
				if on && whenClasses[i] != "" {
					all = joinNonEmpty(all, whenClasses[i])
				}
			}
			return all
		}
		for idx := range dynStyles {
			i := idx
			whenFn := dynStyles[i].When
			cls := dynStyles[i].ClassName
			var dsMounted bool
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				on := false
				if whenFn != nil {
					on = whenFn(t)
				}
				if !dsMounted {
					dsMounted = true
					whenFlags[i] = on
					return
				}
				if batch.aborted || on == whenFlags[i] {
					return
				}
				whenFlags[i] = on
				if cls != "" {
					toggleBatchClass(rt, batch, elemIdx32, &cached, cls, on)
				}
			})
		}
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			next := ""
			if evalFn != nil {
				next = evalFn(t)
			}
			if !mounted {
				mounted = true
				lastDyn = next
				combined := computeCombined(next)
				if combined != "" {
					initB.writeString(` class="`)
					writeEscapedAttr(initB, combined)
					initB.writeByte('"')
				}
				initB = nil
				return
			}
			if batch.aborted || next == lastDyn {
				return
			}
			lastDyn = next
			applyBatchClass(rt, batch, elemIdx32, &cached, computeCombined(next))
		})
		return
	}

	var whenInitial []string
	elWhenIdx := 0
	for _, item := range items {
		ds, ok := item.(view.DynamicStyleItem)
		if !ok {
			continue
		}
		entries := css.WithWhenSublayer(ds.Entries, elWhenIdx)
		elWhenIdx++
		rt.css.ensureEntries(entries)
		st.needEls = true
		st.retainOwner(owner)

		var (
			mounted bool
			lastOn  bool
			cached  js.Value
		)
		cls := ds.ClassName
		whenFn := ds.When
		rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
			on := false
			if whenFn != nil {
				on = whenFn(t)
			}
			if !mounted {
				mounted = true
				lastOn = on
				if on && cls != "" {
					whenInitial = append(whenInitial, cls)
				}
				return
			}
			if batch.aborted || on == lastOn {
				return
			}
			lastOn = on
			if cls != "" {
				toggleBatchClass(rt, batch, elemIdx32, &cached, cls, on)
			}
		})
	}
	allCls := baseClassStr
	if len(whenInitial) > 0 {
		allCls = joinNonEmpty(baseClassStr, strings.Join(whenInitial, " "))
	}
	if allCls != "" {
		b := st.b
		b.writeString(` class="`)
		writeEscapedAttr(b, allCls)
		b.writeByte('"')
	}
}

//go:noinline
func (st *serializeState) serializeElementDynamicAttrs(
	ctx context.Context,
	owner *rx.Owner,
	elemIdx int,
	items []view.Item,
	hasDynAttr bool,
	hasDynBool bool,
	hasDynVar bool,
) {
	rt := st.rt
	batch := st.batch
	useBridge := rt.domBridge.enabled
	elemIdx32 := int32(elemIdx)

	if hasDynAttr {
		for i, item := range items {
			da, ok := item.(view.DynamicAttr)
			if !ok || !isValidAttrASCII(da.Name) || isClassAttrFast(da.Name) || isStyleAttrFast(da.Name) || isBlockedAttrFast(da.Name) || attrShadowed(items, i, da.Name) {
				continue
			}
			st.serializeSingleDynAttr(ctx, owner, elemIdx, da)
		}
	}

	if hasDynBool {
		for i, item := range items {
			db, ok := item.(view.DynamicBoolAttr)
			if !ok || !isValidAttrASCII(db.Name) || isStyleAttrFast(db.Name) || isBlockedAttrFast(db.Name) || attrShadowed(items, i, db.Name) {
				continue
			}
			st.needEls = true
			if !st.batchManaged {
				st.retainOwner(owner)
			}
			attrName := db.Name
			evalFn := db.Eval

			var (
				mounted bool
				last    bool
				cached  js.Value
				initB   = st.b
			)
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				on := false
				if evalFn != nil {
					on = evalFn(t)
				}
				if !mounted {
					mounted = true
					last = on
					if on {
						initB.writeByte(' ')
						initB.writeString(attrName)
					}
					initB = nil
					return
				}
				if batch.aborted || on == last {
					return
				}
				last = on
				if cached.IsUndefined() {
					cached = batch.getEl(int(elemIdx32))
					if jsNil(cached) {
						return
					}
				}
				setBoolDOMAttr(cached, attrName, on)
				if devhook.Enabled {
					notifyDevDOMUpdate(cached, "attr:"+attrName)
				}
			})
		}
	}

	if hasDynVar {
		for _, item := range items {
			dv, ok := item.(view.DynamicCSSVarItem)
			if !ok {
				continue
			}
			st.needEls = true
			if !st.batchManaged {
				st.retainOwner(owner)
			}
			varName := dv.VarName
			evalFn := dv.Eval

			var (
				mounted bool
				last    string
				cached  js.Value
			)
			rxinternal.WatchWithOwner(owner, func(t *rx.Track) {
				next := ""
				if evalFn != nil {
					next = evalFn(t)
				}
				if !mounted {
					mounted = true
					last = next
					if next != "" {
						// Apply via CSSOM (style.setProperty / opSetProp) after mountHTML
						// instead of serializing an inline style="..." attribute, which
						// Strict CSP style-src 'self' 'nonce-...' blocks.
						st.initCSSProps = append(st.initCSSProps, initCSSProp{
							elemIdx: elemIdx32,
							varName: varName,
							val:     next,
						})
					}
					return
				}
				if batch.aborted || next == last {
					return
				}
				last = next
				if useBridge {
					rt.domBridge.queueOpKV(opSetProp, batch.id, elemIdx32, varName, next)
					if devhook.Enabled {
						notifyDevDOMUpdate(batch.getEl(int(elemIdx32)), "cssvar:"+varName)
					}
					return
				}
				if cached.IsUndefined() {
					if jsNil(batch.els) {
						return
					}
					cached = batch.els.Index(int(elemIdx32))
				}
				cached.Get("style").Call("setProperty", varName, next)
				if devhook.Enabled {
					notifyDevDOMUpdate(cached, "cssvar:"+varName)
				}
			})
		}
	}
}

func updateBatchTextSlot(
	rt *wasmRuntime,
	batch *domBatch,
	elemIdx, openIdx int,
	cachedOpen, cachedText, cachedEnd *js.Value,
	val, label string,
) {
	if cachedText.IsUndefined() && cachedEnd.IsUndefined() {
		openC := *cachedOpen
		if openC.IsUndefined() {
			elJS := batch.getEl(elemIdx)
			if jsNil(elJS) {
				return
			}
			openC = elJS.Get("childNodes").Index(openIdx)
		}
		sib := openC.Get("nextSibling")
		if !jsNil(sib) && sib.Get("nodeType").Int() == 3 {
			*cachedText = sib
			*cachedEnd = sib.Get("nextSibling")
		} else {
			*cachedEnd = sib
		}
	}
	if !cachedText.IsUndefined() {
		cachedText.Set("nodeValue", val)
		if devhook.Enabled {
			notifyDevDOMUpdate(*cachedText, label)
		}
	} else if !jsNil(*cachedEnd) {
		tn := rt.js.newText(val)
		p := cachedEnd.Get("parentNode")
		if !jsNil(p) {
			p.Call("insertBefore", tn, *cachedEnd)
			*cachedText = tn
			if devhook.Enabled {
				notifyDevDOMUpdate(tn, label)
			}
		}
	}
}
