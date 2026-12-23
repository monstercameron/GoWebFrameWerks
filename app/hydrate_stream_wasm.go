//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

//go:noinline
func (sc *scopeCursor) hydrateErrorBoundary(ctx context.Context, n *view.ErrorBoundaryNode, isLast bool) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}
	openC, closeC, ok := sc.findMarkerPair("eb:"+scope, "$eb:"+scope, isLast)
	if !ok {
		return newHydrateMismatch(scope, "error-boundary-markers", "missing", "missing ErrorBoundary markers at scope "+scope)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	resetSig := rx.New(0)

	var (
		subOwner          *rx.Owner
		subRange          mountedRange
		inError           bool
		hydrated          bool
		initialHydrateErr error
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
		})
	}

	var showFallback func(err error)
	resetFn := func() {
		resetSig.Update(func(v int) int { return v + 1 })
	}

	showFallback = func(err error) {
		if inError {
			return
		}
		inError = true
		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		subRange.nodes = nil

		sc.rt.reportError(ctx, err)
		if n.Fallback == nil {
			return
		}
		if parentOwner != nil {
			subOwner = parentOwner.NewChild()
		} else {
			_, subOwner = rx.NewRootContext(ctx)
		}
		fbCtx := rx.WithOwner(ctx, subOwner)
		fbNode := n.Fallback(err, resetFn)
		p := closeC.Get("parentNode")
		subRange, _ = mountNodeInParent(fbCtx, sc.rt, p, closeC, fbNode)
	}

	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = resetSig.Get(t)
		inError = false

		if !hydrated {
			hydrated = true
			if parentOwner != nil {
				subOwner = parentOwner.NewChild()
			} else {
				_, subOwner = rx.NewRootContext(ctx)
			}
			subOwner.SetErrorHandler(func(err error) bool {
				showFallback(err)
				return true
			})
			childCtx := rx.WithOwner(ctx, subOwner)

			sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
			var caught error
			var hErr error
			func() {
				defer func() {
					if r := recover(); r != nil {
						caught = recoverToPanicError(r)
					}
				}()
				hErr = sub.hydrateNode(childCtx, n.Child(childCtx), true)
			}()
			if caught != nil {
				showFallback(caught)
				return
			}
			if inError {
				return
			}
			if hErr != nil {
				if subOwner != nil {
					subOwner.Dispose()
					subOwner = nil
				}
				initialHydrateErr = hErr
				return
			}
			subRange = collectNodesBetween(openC, closeC)
			return
		}

		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		subRange.nodes = nil

		if parentOwner != nil {
			subOwner = parentOwner.NewChild()
		} else {
			_, subOwner = rx.NewRootContext(ctx)
		}
		subOwner.SetErrorHandler(func(err error) bool {
			showFallback(err)
			return true
		})
		childCtx := rx.WithOwner(ctx, subOwner)

		var caught error
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			p := closeC.Get("parentNode")
			subRange, _ = mountNodeInParent(childCtx, sc.rt, p, closeC, n.Child(childCtx))
		}()
		if caught != nil {
			showFallback(caught)
		}
	})

	return initialHydrateErr
}

