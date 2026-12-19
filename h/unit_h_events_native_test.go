//go:build !js || !wasm

package h_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func unitExtractBindParts(t *testing.T, item h.Item) (*view.BindValueItem, *view.EventHandler, *view.MountHook) {
	t.Helper()
	var bv *view.BindValueItem
	var ch *view.EventHandler
	var mh *view.MountHook
	for _, it := range extractItems(item) {
		switch v := it.(type) {
		case view.BindValueItem:
			cp := v
			bv = &cp
		case view.EventHandler:
			if v.Event == "change" {
				cp := v
				ch = &cp
			}
		case view.MountHook:
			cp := v
			mh = &cp
		}
	}
	return bv, ch, mh
}

// advanceBubble advances the enclosing synctest.Test virtual clock by d and
// waits until all goroutines in the bubble settle.
func advanceBubble(t *testing.T, d time.Duration) {
	t.Helper()
	timer := time.NewTimer(d)
	defer timer.Stop()
	<-timer.C
	synctest.Wait()
}

func TestUnitDebounceBindDeterministic(t *testing.T) {
	t.Run("coalescing, exact delay boundary, and disposal", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			sig := rx.New("")

			bv, _, mh := unitExtractBindParts(t, h.BindValueWith(sig, h.Trim(), h.DebounceBind(50*time.Millisecond)))
			if bv == nil || mh == nil {
				t.Fatal("DebounceBind missing BindValueItem or MountHook")
			}

			// Write BEFORE mount falls back to immediate applyWrite.
			bv.Write("  pre  ")
			if got := sig.Peek(); got != "pre" {
				t.Fatalf("pre-mount write = got %q, want %q", got, "pre")
			}

			mh.Fn(ctx, &unitBasicHandle{connected: true})
			bv.Write("  one  ")
			advanceBubble(t, 30*time.Millisecond)
			bv.Write("  two  ")
			advanceBubble(t, 49*time.Millisecond)
			if got := sig.Peek(); got != "pre" {
				t.Fatalf("before debounce elapsed: got %q, want %q", got, "pre")
			}

			advanceBubble(t, 1*time.Millisecond)
			if got := sig.Peek(); got != "two" {
				t.Fatalf("at debounce deadline: got %q, want %q", got, "two")
			}

			// Write then dispose before deadline cancels pending write.
			bv.Write("  cancelled  ")
			owner.Dispose()
			owner.Dispose() // double dispose safe
			advanceBubble(t, 100*time.Millisecond)
			if got := sig.Peek(); got != "two" {
				t.Fatalf("after dispose timer fired: got %q, want %q", got, "two")
			}

			// Write AFTER dispose is ignored.
			bv.Write("  after  ")
			advanceBubble(t, 100*time.Millisecond)
			if got := sig.Peek(); got != "two" {
				t.Fatalf("write after dispose mutated signal: got %q, want %q", got, "two")
			}
		})
	})

	t.Run("Lazy combined with DebounceBind and write-only setter", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var writesMu sync.Mutex
			var writesRaw []string
			snapshot := func() []string {
				writesMu.Lock()
				defer writesMu.Unlock()
				return append([]string(nil), writesRaw...)
			}
			bv, ch, mh := unitExtractBindParts(t, h.BindValueFnWith(
				nil,
				func(v string) {
					writesMu.Lock()
					writesRaw = append(writesRaw, v)
					writesMu.Unlock()
				},
				h.Lazy(),
				h.Trim(),
				h.DebounceBind(40*time.Millisecond),
			))
			if bv == nil || ch == nil || mh == nil {
				t.Fatalf("missing parts: bv=%v ch=%v mh=%v", bv, ch, mh)
			}
			if bv.Read != nil || bv.Peek != nil || bv.Write != nil {
				t.Fatalf("write-only Lazy+DebounceBind must have nil Read/Peek/Write")
			}
			mh.Fn(ctx, &unitBasicHandle{connected: true})
			ch.Fn(view.EventData{Type: "change", Value: "  a  "})
			ch.Fn(view.EventData{Type: "change", Value: "  b  "})
			if writes := snapshot(); len(writes) != 0 {
				t.Fatalf("writes fired immediately: got %v, want empty", writes)
			}
			advanceBubble(t, 40*time.Millisecond)
			if writes := snapshot(); len(writes) != 1 || writes[0] != "b" {
				t.Fatalf("writes = got %v, want [b]", writes)
			}
		})
	})

	t.Run("mount with nil ctx and already-disposed owner", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sig := rx.New("")
			bv, _, mh := unitExtractBindParts(t, h.BindValueWith(sig, h.DebounceBind(20*time.Millisecond)))
			mh.Fn(nil, &unitBasicHandle{connected: true})
			bv.Write("ok")
			advanceBubble(t, 20*time.Millisecond)
			if got := sig.Peek(); got != "ok" {
				t.Fatalf("nil-ctx debounced write = got %q, want %q", got, "ok")
			}

			deadCtx, deadOwner := rx.NewRootContext(context.Background())
			deadOwner.Dispose()
			sig2 := rx.New("stay")
			bv2, _, mh2 := unitExtractBindParts(t, h.BindValueWith(sig2, h.DebounceBind(20*time.Millisecond)))
			mh2.Fn(deadCtx, &unitBasicHandle{connected: true})
			bv2.Write("dropped")
			advanceBubble(t, 50*time.Millisecond)
			if got := sig2.Peek(); got != "stay" {
				t.Fatalf("already-disposed owner accepted write: got %q, want %q", got, "stay")
			}
		})
	})

	t.Run("re-entrant dispose inside debounced setter does not deadlock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var calls atomic.Int32
			bv, _, mh := unitExtractBindParts(t, h.BindValueFnWith(
				nil,
				func(string) {
					calls.Add(1)
					owner.Dispose()
				},
				h.DebounceBind(10*time.Millisecond),
			))
			mh.Fn(ctx, &unitBasicHandle{connected: true})
			bv.Write("trigger")
			advanceBubble(t, 10*time.Millisecond)
			if calls.Load() != 1 {
				t.Fatalf("setter calls = got %d, want 1", calls.Load())
			}
		})
	})

	t.Run("BindNumber with DebounceBind skips invalid coalesced input", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			num := rx.New(3.5)
			bv, _, mh := unitExtractBindParts(t, h.BindNumber(num, h.DebounceBind(25*time.Millisecond)))
			mh.Fn(ctx, &unitBasicHandle{connected: true})
			bv.Write("42")
			bv.Write("1.") // overwrites pending with incomplete mid-typing input
			advanceBubble(t, 25*time.Millisecond)
			if got := num.Peek(); got != 3.5 {
				t.Fatalf("incomplete coalesced BindNumber clobbered signal: got %v, want 3.5", got)
			}
			bv.Write("9.25")
			advanceBubble(t, 25*time.Millisecond)
			if got := num.Peek(); got != 9.25 {
				t.Fatalf("valid coalesced BindNumber = got %v, want 9.25", got)
			}
		})
	})
}

