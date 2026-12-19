//go:build js && wasm

package app

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// A server-rendered root whose markup does not match the client tree is a
// hydration mismatch, and the client then remounts the page under a new owner.
// An effect created by the first render belongs to the discarded owner, so
// before the fix it never saw later signal updates. The remount must render the
// page again so the effect stays live under the new owner.
func TestBugfixIssue48RemountKeepsRenderEffectsLive(t *testing.T) {
	env := installFakeBrowserDOM(t)
	// The page binds text with a marker; the SSR root has a <span> without it.
	rootEl := env.newNode(1, "div", "").setAttr("id", "app").setAttr("data-fw-root", "1")
	rootEl.appendChild(env.newNode(1, "span", ""))
	env.body.appendChild(rootEl)

	var fallbacks int
	prevStop := SetHydrationFallbackObserver(func(HydrationFallbackEvent) { fallbacks++ })
	t.Cleanup(prevStop)

	sig := rx.New("a")
	seen := make(chan string, 16)
	mountedCh := make(chan struct{})

	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
			seen <- sig.Get(t)
		})
		return h.Div(h.Text(func(t *rx.Track) string { return sig.Get(t) }))
	})

	a := New(mux, WithOnMount(func(_ context.Context) { close(mountedCh) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.MountContext(ctx, "#app") }()

	select {
	case <-mountedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("app did not mount")
	}

	if fallbacks == 0 {
		t.Fatal("hydration mismatch did not trigger a fallback remount")
	}
	if got := <-seen; got != "a" {
		t.Fatalf("initial effect value = %q, want a", got)
	}

	sig.Set("b")
	rx.Flush(ctx)

	deadline := time.After(10 * time.Second)
	for {
		select {
		case got := <-seen:
			if got == "b" {
				return
			}
		case <-deadline:
			t.Fatal("effect did not run after signal update following remount: render-time effect is dead")
		}
	}
}
