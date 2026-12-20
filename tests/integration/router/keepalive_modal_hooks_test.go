//go:build !js || !wasm

package router_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestKeepAliveCacheLifecycleAndLRUEviction(t *testing.T) {
	env := newTestEnv(t)

	var mu sync.Mutex
	var events []string
	record := func(ev string) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	allowA := true
	mux := router.New(router.WithKeepAliveCache(
		router.KeepAliveInclude("/tab/*"),
		router.KeepAliveExclude("/tab/excluded"),
		router.KeepAliveMax(2),
	))

	makeTab := func(name string, opts ...router.RouteOption) {
		var mounts int
		mux.Handle("/tab/"+name, func(ctx context.Context, _ *router.Context) h.Node {
			mounts++
			record("mount:" + name)
			router.OnActivate(ctx, func() { record("act:" + name) })
			router.OnDeactivate(ctx, func() { record("deact:" + name) })
			rx.OnCleanup(ctx, func() { record("dispose:" + name) })
			return h.Div(h.Data("testid", "tab-"+name), h.T(name))
		}, opts...)
	}

	makeTab("a", router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
		if allowA {
			return router.Allow()
		}
		return router.Deny(nil)
	}))
	makeTab("b")
	makeTab("c")
	makeTab("d")
	makeTab("excluded", router.KeepAlive())

	rc := mux.Bind(bindScope(t, env.Ctx()), "/tab/a", nil)

	rc.Navigate("/tab/a")
	rc.Navigate("/tab/b")
	rc.Navigate("/tab/a") // revisit cached A (should NOT remount)
	rc.Navigate("/tab/c") // inactive: [b, a]
	rc.Navigate("/tab/d") // inactive: [b, a, c] -> max=2 evicts b!

	mu.Lock()
	got := append([]string(nil), events...)
	mu.Unlock()

	if countOccurrences(got, "mount:a") != 1 {
		t.Fatalf("mount:a count: got %d, want 1 (events=%v)", countOccurrences(got, "mount:a"), got)
	}
	if !slices.Contains(got, "dispose:b") {
		t.Fatalf("expected LRU eviction dispose:b in events: %v", got)
	}
	if slices.Contains(got, "dispose:a") {
		t.Fatalf("unexpected dispose:a before eviction: %v", got)
	}

	// Excluded route ignores per-route KeepAlive() and disposes immediately on leave.
	rc.Navigate("/tab/excluded")
	rc.Navigate("/tab/d")
	mu.Lock()
	got = append([]string(nil), events...)
	mu.Unlock()
	if !slices.Contains(got, "dispose:excluded") {
		t.Fatalf("excluded route should dispose immediately on leave: %v", got)
	}

	// When guard turns Deny on revisit, cached A is evicted & disposed instead of reused.
	allowA = false
	rc.Navigate("/tab/a")
	mu.Lock()
	got = append([]string(nil), events...)
	mu.Unlock()
	if !slices.Contains(got, "dispose:a") {
		t.Fatalf("denied cached route should be evicted and disposed: %v", got)
	}
}

