package h_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type nonComparableErr struct {
	msg  string
	data []byte
}

func (e nonComparableErr) Error() string { return e.msg }

func inspectDefer(t *testing.T, node h.Node) (*view.ElementNode, *view.SwitchNode, []view.MountHook, map[string][]view.EventHandler) {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("expected *view.ElementNode, got %T", node)
	}
	if el.Tag != "div" {
		t.Fatalf("expected wrapper <div>, got <%s>", el.Tag)
	}
	var sw *view.SwitchNode
	var mounts []view.MountHook
	events := make(map[string][]view.EventHandler)
	for _, it := range el.Items {
		switch v := it.(type) {
		case *view.SwitchNode:
			sw = v
		case view.MountHook:
			mounts = append(mounts, v)
		case view.EventHandler:
			events[v.Event] = append(events[v.Event], v)
		}
	}
	if sw == nil {
		t.Fatal("missing *view.SwitchNode inside Defer wrapper")
	}
	return el, sw, mounts, events
}

func evalSwitchText(t *testing.T, ctx context.Context, sw *view.SwitchNode) string {
	t.Helper()
	_, render := sw.Eval(rx.Untracked())
	if render == nil {
		return ""
	}
	n := render(ctx)
	if tn, ok := n.(view.TextNode); ok {
		return tn.Content
	}
	return ""
}

func waitUntil(t *testing.T, timeout time.Duration, pred func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pred() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out after %v: %s", timeout, msg)
}

func TestDeferDefaultTriggerAndSSRPlaceholder(t *testing.T) {
	if (h.DeferOptions{}).Trigger != h.DeferOnViewport {
		t.Fatalf("default Trigger = %v, want DeferOnViewport", (h.DeferOptions{}).Trigger)
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var loaded, rendered atomic.Int32
	node := h.Defer(ctx, h.DeferOptions{
		Placeholder:    h.T("placeholder"),
		ContainerAttrs: []h.Item{h.ID("lazy-box")},
		Load: func(context.Context) error {
			loaded.Add(1)
			return nil
		},
	}, func(context.Context) h.Node {
		rendered.Add(1)
		return h.T("ready")
	})

	el, sw, mounts, _ := inspectDefer(t, node)
	hasID := false
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == "id" && a.Value == "lazy-box" {
			hasID = true
		}
	}
	if !hasID {
		t.Fatal("ContainerAttrs id=\"lazy-box\" was not applied to wrapper div")
	}

	// Before OnMount (e.g. during SSR), placeholder is always rendered and Load/render never run.
	if got := evalSwitchText(t, ctx, sw); got != "placeholder" {
		t.Fatalf("SSR branch = %q, want %q", got, "placeholder")
	}
	if loaded.Load() != 0 || rendered.Load() != 0 {
		t.Fatalf("expected 0 load/render before mount, got load=%d render=%d", loaded.Load(), rendered.Load())
	}

	// Mounting viewport trigger on native host stays safely on placeholder (no spurious fire).
	for _, mh := range mounts {
		mh.Fn(ctx, nil)
	}
	if got := evalSwitchText(t, ctx, sw); got != "placeholder" {
		t.Fatalf("native viewport post-mount branch = %q, want %q", got, "placeholder")
	}
}

func TestDeferImmediate(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.Defer(ctx, h.DeferOptions{
		Trigger:     h.DeferImmediate,
		Placeholder: h.T("placeholder"),
	}, func(context.Context) h.Node {
		return h.T("immediate-content")
	})

	_, sw, mounts, _ := inspectDefer(t, node)
	if got := evalSwitchText(t, ctx, sw); got != "placeholder" {
		t.Fatalf("before mount = %q, want placeholder", got)
	}
	for _, mh := range mounts {
		mh.Fn(ctx, nil)
	}
	if got := evalSwitchText(t, ctx, sw); got != "immediate-content" {
		t.Fatalf("after mount = %q, want immediate-content", got)
	}
}

func TestDeferWhen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		ready := rx.New(false)
		var loadCalls atomic.Int32

		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferWhen,
			When:        ready.Get,
			Placeholder: h.T("waiting"),
			Load: func(context.Context) error {
				loadCalls.Add(1)
				return nil
			},
		}, func(context.Context) h.Node {
			return h.T("revealed")
		})

		_, sw, mounts, _ := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		if got := evalSwitchText(t, ctx, sw); got != "waiting" {
			t.Fatalf("while When=false got %q, want waiting", got)
		}

		ready.Set(true)
		waitUntil(t, 500*time.Millisecond, func() bool {
			return evalSwitchText(t, ctx, sw) == "revealed"
		}, "after When=true did not transition to revealed")
		readyIdx, _ := sw.Eval(rx.Untracked())
		if loadCalls.Load() != 1 {
			t.Fatalf("loadCalls = %d, want 1", loadCalls.Load())
		}

		// Toggling back to false and true must not revert branch or re-trigger Load.
		ready.Set(false)
		ready.Set(true)
		if idx, _ := sw.Eval(rx.Untracked()); idx != readyIdx {
			t.Fatalf("branch index changed from %d to %d after re-toggle", readyIdx, idx)
		}
		if loadCalls.Load() != 1 {
			t.Fatalf("loadCalls after re-toggle = %d, want 1", loadCalls.Load())
		}
	})
}

