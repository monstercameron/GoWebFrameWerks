//go:build !js || !wasm

package testkit

import (
	"context"

	"strconv"

	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/app"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (d *TestDOM) mountNode(ctx context.Context, parent *domNode, node h.Node) {
	if node == nil {
		return
	}
	ctx = view.WithDocumentDelegator(ctx, d.delegateDocument)
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return

	case view.TextNode:
		d.appendChild(parent, &domNode{kind: kindText, text: n.Content})
	case *view.TextNode:
		if n != nil {
			d.appendChild(parent, &domNode{kind: kindText, text: n.Content})
		}

	case view.RawHTMLNode:
		for _, c := range parseHTMLFragment(n.HTML) {
			d.appendChild(parent, c)
		}
	case *view.RawHTMLNode:
		if n != nil {
			for _, c := range parseHTMLFragment(n.HTML) {
				d.appendChild(parent, c)
			}
		}

	case *view.BindTextNode:
		if n == nil {
			return
		}
		tn := &domNode{kind: kindText}
		d.appendChild(parent, tn)
		if n.Eval != nil {
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := n.Eval(t)
				d.mu.Lock()
				tn.text = val
				d.mu.Unlock()
			})
		}

	case *view.BindIntNode:
		if n == nil {
			return
		}
		tn := &domNode{kind: kindText}
		d.appendChild(parent, tn)
		if n.Eval != nil {
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := strconv.Itoa(n.Eval(t))
				d.mu.Lock()
				tn.text = val
				d.mu.Unlock()
			})
		}

	case *view.FragmentNode:
		if n == nil {
			return
		}
		for _, item := range n.Items {
			if item == nil {
				continue
			}
			if d.mountFragmentItem(ctx, item) {
				continue
			}
			if child, ok := item.(view.Node); ok {
				d.mountNode(ctx, parent, child)
			}
		}

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		d.mountElement(ctx, parent, n)

	case *view.CondNode:
		if n == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)

		parentOwner, _ := rx.OwnerFromContext(ctx)
		var (
			branchOwner *rx.Owner
			hasBranch   bool
			lastCond    bool
		)
		rx.WatchSync(ctx, func(t *rx.Track) {
			cond := false
			if n.When != nil {
				cond = n.When(t)
			}
			if hasBranch && cond == lastCond {
				return
			}
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			lastCond = cond
			hasBranch = true

			var childCtx context.Context
			if parentOwner != nil {
				branchOwner = parentOwner.NewChild()
				childCtx = rx.WithOwner(ctx, branchOwner)
			} else {
				childCtx, branchOwner = rx.NewRootContext(ctx)
			}
			stage := newAnchorNode()
			if cond && n.Then != nil {
				d.mountNode(childCtx, stage, n.Then(childCtx))
			} else if !cond && n.Otherwise != nil {
				d.mountNode(childCtx, stage, n.Otherwise(childCtx))
			}
			d.commitStage(anchor, stage)
		})

	case *view.SwitchNode:
		if n == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)

		parentOwner, _ := rx.OwnerFromContext(ctx)
		if n.Outlet && n.OnOutletMount != nil {
			if cleanup := n.OnOutletMount(); cleanup != nil && parentOwner != nil {
				parentOwner.OnCleanup(cleanup)
			}
		}
		var (
			branchOwner *rx.Owner
			hasBranch   bool
			lastIdx     int
		)
		rx.WatchSync(ctx, func(t *rx.Track) {
			if n.Eval == nil {
				return
			}
			idx, renderFn := n.Eval(t)
			if hasBranch && idx == lastIdx {
				return
			}
			if branchOwner != nil {
				branchOwner.Dispose()
				branchOwner = nil
			}
			lastIdx = idx
			hasBranch = true

			stage := newAnchorNode()
			if renderFn != nil {
				var childCtx context.Context
				if parentOwner != nil {
					branchOwner = parentOwner.NewChild()
					childCtx = rx.WithOwner(ctx, branchOwner)
				} else {
					childCtx, branchOwner = rx.NewRootContext(ctx)
				}
				if n.Outlet && n.OutletBranchContext != nil {
					childCtx = n.OutletBranchContext(childCtx)
				}
				d.mountNode(childCtx, stage, renderFn(childCtx))
			}
			d.commitStage(anchor, stage)
		})

	case *view.ForNode:
		if n == nil {
			return
		}
		d.mountFor(ctx, parent, n)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)
		awaitID := d.nextID.Add(1)
		tracker, _ := ctx.Value(suspenseCtxKey{}).(*suspenseTracker)
		owner, _ := rx.OwnerFromContext(ctx)
		if owner != nil && tracker != nil {
			owner.OnCleanup(func() {
				tracker.setPending(awaitID, false)
			})
		}

		var lastReady bool
		rx.WatchSync(ctx, func(t *rx.Track) {
			ready, err, resolved := n.Poll(ctx, t)
			if err != nil {
				if tracker != nil {
					tracker.setPending(awaitID, false)
				}
				if owner != nil {
					owner.ReportError(err)
				}
				return
			}
			if ready {
				if !lastReady {
					lastReady = true
					stage := newAnchorNode()
					d.mountNode(ctx, stage, resolved)
					d.commitStage(anchor, stage)
				}
				if tracker != nil {
					tracker.setPending(awaitID, false)
				}
				return
			}
			lastReady = false
			d.clearChildren(anchor)
			if tracker != nil {
				tracker.setPending(awaitID, true)
			}
		})

	case *view.SuspenseNode:
		if n == nil {
			return
		}
		anchor := newAnchorNode()
		d.appendChild(parent, anchor)

		childHost := newAnchorNode()
		fallbackHost := newAnchorNode()

		if n.Fallback != nil {
			d.mountNode(ctx, fallbackHost, n.Fallback)
		}

		tracker := &suspenseTracker{}
		tracker.onReady = func(hasPending bool) {
			if hasPending {
				d.setChildren(anchor, []*domNode{fallbackHost})
			} else {
				d.setChildren(anchor, []*domNode{childHost})
			}
		}
		susCtx := context.WithValue(ctx, suspenseCtxKey{}, tracker)
		if n.Child != nil {
			d.mountNode(susCtx, childHost, n.Child(susCtx))
		}
		tracker.mu.Lock()
		hasPending := len(tracker.pending) > 0
		tracker.mu.Unlock()
		if hasPending {
			d.setChildren(anchor, []*domNode{fallbackHost})
		} else {
			d.setChildren(anchor, []*domNode{childHost})
		}

	case *view.ErrorBoundaryNode:
		if n == nil {
			return
		}
		d.mountErrorBoundary(ctx, parent, n)

	case *view.PortalNode:
		if n == nil {
			return
		}
		target := d.portalTarget(parent, n.TargetSelector)
		d.appendChild(parent, newAnchorNode())
		if n.Child != nil {
			stage := newAnchorNode()
			d.mountNode(ctx, stage, n.Child(ctx))
			d.appendChild(target, stage)
			// The content is not inside the part that drew it, so it has to leave on its own.
			if owner, ok := rx.OwnerFromContext(ctx); ok {
				owner.OnCleanup(func() { d.removeNode(stage) })
			}
		}

	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		el := &domNode{
			kind: kindElement,
			tag:  "div",
			attrs: map[string]string{
				"id":                  n.ID,
				"data-fw-portal-slot": n.ID,
			},
		}
		d.appendChild(parent, el)
	}
}

