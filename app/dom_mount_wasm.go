//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountedRange tracks the live DOM nodes produced by a control-flow branch or node.
type mountedRange struct {
	nodes []js.Value
}

func (mr *mountedRange) removeAll() {
	for i := len(mr.nodes) - 1; i >= 0; i-- {
		n := mr.nodes[i]
		if !jsNil(n) {
			p := n.Get("parentNode")
			if !jsNil(p) {
				p.Call("removeChild", n)
			}
		}
	}
	mr.nodes = nil
}

func (mr *mountedRange) firstNode() js.Value {
	if len(mr.nodes) == 0 {
		return js.Undefined()
	}
	return mr.nodes[0]
}

// canFastMountChild reports whether el, a child inside a subtree that
// canFastMountElement already accepted, can be serialised into the markup. The
// parser check is not repeated here: the root's walk covered every descendant
// with the right ancestor context, so repeating it per child would cost
// O(n*depth).
func canFastMountChild(el *view.ElementNode, inSVG bool) bool {
	if el == nil {
		return false
	}
	if el.SafeTag {
		if isSpecialHTMLTagLower(el.Tag) {
			return false
		}
	} else {
		if !isValidTagASCII(el.Tag) || isSpecialHTMLTag(el.Tag) {
			return false
		}
	}
	if inSVG && el.Tag != "svg" {
		return false
	}
	if len(el.Tag) == 5 && isTableWithDirectTR(el) {
		return false
	}
	return true
}

func isSVGTag(tag string) bool {
	switch tag {
	case "svg", "g", "path", "circle", "rect", "line", "polygon",
		"defs", "linearGradient", "stop", "clipPath", "foreignObject":
		return true
	default:
		return false
	}
}

func canFastMountElement(rt *wasmRuntime, el *view.ElementNode) bool {
	if !rt.js.canUseTemplateHTML || el == nil {
		return false
	}
	if !parserSafeSubtree(el) {
		return false
	}
	if el.SafeTag {
		if isSpecialHTMLTagLower(el.Tag) {
			return false
		}
	} else {
		if !isValidTagASCII(el.Tag) || isSpecialHTMLTag(el.Tag) {
			return false
		}
	}
	if rt.inSVG && el.Tag != "svg" {
		return false
	}
	if len(el.Tag) == 5 && isTableWithDirectTR(el) {
		return false
	}
	return true
}

func mountRootNode(ctx context.Context, rt *wasmRuntime, parent js.Value, node view.Node) (mountedRange, error) {
	return mountNode(ctx, rt, parent, js.Undefined(), node)
}