//go:noinline
func (sc *scopeCursor) hydrateAwait(ctx context.Context, n *view.AwaitNode, isLast bool) error {
	if n == nil || n.Poll == nil {
		return nil
	}
	awaitID := sc.nextAwaitIdx
	sc.nextAwaitIdx++
	awKey := "aw:" + sc.scopePrefix + ":" + strconv.Itoa(awaitID)
	openC, closeC, ok := sc.findMarkerPair(awKey, "$"+awKey, isLast)

	if !ok {
		var hydrated bool
		var initialErr error
		watchSafe(ctx, sc.rt, func(t *rx.Track) {
			ready, err, resolved := n.Poll(ctx, t)
			if err != nil {
				if o, ok := rx.OwnerFromContext(ctx); ok && o != nil && o.ReportError(err) {
					return
				}
				sc.rt.reportError(ctx, err)
				return
			}
			if !hydrated {
				hydrated = true
				if ready {
					initialErr = sc.hydrateNode(ctx, resolved, isLast)
				}
			}
		})
		return initialErr
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	tracker, hasTracker := rx.Use(ctx, suspenseTrackerKey)
	var trackID uint64
	if hasTracker && tracker != nil {
		trackID = tracker.alloc()
		if parentOwner != nil {
			parentOwner.OnCleanup(func() {
				tracker.setPending(trackID, false)
			})
		}
	}

	var (
		subOwner   *rx.Owner
		subRange   mountedRange
		hydrated   bool
		initialErr error
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
		})
	}

	watchSafe(ctx, sc.rt, func(t *rx.Track) {
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			if hasTracker && tracker != nil {
				tracker.setPending(trackID, false)
			}
			if parentOwner != nil && parentOwner.ReportError(err) {
				return
			}
			sc.rt.reportError(ctx, err)
			return
		}
		if !hydrated {
			hydrated = true
			if !ready {
				subRange = collectNodesBetween(openC, closeC)
				return
			}
			if parentOwner != nil {
				subOwner = parentOwner.NewChild()
			} else {
				_, subOwner = rx.NewRootContext(ctx)
			}
			subCtx := rx.WithOwner(ctx, subOwner)
			prevCur := sc.cur
			prevValid := sc.cursorValid
			prevSawText := sc.sawText
			sc.cur = openC.Get("nextSibling")
			sc.cursorValid = !jsNil(sc.cur)
			sc.sawText = false
			hErr := sc.hydrateNode(subCtx, resolved, true)
			sc.cur = prevCur
			sc.cursorValid = prevValid
			sc.sawText = prevSawText
			if hErr != nil {
				subOwner, subRange = hydrateFallbackRemount(ctx, sc.rt, parentOwner, subOwner, openC, closeC, awKey, hErr, func(context.Context) view.Node { return resolved })
			} else {
				subRange = collectNodesBetween(openC, closeC)
			}
			return
		}

		if !ready {
			if hasTracker && tracker != nil {
				tracker.setPending(trackID, true)
			}
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			removeBetweenMarkers(openC, closeC)
			subRange.nodes = nil
			return
		}

		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		removeBetweenMarkers(openC, closeC)
		subRange.nodes = nil

		if parentOwner != nil {
			subOwner = parentOwner.NewChild()
		} else {
			_, subOwner = rx.NewRootContext(ctx)
		}
		subCtx := rx.WithOwner(ctx, subOwner)
		p := closeC.Get("parentNode")
		subRange, _ = mountNodeInParent(subCtx, sc.rt, p, closeC, resolved)
		if hasTracker && tracker != nil {
			tracker.setPending(trackID, false)
		}
	})

	return initialErr
}

func registerChunkHydrator(rt *wasmRuntime, id string, fn func()) {
	if rt == nil || id == "" || fn == nil {
		return
	}
	if rt.chunkHydrators == nil {
		rt.chunkHydrators = make(map[string]func(), 4)
	}
	rt.chunkHydrators[id] = fn
}

func unregisterChunkHydrator(rt *wasmRuntime, id string) {
	if rt == nil || id == "" {
		return
	}
	delete(rt.chunkHydrators, id)
}

func invokeChunkHydrator(rt *wasmRuntime, id string) {
	if rt == nil || id == "" {
		return
	}
	fn := rt.chunkHydrators[id]
	delete(rt.chunkHydrators, id)
	if fn != nil {
		fn()
	}
}

// cleanupStreamHydrators drops every chunk hydrator of rt. Hydrators whose
// template never arrived can no longer run once the owner is disposed or the
// stream has ended.
func cleanupStreamHydrators(rt *wasmRuntime) {
	if rt == nil {
		return
	}
	rt.chunkHydrators = nil
}

