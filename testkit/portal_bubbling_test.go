//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// Portal Event Bubbling Specification (CMP-12):
//
// GoWebFrameWerks uses native physical DOM event delegation (walking parentNode
// from event.target up to document), NOT React-style synthetic virtual-tree
// bubbling:
//  1. Events fired inside h.Portal("#slot", ...) bubble along the physical DOM
//     ancestors of #slot (portal button -> #slot -> #slot's DOM ancestors), and
//     do NOT bubble to the logical component parent where h.Portal was declared.
//  2. Calling ev.StopPropagation() inside a portal prevents bubbling to #slot
//     and its physical DOM ancestors.
//  3. Reactive context (rx.Provide/rx.Use) and rx.Owner lifetime/cleanup follow
//     the logical component tree across the portal boundary.
//  4. Both CSR mount and SSR+Hydration preserve identical bubbling semantics.
func TestPortalEventBubblingSpecification(t *testing.T) {
	runCase := func(t *testing.T, hydrate bool) {
		var (
			order           []string
			logicalClicks   int
			slotWrapClicks  int
			portalCleanedUp bool
			portalRoutePath string
			stopPropagation bool
		)
		showPortal := rx.New(true)

		renderPage := func(_ context.Context) h.Node {
			slotWrapper := h.Div(
				h.TestID("slot-wrapper"),
				h.On("click", func(h.Event) {
					slotWrapClicks++
					order = append(order, "slot-wrapper")
				}),
				app.PortalSlot("modal-slot"),
			)
			logicalParent := h.Div(
				h.TestID("logical-parent"),
				h.On("click", func(h.Event) {
					logicalClicks++
					order = append(order, "logical-parent")
				}),
				h.If(showPortal.Get, func(_ context.Context) h.Node {
					return h.Portal("#modal-slot", func(pCtx context.Context) h.Node {
						if rc := router.From(pCtx); rc != nil {
							portalRoutePath = rc.Path(rx.Untracked())
						}
						if o, ok := rx.OwnerFromContext(pCtx); ok && o != nil {
							o.OnCleanup(func() { portalCleanedUp = true })
						}
						return h.Div(
							h.TestID("portal-dialog"),
							h.On("click", func(h.Event) {
								order = append(order, "portal-dialog")
							}),
							h.Button(
								h.TestID("portal-btn"),
								h.On("click", func(ev h.Event) {
									order = append(order, "portal-btn")
									if stopPropagation {
										ev.StopPropagation()
									}
								}),
								h.T("Confirm"),
							),
						)
					})
				}),
			)
			if hydrate {
				// In single-tree SSR, PortalSlot follows Portal so buffered portal HTML flushes into the slot.
				return h.Div(h.TestID("app-root"), logicalParent, slotWrapper)
			}
			// In CSR testkit.Mount, the target slot exists before Portal resolves #modal-slot.
			return h.Div(h.TestID("app-root"), slotWrapper, logicalParent)
		}

		var dom *testkit.TestDOM
		var flush func()
		var assertNoLeaks func()
		if hydrate {
			mux := router.New()
			mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
				return renderPage(ctx)
			})
			env := testkit.New(t, testkit.WithApp(app.New(mux)))
			dom = env.HydrateSSR("/")
			flush = env.Flush
			assertNoLeaks = env.AssertNoLeaks
			if portalRoutePath != "/" {
				t.Fatalf("router.From(pCtx).Path = %q, want %q", portalRoutePath, "/")
			}
		} else {
			dom = testkit.Mount(t, renderPage)
			flush = dom.Flush
			assertNoLeaks = func() {}
		}

		// 1. Click inside portal bubbles along physical DOM ancestors only.
		dom.ByTestID("portal-btn").Click()
		wantOrder := []string{"portal-btn", "portal-dialog", "slot-wrapper"}
		if len(order) != len(wantOrder) {
			t.Fatalf("bubble order = %v, want %v", order, wantOrder)
		}
		for i := range wantOrder {
			if order[i] != wantOrder[i] {
				t.Fatalf("bubble order[%d] = %q, want %q (full=%v)", i, order[i], wantOrder[i], order)
			}
		}
		if logicalClicks != 0 {
			t.Fatalf("logical parent click count = %d, want 0 (events follow physical DOM, not logical tree)", logicalClicks)
		}
		if slotWrapClicks != 1 {
			t.Fatalf("physical slot-wrapper click count = %d, want 1", slotWrapClicks)
		}

		// 2. StopPropagation inside portal halts bubbling before portal-dialog and slot-wrapper.
		order = nil
		stopPropagation = true
		dom.ByTestID("portal-btn").Click()
		if len(order) != 1 || order[0] != "portal-btn" {
			t.Fatalf("StopPropagation order = %v, want [portal-btn]", order)
		}
		if slotWrapClicks != 1 || logicalClicks != 0 {
			t.Fatalf("StopPropagation leaked: slotWrapClicks=%d logicalClicks=%d", slotWrapClicks, logicalClicks)
		}

		// 3. Unmounting the logical parent branch disposes the portal's Owner cleanup.
		showPortal.Set(false)
		flush()
		if !portalCleanedUp {
			t.Fatal("expected portal child rx.Owner cleanup to run when logical parent unmounts")
		}

		assertNoLeaks()
	}

	t.Run("CSR", func(t *testing.T) { runCase(t, false) })
	t.Run("SSRHydrate", func(t *testing.T) { runCase(t, true) })
}