func mountNode(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, node view.Node) (mountedRange, error) {
	if node == nil {
		return mountedRange{}, nil
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return mountedRange{}, nil

	case view.TextNode:
		tn := rt.js.newText(n.Content)
		insertBeforeOrAppend(parent, tn, beforeNode)
		return mountedRange{nodes: []js.Value{tn}}, nil

	case *view.TextNode:
		if n == nil {
			return mountedRange{}, nil
		}
		tn := rt.js.newText(n.Content)
		insertBeforeOrAppend(parent, tn, beforeNode)
		return mountedRange{nodes: []js.Value{tn}}, nil

	case view.RawHTMLNode:
		return mountRawHTML(rt, parent, beforeNode, n.HTML), nil

	case *view.RawHTMLNode:
		if n == nil {
			return mountedRange{}, nil
		}
		return mountRawHTML(rt, parent, beforeNode, n.HTML), nil

	case *view.BindTextNode:
		if n == nil {
			return mountedRange{}, nil
		}
		tn := rt.js.newText("")
		insertBeforeOrAppend(parent, tn, beforeNode)
		last := ""
		first := true
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := ""
			if n.Eval != nil {
				next = n.Eval(t)
			}
			if first || next != last {
				wasFirst := first
				first = false
				last = next
				tn.Set("nodeValue", next)
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(tn, "text")
				}
			}
		})
		return mountedRange{nodes: []js.Value{tn}}, nil

	case *view.BindIntNode:
		if n == nil {
			return mountedRange{}, nil
		}
		tn := rt.js.newText("")
		insertBeforeOrAppend(parent, tn, beforeNode)
		last := 0
		first := true
		rx.WatchSync(ctx, func(t *rx.Track) {
			next := 0
			if n.Eval != nil {
				next = n.Eval(t)
			}
			if first || next != last {
				wasFirst := first
				first = false
				last = next
				tn.Set("nodeValue", intToString(next))
				if devhook.Enabled && !wasFirst {
					notifyDevDOMUpdate(tn, "int")
				}
			}
		})
		return mountedRange{nodes: []js.Value{tn}}, nil

	case *view.FragmentNode:
		if n == nil || len(n.Items) == 0 {
			return mountedRange{}, nil
		}
		owner, _ := rx.OwnerFromContext(ctx)
		var out mountedRange
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if owner != nil && owner.Disposed() {
				out.removeAll()
				return mountedRange{}, nil
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if gh, ok := item.(view.GlobalEventHandler); ok {
				rt.events.attachGlobal(ctx, gh)
				continue
			}
			warnFragmentItem(item)
			if child, ok := item.(view.Node); ok {
				r, err := mountNode(ctx, rt, parent, beforeNode, child)
				if owner != nil && owner.Disposed() {
					r.removeAll()
					out.removeAll()
					return mountedRange{}, nil
				}
				if err != nil {
					return out, err
				}
				out.nodes = append(out.nodes, r.nodes...)
			}
		}
		return out, nil

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return mountedRange{}, nil
		}
		if canFastMountElement(rt, n) {
			if el, ok := mountElementFast(ctx, rt, parent, beforeNode, n); ok {
				return mountedRange{nodes: []js.Value{el}}, nil
			}
		}
		el := mountElementDirect(ctx, rt, parent, beforeNode, n)
		return mountedRange{nodes: []js.Value{el}}, nil

	case *view.CondNode:
		return mountCond(ctx, rt, parent, beforeNode, n), nil

	case *view.SwitchNode:
		return mountSwitch(ctx, rt, parent, beforeNode, n), nil

	case *view.ForNode:
		return mountFor(ctx, rt, parent, beforeNode, n, false), nil

	case *view.AwaitNode:
		return mountAwait(ctx, rt, parent, beforeNode, n), nil

	case *view.SuspenseNode:
		return mountSuspense(ctx, rt, parent, beforeNode, n), nil

	case *view.ErrorBoundaryNode:
		return mountErrorBoundary(ctx, rt, parent, beforeNode, n), nil

	case *view.PortalNode:
		return mountPortal(ctx, rt, parent, beforeNode, n), nil
	}
	return mountedRange{}, nil
}

//go:noinline
func mountRawHTML(rt *wasmRuntime, parent, beforeNode js.Value, raw string) mountedRange {
	if raw == "" {
		return mountedRange{}
	}
	if rt.js.canUseTemplateHTML {
		var mr mountedRange
		ok := false
		func() {
			defer func() {
				if recover() != nil {
					ok = false
				}
			}()
			tpl := rt.js.newElement("template")
			setTemplateHTMLCached(rt.js, tpl, raw)
			frag := tpl.Get("content")
			children := frag.Get("childNodes")
			n := children.Get("length").Int()
			mr.nodes = make([]js.Value, n)
			for i := 0; i < n; i++ {
				mr.nodes[i] = children.Index(i)
			}
			insertBeforeOrAppend(parent, frag, beforeNode)
			ok = true
		}()
		if ok {
			return mr
		}
	}
	span := rt.js.newElement("span")
	span.Set("textContent", raw)
	insertBeforeOrAppend(parent, span, beforeNode)
	return mountedRange{nodes: []js.Value{span}}
}

func mountElementFast(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) (js.Value, bool) {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	v, fast := mountElementFastBuild(ctx, rt, parent, beforeNode, el)
	ok = true
	return v, fast
}

