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

func (sc *scopeCursor) hydrateNode(ctx context.Context, node view.Node, isLast bool) error {
	if node == nil {
		return nil
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return nil

	case view.TextNode:
		if !isLast && sc.cursorValid && n.Content != "" {
			sc.sawText = true
		}
		return nil

	case *view.TextNode:
		if !isLast && sc.cursorValid && n != nil && n.Content != "" {
			sc.sawText = true
		}
		return nil

	case view.RawHTMLNode, *view.RawHTMLNode:
		if !isLast {
			sc.cursorValid = false
		}
		return nil

	case *view.PortalSlotNode:
		if !isLast && sc.cursorValid && n != nil && n.ID != "" {
			sc.skipPendingText()
			if !jsNil(sc.cur) {
				sc.cur = sc.cur.Get("nextSibling")
			} else {
				sc.cursorValid = false
			}
		}
		return nil

	case *view.FragmentNode:
		if n == nil {
			return nil
		}
		// Find last non-static child so trailing static siblings take 0 JS crossings.
		lastActive := -1
		for i, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				sc.rt.head.apply(ctx, hd)
				continue
			}
			if gh, ok := item.(view.GlobalEventHandler); ok {
				sc.rt.events.attachGlobal(ctx, gh)
				continue
			}
			warnFragmentItem(item)
			if child, ok := item.(view.Node); ok {
				if !isStaticSubtree(child, 0) {
					lastActive = i
				}
			}
		}
		limit := len(n.Items)
		// A dev build walks trailing static elements too, so each one's
		// data-fw-owner is replaced by the client's ID (see retagOwnerDOM).
		if isLast && lastActive >= 0 && !devhook.Enabled {
			limit = lastActive + 1
		} else if isLast && lastActive < 0 && !devhook.Enabled {
			return nil
		}
		for i := 0; i < limit; i++ {
			item := n.Items[i]
			if item == nil {
				continue
			}
			child, ok := item.(view.Node)
			if !ok {
				continue
			}
			// The last child leaves the cursor on its own markers. In a dev build
			// trailing static elements still follow, and they need it moved on.
			childIsLast := isLast && i == lastActive && (!devhook.Enabled || i == limit-1)
			if isStaticSubtree(child, 0) {
				if !childIsLast || devhook.Enabled {
					sc.skipStaticNode(child)
				}
				continue
			}
			if err := sc.hydrateNode(ctx, child, childIsLast); err != nil {
				return err
			}
		}
		return nil

	case *view.BindTextNode:
		if n == nil {
			return nil
		}
		return sc.hydrateBindText(ctx, n, isLast)

	case *view.BindIntNode:
		if n == nil {
			return nil
		}
		return sc.hydrateBindInt(ctx, n, isLast)

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return nil
		}
		return sc.hydrateElement(ctx, n, isLast)

	case *view.CondNode:
		if n == nil {
			return nil
		}
		return sc.hydrateCond(ctx, n, isLast)

	case *view.SwitchNode:
		if n == nil {
			return nil
		}
		return sc.hydrateSwitch(ctx, n, isLast)

	case *view.ForNode:
		if n == nil {
			return nil
		}
		return sc.hydrateFor(ctx, n, isLast)

	case *view.ErrorBoundaryNode:
		if n == nil {
			return nil
		}
		return sc.hydrateErrorBoundary(ctx, n, isLast)

	case *view.SuspenseNode:
		if n == nil {
			return nil
		}
		return sc.hydrateSuspense(ctx, n, isLast)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return nil
		}
		return sc.hydrateAwait(ctx, n, isLast)

	case *view.PortalNode:
		if n == nil {
			return nil
		}
		return sc.hydratePortal(ctx, n, isLast)
	}
	return nil
}

