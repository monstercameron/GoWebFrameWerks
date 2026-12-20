//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type spyFatalTB struct {
	testing.TB
	fatalMsg string
}

type fatalSentinel struct{}

func (s *spyFatalTB) Helper() {}
func (s *spyFatalTB) Cleanup(fn func()) {
	s.TB.Cleanup(fn)
}
func (s *spyFatalTB) Fatalf(format string, args ...any) {
	s.fatalMsg = format
	panic(fatalSentinel{})
}

func TestAssertNoLeaksDetectsLeakedFrameSubscriber(t *testing.T) {
	spy := &spyFatalTB{TB: t}
	env := testkit.New(spy)

	// Create a SpringSignal under a detached, non-cancel-linked owner that
	// inherits env's shared FrameScheduler value but is NOT disposed by
	// env.rootOwner.Dispose().
	leakedCtx, leakedOwner := rx.NewRootContext(context.WithoutCancel(env.Ctx()))
	defer leakedOwner.Dispose()
	target := rx.New(0.0)
	_ = anim.NewSpringSignal(leakedCtx, anim.SpringSnappy, target.Get)
	target.Set(100.0)
	rx.Flush(leakedCtx)

	func() {
		defer func() {
			r := recover()
			if _, ok := r.(fatalSentinel); !ok && r != nil {
				panic(r)
			}
		}()
		env.AssertNoLeaks()
	}()

	if !strings.Contains(spy.fatalMsg, "leaked") || !strings.Contains(spy.fatalMsg, "frame scheduler") {
		t.Fatalf("AssertNoLeaks did not detect leaked frame scheduler subscriber; fatalMsg=%q", spy.fatalMsg)
	}
}

func TestEnvCtxHasRPCTransportBeforeMockQueryAndRaceFree(t *testing.T) {
	env := testkit.New(t)
	capturedCtx := env.Ctx()

	reg := rpc.NewRegistry()
	q := rpc.Query[string, string](reg, "wave4.echo")

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_ = env.Ctx()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			testkit.MockQuery(env, q, func(_ context.Context, in string) (string, error) {
				return "echo:" + in, nil
			})
		}
	}()
	wg.Wait()

	got, err := q.Call(capturedCtx, "hello")
	if err != nil || got != "echo:hello" {
		t.Fatalf("Call on pre-captured Ctx got (%q, %v), want (%q, nil)", got, err, "echo:hello")
	}
	env.AssertNoLeaks()
}

func TestDeferredCallCanceledWaiterDoesNotDropResolution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := testkit.New(t)
		reg := rpc.NewRegistry()
		q := rpc.Query[string, string](reg, "wave4.deferred")
		dq := testkit.DeferredQuery(env, q)

		// 1. Start a call with a cancelable context and cancel it before Resolve.
		ctx1, cancel1 := context.WithCancel(env.Ctx())
		errCh1 := make(chan error, 1)
		go func() {
			_, err := q.Call(ctx1, "first")
			errCh1 <- err
		}()

		// Idle bubble: the first call is parked on its waiter.
		synctest.Wait()
		cancel1()
		if err := <-errCh1; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled call got err=%v, want context.Canceled", err)
		}
		// Idle bubble: the canceled call has unregistered its waiter.
		synctest.Wait()

		// 2. Start a second call and Resolve — it must receive the resolution, not
		// lose it to the already-canceled first waiter.
		resCh2 := make(chan string, 1)
		errCh2 := make(chan error, 1)
		go func() {
			v, err := q.Call(env.Ctx(), "second")
			if err != nil {
				errCh2 <- err
				return
			}
			resCh2 <- v
		}()

		// Idle bubble: the second call is parked on its waiter.
		synctest.Wait()
		dq.Resolve("second-ok")

		select {
		case err := <-errCh2:
			t.Fatalf("second call failed: %v", err)
		case got := <-resCh2:
			if got != "second-ok" {
				t.Fatalf("second call got %q, want %q", got, "second-ok")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for second DeferredCall resolution (dropped by canceled waiter)")
		}
		env.AssertNoLeaks()
	})
}

func TestHydrateDynamicClassAndValueAttrs(t *testing.T) {
	clsSig := rx.New("alpha beta")
	valSig := rx.New("initial")

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.Div(h.TestID("box"), h.BindAttr("class", clsSig.Get), h.T("Box")),
			h.Input(h.TestID("inp"), h.Type("text"), h.BindAttr("value", valSig.Get)),
		)
	})

	env := testkit.New(t, testkit.WithApp(app.New(mux)))
	dom := env.HydrateSSR("/")

	if !dom.ByTestID("box").HasClass("alpha") || !dom.ByTestID("box").HasClass("beta") {
		t.Fatalf("initial classes missing: attr=%q", mustAttr(dom.ByTestID("box"), "class"))
	}
	if got := dom.ByTestID("inp").Value(); got != "initial" {
		t.Fatalf("initial value got %q, want %q", got, "initial")
	}

	clsSig.Set("gamma delta")
	valSig.Set("updated")
	env.Flush()

	if dom.ByTestID("box").HasClass("alpha") || !dom.ByTestID("box").HasClass("gamma") || !dom.ByTestID("box").HasClass("delta") {
		t.Fatalf("updated classes mismatch: attr=%q", mustAttr(dom.ByTestID("box"), "class"))
	}
	if got := dom.ByTestID("inp").Value(); got != "updated" {
		t.Fatalf("updated value got %q, want %q", got, "updated")
	}
	env.AssertNoLeaks()
}

func mustAttr(el *testkit.TestEl, name string) string {
	v, _ := el.Attr(name)
	return v
}

