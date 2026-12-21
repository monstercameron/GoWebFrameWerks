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

// An rx.Effect created in an h.OnMount hook must keep running after the user
// navigates to the not-found route and back to the page that created it.
func TestEffectInMountHookSurvivesNotFoundRoundTrip(t *testing.T) {
	for _, hydrate := range []bool{false, true} {
		name := "csr"
		if hydrate {
			name = "hydrated"
		}
		t.Run(name, func(t *testing.T) { testEffectInMountHookRoundTrip(t, hydrate) })
	}
}

func testEffectInMountHookRoundTrip(t *testing.T, hydrate bool) {
	env := installFakeBrowserDOM(t)
	rootEl := env.newNode(1, "div", "").setAttr("id", "app")
	if hydrate {
		rootEl.setAttr("data-fw-root", "app")
		shell := env.newNode(1, "div", "").setAttr("class", "shell")
		shell.appendChild(env.newNode(1, "div", ""))
		rootEl.appendChild(shell)
	}
	env.body.appendChild(rootEl)
	var fallbacks int
	prevStop := SetHydrationFallbackObserver(func(HydrationFallbackEvent) { fallbacks++ })
	t.Cleanup(prevStop)

	sig := rx.New(0)
	seen := make(chan int, 64)
	ctxCh := make(chan *router.Context, 8)
	mountedCh := make(chan struct{})

	layoutSig := rx.New(0)
	layoutSeen := make(chan int, 64)
	layout := func(ctx context.Context, _ *router.Context, outlet h.Node) h.Node {
		rx.Effect(ctx, func(_ context.Context, tr *rx.Track) { layoutSeen <- layoutSig.Get(tr) })
		return h.Div(h.Attr("class", "shell"), outlet)
	}
	mux := router.New(router.WithHashMode())
	mux.Layout(layout, func(r *router.Mux) {
		r.HandleIndex(func(_ context.Context, rc *router.Context) h.Node {
			select {
			case ctxCh <- rc:
			default:
			}
			return h.Div(h.OnMount(func(ctx context.Context, _ *h.ElRef) {
				rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
					seen <- sig.Get(tr)
				})
			}))
		})
	})
	mux.NotFound(func(ctx context.Context, rc *router.Context) h.Node {
		return layout(ctx, rc, h.Div(h.T("missing")))
	})

	a := New(mux, WithOnMount(func(context.Context) { close(mountedCh) }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.MountContext(ctx, "#app") }()
	select {
	case <-mountedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("app did not mount")
	}
	rc := <-ctxCh
	t.Logf("hydration fallbacks: %d", fallbacks)

	expect := func(want int, label string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case got := <-seen:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("%s: effect never saw %d", label, want)
			}
		}
	}
	expect(0, "first visit initial")
	lexpect := func(want int, label string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case got := <-layoutSeen:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("%s: layout effect never saw %d", label, want)
			}
		}
	}
	lexpect(0, "layout initial")
	sig.Set(1)
	rx.Flush(ctx)
	expect(1, "first visit update")

	rc.Navigate("/nope")
	rc.Navigate("/")
	if len(ctxCh) == 0 {
		t.Fatal("page did not render again after navigating back")
	}
	sig.Set(2)
	rx.Flush(ctx)
	expect(2, "second visit update")
	sig.Set(3)
	rx.Flush(ctx)
	expect(3, "second visit update 2")
	layoutSig.Set(5)
	rx.Flush(ctx)
	lexpect(5, "layout after round trip")
}