func (d *TestDOM) mountErrorBoundary(ctx context.Context, parent *domNode, n *view.ErrorBoundaryNode) {
	anchor := newAnchorNode()
	d.appendChild(parent, anchor)

	parentOwner, _ := rx.OwnerFromContext(ctx)
	var (
		ownerMu     sync.Mutex
		activeOwner *rx.Owner
		attemptSeq  atomic.Uint64
	)

	var mountChild func()
	showFallback := func(seq uint64, err error) {
		ownerMu.Lock()
		if attemptSeq.Load() != seq {
			ownerMu.Unlock()
			return
		}
		prev := activeOwner
		var fbCtx context.Context
		if parentOwner != nil {
			activeOwner = parentOwner.NewChild()
			fbCtx = rx.WithOwner(ctx, activeOwner)
		} else {
			fbCtx, activeOwner = rx.NewRootContext(ctx)
		}
		ownerMu.Unlock()

		if prev != nil {
			prev.Dispose()
		}

		// Stage the entire fallback subtree off-tree so concurrent TestDOM
		// readers never observe the fallback root before its children and
		// synchronous text bindings are populated.
		rx.Batch(fbCtx, func() {
			stage := newAnchorNode()
			if n.Fallback != nil {
				d.mountNode(fbCtx, stage, n.Fallback(err, func() {
					mountChild()
				}))
			}
			d.commitStageIf(anchor, stage, func() bool {
				return attemptSeq.Load() == seq
			})
		})
	}

	mountChild = func() {
		ownerMu.Lock()
		seq := attemptSeq.Add(1)
		prev := activeOwner
		var childCtx context.Context
		if parentOwner != nil {
			activeOwner = parentOwner.NewChild()
			childCtx = rx.WithOwner(ctx, activeOwner)
		} else {
			childCtx, activeOwner = rx.NewRootContext(ctx)
		}
		curOwner := activeOwner
		ownerMu.Unlock()

		if prev != nil {
			prev.Dispose()
		}

		var errHandled atomic.Bool
		curOwner.SetErrorHandler(func(err error) bool {
			if !errHandled.CompareAndSwap(false, true) {
				return true
			}
			showFallback(seq, err)
			return true
		})

		stage := newAnchorNode()
		var panicErr error
		rx.Batch(childCtx, func() {
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						panicErr = &app.PanicError{Value: rec}
					}
				}()
				if n.Child != nil {
					d.mountNode(childCtx, stage, n.Child(childCtx))
				}
			}()
			if panicErr != nil {
				if errHandled.CompareAndSwap(false, true) {
					showFallback(seq, panicErr)
				}
				return
			}
			if !errHandled.Load() {
				d.commitStageIf(anchor, stage, func() bool {
					return !errHandled.Load() && attemptSeq.Load() == seq
				})
			}
		})
	}

	mountChild()
}
