//go:build js && wasm

package app

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type serializeState struct {
	rt              *wasmRuntime
	b               *htmlBuf
	batch           *domBatch
	owner           *rx.Owner
	batchManaged    bool
	captureStatic   bool
	batchOwner      *rx.Owner
	elemCount       int
	sideEffects     int
	needEls         bool
	hasChildMut     bool
	slabHint        int
	textSlab        []bridgeTextWatcher
	textSlabCap     int
	intSlab         []bridgeIntWatcher
	intSlabCap      int
	classSlab       []bridgeClassWatcher
	classSlabCap    int
	attrSlab        []bridgeAttrWatcher
	attrSlabCap     int
	initCSSProps    []initCSSProp
	eager           []eagerItem
	textAnchors     []textAnchor
	postMount       []func()
	inlineForOwners []*rx.Owner
	batchOwners     map[*rx.Owner]struct{}
	staticCache     map[*view.ElementNode]staticElEntry
}

func (st *serializeState) nextSlabSize(curCap int) int {
	if curCap == 0 {
		if st.slabHint > 16 {
			return st.slabHint
		}
		return 16
	}
	if st.slabHint == 0 && curCap < 256 {
		return curCap * 2
	}
	return curCap
}

func (st *serializeState) allocTextWatcher() *bridgeTextWatcher {
	if len(st.textSlab) == 0 {
		sz := st.nextSlabSize(st.textSlabCap)
		st.textSlabCap = sz
		st.textSlab = make([]bridgeTextWatcher, sz)
	}
	w := &st.textSlab[0]
	st.textSlab = st.textSlab[1:]
	return w
}

func (st *serializeState) allocIntWatcher() *bridgeIntWatcher {
	if len(st.intSlab) == 0 {
		sz := st.nextSlabSize(st.intSlabCap)
		st.intSlabCap = sz
		st.intSlab = make([]bridgeIntWatcher, sz)
	}
	w := &st.intSlab[0]
	st.intSlab = st.intSlab[1:]
	return w
}

func (st *serializeState) allocClassWatcher() *bridgeClassWatcher {
	if len(st.classSlab) == 0 {
		sz := st.nextSlabSize(st.classSlabCap)
		st.classSlabCap = sz
		st.classSlab = make([]bridgeClassWatcher, sz)
	}
	w := &st.classSlab[0]
	st.classSlab = st.classSlab[1:]
	return w
}

func (st *serializeState) allocAttrWatcher() *bridgeAttrWatcher {
	if len(st.attrSlab) == 0 {
		sz := st.nextSlabSize(st.attrSlabCap)
		st.attrSlabCap = sz
		st.attrSlab = make([]bridgeAttrWatcher, sz)
	}
	w := &st.attrSlab[0]
	st.attrSlab = st.attrSlab[1:]
	return w
}

func (st *serializeState) retainOwner(o *rx.Owner) {
	if st.batch == nil || st.batchManaged || o == nil {
		return
	}
	if st.batchOwner == nil {
		st.batchOwner = o
		st.batch.retain(o)
		return
	}
	if st.batchOwner == o {
		return
	}
	if st.batchOwners == nil {
		st.batchOwners = make(map[*rx.Owner]struct{}, 4)
		st.batchOwners[st.batchOwner] = struct{}{}
	}
	if _, exists := st.batchOwners[o]; exists {
		return
	}
	st.batchOwners[o] = struct{}{}
	st.batch.retain(o)
}