func TestUnitDeferTriggersAndLifecycleDeterministic(t *testing.T) {
	t.Run("DeferOnIdle and unknown trigger stay safely on placeholder on native", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			trigger h.DeferTrigger
		}{
			{"DeferOnIdle", h.DeferOnIdle},
			{"unknown trigger", h.DeferTrigger(99)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, owner := rx.NewRootContext(context.Background())
				defer owner.Dispose()

				node := h.Defer(ctx, h.DeferOptions{
					Trigger:     tc.trigger,
					Placeholder: h.T("placeholder"),
				}, func(context.Context) h.Node {
					return h.T("ready")
				})
				_, sw, mounts, _ := inspectDefer(t, node)
				for _, mh := range mounts {
					mh.Fn(ctx, nil)
				}
				if got := evalSwitchText(t, ctx, sw); got != "placeholder" {
					t.Errorf("post-mount branch = got %q, want %q", got, "placeholder")
				}
			})
		}
	})

	t.Run("nil ctx, nil mountCtx, and nil Placeholder/Loading/Error/render", func(t *testing.T) {
		node := h.Defer(nil, h.DeferOptions{Trigger: h.DeferImmediate}, nil)
		_, sw, mounts, _ := inspectDefer(t, node)
		if got := evalSwitchText(t, context.Background(), sw); got != "" {
			t.Errorf("nil placeholder text = got %q, want empty", got)
		}
		for _, mh := range mounts {
			mh.Fn(nil, nil)
		}
		if got := evalSwitchText(t, context.Background(), sw); got != "" {
			t.Errorf("nil render text = got %q, want empty", got)
		}

		// Nil Error fallback on failed Load renders empty (NoneNode).
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			errNode := h.Defer(ctx, h.DeferOptions{
				Trigger: h.DeferImmediate,
				Load:    func(context.Context) error { return errors.New("fail") },
			}, func(context.Context) h.Node { return h.T("ok") })
			_, errSW, errMounts, _ := inspectDefer(t, errNode)
			for _, mh := range errMounts {
				mh.Fn(ctx, nil)
			}
			synctest.Wait()
			idx, render := errSW.Eval(rx.Untracked())
			if idx != 3 {
				t.Fatalf("error branch idx = got %d, want 3", idx)
			}
			if _, ok := render(ctx).(view.NoneNode); !ok {
				t.Errorf("nil Error callback rendered %T, want view.NoneNode", render(ctx))
			}
		})
	})

	t.Run("pre-cancelled ctx and pre-disposed owner do not trigger", func(t *testing.T) {
		cCtx, cancel := context.WithCancel(context.Background())
		cancel()
		var loads atomic.Int32
		n1 := h.Defer(cCtx, h.DeferOptions{
			Trigger:     h.DeferImmediate,
			Placeholder: h.T("ph"),
			Load:        func(context.Context) error { loads.Add(1); return nil },
		}, func(context.Context) h.Node { return h.T("ready") })
		_, sw1, m1, _ := inspectDefer(t, n1)
		for _, mh := range m1 {
			mh.Fn(cCtx, nil)
		}
		if loads.Load() != 0 || evalSwitchText(t, cCtx, sw1) != "ph" {
			t.Errorf("pre-cancelled Defer triggered: loads=%d branch=%q", loads.Load(), evalSwitchText(t, cCtx, sw1))
		}

		dCtx, dOwner := rx.NewRootContext(context.Background())
		dOwner.Dispose()
		n2 := h.Defer(dCtx, h.DeferOptions{
			Trigger:     h.DeferImmediate,
			Placeholder: h.T("ph"),
			Load:        func(context.Context) error { loads.Add(1); return nil },
		}, func(context.Context) h.Node { return h.T("ready") })
		_, sw2, m2, _ := inspectDefer(t, n2)
		for _, mh := range m2 {
			mh.Fn(dCtx, nil)
		}
		if loads.Load() != 0 || evalSwitchText(t, dCtx, sw2) != "ph" {
			t.Errorf("pre-disposed Defer triggered: loads=%d branch=%q", loads.Load(), evalSwitchText(t, dCtx, sw2))
		}
	})

	t.Run("DeferWhen already true on mount triggers synchronously", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		when := rx.New(true)
		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferWhen,
			When:        when.Get,
			Placeholder: h.T("wait"),
		}, func(context.Context) h.Node { return h.T("now") })
		_, sw, mounts, _ := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		if got := evalSwitchText(t, ctx, sw); got != "now" {
			t.Errorf("DeferWhen initially true = got %q, want %q", got, "now")
		}
	})

	t.Run("DeferOnTimer fires at exact delay boundary", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferOnTimer,
				Delay:       50 * time.Millisecond,
				Placeholder: h.T("before"),
			}, func(context.Context) h.Node { return h.T("after") })
			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			advanceBubble(t, 49*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "before" {
				t.Fatalf("at delay-1ms: got %q, want %q", got, "before")
			}
			advanceBubble(t, 1*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "after" {
				t.Fatalf("at exact delay: got %q, want %q", got, "after")
			}
		})
	})

	t.Run("MinLoading holds success, holds error, skips when load is slower, and cancels on dispose", func(t *testing.T) {
		// Fast success holds Loading until exact MinLoading.
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferImmediate,
				Placeholder: h.T("ph"),
				Loading:     h.T("loading"),
				MinLoading:  60 * time.Millisecond,
				Load:        func(context.Context) error { return nil },
			}, func(context.Context) h.Node { return h.T("done") })
			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			synctest.Wait()
			advanceBubble(t, 59*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "loading" {
				t.Fatalf("fast success before MinLoading: got %q, want %q", got, "loading")
			}
			advanceBubble(t, 1*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "done" {
				t.Fatalf("fast success at MinLoading: got %q, want %q", got, "done")
			}
		})

		// Fast error holds Loading until MinLoading, then shows Error.
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			node := h.Defer(ctx, h.DeferOptions{
				Trigger:    h.DeferImmediate,
				Loading:    h.T("loading"),
				MinLoading: 40 * time.Millisecond,
				Load:       func(context.Context) error { return errors.New("boom") },
				Error:      func(err error) h.Node { return h.T("err:" + err.Error()) },
			}, func(context.Context) h.Node { return h.T("done") })
			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			synctest.Wait()
			if got := evalSwitchText(t, ctx, sw); got != "loading" {
				t.Fatalf("fast error immediately: got %q, want %q", got, "loading")
			}
			advanceBubble(t, 40*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "err:boom" {
				t.Fatalf("fast error after MinLoading: got %q, want %q", got, "err:boom")
			}
		})

		// Slow load (> MinLoading) transitions immediately without extra wait.
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			release := make(chan struct{})
			node := h.Defer(ctx, h.DeferOptions{
				Trigger:    h.DeferImmediate,
				Loading:    h.T("loading"),
				MinLoading: 20 * time.Millisecond,
				Load: func(context.Context) error {
					<-release
					return nil
				},
			}, func(context.Context) h.Node { return h.T("done") })
			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			advanceBubble(t, 50*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "loading" {
				t.Fatalf("slow load still blocked: got %q, want %q", got, "loading")
			}
			close(release)
			synctest.Wait()
			if got := evalSwitchText(t, ctx, sw); got != "done" {
				t.Fatalf("slow load immediately on return: got %q, want %q", got, "done")
			}
		})

		// Dispose during MinLoading cancels pending transition.
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			node := h.Defer(ctx, h.DeferOptions{
				Trigger:    h.DeferImmediate,
				Loading:    h.T("loading"),
				MinLoading: 50 * time.Millisecond,
				Load:       func(context.Context) error { return nil },
			}, func(context.Context) h.Node { return h.T("done") })
			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			synctest.Wait()
			owner.Dispose()
			owner.Dispose()
			advanceBubble(t, 100*time.Millisecond)
			if got := evalSwitchText(t, ctx, sw); got != "loading" {
				t.Fatalf("dispose during MinLoading transitioned to %q, want loading", got)
			}
		})
	})

	t.Run("parent ctx cancel mid-flight cancels Load and never flips state", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancelled := make(chan struct{})

			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferImmediate,
				Placeholder: h.T("ph"), // Loading nil keeps placeholder visible
				Load: func(loadCtx context.Context) error {
					<-loadCtx.Done()
					close(cancelled)
					return loadCtx.Err()
				},
				Error: func(error) h.Node { return h.T("error") },
			}, func(context.Context) h.Node { return h.T("ready") })
			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			synctest.Wait()
			if got := evalSwitchText(t, ctx, sw); got != "ph" {
				t.Fatalf("nil Loading should keep Placeholder visible: got %q, want %q", got, "ph")
			}
			cancel()
			<-cancelled
			synctest.Wait()
			if got := evalSwitchText(t, ctx, sw); got != "ph" {
				t.Fatalf("cancelled Load mutated state to %q, want ph", got)
			}
		})
	})

	t.Run("DeferOnHover after dispose, double OnMount, trigger before mount, and concurrent interaction", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		hoverNode := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferOnHover,
			Placeholder: h.T("idle"),
		}, func(context.Context) h.Node { return h.T("hovered") })
		_, hsw, hm, hev := inspectDefer(t, hoverNode)
		// Double OnMount is idempotent.
		for _, mh := range hm {
			mh.Fn(ctx, nil)
			mh.Fn(ctx, nil)
		}
		owner.Dispose()
		hev["mouseenter"][0].Fn(view.EventData{Type: "mouseenter"})
		if got := evalSwitchText(t, ctx, hsw); got != "idle" {
			t.Errorf("hover after dispose transitioned to %q, want idle", got)
		}

		// Trigger fired BEFORE OnMount, then owner disposes.
		synctest.Test(t, func(t *testing.T) {
			pCtx, pOwner := rx.NewRootContext(context.Background())
			preCancelled := make(chan struct{})
			preNode := h.Defer(pCtx, h.DeferOptions{
				Trigger:     h.DeferOnInteraction,
				Placeholder: h.T("idle"),
				Loading:     h.T("loading"),
				Load: func(loadCtx context.Context) error {
					<-loadCtx.Done()
					close(preCancelled)
					return loadCtx.Err()
				},
			}, func(context.Context) h.Node { return h.T("done") })
			_, psw, pm, pev := inspectDefer(t, preNode)
			pev["click"][0].Fn(view.EventData{Type: "click"})
			if got := evalSwitchText(t, pCtx, psw); got != "loading" {
				t.Fatalf("pre-mount click state = got %q, want loading", got)
			}
			for _, mh := range pm {
				mh.Fn(pCtx, nil)
			}
			pOwner.Dispose()
			<-preCancelled
			synctest.Wait()
		})

		// Concurrent click/focus triggers run Load at most once.
		synctest.Test(t, func(t *testing.T) {
			cCtx, cOwner := rx.NewRootContext(context.Background())
			defer cOwner.Dispose()

			var loadCount atomic.Int32
			cNode := h.Defer(cCtx, h.DeferOptions{
				Trigger:     h.DeferOnInteraction,
				Placeholder: h.T("idle"),
				Load: func(context.Context) error {
					loadCount.Add(1)
					return nil
				},
			}, func(context.Context) h.Node { return h.T("done") })
			_, _, cm, cev := inspectDefer(t, cNode)
			for _, mh := range cm {
				mh.Fn(cCtx, nil)
			}
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					if i%2 == 0 {
						cev["click"][0].Fn(view.EventData{Type: "click"})
					} else {
						cev["focus"][0].Fn(view.EventData{Type: "focus"})
					}
				}(i)
			}
			wg.Wait()
			synctest.Wait()
			if got := loadCount.Load(); got != 1 {
				t.Errorf("concurrent interaction loadCount = got %d, want 1", got)
			}
		})
	})
}
