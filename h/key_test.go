//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestOnUnmountFiresWhileAttachedThenDetaches(t *testing.T) {
	show := rx.New(true)
	var (
		ref           h.ElRef
		unmountCalls  int
		connectedWhen bool
		refConnWhen   bool
		htmlWhen      string
	)

	var dom *testkit.TestDOM
	dom = testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.If(show.Get, func(ctx context.Context) h.Node {
			return h.Div(
				h.ID("target"),
				h.Ref(&ref),
				h.OnUnmount(func(el *h.ElRef) {
					unmountCalls++
					connectedWhen = el.IsConnected()
					refConnWhen = ref.IsConnected()
					htmlWhen = dom.HTML()
				}),
				h.T("alive"),
			)
		})
	})

	if !ref.IsConnected() {
		t.Fatal("expected element to be connected after mount")
	}

	show.Set(false)
	dom.Flush()

	if unmountCalls != 1 {
		t.Fatalf("unmountCalls = %d, want 1", unmountCalls)
	}
	if !connectedWhen {
		t.Fatal("expected el.IsConnected() == true inside OnUnmount")
	}
	if !refConnWhen {
		t.Fatal("expected h.Ref to still be bound and connected inside OnUnmount")
	}
	if !strings.Contains(htmlWhen, `id="target"`) {
		t.Fatalf("expected element to still be present in DOM HTML inside OnUnmount, got %q", htmlWhen)
	}
	if ref.IsConnected() {
		t.Fatal("expected element to be detached and ref unbound after unmount")
	}
	if strings.Contains(dom.HTML(), `id="target"`) {
		t.Fatalf("expected element to be detached from DOM HTML after unmount, got %q", dom.HTML())
	}
}

func TestOnUnmountPanicRecoveredWithoutAbortingTeardown(t *testing.T) {
	show := rx.New(true)
	var (
		secondRan bool
		caughtErr error
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.ErrorBoundary(
			func(err error, _ func()) h.Node {
				caughtErr = err
				return h.T("fallback")
			},
			func(ctx context.Context) h.Node {
				return h.If(show.Get, func(ctx context.Context) h.Node {
					return h.Div(
						h.ID("panic-el"),
						h.OnUnmount(func(_ *h.ElRef) {
							secondRan = true
						}),
						h.OnUnmount(func(_ *h.ElRef) {
							panic("boom-in-unmount")
						}),
						h.T("x"),
					)
				})
			},
		)
	})

	show.Set(false)
	dom.Flush()

	if !secondRan {
		t.Fatal("expected remaining OnUnmount hooks to run despite panic")
	}
	if caughtErr == nil {
		t.Fatal("expected panic inside OnUnmount to be recovered and reported to ErrorBoundary")
	}
	if strings.Contains(dom.HTML(), `id="panic-el"`) {
		t.Fatalf("expected element to still be detached after OnUnmount panic, got %q", dom.HTML())
	}
}

func TestKeyMountSameKeyAndRemount(t *testing.T) {
	keySig := rx.New("k1")
	unrelated := rx.New(0)
	var (
		renders   []string
		events    []string
		connected []bool
		counters  []*rx.Signal[int]
	)

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Key(func(t *rx.Track) string {
			_ = unrelated.Get(t)
			return keySig.Get(t)
		}, func(ctx context.Context, k string) h.Node {
			renders = append(renders, k)
			local := rx.New(0)
			counters = append(counters, local)
			rx.OnCleanup(ctx, func() {
				events = append(events, "cleanup:"+k)
			})
			return h.Div(
				h.ID("key-"+k),
				h.OnUnmount(func(el *h.ElRef) {
					events = append(events, "unmount:"+k)
					connected = append(connected, el.IsConnected())
				}),
				h.T(k+":"),
				h.TextInt(local.Get),
			)
		})
	})

	if len(renders) != 1 || renders[0] != "k1" {
		t.Fatalf("initial renders = %v, want [k1]", renders)
	}
	if got := dom.Text(); got != "k1:0" {
		t.Fatalf("initial text = %q, want %q", got, "k1:0")
	}

	// Mutate local state inside k1.
	counters[0].Set(42)
	dom.Flush()
	if got := dom.Text(); got != "k1:42" {
		t.Fatalf("after local update text = %q, want %q", got, "k1:42")
	}

	// Re-evaluate key getter returning the SAME key: must NOT remount.
	unrelated.Set(1)
	dom.Flush()
	if len(renders) != 1 {
		t.Fatalf("same-key update remounted: renders = %v, want [k1]", renders)
	}
	if len(events) != 0 {
		t.Fatalf("same-key update fired lifecycle events: %v", events)
	}
	if got := dom.Text(); got != "k1:42" {
		t.Fatalf("same-key update lost local state: text = %q, want %q", got, "k1:42")
	}

	// Change key k1 -> k2: must fire OnUnmount (still connected!) + OnCleanup, and mount fresh state for k2.
	keySig.Set("k2")
	dom.Flush()

	if len(renders) != 2 || renders[1] != "k2" {
		t.Fatalf("after key change renders = %v, want [k1 k2]", renders)
	}
	if len(connected) != 1 || !connected[0] {
		t.Fatalf("expected k1 element to be connected during OnUnmount, got %v", connected)
	}
	if len(events) != 2 || events[0] != "unmount:k1" || events[1] != "cleanup:k1" {
		t.Fatalf("events = %v, want [unmount:k1 cleanup:k1]", events)
	}
	if got := dom.Text(); got != "k2:0" {
		t.Fatalf("after key change text = %q, want fresh %q", got, "k2:0")
	}
	if strings.Contains(dom.HTML(), `id="key-k1"`) {
		t.Fatalf("expected k1 DOM to be detached after key change, got %q", dom.HTML())
	}
	if !strings.Contains(dom.HTML(), `id="key-k2"`) {
		t.Fatalf("expected k2 DOM to be mounted after key change, got %q", dom.HTML())
	}
}