// serializeElement writes el into st.buf in exact DFS preorder matching querySelectorAll("*").
// Kept intentionally small with cold/reactive helpers outlined so V8 TurboFan
// keeps the hot element-serialization frame tiny and fully tier-up optimized.
func (st *serializeState) serializeElement(ctx context.Context, owner *rx.Owner, el *view.ElementNode, inSVG bool) int {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return -1
	}
	if !inSVG && st.staticCache != nil {
		if entry, ok := st.staticCache[el]; ok {
			elemIdx := st.elemCount
			st.elemCount += entry.elemDelta
			st.b.writeString(entry.html)
			return elemIdx
		}
	}
	elemIdx := st.elemCount
	st.elemCount++

	rt := st.rt
	// -tags fwdev writes each owner's ID into the nodes it builds, so a hoisted
	// node serializes differently for each owner and cannot be cached by pointer.
	capture := !devhook.Enabled && st.captureStatic && !inSVG && el.SafeTag
	startOff := 0
	startSide := 0
	if capture {
		startOff = len(st.b.buf)
		startSide = st.sideEffects
	}

	var (
		extClassStr   string
		staticClass   string
		hasStaticCls  bool
		dynClassItem  view.DynamicAttr
		hasDynClass   bool
		firstDynAttr  view.DynamicAttr
		dynAttrCount  int
		hasStaticSty  bool
		hasDynStyle   bool
		hasDynVar     bool
		hasDynBool    bool
		hasHandler    bool
		hasBindEager  bool
		childCount    int
		firstChildIdx int
	)

	b := st.b
	b.writeOpenTag(el.Tag)

	// Pass 1: lightweight metadata scan over el.Items with zero slice allocations;
	// static non-class/non-style attributes are written directly in-pass.
	// Concrete Node types are matched explicitly before interface cases to avoid
	// runtime.assertI2I2 checks on the hot path.
	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case *view.ElementNode, *view.BindTextNode, *view.BindIntNode, view.TextNode, *view.TextNode, *view.ForNode:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++

		case view.ExternalClassItem:
			if it.ClassName != "" {
				if extClassStr == "" {
					extClassStr = it.ClassName
				} else {
					extClassStr += " " + it.ClassName
				}
			}

		case view.Attr:
			if !isValidAttrASCII(it.Name) {
				continue
			}
			if len(it.Name) > 5 && it.Name[0] == 'd' && it.Name[:5] == "data-" {
				if it.Set && !attrShadowed(el.Items, i, it.Name) {
					b.writeByte(' ')
					b.writeString(it.Name)
					if !it.Bool {
						b.writeString(`="`)
						writeEscapedAttr(b, it.Value)
						b.writeByte('"')
					}
				}
				continue
			}
			if isBlockedAttrFast(it.Name) {
				continue
			}
			if len(it.Name) == 5 {
				if isClassAttrFast(it.Name) {
					if it.Set && it.Value != "" {
						if hasStaticCls {
							staticClass += " " + it.Value
						} else {
							staticClass = it.Value
							hasStaticCls = true
						}
					}
					continue
				}
				if isStyleAttrFast(it.Name) {
					// Strict CSP forbids inline style="..." attributes; drop raw style attrs.
					continue
				}
			}
			if attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if it.Set {
				val := it.Value
				if !it.Bool {
					if kind := attrKindOf(it.Name); kind != attrKindPlain {
						var keep bool
						if val, keep = sanitizeAttrValue(kind, val, it.BypassURLSanitize); !keep {
							continue
						}
					}
				}
				b.writeByte(' ')
				b.writeString(it.Name)
				if !it.Bool {
					b.writeString(`="`)
					writeEscapedAttr(b, val)
					b.writeByte('"')
				}
			}

		case view.DynamicAttr:
			if it.Name == "class" {
				dynClassItem = it
				hasDynClass = true
				continue
			}
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				dynClassItem = it
				hasDynClass = true
				continue
			}
			if attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if dynAttrCount == 0 {
				firstDynAttr = it
			}
			dynAttrCount++

		case view.DynamicBoolAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) || attrShadowed(el.Items, i, it.Name) {
				continue
			}
			hasDynBool = true

		case view.DynamicStyleItem:
			hasDynStyle = true

		case view.DynamicCSSVarItem:
			hasDynVar = true

		case view.EventHandler:
			hasHandler = true

		case view.BindValueItem, view.BindCheckedItem, view.BindSelectItem, view.BindFilesItem, view.RefBinding, view.MountHook, view.UnmountHook:
			hasBindEager = true

		case view.HeadDirective:
			st.sideEffects++
			rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
			st.sideEffects++
			rt.events.attachGlobal(ctx, it)

		case view.StyleItem:
			hasStaticSty = true

		case view.Node:
			if childCount == 0 {
				firstChildIdx = i
			}
			childCount++
		}
	}

	if hasStaticSty || hasDynClass || hasDynStyle || dynAttrCount > 0 || hasDynBool || hasDynVar || hasHandler || hasBindEager {
		st.sideEffects++
	}
	baseClassStr := joinNonEmpty(extClassStr, staticClass)
	if hasStaticSty {
		baseClassStr = st.mergeStaticStyles(el.Items, baseClassStr)
	}

	if hasDynClass && !hasDynStyle && baseClassStr == "" {
		st.serializeDynClassOnly(ctx, owner, elemIdx, dynClassItem.Eval)
	} else if hasDynClass || hasDynStyle {
		st.serializeElementClasses(ctx, owner, elemIdx, el.Items, baseClassStr, hasDynClass, dynClassItem, hasDynStyle)
	} else if baseClassStr != "" {
		b.writeString(` class="`)
		writeEscapedAttr(b, baseClassStr)
		b.writeByte('"')
	}

	if dynAttrCount == 1 && !hasDynBool && !hasDynVar {
		st.serializeSingleDynAttr(ctx, owner, elemIdx, firstDynAttr)
	} else if dynAttrCount > 0 || hasDynBool || hasDynVar {
		st.serializeElementDynamicAttrs(ctx, owner, elemIdx, el.Items, dynAttrCount > 0, hasDynBool, hasDynVar)
	}

	if hasHandler || hasBindEager {
		st.serializeElementEager(ctx, owner, elemIdx, el.Items, hasHandler, hasBindEager)
	}

	b.writeByte('>')
	openEnd := len(b.buf)
	if el.SafeTag {
		if isVoidHTMLTagLower(el.Tag) {
			if capture && st.sideEffects == startSide {
				st.saveStaticEl(el, startOff, elemIdx)
			}
			return elemIdx
		}
	} else if isVoidHTMLTag(el.Tag) {
		return elemIdx
	}

	if childCount == 0 {
		b.closeElement(el.Tag, openEnd)
		if capture && st.sideEffects == startSide {
			st.saveStaticEl(el, startOff, elemIdx)
		}
		return elemIdx
	}

	// foreignObject children are HTML (its SVG parent is an HTML integration
	// point), so they must not inherit the SVG namespace.
	childSVG := (inSVG || el.Tag == "svg") && el.Tag != "foreignObject"

	if childCount == 1 {
		// Fast path 1: Sole child -> zero slice/closure allocation!
		switch sole := el.Items[firstChildIdx].(type) {
		case *view.BindTextNode:
			if sole != nil {
				st.serializeSoleBindText(ctx, owner, elemIdx, sole)
			}

		case *view.BindIntNode:
			if sole != nil {
				st.serializeSoleBindInt(ctx, owner, elemIdx, sole)
			}

		case *view.ForNode:
			if sole != nil && !childSVG {
				if st.trySerializeSoleFor(ctx, owner, elemIdx, sole) {
					break
				}
				st.needEls = true
				st.eager = append(st.eager, eagerItem{
					kind:         eagerChildControl,
					elemIdx:      elemIdx,
					childNodeIdx: -1, // Sole child flag for bulk clear / replace.
					ctx:          ctx,
					owner:        owner,
					childNode:    sole,
				})
			} else if sole != nil {
				st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, sole)
			}

		case view.TextNode:
			if sole.Content != "" {
				writeEscapedText(b, sole.Content)
			}

		case *view.TextNode:
			if sole != nil && sole.Content != "" {
				writeEscapedText(b, sole.Content)
			}

		case *view.ElementNode:
			if canFastMountChild(sole, childSVG) {
				st.serializeElement(ctx, owner, sole, childSVG)
			} else {
				st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, sole)
			}

		default:
			st.serializeSingleFallbackChild(ctx, owner, elemIdx, childSVG, el.Items[firstChildIdx].(view.Node))
		}
		b.closeElement(el.Tag, openEnd)
		if capture && st.sideEffects == startSide {
			st.saveStaticEl(el, startOff, elemIdx)
		}
		return elemIdx
	}

	// Pass 2: multiple children -> iterate from firstChildIdx in place without allocating a children slice.
	prevHasChildMut := st.hasChildMut
	textStart := len(st.textAnchors)
	st.hasChildMut = false
	childNodeIdx := 0
	prevWasText := false
	for i := firstChildIdx; i < len(el.Items); i++ {
		item := el.Items[i]
		if childEl, ok := item.(*view.ElementNode); ok {
			if childEl == nil || (!childEl.SafeTag && !isValidTagASCII(childEl.Tag)) {
				continue
			}
			if (childEl.SafeTag && !childSVG && len(childEl.Tag) < 3) || canFastMountChild(childEl, childSVG) {
				prevWasText = false
				childNodeIdx++
				st.serializeElement(ctx, owner, childEl, childSVG)
				continue
			}
		}
		if cn, ok := item.(view.Node); ok {
			childNodeIdx, prevWasText = st.serializeChildNode(ctx, cn, elemIdx, childSVG, owner, childNodeIdx, prevWasText)
		}
	}
	st.endTextAnchors(textStart, prevHasChildMut)

	b.closeElement(el.Tag, openEnd)
	if capture && st.sideEffects == startSide {
		st.saveStaticEl(el, startOff, elemIdx)
	}
	return elemIdx
}