func mountElementFastBuild(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) (js.Value, bool) {
	var startMs float64
	if devhook.Enabled {
		startMs = devhook.NowMs()
	}
	b := rt.getHTMLBuf()

	batch := &domBatch{rt: rt}
	owner, _ := rx.OwnerFromContext(ctx)
	st := &serializeState{
		rt:       rt,
		b:        b,
		batch:    batch,
		owner:    owner,
		slabHint: 64,
	}

	var inlineForOwners []*rx.Owner
	bufReturned := false
	needRollback := false
	var (
		batchID int
		rootEl  js.Value
	)
	defer func() {
		if !bufReturned {
			rt.putHTMLBuf(b)
			batch.aborted = true
			disposeInlineForOwners(inlineForOwners)
			batch.free()
			return
		}
		if needRollback {
			removeBatchRootEl(rt, batchID, rootEl, st.needEls)
			if batch.refs == 0 {
				batch.free()
			}
		}
	}()

	st.serializeElement(ctx, owner, el, false)
	inlineForOwners = st.inlineForOwners

	htmlStr := b.unsafeString()
	if htmlStr == "" {
		bufReturned = true
		rt.putHTMLBuf(b)
		return js.Undefined(), true
	}

	if rt.domBridge.enabled {
		ok := true
		func() {
			defer func() {
				if recover() != nil {
					ok = false
				}
			}()
			batchID = rt.domBridge.mountHTML.Invoke(parent, beforeNode, htmlStr, st.needEls, false).Int()
		}()
		bufReturned = true
		rt.putHTMLBuf(b)
		if !ok {
			batch.aborted = true
			disposeInlineForOwners(inlineForOwners)
			rt.js.canUseTemplateHTML = false
			return js.Undefined(), false
		}
		batch.id = int32(batchID)
		needRollback = true
		st.applyInitCSSProps()
		rootEl = st.resolveEager()
		needRollback = false
		if owner != nil && owner.Disposed() {
			removeBatchRootEl(rt, batchID, rootEl, st.needEls)
			if batch.refs == 0 {
				batch.free()
			}
			return js.Undefined(), true
		}
		rt.afterAttach(st.runPostMount)
		if (jsNil(rootEl)) && st.needEls && batchID != 0 {
			rootEl = rt.domBridge.getEl.Invoke(batchID, 0)
		}
		if batch.refs == 0 {
			batch.free()
		}
		if jsNil(rootEl) {
			if !jsNil(beforeNode) {
				rootEl = beforeNode.Get("previousSibling")
			} else {
				rootEl = parent.Get("lastChild")
			}
		}
		if devhook.Enabled {
			if st.elemCount >= 50 || len(el.Items) >= 50 {
				devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(st.elemCount)+" elements")
			}
			registerDevOwnerDOM(owner, rootEl, el.Tag)
		}
		return rootEl, true
	}

	tpl := rt.js.newElement("template")
	ok := true
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		setTemplateHTMLCached(rt.js, tpl, htmlStr)
	}()
	bufReturned = true
	rt.putHTMLBuf(b)
	if !ok {
		batch.aborted = true
		disposeInlineForOwners(inlineForOwners)
		rt.js.canUseTemplateHTML = false
		return js.Undefined(), false
	}

	frag := tpl.Get("content")
	rootEl = frag.Get("firstChild")
	if st.needEls {
		batch.els = frag.Call("querySelectorAll", "*")
	}

	st.applyInitCSSProps()
	st.resolveEager()
	if owner != nil && owner.Disposed() {
		if batch.refs == 0 {
			batch.free()
		}
		return js.Undefined(), true
	}
	insertBeforeOrAppend(parent, frag, beforeNode)
	rt.afterAttach(st.runPostMount)

	if devhook.Enabled {
		if st.elemCount >= 50 || len(el.Items) >= 50 {
			devhook.TraceSpan("DOM", "dom.BulkMount", "secondary", startMs, strconv.Itoa(st.elemCount)+" elements")
		}
		registerDevOwnerDOM(owner, rootEl, el.Tag)
	}
	return rootEl, true
}

// disposeInlineForOwners disposes the sole-For owners created by an aborted
// fast mount so their watchers cannot touch a batch that was never mounted;
// the caller then re-mounts the element through the createElement fallback.
func disposeInlineForOwners(owners []*rx.Owner) {
	for _, fo := range owners {
		fo.Dispose()
	}
}

//go:noinline
func mountElementDirect(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) js.Value {
	rt.beginBuild()
	ok := false
	defer func() { rt.endBuild(ok) }()
	v := mountElementDirectBuild(ctx, rt, parent, beforeNode, el)
	ok = true
	return v
}