//go:noinline
func (sc *scopeCursor) hydrateSuspense(ctx context.Context, n *view.SuspenseNode, isLast bool) error {
	scope := sc.nextScope()
	if n.Child == nil {
		return nil
	}

	openC, closeC, hasMarkers := sc.findMarkerPair("sus:"+scope, "$sus:"+scope, isLast)

	var susID string
	var susEl js.Value
	if hasMarkers {
		for cur := openC.Get("nextSibling"); !jsNil(cur) && !cur.Equal(closeC); cur = cur.Get("nextSibling") {
			if jsInt(cur.Get("nodeType")) == 1 {
				if attr := cur.Call("getAttribute", "data-fw-suspense"); attr.Type() == js.TypeString {
					if id := attr.String(); id != "" {
						if sc.sess.idx != nil {
							if el, ok := sc.sess.idx.suspense[id]; ok && !jsNil(el) {
								susID = id
								susEl = el
							} else {
								susID = id
								susEl = cur
							}
						} else {
							susID = id
							susEl = cur
						}
						break
					}
				}
			}
		}
	}

	if susID != "" && !jsNil(susEl) {
		parentOwner, _ := rx.OwnerFromContext(ctx)
		registerChunkHydrator(sc.rt, susID, func() {
			if parentOwner != nil && parentOwner.Disposed() {
				return
			}
			p := closeC.Get("parentNode")
			if jsNil(p) {
				return
			}
			chunkIdx := buildRangeDOMIndex(sc.rt, openC, closeC)
			var childOwner *rx.Owner
			if parentOwner != nil {
				childOwner = parentOwner.NewChild()
			} else {
				_, childOwner = rx.NewRootContext(ctx)
			}
			childCtx := rx.WithOwner(ctx, childOwner)
			subSess := &hydrateSession{
				rt:     sc.rt,
				rootEl: p,
				idx:    chunkIdx,
			}
			sub := &scopeCursor{
				rt:          sc.rt,
				sess:        subSess,
				scopePrefix: scope,
				parentEl:    p,
				cur:         openC.Get("nextSibling"),
				cursorValid: true,
			}
			if err := sub.hydrateNode(childCtx, n.Child(childCtx), true); err != nil {
				_, _ = hydrateFallbackRemount(ctx, sc.rt, parentOwner, childOwner, openC, closeC, scope, err, n.Child)
			}
		})
		if parentOwner != nil {
			parentOwner.OnCleanup(func() {
				unregisterChunkHydrator(sc.rt, susID)
			})
		}
		return nil
	}

	if hasMarkers {
		sub := sc.forkWithCursor(scope, sc.parentEl, openC.Get("nextSibling"))
		return sub.hydrateNode(ctx, n.Child(ctx), true)
	}
	sub := sc.fork(scope)
	return sub.hydrateNode(ctx, n.Child(ctx), true)
}

// streamNodeParsed reports whether the parser is past node. While the document
// loads, a node with nothing after it may have only part of its content, and
// using it would drop the rest. The server ends each streamed frame with a
// comment (streamFrameEnd), so a complete node is always followed by one.
func streamNodeParsed(rt *wasmRuntime, node js.Value) bool {
	return !jsNil(node.Get("nextSibling")) || jsString(rt.js.doc.Get("readyState")) != "loading"
}

func applyStreamScriptNode(rt *wasmRuntime, node js.Value) bool {
	if jsNil(node) || jsInt(node.Get("nodeType")) != 1 || !streamNodeParsed(rt, node) {
		return false
	}
	if !eqFoldASCII(jsString(node.Get("tagName")), "script") {
		return false
	}
	if id := jsString(node.Call("getAttribute", "data-fw-css-chunk")); id != "" {
		raw := jsString(node.Get("textContent"))
		applyCSSChunkJSON(rt, raw)
		removeDOMNode(node)
		return true
	}
	if key := jsString(node.Call("getAttribute", "data-fw-res")); key != "" {
		raw := jsString(node.Get("textContent"))
		if raw != "" {
			rxinternal.SetBootData(rt.rxRT, key, []byte(raw))
		}
		removeDOMNode(node)
		return true
	}
	return false
}

func applyExistingStreamScripts(rt *wasmRuntime) {
	if rt == nil || jsNil(rt.js.doc) {
		return
	}
	scripts := rt.js.doc.Call("querySelectorAll", "script[data-fw-css-chunk], script[data-fw-res]")
	if jsNil(scripts) {
		return
	}
	n := jsInt(scripts.Get("length"))
	for i := 0; i < n; i++ {
		applyStreamScriptNode(rt, scripts.Index(i))
	}
}

