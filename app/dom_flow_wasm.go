//go:build js && wasm

package app

import (
	"context"
	"sync"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func insertBeforeOrAppend(parent, child, beforeNode js.Value) {
	if !jsNil(child) && child.Get("isConnected").Truthy() {
		moveConnectedNode(parent, child, beforeNode)
		return
	}
	if !jsNil(beforeNode) {
		parent.Call("insertBefore", child, beforeNode)
		return
	}
	parent.Call("appendChild", child)
}

// moveConnectedNode repositions an already-connected DOM node without losing
// focus, inner scroll, CSS animations, or iframe state when possible.
// It uses Element.prototype.moveBefore (Chromium 133+) when available, and
// falls back to insertBefore/appendChild while restoring focus with
// { preventScroll: true } if the move dropped document.activeElement.
func moveConnectedNode(parent, child, beforeNode js.Value) {
	if parent.Get("moveBefore").Type() == js.TypeFunction {
		ref := js.Null()
		if !jsNil(beforeNode) {
			ref = beforeNode
		}
		moved := false
		func() {
			defer func() {
				if recover() != nil {
					moved = false
				}
			}()
			parent.Call("moveBefore", child, ref)
			moved = true
		}()
		if moved {
			return
		}
	}

	var doc, savedFocus js.Value
	if d := parent.Get("ownerDocument"); !jsNil(d) {
		doc = d
	} else {
		doc = js.Global().Get("document")
	}
	if !jsNil(doc) && child.Get("contains").Type() == js.TypeFunction {
		active := doc.Get("activeElement")
		if !jsNil(active) && child.Call("contains", active).Bool() {
			savedFocus = active
		}
	}

	if !jsNil(beforeNode) {
		parent.Call("insertBefore", child, beforeNode)
	} else {
		parent.Call("appendChild", child)
	}

	if !jsNil(savedFocus) && savedFocus.Get("isConnected").Truthy() && !savedFocus.Equal(doc.Get("activeElement")) {
		if savedFocus.Get("focus").Type() == js.TypeFunction {
			opts := js.Global().Get("Object").New()
			opts.Set("preventScroll", true)
			savedFocus.Call("focus", opts)
		}
	}
}

func swapMountedBranch(
	ctx context.Context,
	rt *wasmRuntime,
	parentOwner *rx.Owner,
	parent, endMarker js.Value,
	branchOwner **rx.Owner,
	branchRange *mountedRange,
	inSVG bool,
	renderFn func(context.Context) view.Node,
) {
	if *branchOwner != nil {
		(*branchOwner).Dispose()
		*branchOwner = nil
	}
	branchRange.removeAll()
	if renderFn == nil {
		return
	}
	*branchOwner = parentOwner.NewChild()
	branchCtx := rx.WithOwner(ctx, *branchOwner)
	p := endMarker.Get("parentNode")
	if jsNil(p) {
		p = parent
	}
	defer rt.enterSVG(inSVG)()
	*branchRange, _ = mountNode(branchCtx, rt, p, endMarker, renderFn(branchCtx))
}

func mountCond(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.CondNode) mountedRange {
	if n == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	inSVG := rt.inSVG
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		branchRange mountedRange
		hasMounted  bool
		lastCond    bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, inSVG, nil)
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		next := false
		if n.When != nil {
			next = n.When(t)
		}
		if hasMounted && next == lastCond {
			return
		}
		hasMounted = true
		lastCond = next
		var renderFn func(context.Context) view.Node
		if next {
			renderFn = n.Then
		} else {
			renderFn = n.Otherwise
		}
		swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, inSVG, renderFn)
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