func TestHydratePortalAndCleanup(t *testing.T) {
	showModal := rx.New(true)
	msg := rx.New("Portal Ready")

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.If(showModal.Get, func(_ context.Context) h.Node {
				return h.Portal("#modal-slot", func(_ context.Context) h.Node {
					return h.Div(h.TestID("portal-body"), h.Text(msg.Get))
				})
			}),
			app.PortalSlot("modal-slot"),
		)
	})

	env := testkit.New(t, testkit.WithApp(app.New(mux)))
	dom := env.HydrateSSR("/")

	if got := dom.ByTestID("portal-body").Text(); got != "Portal Ready" {
		t.Fatalf("hydrated portal text got %q, want %q", got, "Portal Ready")
	}
	msg.Set("Portal Updated")
	env.Flush()
	if got := dom.ByTestID("portal-body").Text(); got != "Portal Updated" {
		t.Fatalf("reactive portal text got %q, want %q", got, "Portal Updated")
	}

	showModal.Set(false)
	env.Flush()
	if dom.ByTestID("portal-body").Exists() {
		t.Fatal("expected portal body to be cleaned up when unmounted")
	}
	env.AssertNoLeaks()
}

func TestHydrateErrorBoundaryAndAwaitReactivity(t *testing.T) {
	t.Run("ErrorBoundary catches async owner error after hydration", func(t *testing.T) {
		boom := errors.New("hydrated boom")
		trigger := rx.New(false)

		mux := router.New()
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
			return h.ErrorBoundary(
				func(err error, reset func()) h.Node {
					return h.Div(
						h.TestID("eb-fallback"),
						h.T("Caught: "+err.Error()),
						h.Button(h.TestID("eb-reset"), h.Click(func() {
							trigger.Set(false)
							reset()
						}), h.T("Reset")),
					)
				},
				func(childCtx context.Context) h.Node {
					rx.WatchSync(childCtx, func(tr *rx.Track) {
						if trigger.Get(tr) {
							if owner, ok := rx.OwnerFromContext(childCtx); ok && owner != nil {
								owner.ReportError(boom)
							}
						}
					})
					return h.P(h.TestID("eb-ok"), h.T("Healthy"))
				},
			)
		})

		env := testkit.New(t, testkit.WithApp(app.New(mux)))
		dom := env.HydrateSSR("/")
		if got := dom.ByTestID("eb-ok").Text(); got != "Healthy" {
			t.Fatalf("initial eb-ok got %q, want Healthy", got)
		}

		trigger.Set(true)
		env.Flush()
		if !dom.ByTestID("eb-fallback").Exists() || !strings.Contains(dom.ByTestID("eb-fallback").Text(), "hydrated boom") {
			t.Fatalf("expected ErrorBoundary fallback, got html=%s", dom.HTML())
		}

		dom.ByTestID("eb-reset").Click()
		if got := dom.ByTestID("eb-ok").Text(); got != "Healthy" {
			t.Fatalf("after reset eb-ok got %q, want Healthy", got)
		}
		env.AssertNoLeaks()
	})

	t.Run("AwaitNode polls reactively during hydration", func(t *testing.T) {
		release := make(chan string, 1)
		ssrDone := false

		mux := router.New()
		mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
			var res *rx.Resource[string]
			if !ssrDone {
				ssrDone = true
				res = rx.NewResource(ctx, func(_ context.Context) (string, error) {
					return "ssr-v1", nil
				})
			} else {
				res = rx.NewResource(ctx, func(rctx context.Context) (string, error) {
					select {
					case v := <-release:
						return v, nil
					case <-rctx.Done():
						return "", rctx.Err()
					}
				})
			}
			return h.Div(
				h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Span(h.TestID("awaited"), h.Text(func(tr *rx.Track) string {
						return "Loaded: " + v.Get(tr)
					}))
				}),
			)
		})

		env := testkit.New(t, testkit.WithApp(app.New(mux)))
		dom := env.HydrateSSR("/")

		// Client resource starts pending; once resolved, WatchSync mounts it.
		release <- "async-v2"
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			env.Flush()
			if dom.ByTestID("awaited").Exists() && dom.ByTestID("awaited").Text() == "Loaded: async-v2" {
				break
			}
			runtime.Gosched()
		}
		if got := dom.ByTestID("awaited").Text(); got != "Loaded: async-v2" {
			t.Fatalf("reactive awaited got %q, want %q", got, "Loaded: async-v2")
		}
		env.AssertNoLeaks()
	})
}

func TestHydrateRCDATABindTextAndInt(t *testing.T) {
	noteSig := rx.New("hello raw")
	numSig := rx.New(7)

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.Textarea(h.TestID("ta"), h.Text(noteSig.Get)),
			h.Select(
				h.Option(h.TestID("opt"), h.Attr("value", "n"), h.TextInt(numSig.Get)),
			),
		)
	})

	env := testkit.New(t, testkit.WithApp(app.New(mux)))
	dom := env.HydrateSSR("/")

	if got := dom.ByTestID("ta").Text(); got != "hello raw" {
		t.Fatalf("initial textarea got %q, want %q", got, "hello raw")
	}
	if got := dom.ByTestID("opt").Text(); got != "7" {
		t.Fatalf("initial option got %q, want %q", got, "7")
	}

	noteSig.Set("updated raw")
	numSig.Set(42)
	env.Flush()

	if got := dom.ByTestID("ta").Text(); got != "updated raw" {
		t.Fatalf("updated textarea got %q, want %q", got, "updated raw")
	}
	if got := dom.ByTestID("opt").Text(); got != "42" {
		t.Fatalf("updated option got %q, want %q", got, "42")
	}
	env.AssertNoLeaks()
}
