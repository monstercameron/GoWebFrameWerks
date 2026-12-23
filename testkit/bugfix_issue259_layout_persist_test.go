//go:build !js || !wasm

package testkit

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBugfixIssue259PersistentLayoutAcrossSiblingsAndNesting(t *testing.T) {
	var (
		shellBuilds    int
		settingsBuilds int
		billingBuilds  int
		shellEffects   int
		shellDisposed  int
		innerDisposed  int
		shellShortcuts int
		pageAShortcuts int
		pageBShortcuts int
		shellCount     = rx.New(0)
	)

	var (
		shellOwner    *rx.Owner
		settingsOwner *rx.Owner
		events        []string
	)

	shell := func(ctx context.Context, rc *router.Context, outlet h.Node) h.Node {
		shellBuilds++
		shellOwner, _ = rx.OwnerFromContext(ctx)
		rx.OnCleanup(ctx, func() {
			shellDisposed++
			events = append(events, "-shell")
		})
		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
			_ = shellCount.Get(tr)
			shellEffects++
		})
		return h.Div(
			h.ID("shell"),
			head.TitleTemplate("%s | App"),
			head.Meta("shell-meta", "keep-me"),
			h.Shortcut("Ctrl+K", func(h.Event) { shellShortcuts++ }),
			h.Div(h.ID("shell-count"), h.Text(func(tr *rx.Track) string {
				if shellCount.Get(tr) > 0 {
					return "updated"
				}
				return "init"
			})),
			h.Div(h.ID("active-path"), h.Text(func(tr *rx.Track) string { return rc.Path(tr) })),
			h.Div(h.Attr("data-fw-a11y-live", "polite"), h.ID("live")),
			outlet,
		)
	}

	settingsLayout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		settingsBuilds++
		settingsOwner, _ = rx.OwnerFromContext(ctx)
		rx.OnCleanup(ctx, func() {
			innerDisposed++
			events = append(events, "-settings")
		})
		return h.Section(h.ID("settings"), outlet)
	}

	billingLayout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		billingBuilds++
		rx.OnCleanup(ctx, func() {
			events = append(events, "-billing")
		})
		return h.Section(h.ID("billing"), outlet)
	}

	mux := router.New(router.WithA11yFocus())
	mux.Layout(shell, func(r *router.Mux) {
		r.Layout(settingsLayout, func(r *router.Mux) {
			r.Handle("/settings/profile", func(ctx context.Context, _ *router.Context) h.Node {
				rx.OnCleanup(ctx, func() { events = append(events, "-profile") })
				return h.Main(
					head.Title("Profile"),
					head.Meta("page-meta", "profile"),
					h.Shortcut("Ctrl+S", func(h.Event) { pageAShortcuts++ }),
					h.H1(h.T("Profile")),
				)
			})
			r.Handle("/settings/security", func(ctx context.Context, _ *router.Context) h.Node {
				rx.OnCleanup(ctx, func() { events = append(events, "-security") })
				return h.Main(
					head.Title("Security"),
					h.Shortcut("Ctrl+S", func(h.Event) { pageBShortcuts++ }),
					h.H1(h.T("Security")),
				)
			})
		})
		r.Layout(billingLayout, func(r *router.Mux) {
			r.Handle("/billing/invoices", func(_ context.Context, _ *router.Context) h.Node {
				return h.Main(head.Title("Invoices"), h.H1(h.T("Invoices")))
			})
		})
		r.Handle("/p/{slug}", func(_ context.Context, rc *router.Context) h.Node {
			return h.Main(
				head.Title("Post"),
				h.H1(h.ID("slug"), h.Text(func(tr *rx.Track) string { return rc.PathValue(tr, "slug") })),
			)
		})
	})
	mux.Handle("/bare", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(head.Title("Bare"), h.H1(h.T("Bare")))
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/settings/profile"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	initialShellNode := dom.QueryAll("#shell")[0].node
	initialSettingsNode := dom.QueryAll("#settings")[0].node
	initialShellOwner := shellOwner
	initialSettingsOwner := settingsOwner

	if shellBuilds != 1 || settingsBuilds != 1 {
		t.Fatalf("initial builds: shell=%d settings=%d, want 1,1", shellBuilds, settingsBuilds)
	}
	if got := dom.Title(); got != "Profile | App" {
		t.Fatalf("initial title = %q, want %q", got, "Profile | App")
	}
	if got := dom.meta["shell-meta"]; got != "keep-me" {
		t.Fatalf("initial shell-meta = %q, want keep-me", got)
	}

	// Sibling navigation inside same nested layout chain: neither layout rebuilds,
	// DOM nodes and owners stay identical, reactive state/effects stay live,
	// old page head meta is cleared while shell meta/template persist,
	// and WithA11yFocus updates the polite live region.
	shellCount.Set(1)
	dom.Flush()
	dom.Router().Navigate("/settings/security")
	dom.Flush()

	if shellBuilds != 1 || settingsBuilds != 1 {
		t.Fatalf("sibling nav rebuilt layout: shell=%d settings=%d, want 1,1", shellBuilds, settingsBuilds)
	}
	if dom.QueryAll("#shell")[0].node != initialShellNode {
		t.Fatalf("shell DOM node was replaced on sibling navigation")
	}
	if dom.QueryAll("#settings")[0].node != initialSettingsNode {
		t.Fatalf("settings DOM node was replaced on sibling navigation")
	}
	if shellOwner != initialShellOwner || shellOwner.Disposed() {
		t.Fatalf("shell owner changed or disposed on sibling navigation")
	}
	if settingsOwner != initialSettingsOwner || settingsOwner.Disposed() {
		t.Fatalf("settings owner changed or disposed on sibling navigation")
	}
	if got := dom.QueryAll("#shell-count")[0].Text(); got != "updated" {
		t.Fatalf("shell reactive state = %q, want updated", got)
	}
	if got := dom.QueryAll("#active-path")[0].Text(); got != "/settings/security" {
		t.Fatalf("active-path = %q, want /settings/security", got)
	}
	if got := dom.Title(); got != "Security | App" {
		t.Fatalf("sibling title = %q, want %q", got, "Security | App")
	}
	if got := dom.meta["shell-meta"]; got != "keep-me" {
		t.Fatalf("shell-meta was lost on sibling navigation: got %q", got)
	}
	if _, exists := dom.meta["page-meta"]; exists {
		t.Fatalf("old page-meta leaked across sibling navigation")
	}
	if got := dom.QueryAll("#live")[0].Text(); got != "Security | App" {
		t.Fatalf("a11y live region = %q, want %q", got, "Security | App")
	}
	if !slices.Contains(events, "-profile") {
		t.Fatalf("old profile page was not disposed; events=%v", events)
	}

	// Shortcuts: shell + new page active; old page shortcut gone.
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "k", CtrlKey: true})
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "s", CtrlKey: true})
	if shellShortcuts != 1 || pageAShortcuts != 0 || pageBShortcuts != 1 {
		t.Fatalf("shortcuts: shell=%d pageA=%d pageB=%d, want 1,0,1", shellShortcuts, pageAShortcuts, pageBShortcuts)
	}

	// Switch inner layout group: shell stays mounted, settings disposes, billing mounts.
	dom.Router().Navigate("/billing/invoices")
	dom.Flush()
	if shellBuilds != 1 || billingBuilds != 1 || innerDisposed != 1 {
		t.Fatalf("group switch: shellBuilds=%d billingBuilds=%d innerDisposed=%d, want 1,1,1", shellBuilds, billingBuilds, innerDisposed)
	}
	if dom.QueryAll("#shell")[0].node != initialShellNode {
		t.Fatalf("shell DOM node was replaced when switching inner layout")
	}
	if !settingsOwner.Disposed() {
		t.Fatalf("settings owner was not disposed when switching inner layout")
	}

	// Parameterised child route inside persistent layout extracts updated PathValue.
	dom.Router().Navigate("/p/hello")
	dom.Flush()
	if got := dom.QueryAll("#slug")[0].Text(); got != "hello" {
		t.Fatalf("slug = %q, want hello", got)
	}
	dom.Router().Navigate("/p/world")
	dom.Flush()
	if got := dom.QueryAll("#slug")[0].Text(); got != "world" {
		t.Fatalf("slug = %q, want world", got)
	}
	if shellBuilds != 1 || dom.QueryAll("#shell")[0].node != initialShellNode {
		t.Fatalf("param nav rebuilt shell: builds=%d", shellBuilds)
	}

	// Leaving all layouts disposes shell and removes its shortcut listener.
	dom.Router().Navigate("/bare")
	dom.Flush()
	if shellDisposed != 1 || !shellOwner.Disposed() {
		t.Fatalf("leaving layout did not dispose shell: disposed=%d", shellDisposed)
	}
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "k", CtrlKey: true})
	if shellShortcuts != 1 {
		t.Fatalf("shell shortcut fired after leaving layout: count=%d", shellShortcuts)
	}
	if got := dom.Title(); got != "Bare" {
		t.Fatalf("bare title = %q, want Bare (shell titleTemplate cleared)", got)
	}
}

