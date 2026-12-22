//go:build !js || !wasm

package testkit

import (
	"context"
	"slices"

	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (hy *hydrator) hydrateErrorBoundary(ctx context.Context, parent *domNode, cur *childCursor, n *view.ErrorBoundaryNode) {
	scope := hy.nextScope()
	openM := hy.idx.openMarkers["eb:"+scope]
	closeM := hy.idx.closeMarkers["$eb:"+scope]
	hasMarkers := openM != nil && closeM != nil && openM.parent == closeM.parent

	var fallbackHost *domNode
	if !hasMarkers {
		fallbackHost = newAnchorNode()
		hy.dom.appendChild(parent, fallbackHost)
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var childOwner *rx.Owner

	if parentOwner != nil {
		parentOwner.OnCleanup(func() {
			if childOwner != nil {
				childOwner.Dispose()
				childOwner = nil
			}
		})
	}

	var mountFreshChild func()
	showFallback := func(err error) {
		if childOwner != nil {
			childOwner.Dispose()
			childOwner = nil
		}
		anchor := newAnchorNode()
		if n.Fallback != nil {
			hy.dom.mountNode(ctx, anchor, n.Fallback(err, func() {
				mountFreshChild()
			}))
		}
		if hasMarkers {
			hy.replaceRange(openM, closeM, anchor)
		} else {
			hy.dom.setChildren(fallbackHost, []*domNode{anchor})
		}
	}

	mountFreshChild = func() {
		if childOwner != nil {
			childOwner.Dispose()
		}
		var childCtx context.Context
		if parentOwner != nil {
			childOwner = parentOwner.NewChild()
			childCtx = rx.WithOwner(ctx, childOwner)
		} else {
			childCtx, childOwner = rx.NewRootContext(ctx)
		}
		var asyncErr error
		childOwner.SetErrorHandler(func(err error) bool {
			asyncErr = err
			showFallback(err)
			return true
		})

		anchor := newAnchorNode()
		var panicErr error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					panicErr = &app.PanicError{Value: rec}
				}
			}()
			if n.Child != nil {
				hy.dom.mountNode(childCtx, anchor, n.Child(childCtx))
			}
		}()
		if panicErr != nil && asyncErr == nil {
			showFallback(panicErr)
			return
		}
		if asyncErr == nil {
			if hasMarkers {
				hy.replaceRange(openM, closeM, anchor)
			} else {
				hy.dom.setChildren(fallbackHost, []*domNode{anchor})
			}
		}
	}

	var childCtx context.Context
	if parentOwner != nil {
		childOwner = parentOwner.NewChild()
		childCtx = rx.WithOwner(ctx, childOwner)
	} else {
		childCtx, childOwner = rx.NewRootContext(ctx)
	}
	var asyncErr error
	childOwner.SetErrorHandler(func(err error) bool {
		asyncErr = err
		showFallback(err)
		return true
	})

	sub := hy.fork(scope)
	var panicErr error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicErr = &app.PanicError{Value: rec}
			}
		}()
		if n.Child != nil {
			if hasMarkers {
				sub.hydrateNode(childCtx, openM.parent, newCursorBetween(openM, closeM), n.Child(childCtx))
				cur.advancePast(closeM)
			} else {
				sub.hydrateNode(childCtx, parent, cur, n.Child(childCtx))
			}
		}
	}()
	hy.mergeWarns(sub)
	if panicErr != nil && asyncErr == nil {
		showFallback(panicErr)
	}
}