func mountElementDirectBuild(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, el *view.ElementNode) js.Value {
	if el == nil || (!el.SafeTag && !isValidTagASCII(el.Tag)) {
		return js.Undefined()
	}
	// Same rule as serializeElement: foreignObject is created in SVG but its
	// children are HTML.
	elemSVG := rt.inSVG || el.Tag == "svg" || isSVGTag(el.Tag)
	childSVG := elemSVG && el.Tag != "foreignObject"
	var domEl js.Value
	if elemSVG {
		domEl = rt.js.newElementNS(svgNamespace, el.Tag)
	} else {
		domEl = rt.js.newElement(el.Tag)
	}

	owner, _ := rx.OwnerFromContext(ctx)
	var (
		items    hydrateElemItems
		unmounts []view.UnmountHook
		children []view.Node
	)

	for i, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				if it.Set && it.Value != "" {
					if items.hasStaticCls {
						items.staticClass += " " + it.Value
					} else {
						items.staticClass = it.Value
						items.hasStaticCls = true
					}
				}
				continue
			}
			if !it.Set || attrShadowed(el.Items, i, it.Name) {
				continue
			}
			if it.Bool {
				setBoolDOMAttr(domEl, it.Name, true)
			} else {
				val, keep := sanitizeAttrValue(attrKindOf(it.Name), it.Value, it.BypassURLSanitize)
				if !keep {
					continue
				}
				domEl.Call("setAttribute", it.Name, val)
			}

		case view.DynamicAttr:
			if !isValidAttrASCII(it.Name) || isBlockedAttrFast(it.Name) || isStyleAttrFast(it.Name) {
				continue
			}
			if isClassAttrFast(it.Name) {
				copyIt := it
				items.dynClassItem = &copyIt
			} else if !attrShadowed(el.Items, i, it.Name) {
				// URL values are sanitised by the shared binder; srcset and SMIL
				// animation values are screened here before they reach it.
				if k := attrKindOf(it.Name); k == attrKindSrcset || k == attrKindAnim || k == attrKindAnimValues {
					it.Eval = sanitizedAttrEval(it.Eval, k)
				}
				items.dynAttrs = append(items.dynAttrs, it)
			}

		case view.DynamicBoolAttr:
			if isValidAttrASCII(it.Name) && !isBlockedAttrFast(it.Name) && !isStyleAttrFast(it.Name) && !attrShadowed(el.Items, i, it.Name) {
				items.dynBools = append(items.dynBools, it)
			}

		case view.StyleItem:
			items.staticStyles = append(items.staticStyles, it)

		case view.ExternalClassItem:
			if it.ClassName != "" {
				items.extClasses = append(items.extClasses, it.ClassName)
			}

		case view.DynamicStyleItem:
			items.dynStyles = append(items.dynStyles, it)

		case view.DynamicCSSVarItem:
			items.dynVars = append(items.dynVars, it)

		case view.EventHandler:
			rt.events.attachHandler(ctx, domEl, it)

		case view.BindValueItem:
			bindValueDirect(ctx, rt, domEl, it, false)

		case view.BindCheckedItem:
			bindCheckedDirect(ctx, rt, domEl, it, false)

		case view.BindSelectItem:
			items.bindSels = append(items.bindSels, it)

		case view.BindFilesItem:
			bf := it
			if bf.OnFiles != nil {
				rt.events.attachBindChange(ctx, domEl, func(target js.Value) {
					bf.OnFiles(target.Get("files"))
				})
			}

		case view.RefBinding:
			items.refs = append(items.refs, it)

		case view.MountHook:
			items.mounts = append(items.mounts, it)

		case view.UnmountHook:
			unmounts = append(unmounts, it)

		case view.HeadDirective:
			rt.head.apply(ctx, it)

		case view.GlobalEventHandler:
			rt.events.attachGlobal(ctx, it)

		case view.Node:
			children = append(children, it)
		}
	}

	bindElemDynProperties(ctx, owner, rt, nil, &lazyHydrateElem{el: domEl}, &items, false)

	prevSVG := rt.inSVG
	rt.inSVG = childSVG
	if len(children) == 1 {
		if fn, ok := children[0].(*view.ForNode); ok && fn != nil && !childSVG {
			mountFor(ctx, rt, domEl, js.Undefined(), fn, true)
			children = nil
		}
	}
	for _, ch := range children {
		if owner != nil && owner.Disposed() {
			rt.inSVG = prevSVG
			return js.Undefined()
		}
		_, _ = mountNode(ctx, rt, domEl, js.Undefined(), ch)
	}
	rt.inSVG = prevSVG

	if owner != nil && owner.Disposed() {
		return js.Undefined()
	}
	for _, bs := range items.bindSels {
		bindSelectDirect(ctx, rt, domEl, bs, false)
	}

	insertBeforeOrAppend(parent, domEl, beforeNode)
	attachRefsAndMounts(ctx, owner, domEl, el.Tag, items.refs, nil)
	rt.afterAttachMounts(ctx, owner, items.mounts, func(c context.Context, mh view.MountHook) { mh.Fn(c, wasmel.New(domEl)) })
	for _, uh := range unmounts {
		registerUnmountHook(ctx, rt, owner, domEl, uh)
	}
	return domEl
}

func registerUnmountHook(ctx context.Context, rt *wasmRuntime, owner *rx.Owner, domEl js.Value, uh view.UnmountHook) {
	if owner == nil || uh.Fn == nil {
		return
	}
	fn := uh.Fn
	elCopy := domEl
	owner.OnCleanup(func() {
		defer func() {
			if r := recover(); r != nil {
				handleRecoveredPanic(ctx, rt, owner, r)
			}
		}()
		fn(wasmel.New(elCopy))
	})
}