func mountSwitch(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.SwitchNode) mountedRange {
	if n == nil || n.Eval == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$s")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	inSVG := rt.inSVG
	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		branchOwner *rx.Owner
		branchRange mountedRange
		hasMounted  bool
		lastIdx     = -2
	)

	if parentOwner != nil {
		if n.Outlet && n.OnOutletMount != nil {
			if cleanup := n.OnOutletMount(); cleanup != nil {
				parentOwner.OnCleanup(cleanup)
			}
		}
		parentOwner.OnCleanup(func() {
			swapMountedBranch(ctx, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, inSVG, nil)
		})
	} else if n.Outlet && n.OnOutletMount != nil {
		_ = n.OnOutletMount()
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		idx, renderFn := n.Eval(t)
		if hasMounted && idx == lastIdx {
			return
		}
		hasMounted = true
		lastIdx = idx
		branchCtxBase := ctx
		if n.Outlet && n.OutletBranchContext != nil {
			branchCtxBase = n.OutletBranchContext(ctx)
		}
		swapMountedBranch(branchCtxBase, rt, parentOwner, parent, endMarker, &branchOwner, &branchRange, inSVG, renderFn)
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

//go:noinline
func mountErrorBoundary(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.ErrorBoundaryNode) mountedRange {
	if n == nil {
		return mountedRange{}
	}
	startMarker := rt.js.newComment("$eb")
	endMarker := rt.js.newComment("/$eb")
	insertBeforeOrAppend(parent, startMarker, beforeNode)
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	resetSig := rx.New(0)
	inSVG := rt.inSVG

	var (
		subOwner *rx.Owner
		subRange mountedRange
		inError  bool
	)

	clearBetween := func() {
		p := startMarker.Get("parentNode")
		if jsNil(p) {
			return
		}
		for cur := startMarker.Get("nextSibling"); !jsNil(cur) && !cur.Equal(endMarker); {
			next := cur.Get("nextSibling")
			p.Call("removeChild", cur)
			cur = next
		}
	}

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			clearBetween()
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
		subRange.removeAll()
		clearBetween()

		rt.reportError(ctx, err)
		if n.Fallback == nil {
			return
		}
		subOwner = parentOwner.NewChild()
		fbOwner := subOwner
		fbCtx := rx.WithOwner(ctx, subOwner)
		var (
			fbPanic error
			fbRange mountedRange
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					fbPanic = recoverToPanicError(r)
				}
			}()
			fbNode := n.Fallback(err, resetFn)
			p := endMarker.Get("parentNode")
			if jsNil(p) {
				p = parent
			}
			defer rt.enterSVG(inSVG)()
			fbRange, _ = mountNode(fbCtx, rt, p, endMarker, fbNode)
		}()
		if fbPanic != nil {
			fbRange.removeAll()
			if subOwner == fbOwner && subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			clearBetween()
			if parentOwner == nil || !parentOwner.ReportError(fbPanic) {
				rt.reportError(ctx, fbPanic)
			}
		} else if subOwner == fbOwner {
			subRange = fbRange
		} else {
			fbRange.removeAll()
		}
	}

	rx.WatchSync(ctx, func(t *rx.Track) {
		_ = resetSig.Get(t)
		inError = false
		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		subRange.removeAll()
		clearBetween()

		if n.Child == nil {
			return
		}
		subOwner = parentOwner.NewChild()
		attemptOwner := subOwner
		subOwner.SetErrorHandler(func(err error) bool {
			showFallback(err)
			return true
		})
		childCtx := rx.WithOwner(ctx, subOwner)

		var (
			caught       error
			attemptRange mountedRange
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					caught = recoverToPanicError(r)
				}
			}()
			childNode := n.Child(childCtx)
			p := endMarker.Get("parentNode")
			if jsNil(p) {
				p = parent
			}
			defer rt.enterSVG(inSVG)()
			attemptRange, _ = mountNode(childCtx, rt, p, endMarker, childNode)
		}()
		if caught != nil {
			attemptRange.removeAll()
			showFallback(caught)
		} else if inError || subOwner != attemptOwner {
			attemptRange.removeAll()
		} else {
			subRange = attemptRange
		}
	})

	return mountedRange{nodes: []js.Value{startMarker, endMarker}}
}

type suspenseTracker struct {
	mu      sync.Mutex
	pending map[uint64]struct{}
	nextID  uint64
	sig     *rx.Signal[int]
}

func newSuspenseTracker() *suspenseTracker {
	return &suspenseTracker{
		pending: make(map[uint64]struct{}),
		sig:     rx.New(0),
	}
}

func (st *suspenseTracker) alloc() uint64 {
	st.mu.Lock()
	st.nextID++
	id := st.nextID
	st.mu.Unlock()
	return id
}

func (st *suspenseTracker) setPending(id uint64, isPending bool) {
	st.mu.Lock()
	if isPending {
		st.pending[id] = struct{}{}
	} else {
		delete(st.pending, id)
	}
	n := len(st.pending)
	st.mu.Unlock()
	st.sig.Set(n)
}