//go:noinline
func (sc *scopeCursor) hydratePortal(ctx context.Context, n *view.PortalNode, isLast bool) error {
	sc.nextPortalID++
	scope := sc.nextScope()
	if !isLast && sc.cursorValid {
		// Advance past <!--$portal:pid--> comment in the host tree.
		sc.skipPendingText()
		if !jsNil(sc.cur) {
			sc.cur = sc.cur.Get("nextSibling")
		} else {
			sc.cursorValid = false
		}
	}
	if n.Child == nil {
		return nil
	}
	var target js.Value
	if n.TargetSelector != "" {
		target = sc.rt.js.query(n.TargetSelector)
	}
	if jsNil(target) {
		target = sc.rt.js.doc.Get("body")
	}
	if jsNil(target) {
		return nil
	}
	parentOwner, _ := rx.OwnerFromContext(ctx)
	childOwner := parentOwner.NewChild()
	childCtx := rx.WithOwner(ctx, childOwner)
	portalIdx := buildDOMIndex(sc.rt, target)
	openC, ok1 := portalIdx.openMarkers["p:"+scope]
	closeC, ok2 := portalIdx.closeMarkers["$p:"+scope]
	if ok1 && ok2 {
		rangeIdx := buildRangeDOMIndex(sc.rt, openC, closeC)
		subSess := &hydrateSession{
			rt:     sc.rt,
			rootEl: target,
			idx:    rangeIdx,
		}
		sub := &scopeCursor{
			rt:          sc.rt,
			sess:        subSess,
			scopePrefix: scope,
			parentEl:    target,
			cur:         openC.Get("nextSibling"),
			cursorValid: true,
		}
		if err := sub.hydrateNode(childCtx, n.Child(childCtx), true); err != nil {
			childOwner, _ = hydrateFallbackRemount(ctx, sc.rt, parentOwner, childOwner, openC, closeC, scope, err, n.Child)
		}
	} else {
		openC = sc.rt.js.newComment("$p:" + scope)
		closeC = sc.rt.js.newComment("/$p:" + scope)
		target.Call("appendChild", openC)
		target.Call("appendChild", closeC)
		_, _ = mountNodeInParent(childCtx, sc.rt, target, closeC, n.Child(childCtx))
	}
	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
			removeBetweenMarkers(openC, closeC)
			removeDOMNode(openC)
			removeDOMNode(closeC)
		})
	}
	return nil
}