func TestKeySignalAndCustomStructKeyAndSSR(t *testing.T) {
	type compositeKey struct {
		section string
		id      int
	}
	sig := rx.New(compositeKey{section: "a", id: 1})
	var renders int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Key(sig.Get, func(_ context.Context, k compositeKey) h.Node {
			renders++
			return h.Span(h.T(k.section))
		})
	})

	if renders != 1 || dom.Text() != "a" {
		t.Fatalf("initial composite key: renders=%d text=%q", renders, dom.Text())
	}

	// Same struct value: no remount.
	sig.Set(compositeKey{section: "a", id: 1})
	dom.Flush()
	if renders != 1 {
		t.Fatalf("equal struct key remounted: renders=%d", renders)
	}

	// Different struct value: remounts.
	sig.Set(compositeKey{section: "b", id: 2})
	dom.Flush()
	if renders != 2 || dom.Text() != "b" {
		t.Fatalf("changed struct key: renders=%d text=%q", renders, dom.Text())
	}

	// SSR must render cleanly with h.Key.
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Key(func(*rx.Track) string { return "ssr-key" }, func(_ context.Context, k string) h.Node {
			return h.P(h.T("rendered:" + k))
		})
	})
	resp := testkit.RenderSSR(t, app.New(mux), "/")
	if resp.Status != 200 || !strings.Contains(resp.HTML, "rendered:ssr-key") {
		t.Fatalf("SSR with h.Key failed: status=%d html=%q", resp.Status, resp.HTML)
	}
}

func TestErrorBoundaryCatchesWatchSyncRerunPanic(t *testing.T) {
	value := rx.New(0)
	var cleanups int
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.ErrorBoundary(
			func(error, func()) h.Node { return h.T("fallback") },
			func(ctx context.Context) h.Node {
				rx.WatchSync(ctx, func(track *rx.Track) {
					if value.Get(track) == 1 {
						panic("watch boom")
					}
				})
				rx.OnCleanup(ctx, func() { cleanups++ })
				return h.T("child")
			},
		)
	})

	value.Set(1)
	if got := dom.HTML(); !strings.Contains(got, "fallback") {
		t.Fatalf("got HTML %q, want fallback", got)
	}
	if got := cleanups; got != 1 {
		t.Fatalf("got cleanup count %d, want 1", got)
	}
}

func TestErrorBoundaryFallbackMayUseSignalsDuringPanicReport(t *testing.T) {
	value := rx.New(0)
	fallbackRenders := rx.New(0)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.ErrorBoundary(
			func(error, func()) h.Node {
				fallbackRenders.Set(fallbackRenders.Get(rx.Untracked()) + 1)
				return h.T("fallback")
			},
			func(ctx context.Context) h.Node {
				rx.WatchSync(ctx, func(track *rx.Track) {
					if value.Get(track) == 1 {
						panic("watch boom")
					}
				})
				return h.T("child")
			},
		)
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		value.Set(1)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("got a hang while the fallback wrote a signal, want the panic report to finish")
	}
	if got := dom.HTML(); !strings.Contains(got, "fallback") {
		t.Fatalf("got HTML %q, want fallback", got)
	}
	if got := fallbackRenders.Get(rx.Untracked()); got < 1 {
		t.Fatalf("got %d fallback renders, want at least 1", got)
	}
}