//go:noinline
func mountSuspense(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.SuspenseNode) mountedRange {
	if n == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$sus")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	tracker := newSuspenseTracker()
	inSVG := rt.inSVG

	childOwner := parentOwner.NewChild()
	childCtx := rx.Provide(rx.WithOwner(ctx, childOwner), suspenseTrackerKey, tracker)

	// Mount Child into an offscreen staging fragment first so pending AwaitNodes
	// register synchronously without flashing unready content.
	stage := rt.js.createDocFrag.Invoke()
	startMarker := rt.js.newComment("$sus")
	stage.Call("appendChild", startMarker)
	var childRange mountedRange
	if n.Child != nil {
		childRange, _ = mountNode(childCtx, rt, stage, js.Undefined(), n.Child(childCtx))
	}

	var (
		fbOwner  *rx.Owner
		fbRange  mountedRange
		attached bool
	)

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if fbOwner != nil {
				fbOwner.Dispose()
				fbOwner = nil
			}
			fbRange.removeAll()
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
			if attached {
				for cur := startMarker; !jsNil(cur) && !cur.Equal(endMarker); {
					next := cur.Get("nextSibling")
					if p := cur.Get("parentNode"); !jsNil(p) {
						p.Call("removeChild", cur)
					}
					cur = next
				}
				attached = false
			}
			childRange.removeAll()
		})
	}

	watchSafe(ctx, rt, func(t *rx.Track) {
		pendingCount := tracker.sig.Get(t)
		p := endMarker.Get("parentNode")
		if jsNil(p) {
			p = parent
		}
		if pendingCount > 0 {
			if attached {
				for cur := startMarker; !jsNil(cur) && !cur.Equal(endMarker); {
					next := cur.Get("nextSibling")
					stage.Call("appendChild", cur)
					cur = next
				}
				attached = false
			}
			if fbOwner == nil && n.Fallback != nil {
				fbOwner = parentOwner.NewChild()
				fbCtx := rx.WithOwner(ctx, fbOwner)
				restore := rt.enterSVG(inSVG)
				fbRange, _ = mountNode(fbCtx, rt, p, endMarker, n.Fallback)
				restore()
			}
			return
		}
		if fbOwner != nil {
			fbOwner.Dispose()
			fbOwner = nil
		}
		fbRange.removeAll()
		if !attached {
			insertBeforeOrAppend(p, stage, endMarker)
			attached = true
		}
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

//go:noinline
func mountAwait(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.AwaitNode) mountedRange {
	if n == nil || n.Poll == nil {
		return mountedRange{}
	}
	endMarker := rt.js.newComment("/$aw")
	insertBeforeOrAppend(parent, endMarker, beforeNode)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	inSVG := rt.inSVG
	tracker, hasTracker := rx.Use(ctx, suspenseTrackerKey)
	var awaitID uint64
	if hasTracker && tracker != nil {
		awaitID = tracker.alloc()
		if parentOwner != nil {
			parentOwner.OnCleanup(func() {
				tracker.setPending(awaitID, false)
			})
		}
	}

	var (
		subOwner *rx.Owner
		subRange mountedRange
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

	watchSafe(ctx, rt, func(t *rx.Track) {
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			if hasTracker && tracker != nil {
				tracker.setPending(awaitID, false)
			}
			if parentOwner != nil && parentOwner.ReportError(err) {
				return
			}
			rt.reportError(ctx, err)
			return
		}
		if !ready {
			if hasTracker && tracker != nil {
				tracker.setPending(awaitID, true)
			}
			if subOwner != nil {
				subOwner.Dispose()
				subOwner = nil
			}
			subRange.removeAll()
			return
		}

		if subOwner != nil {
			subOwner.Dispose()
			subOwner = nil
		}
		subRange.removeAll()

		subOwner = parentOwner.NewChild()
		subCtx := rx.WithOwner(ctx, subOwner)
		p := endMarker.Get("parentNode")
		if jsNil(p) {
			p = parent
		}
		restore := rt.enterSVG(inSVG)
		subRange, _ = mountNode(subCtx, rt, p, endMarker, resolved)
		restore()
		if hasTracker && tracker != nil {
			tracker.setPending(awaitID, false)
		}
	})

	return mountedRange{nodes: []js.Value{endMarker}}
}

//go:noinline
func mountPortal(ctx context.Context, rt *wasmRuntime, parent, beforeNode js.Value, n *view.PortalNode) mountedRange {
	if n == nil || n.Child == nil {
		return mountedRange{}
	}
	var target js.Value
	if n.TargetSelector != "" {
		target = rt.js.query(n.TargetSelector)
	}
	if jsNil(target) {
		target = rt.js.doc.Get("body")
	}
	if jsNil(target) {
		return mountedRange{}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	childOwner := parentOwner.NewChild()
	childCtx := rx.WithOwner(ctx, childOwner)
	portalRange, _ := mountNodeInParent(childCtx, rt, target, js.Undefined(), n.Child(childCtx))

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if childOwner != nil {
				childOwner.Dispose()
			}
			portalRange.removeAll()
		})
	}

	anchor := rt.js.newComment("$portal")
	insertBeforeOrAppend(parent, anchor, beforeNode)
	return mountedRange{nodes: []js.Value{anchor}}
}