func (hy *hydrator) hydrateAwait(ctx context.Context, parent *domNode, cur *childCursor, n *view.AwaitNode) {
	awaitIdx := hy.nextAwaitIdx
	hy.nextAwaitIdx++
	awKey := "aw:" + hy.scopePrefix + ":" + strconv.Itoa(awaitIdx)
	openM := hy.idx.openMarkers[awKey]
	closeM := hy.idx.closeMarkers["$"+awKey]
	hasMarkers := openM != nil && closeM != nil && openM.parent == closeM.parent

	var fallbackAnchor *domNode
	if !hasMarkers {
		fallbackAnchor = newAnchorNode()
		hy.dom.appendChild(parent, fallbackAnchor)
	}

	awaitID := hy.dom.nextID.Add(1)
	tracker, _ := ctx.Value(suspenseCtxKey{}).(*suspenseTracker)
	owner, _ := rx.OwnerFromContext(ctx)
	if owner != nil && tracker != nil {
		owner.OnCleanup(func() {
			tracker.setPending(awaitID, false)
		})
	}

	var hydrated bool
	var lastReady bool
	rx.WatchSync(ctx, func(t *rx.Track) {
		ready, err, resolved := n.Poll(ctx, t)
		if err != nil {
			hydrated = true
			if tracker != nil {
				tracker.setPending(awaitID, false)
			}
			if owner != nil {
				owner.ReportError(err)
			}
			return
		}
		if !hydrated {
			hydrated = true
			if ready {
				lastReady = true
				if hasMarkers {
					hy.hydrateNode(ctx, openM.parent, newCursorBetween(openM, closeM), resolved)
					cur.advancePast(closeM)
				} else {
					hy.hydrateNode(ctx, parent, cur, resolved)
				}
				if tracker != nil {
					tracker.setPending(awaitID, false)
				}
				return
			}
			lastReady = false
			if hasMarkers {
				hy.replaceRange(openM, closeM, nil)
			} else {
				hy.dom.clearChildren(fallbackAnchor)
			}
			if tracker != nil {
				tracker.setPending(awaitID, true)
			}
			return
		}

		if ready {
			if !lastReady {
				lastReady = true
				if hasMarkers {
					anchor := newAnchorNode()
					hy.dom.mountNode(ctx, anchor, resolved)
					hy.replaceRange(openM, closeM, anchor)
				} else {
					hy.dom.clearChildren(fallbackAnchor)
					hy.dom.mountNode(ctx, fallbackAnchor, resolved)
				}
			}
			if tracker != nil {
				tracker.setPending(awaitID, false)
			}
			return
		}
		lastReady = false
		if hasMarkers {
			hy.replaceRange(openM, closeM, nil)
		} else {
			hy.dom.clearChildren(fallbackAnchor)
		}
		if tracker != nil {
			tracker.setPending(awaitID, true)
		}
	})
}