func startStreamObserver(ctx context.Context, rt *wasmRuntime) {
	if !jsNil(rt.js.win) {
		if disconnectPre := rt.js.win.Get("__FW_DISCONNECT_STREAM_SWAP__"); disconnectPre.Type() == js.TypeFunction {
			disconnectPre.Invoke()
		}
	}

	doc := rt.js.doc
	body := doc.Get("body")
	if jsNil(body) {
		// Register the cleanup before returning so hydrators registered
		// earlier are released when the owner is disposed.
		rt.rootOwner.OnCleanup(func() {
			cleanupStreamHydrators(rt)
		})
		return
	}

	isStillLoading := func() bool {
		return jsString(doc.Get("readyState")) == "loading"
	}
	applyTemplate := func(node js.Value) {
		if jsNil(node) || jsInt(node.Get("nodeType")) != 1 || !streamNodeParsed(rt, node) {
			return
		}
		if !eqFoldASCII(jsString(node.Get("tagName")), "template") {
			return
		}
		if id := jsString(node.Call("getAttribute", "data-fw-chunk")); id != "" {
			target := doc.Call("querySelector", `[data-fw-suspense="`+escapeAttrSelector(id)+`"]`)
			if !jsNil(target) {
				content := node.Get("content")
				target.Call("replaceWith", content)
				invokeChunkHydrator(rt, id)
			} else {
				unregisterChunkHydrator(rt, id)
			}
			removeDOMNode(node)
			return
		}
		if id := jsString(node.Call("getAttribute", "data-fw-err")); id != "" {
			target := doc.Call("querySelector", `[data-fw-suspense="`+escapeAttrSelector(id)+`"]`)
			if !jsNil(target) {
				target.Set("textContent", "Error loading content")
			}
			unregisterChunkHydrator(rt, id)
			rt.reportError(ctx, errcode.New(errcode.ConcPanic, "deferred suspense chunk error: "+jsString(node.Get("innerHTML")), nil))
			removeDOMNode(node)
		}
	}

	// Process any chunks already present in the document before observer attaches,
	// applying CSS and resource scripts before swapping/hydrating templates.
	// Combine with [data-fw-suspense] detection to avoid a second full-DOM scan.
	applyPresent := func() int {
		existing := doc.Call("querySelectorAll", "template[data-fw-chunk], template[data-fw-err], script[data-fw-css-chunk], script[data-fw-res], [data-fw-suspense]")
		n := jsInt(existing.Get("length"))
		for i := 0; i < n; i++ {
			applyStreamScriptNode(rt, existing.Index(i))
		}
		for i := 0; i < n; i++ {
			applyTemplate(existing.Index(i))
		}
		return n
	}
	n := applyPresent()

	// Only keep a live MutationObserver when the HTML document is still streaming
	// or unresolved [data-fw-suspense] placeholders exist. Observing body with
	// subtree:false avoids firing Wasm callbacks on normal app DOM updates inside #app.
	hasPendingSuspense := func() bool {
		q := doc.Call("querySelector", "[data-fw-suspense]")
		return !jsNil(q)
	}
	if !isStillLoading() && (n == 0 || !hasPendingSuspense()) {
		rt.rootOwner.OnCleanup(func() {
			cleanupStreamHydrators(rt)
		})
		return
	}

	moCtor := rt.js.global.Get("MutationObserver")
	if jsNil(moCtor) {
		rt.rootOwner.OnCleanup(func() {
			cleanupStreamHydrators(rt)
		})
		return
	}

	var observer js.Value
	disconnected := false
	var cb js.Func
	disconnect := func() {
		if disconnected {
			return
		}
		disconnected = true
		if !jsNil(observer) {
			observer.Call("disconnect")
		}
	}

	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		// Look at every node that is present, not only at the added ones: a node
		// that was incomplete when it was added is complete now.
		applyPresent()
		if !isStillLoading() && !hasPendingSuspense() {
			// The stream has ended and no suspense placeholder is left, so a
			// hydrator still registered can never be invoked. Release it now.
			disconnect()
			cleanupStreamHydrators(rt)
		}
		return nil
	})

	observer = moCtor.New(cb)
	opts := rt.js.objectObj.New()
	opts.Set("childList", true)
	opts.Set("subtree", false)
	observer.Call("observe", body, opts)

	rt.rootOwner.OnCleanup(func() {
		disconnect()
		cb.Release()
		cleanupStreamHydrators(rt)
	})
}

func applyCSSChunkJSON(rt *wasmRuntime, raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	var arr js.Value
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		arr = rt.js.jsonObj.Call("parse", raw)
		ok = !jsNil(arr)
	}()
	if !ok {
		return
	}
	n := jsInt(arr.Get("length"))
	for i := 0; i < n; i++ {
		item := arr.Index(i)
		hash := jsString(item.Get("hash"))
		layer := jsString(item.Get("layer"))
		rule := jsString(item.Get("rule"))
		rt.css.insertRawRule(hash, layer, rule)
	}
}
