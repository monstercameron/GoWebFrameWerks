//go:build js && wasm

package app

import (
	"context"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var devOwnerDOMSeq atomic.Uint64

func registerDevOwnerDOM(owner *rx.Owner, domNode js.Value, tag string) {
	if !devhook.Enabled || owner == nil || tag == "" || jsNil(domNode) {
		return
	}
	id := devOwnerDOMSeq.Add(1) + 1
	devhook.RegisterOwnerDOM(domNode, devhook.OwnerMeta{
		ID:   id,
		Name: "<" + tag + ">",
	})
	owner.OnCleanup(func() {
		devhook.UnregisterOwnerDOM(domNode)
	})
}

func notifyDevDOMUpdate(el js.Value, label string) {
	if !devhook.Enabled || jsNil(el) {
		return
	}
	if el.Get("nodeType").Int() == 3 {
		el = el.Get("parentElement")
		if jsNil(el) {
			return
		}
	}
	devhook.NotifyDOMUpdate(el, label)
}

// Control flow implementations: CondNode, SwitchNode, ErrorBoundaryNode, SuspenseNode, AwaitNode, PortalNode

var suspenseTrackerKey = rx.NewKey[*suspenseTracker]()

// Keyed h.For Reconciler with 4 Fast Paths + O(N log N) LIS

// Fast HTML escaping & integer formatting helpers (zero fmt/html overhead)

func watchSafe(ctx context.Context, rt *wasmRuntime, fn func(t *rx.Track)) {
	owner, _ := rx.OwnerFromContext(ctx)
	rx.WatchSync(ctx, func(t *rx.Track) {
		defer func() {
			if r := recover(); r != nil {
				pe := recoverToPanicError(r)
				if owner != nil && owner.ReportError(pe) {
					return
				}
				rt.reportError(ctx, pe)
			}
		}()
		fn(t)
	})
}

// retagOwnerDOM makes the data-fw-owner attribute of a hydrated element carry
// the client-side component ID. The server renders its own owner IDs into the
// HTML, which mean nothing to the page; the component inspector finds a
// component's elements by the client ID. Without -tags fwdev it does nothing.
func retagOwnerDOM(el *view.ElementNode, dom js.Value) {
	if !devhook.Enabled || el == nil || jsNil(dom) {
		return
	}
	for _, it := range el.Items {
		a, ok := it.(view.Attr)
		if !ok || a.Name != devcomp.OwnerAttr {
			continue
		}
		if jsString(dom.Call("getAttribute", a.Name)) != a.Value {
			dom.Call("setAttribute", a.Name, a.Value)
		}
		return
	}
}
