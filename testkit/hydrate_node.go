//go:build !js || !wasm

package testkit

import (
	"context"

	"fmt"

	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func (hy *hydrator) hydrateNode(ctx context.Context, parent *domNode, cur *childCursor, node h.Node) {
	if node == nil {
		return
	}
	switch n := node.(type) {
	case view.NoneNode, *view.NoneNode:
		return

	case view.TextNode, *view.TextNode:
		// Static text already rendered in SSR.
		return

	case view.RawHTMLNode:
		cur.skipRawHTML(n.HTML)
		return

	case *view.RawHTMLNode:
		if n != nil {
			cur.skipRawHTML(n.HTML)
		}
		return

	case *view.BindTextNode:
		if n == nil {
			return
		}
		if hy.inRawText {
			if n.Eval != nil {
				expected := n.Eval(rx.Untracked())
				actual := nodeText(parent)
				if actual != expected {
					hy.mismatch(fmt.Sprintf("raw text mismatch in <%s>: ssr=%q client=%q", parent.tag, actual, expected))
					if hy.recoverMismatch {
						hy.dom.setChildren(parent, []*domNode{{kind: kindText, text: expected}})
					}
				}
				rx.WatchSync(ctx, func(t *rx.Track) {
					val := n.Eval(t)
					hy.dom.mu.Lock()
					for _, old := range parent.children {
						old.parent = nil
					}
					parent.children = []*domNode{{kind: kindText, text: val, parent: parent}}
					if parent.tag == "textarea" {
						parent.value = val
						parent.hasValue = true
					}
					hy.dom.mu.Unlock()
				})
			}
			return
		}
		scope := hy.nextScope()
		tn := hy.bindSlot(scope)
		if tn == nil {
			hy.mismatch("missing text hydration markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		if n.Eval != nil {
			expected := n.Eval(rx.Untracked())
			if tn.text != expected {
				hy.mismatch(fmt.Sprintf("text mismatch at scope %s: ssr=%q client=%q", scope, tn.text, expected))
				if hy.recoverMismatch {
					tn.text = expected
				}
			}
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := n.Eval(t)
				hy.dom.mu.Lock()
				tn.text = val
				hy.dom.mu.Unlock()
			})
		}

	case *view.BindIntNode:
		if n == nil {
			return
		}
		if hy.inRawText {
			if n.Eval != nil {
				expected := strconv.Itoa(n.Eval(rx.Untracked()))
				actual := nodeText(parent)
				if actual != expected {
					hy.mismatch(fmt.Sprintf("raw int mismatch in <%s>: ssr=%q client=%q", parent.tag, actual, expected))
					if hy.recoverMismatch {
						hy.dom.setChildren(parent, []*domNode{{kind: kindText, text: expected}})
					}
				}
				rx.WatchSync(ctx, func(t *rx.Track) {
					val := strconv.Itoa(n.Eval(t))
					hy.dom.mu.Lock()
					for _, old := range parent.children {
						old.parent = nil
					}
					parent.children = []*domNode{{kind: kindText, text: val, parent: parent}}
					if parent.tag == "textarea" {
						parent.value = val
						parent.hasValue = true
					}
					hy.dom.mu.Unlock()
				})
			}
			return
		}
		scope := hy.nextScope()
		tn := hy.bindSlot(scope)
		if tn == nil {
			hy.mismatch("missing int hydration markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		if n.Eval != nil {
			expected := strconv.Itoa(n.Eval(rx.Untracked()))
			if tn.text != expected {
				hy.mismatch(fmt.Sprintf("int mismatch at scope %s: ssr=%q client=%q", scope, tn.text, expected))
				if hy.recoverMismatch {
					tn.text = expected
				}
			}
			rx.WatchSync(ctx, func(t *rx.Track) {
				val := strconv.Itoa(n.Eval(t))
				hy.dom.mu.Lock()
				tn.text = val
				hy.dom.mu.Unlock()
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
			if hy.dom.mountFragmentItem(ctx, item) {
				continue
			}
			if child, ok := item.(view.Node); ok {
				hy.hydrateNode(ctx, parent, cur, child)
			}
		}

	case *view.ElementNode:
		if n == nil || n.Tag == "" {
			return
		}
		hy.hydrateElement(ctx, parent, cur, n)

	case *view.CondNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing CondNode markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		hy.hydrateCond(ctx, scope, openM, closeM, n)
		cur.advancePast(closeM)

	case *view.SwitchNode:
		if n == nil {
			return
		}
		if n.Outlet {
			openM, closeM := findOutletMarkerPair(cur)
			if openM == nil || closeM == nil || openM.parent != closeM.parent {
				hy.mismatch("missing layout outlet markers")
				if hy.recoverMismatch {
					hy.dom.mountNode(ctx, parent, n)
				}
				return
			}
			hy.hydrateOutlet(ctx, openM, closeM, n)
			cur.advancePast(closeM)
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing SwitchNode markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		hy.hydrateSwitch(ctx, scope, openM, closeM, n)
		cur.advancePast(closeM)

	case *view.ForNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers[scope]
		closeM := hy.idx.closeMarkers[scope]
		if openM == nil || closeM == nil || openM.parent != closeM.parent {
			hy.mismatch("missing ForNode markers at scope " + scope)
			if hy.recoverMismatch {
				hy.dom.mountNode(ctx, parent, n)
			}
			return
		}
		hy.hydrateFor(ctx, scope, openM, closeM, n)
		cur.advancePast(closeM)

	case *view.ErrorBoundaryNode:
		if n == nil {
			return
		}
		hy.hydrateErrorBoundary(ctx, parent, cur, n)

	case *view.SuspenseNode:
		if n == nil {
			return
		}
		scope := hy.nextScope()
		openM := hy.idx.openMarkers["sus:"+scope]
		closeM := hy.idx.closeMarkers["$sus:"+scope]
		sub := hy.fork(scope)
		if n.Child != nil {
			if openM != nil && closeM != nil && openM.parent == closeM.parent {
				sub.hydrateNode(ctx, openM.parent, newCursorBetween(openM, closeM), n.Child(ctx))
				cur.advancePast(closeM)
			} else {
				sub.hydrateNode(ctx, parent, cur, n.Child(ctx))
			}
		}
		hy.mergeWarns(sub)

	case *view.AwaitNode:
		if n == nil || n.Poll == nil {
			return
		}
		hy.hydrateAwait(ctx, parent, cur, n)

	case *view.PortalNode:
		if n == nil {
			return
		}
		hy.hydratePortal(ctx, n)

	case *view.PortalSlotNode:
		if n == nil || n.ID == "" {
			return
		}
		if slotEl := hy.dom.findByID(n.ID); slotEl != nil {
			cur.advancePast(slotEl)
		}
	}
}