func (st *serializeState) trySerializeSoleFor(ctx context.Context, parentOwner *rx.Owner, parentElemIdx int, n *view.ForNode) bool {
	if st.batchManaged || parentOwner == nil || n == nil || (n.Rows == nil && n.RowsFast == nil) {
		return false
	}
	rt := st.rt
	batch := st.batch
	st.sideEffects++
	st.needEls = true
	st.retainOwner(parentOwner)

	forOwner := parentOwner.NewChild()
	forCtx := rx.WithOwner(ctx, forOwner)
	var rowsOwner *rx.Owner

	var rows []*mountedForRow
	var parentEl js.Value
	mounted := false
	inlinedOK := true

	forOwner.OnCleanup(func() {
		for _, r := range rows {
			r.releaseBatch(false)
		}
		rows = nil
		rowsOwner = nil
	})

	watchSafe(forCtx, rt, func(t *rx.Track) {
		var next view.ForCursor
		if n.RowsFast != nil {
			next = n.RowsFast(t)
		} else {
			next = forRowSlice(n.Rows(t))
		}
		if !mounted {
			mounted = true
			nextLen := 0
			if next != nil {
				nextLen = next.Len()
			}
			if nextLen == 0 {
				return
			}
			if n.BeforeReorder != nil {
				n.BeforeReorder()
			}
			savedBLen := len(st.b.buf)
			savedElemCount := st.elemCount
			savedEagerLen := len(st.eager)
			savedTextLen := len(st.textAnchors)
			savedPostLen := len(st.postMount)

			if st.slabHint < nextLen {
				st.slabHint = nextLen
			}
			st.b.grow(nextLen * 256)
			rowsOwner = forOwner.NewChild()
			owners := rxinternal.NewChildOwners(rowsOwner, nextLen).([]rx.Owner)
			rowSlab := make([]mountedForRow, nextLen)
			candRows := make([]*mountedForRow, nextLen)
			allOK := true
			prevCapture := st.captureStatic
			for i := 0; i < nextLen; i++ {
				st.captureStatic = i < 8
				ro := &owners[i]
				rCtx := rx.WithOwner(forCtx, ro)
				rNode := next.Render(i, rCtx)
				elNode, ok := rNode.(*view.ElementNode)
				if !ok || !canFastMountElement(rt, elNode) {
					allOK = false
					break
				}
				row := &rowSlab[i]
				row.key = next.Key(i)
				row.owner = ro
				row.batch = batch
				row.rootElemIdx = int32(st.serializeElement(rCtx, ro, elNode, false))
				row.elemEnd = int32(st.elemCount)
				candRows[i] = row
			}
			st.captureStatic = prevCapture
			if !allOK {
				rowsOwner.Dispose()
				rowsOwner = nil
				st.staticCache = nil
				st.b.buf = st.b.buf[:savedBLen]
				st.elemCount = savedElemCount
				st.eager = st.eager[:savedEagerLen]
				st.textAnchors = st.textAnchors[:savedTextLen]
				st.postMount = st.postMount[:savedPostLen]
				inlinedOK = false
				return
			}
			batch.refs += nextLen
			rows = candRows
			if n.OnRowMount != nil {
				rowsCopy := candRows
				st.postMount = append(st.postMount, func() {
					for _, r := range rowsCopy {
						n.OnRowMount(r.key, r.handle())
					}
				})
			}
			if n.AfterReorder != nil {
				st.postMount = append(st.postMount, n.AfterReorder)
			}
			return
		}
		if !inlinedOK {
			return
		}
		if jsNil(parentEl) {
			parentEl = batch.getEl(parentElemIdx)
		}
		// Only lists whose rows are HTML are serialised inline.
		defer rt.enterSVG(false)()
		rows = reconcileForWithRowsOwner(forCtx, rt, forOwner, &rowsOwner, parentEl, js.Undefined(), true, n, rows, next)
	})
	if !inlinedOK {
		forOwner.Dispose()
		return false
	}
	st.inlineForOwners = append(st.inlineForOwners, forOwner)
	return true
}