func TestBugfixIssue259KeepAliveInactiveShortcutAndReuseFocus(t *testing.T) {
	var (
		kaShortcuts int
		pageCount   int
	)
	mux := router.New(router.WithA11yFocus())
	mux.Handle("/items/{id}", func(_ context.Context, rc *router.Context) h.Node {
		pageCount++
		return h.Main(
			head.Title("Item"),
			h.Div(h.Attr("data-fw-a11y-live", "polite"), h.ID("live")),
			h.Shortcut("Ctrl+J", func(h.Event) { kaShortcuts++ }),
			h.H1(h.ID("item-id"), h.Text(func(tr *rx.Track) string { return rc.PathValue(tr, "id") })),
		)
	}, router.KeepAlive())
	mux.Handle("/other", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(head.Title("Other"), h.H1(h.T("Other")))
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/items/1"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	// Active KeepAlive shortcut works.
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "j", CtrlKey: true})
	if kaShortcuts != 1 {
		t.Fatalf("active KeepAlive shortcut count = %d, want 1", kaShortcuts)
	}

	// Same-pattern KeepAlive reuse keeps page mounted and runs WithA11yFocus announcement.
	dom.Router().Navigate("/items/2")
	dom.Flush()
	if pageCount != 1 {
		t.Fatalf("KeepAlive remounted on param change: pageCount=%d, want 1", pageCount)
	}
	if got := dom.QueryAll("#live")[0].Text(); got != "Item" {
		t.Fatalf("WithA11yFocus live region after KeepAlive reuse = %q, want %q", got, "Item")
	}

	// Leaving KeepAlive route suppresses its background shortcut listener.
	dom.Router().Navigate("/other")
	dom.Flush()
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "j", CtrlKey: true})
	if kaShortcuts != 1 {
		t.Fatalf("inactive KeepAlive shortcut fired in background: count=%d, want 1", kaShortcuts)
	}

	// Revisiting KeepAlive route re-enables its shortcut listener without remounting.
	dom.Router().Navigate("/items/3")
	dom.Flush()
	if pageCount != 1 {
		t.Fatalf("KeepAlive remounted on revisit: pageCount=%d, want 1", pageCount)
	}
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "j", CtrlKey: true})
	if kaShortcuts != 2 {
		t.Fatalf("reactivated KeepAlive shortcut count = %d, want 2", kaShortcuts)
	}
}