func (sc *scopeCursor) hydrateElement(ctx context.Context, el *view.ElementNode, isLast bool) error {
	if !hydrateIsValidHTMLTag(el.Tag) {
		return nil
	}

	// O(1) Qwik-style hydration boundary skip: elements marked data-fw-static="1"
	// or data-fw-island="<name>" (owned by MountIslands) with no dynamic
	// bindings/events on their own node skip descending into DOM children
	// completely (zero DOM child walk, zero childNodes JS crossings).
	if hasHydrationBoundaryMarker(el) {
		if !isLast || devhook.Enabled {
			sc.skipStaticNode(el)
		}
		sc.advanceSkippedScopes(el)
		return nil
	}
	if isStaticSubtree(el, 0) {
		if !isLast || devhook.Enabled {
			sc.skipStaticNode(el)
		}
		return nil
	}

	isRawTag := hydrateIsRCDATAOrRAWTEXTTag(el.Tag)
	items, isDynamic, hasAnyChild, lastDynItem := collectHydrateElemItems(el, isRawTag, true)
	for _, hd := range items.headDirectives {
		sc.rt.head.apply(ctx, hd)
	}
	for _, gh := range items.globalHandlers {
		sc.rt.events.attachGlobal(ctx, gh)
	}

	var domEl js.Value
	var nextSib js.Value
	nextValid := false

	if isDynamic {
		elScope := sc.nextScope()
		matched := false
		if sc.cursorValid {
			sc.skipPendingText()
			if !jsNil(sc.cur) {
				actualTag := jsString(sc.cur.Get("tagName"))
				if hydrateEqualFoldASCII(actualTag, el.Tag) && jsString(sc.cur.Call("getAttribute", "data-fw")) == elScope {
					domEl = sc.cur
					matched = true
					if !isLast {
						nextSib = sc.cur.Get("nextSibling")
						nextValid = true
					}
				}
			}
		}
		if !matched {
			sc.cursorValid = false
			idx := sc.sess.ensureIndex()
			var ok bool
			domEl, ok = idx.elements[elScope]
			if !ok || jsNil(domEl) {
				return newHydrateMismatch(elScope, el.Tag, "missing", "missing element at scope "+elScope)
			}
			actualTag := jsString(domEl.Get("tagName"))
			if !hydrateEqualFoldASCII(actualTag, el.Tag) {
				return newHydrateMismatch(
					elScope,
					el.Tag,
					actualTag,
					"tag mismatch at scope "+elScope+": got "+actualTag+", want "+el.Tag,
				)
			}
		}

		owner, _ := rx.OwnerFromContext(ctx)
		target := &lazyHydrateElem{el: domEl}
		bindElemDynProperties(ctx, owner, sc.rt, sc.sess, target, &items, true)
		if len(items.handlers) > 0 || len(items.bindVals) > 0 || len(items.bindChks) > 0 || len(items.bindFiles) > 0 {
			hydrateAttachFormAndEvents(ctx, sc.rt, domEl, &items)
		}
	} else if sc.cursorValid {
		// Non-dynamic wrapper element that has dynamic descendants (or head/global directives).
		sc.skipPendingText()
		if !jsNil(sc.cur) && hydrateEqualFoldASCII(jsString(sc.cur.Get("tagName")), el.Tag) {
			domEl = sc.cur
			if !isLast {
				nextSib = sc.cur.Get("nextSibling")
				nextValid = true
			}
		} else {
			sc.cursorValid = false
		}
	}

	if devhook.Enabled && !jsNil(domEl) {
		retagOwnerDOM(el, domEl)
	}

	// Hydrate child nodes before BindSelect and MountHook run.
	if isRawTag {
		if hasAnyChild {
			var children []view.Node
			hasDynText := false
			for _, item := range el.Items {
				if ch, ok := item.(view.Node); ok {
					children = append(children, ch)
					sc.advanceRawTextScopes(ch)
					if !hasDynText && containsBindTextOrInt(ch) {
						hasDynText = true
					}
				}
			}
			if hasDynText && !jsNil(domEl) {
				hydrateRawTextChildren(ctx, sc.rt, domEl, children)
			}
		}
	} else if lastDynItem >= 0 {
		prevRaw := sc.inRawText
		prevParent := sc.parentEl
		prevCur := sc.cur
		prevValid := sc.cursorValid
		prevSawText := sc.sawText

		if !jsNil(domEl) {
			sc.parentEl = domEl
			sc.cur = domEl.Get("firstChild")
			sc.cursorValid = !jsNil(sc.cur)
			sc.sawText = false
		} else {
			// The element was not located (the cursor is lost after a filled
			// conditional or list, and a static wrapper has no scope to look up).
			// Its descendants must not take the outer element for their parent:
			// they read the real one from their own markers.
			sc.parentEl = js.Undefined()
			sc.cursorValid = false
			sc.sawText = false
		}

		for i := 0; i <= lastDynItem; i++ {
			item := el.Items[i]
			if item == nil {
				continue
			}
			ch, ok := item.(view.Node)
			if !ok {
				continue
			}
			childIsLast := i == lastDynItem
			if isStaticSubtree(ch, 0) {
				if !childIsLast {
					sc.skipStaticNode(ch)
				}
				continue
			}
			if err := sc.hydrateNode(ctx, ch, childIsLast); err != nil {
				sc.inRawText = prevRaw
				sc.parentEl = prevParent
				sc.cur = prevCur
				sc.cursorValid = prevValid
				sc.sawText = prevSawText
				return err
			}
		}

		sc.inRawText = prevRaw
		sc.parentEl = prevParent
		sc.cur = prevCur
		sc.cursorValid = prevValid
		sc.sawText = prevSawText
	}

	// Advance outer cursor past this element if caller has subsequent siblings.
	if nextValid {
		sc.cur = nextSib
		sc.cursorValid = !jsNil(nextSib)
		sc.sawText = false
	}

	if isDynamic && (len(items.bindSels) > 0 || len(items.refs) > 0 || len(items.mounts) > 0 || len(items.unmounts) > 0 || devhook.Enabled) {
		hydrateAttachPostChildren(ctx, sc.rt, domEl, el.Tag, &items)
	}
	return nil
}

func (sc *scopeCursor) advanceRawTextScopes(node view.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok {
				sc.advanceRawTextScopes(child)
			}
		}
	case *view.CondNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.SwitchNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.ForNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.ErrorBoundaryNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.SuspenseNode:
		if n != nil {
			_ = sc.nextScope()
		}
	case *view.PortalNode:
		if n != nil {
			sc.nextPortalID++
			_ = sc.nextScope()
		}
	case *view.AwaitNode:
		if n != nil && n.Poll != nil {
			sc.nextAwaitIdx++
		}
	}
}

//go:noinline
func hydrateRawTextChildren(ctx context.Context, rt *wasmRuntime, domEl js.Value, children []view.Node) {
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var evalOwner *rx.Owner
	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if evalOwner != nil {
				evalOwner.Dispose()
				evalOwner = nil
			}
		})
	}

	first := true
	last := jsString(domEl.Get("textContent"))
	watchSafe(ctx, rt, func(t *rx.Track) {
		if evalOwner != nil {
			evalOwner.Dispose()
			evalOwner = nil
		}
		runCtx := ctx
		if parentOwner != nil {
			evalOwner = parentOwner.NewChild()
			runCtx = rx.WithOwner(ctx, evalOwner)
		}
		var buf []byte
		for _, ch := range children {
			evalRawTextNode(runCtx, rt, t, &buf, ch)
		}
		next := string(buf)
		if first {
			first = false
			if next == last {
				return
			}
		} else if next == last {
			return
		}
		last = next
		domEl.Set("textContent", next)
		if devhook.Enabled {
			notifyDevDOMUpdate(domEl, "text")
		}
	})
}