func (st *serializeState) serializeSingleFallbackChild(ctx context.Context, owner *rx.Owner, elemIdx int, childSVG bool, child view.Node) {
	st.sideEffects++
	prevHasChildMut := st.hasChildMut
	textStart := len(st.textAnchors)
	st.hasChildMut = false
	st.serializeChildNode(ctx, child, elemIdx, childSVG, owner, 0, false)
	st.endTextAnchors(textStart, prevHasChildMut)
}

// endTextAnchors drops the text anchors recorded since textStart when nothing can
// shift the nodes around them: no child mount and no text slot that starts
// empty. An element inside this one may have such a child, and its anchors are
// in the same range, so the flag stays set for the enclosing element too.
func (st *serializeState) endTextAnchors(textStart int, prevHasChildMut bool) {
	if !st.hasChildMut {
		st.textAnchors = st.textAnchors[:textStart]
	}
	st.hasChildMut = st.hasChildMut || prevHasChildMut
}

//go:noinline
func (st *serializeState) mergeStaticStyles(items []view.Item, baseClassStr string) string {
	var staticStyles []view.StyleItem
	for _, item := range items {
		if si, ok := item.(view.StyleItem); ok {
			staticStyles = append(staticStyles, si)
		}
	}
	cls, entries := css.MergeSheets(staticStyles...)
	st.rt.css.ensureEntries(entries)
	return joinNonEmpty(cls, baseClassStr)
}