func TestBugfixIssue259ErrorPanicLoaderAndNotFoundInSharedLayout(t *testing.T) {
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(h.ID("shell"), outlet)
	}

	mux := router.New()
	mux.ErrorPage(func(_ context.Context, _ *router.Context, err error) h.Node {
		return h.Main(h.ID("err-view"), h.T("ERR:"+err.Error()))
	})
	mux.NotFound(func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("nf-view"), h.T("NOT_FOUND"))
	})
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-a"), h.T("PAGE_A"))
		})
		r.Handle("/panic", func(_ context.Context, _ *router.Context) h.Node {
			panic(errors.New("boom"))
		})
		r.Handle("/loader-err", router.Loaded(
			func(_ context.Context, _ *router.Context) (string, error) {
				return "", errors.New("load-fail")
			},
			func(_ context.Context, _ *router.Context, _ rx.Read[string]) h.Node {
				return h.Main(h.ID("never"), h.T("NEVER"))
			},
		))
		r.Handle("/trigger-nf", func(ctx context.Context, _ *router.Context) h.Node {
			router.TriggerNotFound(ctx)
			return h.Main(h.ID("never-nf"), h.T("NEVER_NF"))
		})
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/a"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	// 1. Panicking page inside shared layout renders error view and records history (Back returns to /a).
	dom.Router().Navigate("/panic")
	dom.Flush()
	if got := dom.QueryAll("#err-view"); len(got) != 1 || got[0].Text() != "ERR:boom" {
		t.Fatalf("after /panic: #err-view=%v, want ERR:boom", got)
	}
	dom.Router().Back()
	dom.Flush()
	if got := dom.Router().Path(rx.Untracked()); got != "/a" {
		t.Fatalf("after Back from /panic: path=%q, want /a", got)
	}
	if got := dom.QueryAll("#page-a"); len(got) != 1 {
		t.Fatalf("after Back from /panic: #page-a missing")
	}

	// 2. Loader error inside shared layout renders error view cleanly.
	dom.Router().Navigate("/loader-err")
	dom.Flush()
	if got := dom.QueryAll("#err-view"); len(got) != 1 || got[0].Text() != "ERR:load-fail" {
		t.Fatalf("after /loader-err: #err-view=%v, want ERR:load-fail", got)
	}
	dom.Router().Back()
	dom.Flush()
	if got := dom.QueryAll("#page-a"); len(got) != 1 {
		t.Fatalf("after Back from /loader-err: #page-a missing")
	}

	// 3. TriggerNotFound inside shared layout renders not-found view cleanly.
	dom.Router().Navigate("/trigger-nf")
	dom.Flush()
	if got := dom.QueryAll("#nf-view"); len(got) != 1 || got[0].Text() != "NOT_FOUND" {
		t.Fatalf("after /trigger-nf: #nf-view=%v, want NOT_FOUND", got)
	}
	dom.Router().Back()
	dom.Flush()
	if got := dom.QueryAll("#page-a"); len(got) != 1 {
		t.Fatalf("after Back from /trigger-nf: #page-a missing")
	}
}