func (hy *hydrator) hydratePortal(ctx context.Context, n *view.PortalNode) {
	scope := hy.nextScope()
	if n.Child == nil {
		return
	}
	target := hy.dom.root
	if n.TargetSelector != "" && n.TargetSelector != "body" {
		hy.dom.requireSupportedPortalSelector(n.TargetSelector)
		if found := hy.dom.findSelectorFrom(nil, n.TargetSelector); found != nil {
			target = found
		} else if hy.docRoot != nil {
			if found := findSelectorNode(hy.docRoot, n.TargetSelector); found != nil {
				// Attach sibling portal target (e.g. DocumentShell's #modal-root) into dom.root so TestDOM queries find it too.
				hy.dom.appendChild(hy.dom.root, found)
				target = found
			}
		}
	}

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var childOwner *rx.Owner
	var childCtx context.Context
	if parentOwner != nil {
		childOwner = parentOwner.NewChild()
		childCtx = rx.WithOwner(ctx, childOwner)
	} else {
		childCtx, childOwner = rx.NewRootContext(ctx)
	}

	portalIdx := buildSSRIndex(target)
	sub := &hydrator{
		dom:             hy.dom,
		docRoot:         hy.docRoot,
		idx:             portalIdx,
		scopePrefix:     scope,
		recoverMismatch: hy.recoverMismatch,
	}
	openP := portalIdx.openMarkers["p:"+scope]
	closeP := portalIdx.closeMarkers["$p:"+scope]
	var portalCur *childCursor
	if openP != nil && closeP != nil && openP.parent == closeP.parent {
		portalCur = newCursorBetween(openP, closeP)
	} else {
		portalCur = newCursor(target)
	}
	startPos := portalCur.pos
	sub.hydrateNode(childCtx, target, portalCur, n.Child(childCtx))

	var cleanupNodes []*domNode
	if len(sub.warns) > 0 && hy.recoverMismatch {
		hy.warns = append(hy.warns, sub.warns...)
		childOwner.Dispose()
		if parentOwner != nil {
			childOwner = parentOwner.NewChild()
			childCtx = rx.WithOwner(ctx, childOwner)
		} else {
			childCtx, childOwner = rx.NewRootContext(ctx)
		}
		if target != hy.dom.root {
			hy.dom.clearChildren(target)
		}
		anchor := newAnchorNode()
		hy.dom.appendChild(target, anchor)
		hy.dom.mountNode(childCtx, anchor, n.Child(childCtx))
		cleanupNodes = []*domNode{anchor}
	} else {
		hy.warns = append(hy.warns, sub.warns...)
		if target != hy.dom.root {
			hy.dom.mu.RLock()
			if portalCur.pos > startPos && portalCur.pos <= len(target.children) {
				cleanupNodes = append([]*domNode(nil), target.children[startPos:portalCur.pos]...)
			} else if target.attrs["data-fw-portal-slot"] != "" {
				cleanupNodes = append([]*domNode(nil), target.children...)
			}
			hy.dom.mu.RUnlock()
		}
	}

	if parentOwner != nil {
		ownerRef := childOwner
		nodesRef := cleanupNodes
		parentOwner.OnCleanup(func() {
			if ownerRef != nil {
				ownerRef.Dispose()
			}
			for _, cn := range nodesRef {
				hy.dom.removeNode(cn)
			}
		})
	}
}

// bindSlot returns the text node of the bound value at scope, creating it when
// the server rendered an empty value, or nil when the markers do not fit. A
// value that is the only child of its element has an opening marker alone: at
// most its text follows.
func (h *hydrator) bindSlot(scope string) *domNode {
	openM, closeM := h.idx.openMarkers[scope], h.idx.closeMarkers[scope]
	if openM == nil || openM.parent == nil {
		return nil
	}
	if closeM != nil {
		if closeM.parent != openM.parent {
			return nil
		}
		return h.ensureTextBetween(openM, closeM)
	}
	siblings := openM.parent.children
	rest := siblings[slices.Index(siblings, openM)+1:]
	if len(rest) > 1 || (len(rest) == 1 && rest[0].kind != kindText) {
		return nil
	}
	return h.ensureTextBetween(openM, nil)
}

func (h *hydrator) ensureTextBetween(openM, closeM *domNode) *domNode {
	p := openM.parent
	for i := 0; i < len(p.children); i++ {
		if p.children[i] == openM {
			if i+1 < len(p.children) && p.children[i+1] != closeM && p.children[i+1].kind == kindText {
				return p.children[i+1]
			}
			tn := &domNode{kind: kindText, parent: p}
			p.children = append(p.children[:i+1], append([]*domNode{tn}, p.children[i+1:]...)...)
			return tn
		}
	}
	return &domNode{kind: kindText}
}

func (h *hydrator) replaceRange(openM, closeM *domNode, replacement *domNode) {
	p := openM.parent
	if p == nil {
		return
	}
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	oi, ci := -1, -1
	for i, c := range p.children {
		if c == openM {
			oi = i
		} else if c == closeM {
			ci = i
			break
		}
	}
	if oi < 0 || ci <= oi {
		return
	}
	for i := oi + 1; i < ci; i++ {
		p.children[i].parent = nil
	}
	var mid []*domNode
	if replacement != nil {
		replacement.parent = p
		mid = []*domNode{replacement}
	}
	next := make([]*domNode, 0, len(p.children)-(ci-oi-1)+len(mid))
	next = append(next, p.children[:oi+1]...)
	next = append(next, mid...)
	next = append(next, p.children[ci:]...)
	p.children = next
}