//go:noinline
func applyFallbackBatchText(b *domBatch, elemIdx int32, val, label string) {
	if jsNil(b.els) {
		return
	}
	el := b.els.Index(int(elemIdx))
	el.Set("textContent", val)
	if devhook.Enabled {
		notifyDevDOMUpdate(el, label)
	}
}

//go:noinline
func applyFallbackBatchClass(b *domBatch, elemIdx int32, cls string) {
	if jsNil(b.els) {
		return
	}
	el := b.els.Index(int(elemIdx))
	if cls == "" {
		el.Call("removeAttribute", "class")
	} else {
		setElementClass(el, cls)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(el, "class")
	}
}

// applyFallbackBatchAttr writes or removes an attribute on the batch's element
// when no bridge is available. An empty value removes the attribute unless
// keepEmpty is set, which mirrors h.BindEmptyAttr.
//
//go:noinline
func applyFallbackBatchAttr(b *domBatch, elemIdx int32, name, val string, keepEmpty bool) {
	if jsNil(b.els) {
		return
	}
	el := b.els.Index(int(elemIdx))
	if val == "" && !keepEmpty {
		el.Call("removeAttribute", name)
	} else {
		el.Call("setAttribute", name, val)
	}
	if devhook.Enabled {
		notifyDevDOMUpdate(el, "attr:"+name)
	}
}