func TestBugfixIssue259ModalRouteWithSharedAndModalLayouts(t *testing.T) {
	var (
		liveShell       int
		liveModalLayout int
		shellBuilds     int
	)
	shell := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		shellBuilds++
		liveShell++
		rx.OnCleanup(ctx, func() { liveShell-- })
		return h.Div(h.ID("shell"), outlet)
	}
	modalLayout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		liveModalLayout++
		rx.OnCleanup(ctx, func() { liveModalLayout-- })
		return h.Section(h.ID("modal-layout"), outlet)
	}

	mux := router.New()
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-a"), h.T("A"))
		})
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-b"), h.T("B"))
		})
		r.Handle("/c", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-c"), h.T("C"))
		})
	})
	mux.Layout(modalLayout, func(r *router.Mux) {
		r.Handle("/modal", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.ID("modal-body"), h.T("MODAL"))
		}, router.AsModalFrom("/a", "/b"))
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/a"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	// Sibling navigation under the layout before opening modal must preserve the layout in background.
	dom.Router().Navigate("/b")
	dom.Flush()
	if liveShell != 1 || shellBuilds != 1 {
		t.Fatalf("after /b: liveShell=%d shellBuilds=%d, want 1,1", liveShell, shellBuilds)
	}

	// Open and dismiss 4 cycles: overlay disappears, background layout stays intact, zero leaked layouts.
	for i := 0; i < 4; i++ {
		dom.Router().Navigate("/modal")
		dom.Flush()
		if len(dom.QueryAll(`[role="dialog"]`)) != 1 {
			t.Fatalf("cycle %d: dialog overlay missing", i)
		}
		if len(dom.QueryAll("#shell")) != 1 || len(dom.QueryAll("#page-b")) != 1 {
			t.Fatalf("cycle %d: background lost layout or page-b", i)
		}
		if liveShell != 1 || liveModalLayout != 1 {
			t.Fatalf("cycle %d open: liveShell=%d liveModalLayout=%d, want 1,1", i, liveShell, liveModalLayout)
		}
		dom.Router().DismissModal()
		dom.Flush()
		if len(dom.QueryAll(`[role="dialog"]`)) != 0 {
			t.Fatalf("cycle %d dismiss: dialog overlay stayed mounted", i)
		}
		if len(dom.QueryAll("#shell")) != 1 || len(dom.QueryAll("#page-b")) != 1 {
			t.Fatalf("cycle %d dismiss: background layout or page-b missing", i)
		}
		if liveShell != 1 || liveModalLayout != 0 {
			t.Fatalf("cycle %d dismiss: liveShell=%d liveModalLayout=%d, want 1,0", i, liveShell, liveModalLayout)
		}
	}

	// Navigating from an open modal directly to a sibling route under the layout removes the overlay.
	dom.Router().Navigate("/modal")
	dom.Flush()
	dom.Router().Navigate("/c")
	dom.Flush()
	if len(dom.QueryAll(`[role="dialog"]`)) != 0 {
		t.Fatalf("after /modal -> /c: dialog overlay stayed mounted")
	}
	if len(dom.QueryAll("#shell")) != 1 || len(dom.QueryAll("#page-c")) != 1 {
		t.Fatalf("after /modal -> /c: #shell or #page-c missing")
	}
	if liveShell != 1 || liveModalLayout != 0 {
		t.Fatalf("after /modal -> /c: liveShell=%d liveModalLayout=%d, want 1,0", liveShell, liveModalLayout)
	}
}

func TestBugfixIssue259HeadCleanupAndStackRestore(t *testing.T) {
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("shell"),
			head.Title("Default"),
			head.Meta("description", "Layout desc"),
			outlet,
		)
	}

	mux := router.New()
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(
				head.Title("Page A"),
				head.Meta("description", "Desc A"),
				head.Property("og:title", "OG A"),
				head.Canonical("https://example.com/a"),
				head.JSONLD(`{"@type":"WebPage","name":"A"}`),
				head.Alternate("fr", "https://example.com/fr/a"),
				head.Link("icon", "/favicon-a.ico"),
				head.MetaMedia("theme-color", "(prefers-color-scheme: dark)", "#111111"),
				head.Preload("/a.js", "script"),
				h.T("A"),
			)
		})
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.T("B"))
		})
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/a"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	if got := dom.Title(); got != "Page A" {
		t.Fatalf("/a title = %q, want %q", got, "Page A")
	}
	if got := dom.meta["description"]; got != "Desc A" {
		t.Fatalf("/a description = %q, want %q", got, "Desc A")
	}

	// Navigate /a -> /b (which sets no head directives):
	// layout defaults are restored and ALL of /a's extra head tags are removed.
	dom.Router().Navigate("/b")
	dom.Flush()

	if got := dom.Title(); got != "Default" {
		t.Fatalf("/b title = %q, want layout default %q", got, "Default")
	}
	if got := dom.meta["description"]; got != "Layout desc" {
		t.Fatalf("/b description = %q, want layout default %q", got, "Layout desc")
	}
	dom.mu.RLock()
	headKeys := len(dom.headStacks)
	jsonldKeys := len(dom.jsonldStacks)
	dom.mu.RUnlock()
	if headKeys != 0 {
		t.Fatalf("/b leaked headStacks keys: %d", headKeys)
	}
	if jsonldKeys != 0 {
		t.Fatalf("/b leaked jsonldStacks keys: %d", jsonldKeys)
	}
}

func TestBugfixIssue259LayoutErrorBoundaryRecoversOnSiblingNav(t *testing.T) {
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("shell"),
			h.ErrorBoundary(
				func(_ error, _ func()) h.Node {
					return h.Div(h.ID("eb-fallback"), h.T("FALLBACK"))
				},
				func(_ context.Context) h.Node {
					return outlet
				},
			),
		)
	}

	mux := router.New()
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/ok", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("ok-page"), h.T("OK"))
		})
		r.Handle("/mount-panic", func(_ context.Context, _ *router.Context) h.Node {
			return h.Div(h.If(func(_ *rx.Track) bool { return true }, func(_ context.Context) h.Node {
				panic("mount-boom")
			}))
		})
		r.Handle("/healthy", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("healthy-page"), h.T("HEALTHY"))
		})
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/ok"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	dom.Router().Navigate("/mount-panic")
	dom.Flush()
	if got := dom.QueryAll("#eb-fallback"); len(got) != 1 || got[0].Text() != "FALLBACK" {
		t.Fatalf("after /mount-panic: fallback missing, got=%v", got)
	}

	dom.Router().Navigate("/healthy")
	dom.Flush()
	if len(dom.QueryAll("#eb-fallback")) != 0 {
		t.Fatalf("after /healthy: stuck on ErrorBoundary FALLBACK")
	}
	if got := dom.QueryAll("#healthy-page"); len(got) != 1 || got[0].Text() != "HEALTHY" {
		t.Fatalf("after /healthy: #healthy-page missing, got=%v", got)
	}
	if len(dom.QueryAll("#shell")) != 1 {
		t.Fatalf("after /healthy: #shell missing")
	}
}