func TestDeferWhenNilGetter(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.Defer(ctx, h.DeferOptions{
		Trigger:     h.DeferWhen,
		Placeholder: h.T("idle"),
	}, func(context.Context) h.Node {
		return h.T("nope")
	})
	_, sw, mounts, _ := inspectDefer(t, node)
	for _, mh := range mounts {
		mh.Fn(ctx, nil)
	}
	if got := evalSwitchText(t, ctx, sw); got != "idle" {
		t.Fatalf("got %q, want idle", got)
	}
}

func TestDeferOnTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferOnTimer,
			Delay:       25 * time.Millisecond,
			Placeholder: h.T("before-timer"),
		}, func(context.Context) h.Node {
			return h.T("after-timer")
		})

		_, sw, mounts, _ := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		if got := evalSwitchText(t, ctx, sw); got != "before-timer" {
			t.Fatalf("immediately after mount got %q, want before-timer", got)
		}

		waitUntil(t, 500*time.Millisecond, func() bool {
			return evalSwitchText(t, ctx, sw) == "after-timer"
		}, "timer trigger did not transition to after-timer")
	})
}

func TestDeferOnInteractionClickAndFocus(t *testing.T) {
	t.Run("click", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var renders atomic.Int32
		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferOnInteraction,
			Placeholder: h.T("interact"),
		}, func(context.Context) h.Node {
			renders.Add(1)
			return h.T("clicked")
		})
		_, sw, mounts, events := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		if len(events["click"]) != 1 || len(events["focus"]) != 1 {
			t.Fatalf("expected click and focus handlers, got click=%d focus=%d", len(events["click"]), len(events["focus"]))
		}
		if got := evalSwitchText(t, ctx, sw); got != "interact" {
			t.Fatalf("before click got %q, want interact", got)
		}
		events["click"][0].Fn(view.EventData{Type: "click"})
		events["focus"][0].Fn(view.EventData{Type: "focus"})
		if got := evalSwitchText(t, ctx, sw); got != "clicked" {
			t.Fatalf("after click got %q, want clicked", got)
		}
		if renders.Load() != 1 {
			t.Fatalf("renders = %d, want 1 (idempotent)", renders.Load())
		}
	})

	t.Run("focus", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferOnInteraction,
			Placeholder: h.T("interact"),
		}, func(context.Context) h.Node {
			return h.T("focused")
		})
		_, sw, mounts, events := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		events["focus"][0].Fn(view.EventData{Type: "focus"})
		if got := evalSwitchText(t, ctx, sw); got != "focused" {
			t.Fatalf("after focus got %q, want focused", got)
		}
	})
}

func TestDeferOnHover(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	node := h.Defer(ctx, h.DeferOptions{
		Trigger:     h.DeferOnHover,
		Placeholder: h.T("hover-me"),
	}, func(context.Context) h.Node {
		return h.T("hovered")
	})

	_, sw, mounts, events := inspectDefer(t, node)
	for _, mh := range mounts {
		mh.Fn(ctx, nil)
	}
	if len(events["mouseenter"]) != 1 {
		t.Fatalf("expected 1 mouseenter handler, got %d", len(events["mouseenter"]))
	}
	if got := evalSwitchText(t, ctx, sw); got != "hover-me" {
		t.Fatalf("before hover got %q, want hover-me", got)
	}
	events["mouseenter"][0].Fn(view.EventData{Type: "mouseenter"})
	if got := evalSwitchText(t, ctx, sw); got != "hovered" {
		t.Fatalf("after hover got %q, want hovered", got)
	}
}

func TestDeferAsyncLoadLoadingAndMinLoading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		started := make(chan struct{})
		release := make(chan struct{})

		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferImmediate,
			Placeholder: h.T("placeholder"),
			Loading:     h.T("loading..."),
			MinLoading:  40 * time.Millisecond,
			Load: func(context.Context) error {
				close(started)
				<-release
				return nil
			},
		}, func(context.Context) h.Node {
			return h.T("loaded-view")
		})

		_, sw, mounts, _ := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}

		<-started
		if got := evalSwitchText(t, ctx, sw); got != "loading..." {
			t.Fatalf("while Load running got %q, want loading...", got)
		}
		close(release)

		waitUntil(t, 500*time.Millisecond, func() bool {
			return evalSwitchText(t, ctx, sw) == "loaded-view"
		}, "did not transition from loading to loaded-view")
	})
}