func TestModalRouteOverlayBackAndDismiss(t *testing.T) {
	env := newTestEnv(t)

	var bgMounts, bgDisposes, modalDisposes int
	mux := router.New()
	mux.Handle("/feed", func(ctx context.Context, _ *router.Context) h.Node {
		bgMounts++
		rx.OnCleanup(ctx, func() { bgDisposes++ })
		return h.Main(h.Data("testid", "bg-feed"), h.T("Feed List"))
	})
	mux.Handle("/about", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.Data("testid", "about"), h.T("About"))
	})
	mux.Handle("/other", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.Data("testid", "other"), h.T("Other"))
	})
	mux.Handle("/photo/{id}", func(ctx context.Context, rc *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { modalDisposes++ })
		return h.Div(h.Data("testid", "modal-photo"), h.T("Photo "+rc.PeekPathValue("id")))
	}, router.AsModalFrom("/feed"))

	var lastRes *router.MatchResult
	rc := mux.Bind(bindScope(t, env.Ctx()), "/feed", func(res *router.MatchResult, _ h.Node) {
		lastRes = res
	})

	// Initial commit of /feed.
	rc.Navigate("/feed")
	if bgMounts != 1 {
		t.Fatalf("bgMounts: got %d, want 1", bgMounts)
	}

	// Navigate from /feed -> /photo/42 opens modal overlay preserving background.
	rc.Navigate("/photo/42")
	if !rc.IsModal(rx.Untracked()) {
		t.Fatalf("IsModal after /feed -> /photo/42: got false, want true")
	}
	if got := rc.ModalBackgroundPath(rx.Untracked()); got != "/feed" {
		t.Fatalf("ModalBackgroundPath: got %q, want %q", got, "/feed")
	}
	if lastRes == nil || !lastRes.IsModal {
		t.Fatalf("MatchResult.IsModal: got false, want true")
	}
	if bgDisposes != 0 {
		t.Fatalf("background disposed while modal open: got %d, want 0", bgDisposes)
	}

	// Back navigation restores preserved /feed without remounting and disposes modal.
	rc.Back()
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("IsModal after Back(): got true, want false")
	}
	if got := rc.Path(rx.Untracked()); got != "/feed" {
		t.Fatalf("path after Back(): got %q, want %q", got, "/feed")
	}
	if bgMounts != 1 || bgDisposes != 0 {
		t.Fatalf("background remounted/disposed: mounts=%d disposes=%d, want 1/0", bgMounts, bgDisposes)
	}
	if modalDisposes != 1 {
		t.Fatalf("modalDisposes after Back(): got %d, want 1", modalDisposes)
	}

	// DismissModal also closes cleanly back to /feed.
	rc.Navigate("/photo/77")
	if !rc.IsModal(rx.Untracked()) {
		t.Fatalf("expected modal open for /photo/77")
	}
	rc.DismissModal()
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("IsModal after DismissModal: got true, want false")
	}
	if got := rc.Path(rx.Untracked()); got != "/feed" {
		t.Fatalf("path after DismissModal: got %q, want %q", got, "/feed")
	}

	// Navigating from a non-matching route (/about -> /photo/8) renders as full page, NOT modal.
	rc.Navigate("/about")
	if bgDisposes != 1 {
		t.Fatalf("bgDisposes after leaving /feed: got %d, want 1", bgDisposes)
	}
	rc.Navigate("/photo/8")
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("IsModal from non-matching /about: got true, want false")
	}

	// Leaving an open modal to a third route (/other) disposes BOTH modal and background.
	rc.Navigate("/feed")
	bgMounts = 0
	bgDisposes = 0
	modalDisposes = 0
	rc.Navigate("/photo/9")
	rc.Navigate("/other")
	if rc.IsModal(rx.Untracked()) {
		t.Fatalf("IsModal after leaving to /other: got true, want false")
	}
	if bgDisposes != 1 || modalDisposes != 1 {
		t.Fatalf("disposes after modal->/other: bg=%d modal=%d, want 1/1", bgDisposes, modalDisposes)
	}
}

func TestScrollAndA11yFocusHooksIntegration(t *testing.T) {
	env := newTestEnv(t)
	mux := router.New(router.WithA11yFocus())
	if !mux.A11yFocus() {
		t.Fatalf("Mux.A11yFocus(): got false, want true")
	}

	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("main-home"), h.T("Home"))
	})
	mux.Handle("/settings", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(h.ID("main-settings"), h.T("Settings"))
	})

	a11yCtx := a11y.WithContext(bindScope(t, env.Ctx()))
	var focusEvents int
	rc := mux.Bind(a11yCtx, "/", func(res *router.MatchResult, _ h.Node) {
		if mux.A11yFocus() {
			a11y.MoveFocusOnRoute(a11yCtx, "main, [role='main'], h1")
			a11y.Announce(a11yCtx, "Navigated to "+res.Location.Path, a11y.Polite)
			focusEvents++
		}
	})

	// Explicit WithScroll(false) and WithScroll(true) navigate cleanly.
	rc.Navigate("/settings", router.WithScroll(false))
	rc.Navigate("/", router.WithScroll(true))

	if focusEvents != 2 {
		t.Fatalf("focus hook count: got %d, want 2", focusEvents)
	}
	anns := a11y.Announcements(a11yCtx)
	if len(anns) != 2 {
		t.Fatalf("announcements len: got %d, want 2", len(anns))
	}
	if !strings.Contains(anns[0].Message, "/settings") || anns[0].Politeness != a11y.Polite {
		t.Fatalf("first announcement: got %+v, want polite /settings", anns[0])
	}
	if !strings.Contains(anns[1].Message, "/") || anns[1].Politeness != a11y.Polite {
		t.Fatalf("second announcement: got %+v, want polite /", anns[1])
	}
}

func countOccurrences(items []string, target string) int {
	n := 0
	for _, s := range items {
		if s == target {
			n++
		}
	}
	return n
}