func TestBugfixIssue259LayoutShortcutStaysActiveAcrossKeepAliveSiblingNav(t *testing.T) {
	var (
		layoutCtrlK int
		pageACtrlJ  int
	)
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.ID("shell"),
			h.Shortcut("Control+k", func(h.Event) { layoutCtrlK++ }),
			outlet,
		)
	}

	mux := router.New()
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(
				h.ID("ka-a"),
				h.Shortcut("Control+j", func(h.Event) { pageACtrlJ++ }),
				h.T("A"),
			)
		}, router.KeepAlive())
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-b"), h.T("B"))
		})
	})
	mux.Handle("/bare", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("bare"), h.T("BARE"))
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/a"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	// Both layout Ctrl+K and KeepAlive page /a Ctrl+J fire on /a.
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "k", CtrlKey: true})
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "j", CtrlKey: true})
	if layoutCtrlK != 1 || pageACtrlJ != 1 {
		t.Fatalf("on /a: layoutCtrlK=%d pageACtrlJ=%d, want 1,1", layoutCtrlK, pageACtrlJ)
	}

	// After navigating /a -> /b, layout Ctrl+K still fires; KeepAlive /a Ctrl+J does NOT.
	dom.Router().Navigate("/b")
	dom.Flush()
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "k", CtrlKey: true})
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "j", CtrlKey: true})
	if layoutCtrlK != 2 || pageACtrlJ != 1 {
		t.Fatalf("on /b: layoutCtrlK=%d pageACtrlJ=%d, want 2,1", layoutCtrlK, pageACtrlJ)
	}

	// Leaving the layout to /bare stops layout Ctrl+K.
	dom.Router().Navigate("/bare")
	dom.Flush()
	dom.DispatchDocumentEvent("keydown", view.EventData{Key: "k", CtrlKey: true})
	if layoutCtrlK != 2 {
		t.Fatalf("on /bare: layoutCtrlK=%d, want 2", layoutCtrlK)
	}
}

func TestBugfixIssue259KeepAliveInsideLayoutDoesNotDoubleWrap(t *testing.T) {
	var (
		shellBuilds    int
		kaPageDisposed int
	)
	shell := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		shellBuilds++
		return h.Div(h.ID("shell"), outlet)
	}

	mux := router.New()
	mux.Layout(shell, func(r *router.Mux) {
		r.Handle("/a", func(ctx context.Context, _ *router.Context) h.Node {
			rx.OnCleanup(ctx, func() { kaPageDisposed++ })
			return h.Main(h.ID("ka-a"), h.T("A"))
		}, router.KeepAlive())
		r.Handle("/b", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.ID("page-b"), h.T("B"))
		})
	})
	mux.Handle("/bare", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("bare"), h.T("BARE"))
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/a"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	dom.Router().Navigate("/b")
	dom.Flush()
	dom.Router().Navigate("/a")
	dom.Flush()
	if got := len(dom.QueryAll("#shell")); got != 1 {
		t.Fatalf("KeepAlive reuse double-wrapped layout: #shell count=%d, want 1", got)
	}
	if shellBuilds != 1 {
		t.Fatalf("shellBuilds=%d, want 1", shellBuilds)
	}

	// Leaving the layout disposes cached KeepAlive pages inside it.
	dom.Router().Navigate("/b")
	dom.Flush()
	dom.Router().Navigate("/bare")
	dom.Flush()
	if kaPageDisposed != 1 {
		t.Fatalf("leaving layout did not dispose cached KeepAlive page: kaPageDisposed=%d, want 1", kaPageDisposed)
	}
}

func reviewPage(id string) router.PageFunc {
	return func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID(id), h.T(id))
	}
}

func reviewLayout(id string, builds, shortcuts *int) router.LayoutFunc {
	return func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		*builds++
		return h.Div(h.ID(id), h.Shortcut("Ctrl+K", func(h.Event) { *shortcuts++ }), outlet)
	}
}

func reviewHas(d *TestDOM, id string) bool {
	return len(d.QueryAll("#"+id)) > 0
}

func reviewPressCtrl(d *TestDOM, key string) {
	d.DispatchDocumentEvent("keydown", view.EventData{Key: key, CtrlKey: true})
}