//go:noinline
func evalRawTextNode(ctx context.Context, rt *wasmRuntime, t *rx.Track, b *[]byte, node view.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return
	case view.TextNode:
		*b = append(*b, n.Content...)
	case *view.TextNode:
		if n != nil {
			*b = append(*b, n.Content...)
		}
	case view.RawHTMLNode:
		*b = append(*b, n.HTML...)
	case *view.RawHTMLNode:
		if n != nil {
			*b = append(*b, n.HTML...)
		}
	case *view.BindTextNode:
		if n != nil && n.Eval != nil {
			*b = append(*b, n.Eval(t)...)
		}
	case *view.BindIntNode:
		if n != nil && n.Eval != nil {
			*b = strconv.AppendInt(*b, int64(n.Eval(t)), 10)
		}
	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if hd, ok := item.(view.HeadDirective); ok {
				rt.head.apply(ctx, hd)
				continue
			}
			if child, ok := item.(view.Node); ok {
				evalRawTextNode(ctx, rt, t, b, child)
			}
		}
	case *view.CondNode:
		if n == nil {
			return
		}
		cond := false
		if n.When != nil {
			cond = n.When(t)
		}
		if cond && n.Then != nil {
			evalRawTextNode(ctx, rt, t, b, n.Then(ctx))
		} else if !cond && n.Otherwise != nil {
			evalRawTextNode(ctx, rt, t, b, n.Otherwise(ctx))
		}
	case *view.SwitchNode:
		if n == nil || n.Eval == nil {
			return
		}
		_, renderFn := n.Eval(t)
		if renderFn != nil {
			evalRawTextNode(ctx, rt, t, b, renderFn(ctx))
		}
	case *view.ForNode:
		if n == nil {
			return
		}
		if n.RowsFast != nil {
			cur := n.RowsFast(t)
			for i := 0; i < cur.Len(); i++ {
				evalRawTextNode(ctx, rt, t, b, cur.Render(i, ctx))
			}
		} else if n.Rows != nil {
			for _, row := range n.Rows(t) {
				if row.Render != nil {
					evalRawTextNode(ctx, rt, t, b, row.Render(ctx))
				}
			}
		}
	case *view.ErrorBoundaryNode:
		if n == nil || n.Child == nil {
			return
		}
		var caught error
		var sub []byte
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			evalRawTextNode(ctx, rt, t, &sub, n.Child(ctx))
		}()
		if caught != nil {
			rt.reportError(ctx, caught)
			if n.Fallback != nil {
				evalRawTextNode(ctx, rt, t, b, n.Fallback(caught, func() {}))
			}
		} else {
			*b = append(*b, sub...)
		}
	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			rt.reportError(ctx, err)
			return
		}
		if ready {
			evalRawTextNode(ctx, rt, t, b, resolved)
		}
	case *view.SuspenseNode:
		if n == nil || n.Child == nil {
			return
		}
		evalRawTextNode(ctx, rt, t, b, n.Child(ctx))
	}
}

func isSelectDirty(selEl js.Value) bool {
	opts := selEl.Get("options")
	if jsNil(opts) {
		return false
	}
	n := jsInt(opts.Get("length"))
	for i := 0; i < n; i++ {
		opt := opts.Index(i)
		if jsBool(opt.Get("selected")) != jsBool(opt.Get("defaultSelected")) {
			return true
		}
	}
	return false
}

//go:noinline
func hydrateFallbackRemount(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	branchOwner *rx.Owner,
	openC, closeC js.Value,
	scope string,
	err error,
	renderFn func(context.Context) view.Node,
) (*rx.Owner, mountedRange) {
	rt.reportError(ctx, err)
	reportWasmHydrationFallback(ctx, rt, scope, "", "", err)
	if branchOwner != nil {
		branchOwner.Dispose()
	}
	removeBetweenMarkers(openC, closeC)
	var nextOwner *rx.Owner
	if parentOwner != nil {
		nextOwner = parentOwner.NewChild()
	} else {
		_, nextOwner = rx.NewRootContext(ctx)
	}
	nextCtx := rx.WithOwner(ctx, nextOwner)
	p := closeC.Get("parentNode")
	mr, _ := mountNodeInParent(nextCtx, rt, p, closeC, renderFn(nextCtx))
	return nextOwner, mr
}