func TestDeferAsyncLoadErrorFallback(t *testing.T) {
	t.Run("standard error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			wantErr := errors.New("boom")
			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferImmediate,
				Placeholder: h.T("placeholder"),
				Loading:     h.T("loading"),
				Load: func(context.Context) error {
					return wantErr
				},
				Error: func(err error) h.Node {
					return h.T("err:" + err.Error())
				},
			}, func(context.Context) h.Node {
				return h.T("should-not-render")
			})

			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}

			waitUntil(t, 500*time.Millisecond, func() bool {
				return evalSwitchText(t, ctx, sw) == "err:boom"
			}, "did not transition to error fallback")
		})
	})

	t.Run("non-comparable error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferImmediate,
				Placeholder: h.T("placeholder"),
				Load: func(context.Context) error {
					return nonComparableErr{msg: "noncmp", data: []byte{1, 2}}
				},
				Error: func(err error) h.Node {
					return h.T("err:" + err.Error())
				},
			}, func(context.Context) h.Node {
				return h.T("never")
			})

			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}

			waitUntil(t, 500*time.Millisecond, func() bool {
				return evalSwitchText(t, ctx, sw) == "err:noncmp"
			}, "did not transition to error fallback for non-comparable error")
		})
	})
}

func TestDeferOwnerDisposalCleanup(t *testing.T) {
	t.Run("disposal cancels pending timer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var renders atomic.Int32
			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferOnTimer,
				Delay:       40 * time.Millisecond,
				Placeholder: h.T("waiting"),
			}, func(context.Context) h.Node {
				renders.Add(1)
				return h.T("fired")
			})

			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			owner.Dispose()
			time.Sleep(80 * time.Millisecond)

			if got := evalSwitchText(t, ctx, sw); got != "waiting" {
				t.Fatalf("after dispose timer transitioned to %q, want waiting", got)
			}
			if renders.Load() != 0 {
				t.Fatalf("renders = %d, want 0 after dispose", renders.Load())
			}
		})
	})

	t.Run("disposal cancels in-flight Load", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			loadCancelled := make(chan struct{})
			loadDone := make(chan struct{})

			node := h.Defer(ctx, h.DeferOptions{
				Trigger:     h.DeferImmediate,
				Placeholder: h.T("placeholder"),
				Loading:     h.T("loading"),
				Load: func(loadCtx context.Context) error {
					defer close(loadDone)
					<-loadCtx.Done()
					close(loadCancelled)
					return loadCtx.Err()
				},
				Error: func(error) h.Node {
					return h.T("error")
				},
			}, func(context.Context) h.Node {
				return h.T("ready")
			})

			_, sw, mounts, _ := inspectDefer(t, node)
			for _, mh := range mounts {
				mh.Fn(ctx, nil)
			}
			owner.Dispose()

			select {
			case <-loadCancelled:
			case <-time.After(500 * time.Millisecond):
				t.Fatal("in-flight Load context was not cancelled on owner dispose")
			}
			<-loadDone
			if got := evalSwitchText(t, ctx, sw); got != "loading" {
				t.Fatalf("disposed Load mutated state to %q, want loading", got)
			}
		})
	})

	t.Run("disposal blocks subsequent interaction", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferOnInteraction,
			Placeholder: h.T("idle"),
		}, func(context.Context) h.Node {
			return h.T("active")
		})
		_, sw, mounts, events := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		owner.Dispose()
		events["click"][0].Fn(view.EventData{Type: "click"})
		if got := evalSwitchText(t, ctx, sw); got != "idle" {
			t.Fatalf("click after dispose transitioned to %q, want idle", got)
		}
	})

	t.Run("disposal blocks When watcher", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		whenSig := rx.New(false)
		node := h.Defer(ctx, h.DeferOptions{
			Trigger:     h.DeferWhen,
			When:        whenSig.Get,
			Placeholder: h.T("idle"),
		}, func(context.Context) h.Node {
			return h.T("active")
		})
		_, sw, mounts, _ := inspectDefer(t, node)
		for _, mh := range mounts {
			mh.Fn(ctx, nil)
		}
		owner.Dispose()
		whenSig.Set(true)
		if got := evalSwitchText(t, ctx, sw); got != "idle" {
			t.Fatalf("When=true after dispose transitioned to %q, want idle", got)
		}
	})
}