func TestBugfixIssue259KeepAliveReturnDisposesStaleLayout(t *testing.T) {
	var builds, shellShortcuts int
	mux := router.New()
	mux.Handle("/", reviewPage("home"), router.KeepAlive())
	mux.Layout(reviewLayout("L0", &builds, &shellShortcuts), func(r *router.Mux) {
		r.Handle("/x", reviewPage("x"))
		r.Handle("/y", reviewPage("y"))
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	dom.Router().Navigate("/x")
	dom.Flush()
	if !reviewHas(dom, "x") || !reviewHas(dom, "L0") || builds != 1 {
		t.Fatalf("at /x: x=%v L0=%v builds=%d, want true,true,1", reviewHas(dom, "x"), reviewHas(dom, "L0"), builds)
	}
	shellShortcuts = 0
	reviewPressCtrl(dom, "k")
	if shellShortcuts != 1 {
		t.Fatalf("at /x: shell shortcut fired %d times, want 1", shellShortcuts)
	}

	// Returning to cached no-layout KeepAlive "/" must dispose L0 and clear activeLayouts.
	dom.Router().Navigate("/")
	dom.Flush()
	if !reviewHas(dom, "home") || reviewHas(dom, "L0") {
		t.Fatalf("at /: home=%v L0=%v, want true,false", reviewHas(dom, "home"), reviewHas(dom, "L0"))
	}
	shellShortcuts = 0
	reviewPressCtrl(dom, "k")
	if shellShortcuts != 0 {
		t.Fatalf("at /: stale layout shortcut fired %d times, want 0", shellShortcuts)
	}

	// Navigating back into L0 via /y must mount a fresh L0 and render /y.
	dom.Router().Navigate("/y")
	dom.Flush()
	if !reviewHas(dom, "y") || !reviewHas(dom, "L0") || builds != 2 {
		t.Fatalf("at /y: y=%v L0=%v builds=%d, want true,true,2", reviewHas(dom, "y"), reviewHas(dom, "L0"), builds)
	}
	shellShortcuts = 0
	reviewPressCtrl(dom, "k")
	if shellShortcuts != 1 {
		t.Fatalf("at /y: shell shortcut fired %d times, want 1", shellShortcuts)
	}
}

func TestBugfixIssue259KeepAliveReturnDisposesNestedLayout(t *testing.T) {
	var b0, b1, s0, s1, d1 int
	mux := router.New()
	mux.Layout(reviewLayout("L0", &b0, &s0), func(r *router.Mux) {
		r.Handle("/home", reviewPage("home"), router.KeepAlive())
		inner := reviewLayout("L1", &b1, &s1)
		r.Layout(func(ctx context.Context, rc *router.Context, o h.Node) h.Node {
			rx.OnCleanup(ctx, func() { d1++ })
			return inner(ctx, rc, o)
		}, func(r *router.Mux) {
			r.Handle("/n/x", reviewPage("x"))
		})
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/home"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	dom.Router().Navigate("/n/x")
	dom.Flush()
	if !reviewHas(dom, "x") || !reviewHas(dom, "L0") || !reviewHas(dom, "L1") || b0 != 1 || b1 != 1 {
		t.Fatalf("first /n/x: x=%v L0=%v L1=%v b0=%d b1=%d", reviewHas(dom, "x"), reviewHas(dom, "L0"), reviewHas(dom, "L1"), b0, b1)
	}

	// Returning to /home under L0 must dispose L1 while keeping L0 alive.
	dom.Router().Navigate("/home")
	dom.Flush()
	if !reviewHas(dom, "home") || !reviewHas(dom, "L0") || reviewHas(dom, "L1") {
		t.Fatalf("at /home: home=%v L0=%v L1=%v, want true,true,false", reviewHas(dom, "home"), reviewHas(dom, "L0"), reviewHas(dom, "L1"))
	}
	if d1 != 1 || b0 != 1 {
		t.Fatalf("at /home: d1=%d b0=%d, want 1,1", d1, b0)
	}

	// Revisiting /n/x must reuse L0 and build a fresh L1.
	dom.Router().Navigate("/n/x")
	dom.Flush()
	if !reviewHas(dom, "x") || !reviewHas(dom, "L0") || !reviewHas(dom, "L1") {
		t.Fatalf("second /n/x: x=%v L0=%v L1=%v, want true,true,true", reviewHas(dom, "x"), reviewHas(dom, "L0"), reviewHas(dom, "L1"))
	}
	if b0 != 1 || b1 != 2 {
		t.Fatalf("second /n/x: b0=%d b1=%d, want 1,2", b0, b1)
	}
}

func TestBugfixIssue259KeepAliveReuseUpdatesModalBackground(t *testing.T) {
	mux := router.New()
	mux.Handle("/gallery", reviewPage("gallery"), router.KeepAlive())
	mux.Handle("/about", reviewPage("about"))
	mux.Handle("/photo", reviewPage("photo"), router.AsModalFrom("/gallery"))

	env := New(t, WithApp(app.New(mux)), InitialURL("/gallery"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	for _, u := range []string{"/about", "/gallery", "/photo"} {
		dom.Router().Navigate(u)
		dom.Flush()
	}
	if !reviewHas(dom, "gallery") || !reviewHas(dom, "photo") || reviewHas(dom, "about") {
		t.Fatalf("modal background mismatch: gallery=%v photo=%v about=%v, want true,true,false",
			reviewHas(dom, "gallery"), reviewHas(dom, "photo"), reviewHas(dom, "about"))
	}
}

func TestBugfixIssue259ModalLayoutlessBackgroundNoLeak(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []router.RouteOption
	}{
		{name: "plain"},
		{name: "keepalive", opts: []router.RouteOption{router.KeepAlive()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fires, builds, textRuns int
			sig := rx.New(0)
			mux := router.New()
			mux.Handle("/gallery", func(_ context.Context, _ *router.Context) h.Node {
				builds++
				return h.Main(
					h.ID("gallery"),
					h.Shortcut("Ctrl+J", func(h.Event) { fires++ }),
					h.Text(func(tr *rx.Track) string {
						_ = sig.Get(tr)
						textRuns++
						return "gallery"
					}),
				)
			}, tc.opts...)
			mux.Handle("/photo", reviewPage("photo"), router.AsModalFrom("/gallery"))

			env := New(t, WithApp(app.New(mux)), InitialURL("/gallery"))
			dom := env.MountApp()
			defer env.AssertNoLeaks()

			for i := 0; i < 3; i++ {
				dom.Router().Navigate("/photo")
				dom.Flush()
				fires = 0
				reviewPressCtrl(dom, "j")
				if fires != 1 {
					t.Fatalf("cycle %d open: shortcut fired %d times, want 1", i, fires)
				}
				dom.Router().DismissModal()
				dom.Flush()
				fires = 0
				reviewPressCtrl(dom, "j")
				if fires != 1 {
					t.Fatalf("cycle %d close: shortcut fired %d times, want 1", i, fires)
				}
			}
			textRuns = 0
			sig.Set(1)
			dom.Flush()
			if textRuns != 1 {
				t.Fatalf("after 3 modal cycles: text binding ran %d times, want 1", textRuns)
			}
			if builds != 1 {
				t.Fatalf("gallery rebuilt across modal cycles: builds=%d, want 1", builds)
			}
		})
	}
}

func TestBugfixIssue259ModalLeaveOnKeepAliveReuse(t *testing.T) {
	mux := router.New()
	mux.Handle("/home", reviewPage("home"), router.KeepAlive())
	mux.Handle("/gallery", reviewPage("gallery"))
	mux.Handle("/photo", reviewPage("photo"), router.AsModalFrom("/gallery"))

	env := New(t, WithApp(app.New(mux)), InitialURL("/home"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	for _, u := range []string{"/gallery", "/photo", "/home"} {
		dom.Router().Navigate(u)
		dom.Flush()
	}
	if dom.Router().IsModal(rx.Untracked()) {
		t.Fatalf("IsModal still true at /home")
	}
	if got := dom.Router().ModalBackgroundPath(rx.Untracked()); got != "" {
		t.Fatalf("ModalBackgroundPath = %q at /home, want empty", got)
	}
	if !reviewHas(dom, "home") || reviewHas(dom, "photo") || reviewHas(dom, "gallery") || len(dom.QueryAll(`[role="dialog"]`)) != 0 {
		t.Fatalf("unexpected DOM at /home: home=%v photo=%v gallery=%v dialogs=%d",
			reviewHas(dom, "home"), reviewHas(dom, "photo"), reviewHas(dom, "gallery"), len(dom.QueryAll(`[role="dialog"]`)))
	}
}

func TestBugfixIssue259KeepAliveAndNestedLayoutUnderNilLayout(t *testing.T) {
	t.Run("revisit-keepalive", func(t *testing.T) {
		builds := 0
		mux := router.New()
		mux.Layout(nil, func(r *router.Mux) {
			r.Handle("/home", func(_ context.Context, _ *router.Context) h.Node {
				builds++
				return h.Main(h.ID("home"))
			}, router.KeepAlive())
			r.Handle("/x", reviewPage("x"))
		}, router.WithLayoutError(func(_ context.Context, _ error) h.Node { return h.T("err") }))

		env := New(t, WithApp(app.New(mux)), InitialURL("/home"))
		dom := env.MountApp()
		defer env.AssertNoLeaks()

		for _, u := range []string{"/x", "/home"} {
			dom.Router().Navigate(u)
			dom.Flush()
		}
		if builds != 1 {
			t.Fatalf("KeepAlive page rebuilt under nil layout: builds=%d, want 1", builds)
		}
	})

	t.Run("same-pattern-keepalive", func(t *testing.T) {
		builds := 0
		mux := router.New()
		mux.Layout(nil, func(r *router.Mux) {
			r.Handle("/item/{id}", func(_ context.Context, _ *router.Context) h.Node {
				builds++
				return h.Main(h.ID("x"))
			}, router.KeepAlive())
		}, router.WithLayoutError(func(_ context.Context, _ error) h.Node { return h.T("err") }))

		env := New(t, WithApp(app.New(mux)), InitialURL("/item/1"))
		dom := env.MountApp()
		defer env.AssertNoLeaks()

		dom.Router().Navigate("/item/2")
		dom.Flush()
		if builds != 1 {
			t.Fatalf("same-pattern KeepAlive rebuilt under nil layout: builds=%d, want 1", builds)
		}
	})

	t.Run("nested-layout-persists", func(t *testing.T) {
		var builds, shortcuts int
		mux := router.New()
		mux.Layout(nil, func(r *router.Mux) {
			r.Layout(reviewLayout("L0", &builds, &shortcuts), func(r *router.Mux) {
				r.Handle("/x", reviewPage("x"))
				r.Handle("/y", reviewPage("y"))
			})
		}, router.WithLayoutError(func(_ context.Context, _ error) h.Node { return h.T("err") }))

		env := New(t, WithApp(app.New(mux)), InitialURL("/x"))
		dom := env.MountApp()
		defer env.AssertNoLeaks()

		dom.Router().Navigate("/y")
		dom.Flush()
		if builds != 1 {
			t.Fatalf("layout under nil layer rebuilt: builds=%d, want 1", builds)
		}
	})
}

func TestBugfixIssue259LayoutPanicDisposesInnerOwners(t *testing.T) {
	disposed, runs := 0, 0
	sig := rx.New(0)
	mux := router.New()
	mux.Handle("/home", reviewPage("home"))
	mux.Layout(func(_ context.Context, _ *router.Context, _ h.Node) h.Node {
		panic("outer boom")
	}, func(r *router.Mux) {
		r.Layout(func(ctx context.Context, _ *router.Context, o h.Node) h.Node {
			rx.OnCleanup(ctx, func() { disposed++ })
			rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
				_ = sig.Get(tr)
				runs++
			})
			return h.Div(o)
		}, func(r *router.Mux) {
			r.Handle("/x", reviewPage("x"))
		})
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/home"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	var panicked any
	func() {
		defer func() { panicked = recover() }()
		dom.Router().Navigate("/x")
	}()
	dom.Flush()
	if panicked == nil {
		t.Fatalf("expected outer layout panic")
	}
	if disposed != 1 {
		t.Fatalf("inner layout owner not disposed after outer layout panic: disposed=%d, want 1", disposed)
	}
	runs = 0
	sig.Set(1)
	dom.Flush()
	if runs != 0 {
		t.Fatalf("inner layout effect still ran after outer layout panic: runs=%d, want 0", runs)
	}
}

func TestBugfixIssue259ModalLayoutRestoreAndSiblingNav(t *testing.T) {
	var builds, shortcuts int
	mux := router.New()
	mux.Layout(reviewLayout("L0", &builds, &shortcuts), func(r *router.Mux) {
		r.Handle("/gallery", reviewPage("gallery"), router.KeepAlive())
		r.Handle("/x", reviewPage("x"), router.KeepAlive())
	})
	mux.Handle("/photo", reviewPage("photo"), router.AsModalFrom("/gallery"))

	env := New(t, WithApp(app.New(mux)), InitialURL("/x"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	for _, u := range []string{"/gallery", "/photo", "/gallery", "/x", "/gallery", "/photo", "/x"} {
		dom.Router().Navigate(u)
		dom.Flush()
		shortcuts = 0
		reviewPressCtrl(dom, "k")
		if shortcuts != 1 {
			t.Fatalf("at %s: shell shortcut fired %d times, want 1", u, shortcuts)
		}
	}
	if !reviewHas(dom, "x") || !reviewHas(dom, "L0") || reviewHas(dom, "photo") || dom.Router().IsModal(rx.Untracked()) {
		t.Fatalf("final /x state mismatch: x=%v L0=%v photo=%v modal=%v",
			reviewHas(dom, "x"), reviewHas(dom, "L0"), reviewHas(dom, "photo"), dom.Router().IsModal(rx.Untracked()))
	}
}

func TestBugfixIssue259KeepAliveNestedLayoutPrefersInnerNode(t *testing.T) {
	var aBuilds, bBuilds, listBuilds int
	count := rx.New("v1")
	layoutA := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		aBuilds++
		return h.Div(h.ID("layout-a"), outlet)
	}
	layoutB := func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		bBuilds++
		return h.Section(h.ID("layout-b"), outlet)
	}

	mux := router.New()
	mux.Layout(layoutA, func(r *router.Mux) {
		r.Handle("/home", reviewPage("home"))
		r.Layout(layoutB, func(r *router.Mux) {
			r.Handle("/s/list", func(_ context.Context, _ *router.Context) h.Node {
				listBuilds++
				return h.Main(h.ID("s-list"), h.Span(h.ID("s-list-val"), h.Text(count.Get)))
			}, router.KeepAlive())
			r.Handle("/s/item", reviewPage("s-item"))
		})
	})

	env := New(t, WithApp(app.New(mux)), InitialURL("/home"))
	dom := env.MountApp()
	defer env.AssertNoLeaks()

	for _, u := range []string{"/s/list", "/s/item", "/s/list"} {
		dom.Router().Navigate(u)
		dom.Flush()
	}

	if aBuilds != 1 || bBuilds != 1 || listBuilds != 1 {
		t.Fatalf("builds: a=%d b=%d list=%d, want 1,1,1", aBuilds, bBuilds, listBuilds)
	}
	if got := len(dom.QueryAll("#layout-a")); got != 1 {
		t.Fatalf("#layout-a count = %d, want 1", got)
	}
	if got := len(dom.QueryAll("#layout-b")); got != 1 {
		t.Fatalf("#layout-b count = %d, want 1", got)
	}
	if got := len(dom.QueryAll("#s-list")); got != 1 {
		t.Fatalf("#s-list count = %d, want 1", got)
	}
	if reviewHas(dom, "home") || reviewHas(dom, "s-item") {
		t.Fatalf("unexpected sibling DOM present: home=%v s-item=%v", reviewHas(dom, "home"), reviewHas(dom, "s-item"))
	}
	if got := dom.QueryAll("#s-list-val")[0].Text(); got != "v1" {
		t.Fatalf("#s-list-val = %q, want v1", got)
	}
	count.Set("v2")
	dom.Flush()
	if got := dom.QueryAll("#s-list-val")[0].Text(); got != "v2" {
		t.Fatalf("after signal update #s-list-val = %q, want v2", got)
	}
}
