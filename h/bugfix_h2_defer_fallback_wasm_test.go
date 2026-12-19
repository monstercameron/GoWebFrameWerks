//go:build js && wasm

package h

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
)

// bugfixH2SaveGlobal restores a global JS value when the test finishes.
func bugfixH2SaveGlobal(t *testing.T, name string) {
	t.Helper()
	g := js.Global()
	prev := g.Get(name)
	t.Cleanup(func() {
		if prev.IsUndefined() {
			g.Delete(name)
		} else {
			g.Set(name, prev)
		}
	})
}

func TestBugfixH2ObserveDeferViewportFallsBackToMount(t *testing.T) {
	t.Run("constructor_throws_mounts_immediately", func(t *testing.T) {
		bugfixH2SaveGlobal(t, "IntersectionObserver")
		js.Global().Set("IntersectionObserver", js.Global().Get("Function").New(`throw new Error("no observer")`))

		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		visible := 0
		cleanup := observeDeferViewport(context.Background(), el, func() { visible++ })
		if cleanup == nil {
			t.Fatal("observeDeferViewport returned nil cleanup after constructor throw")
		}
		if visible != 1 {
			t.Fatalf("onVisible calls = got %d, want %d", visible, 1)
		}
		cleanup()
		cleanup()
		if visible != 1 {
			t.Fatalf("onVisible calls after cleanup = got %d, want %d", visible, 1)
		}
	})

	t.Run("observe_throws_disconnects_and_mounts_immediately", func(t *testing.T) {
		bugfixH2SaveGlobal(t, "IntersectionObserver")
		js.Global().Set("IntersectionObserver", js.Global().Get("Function").New("cb", `
			this.observe = function() { throw new Error("observe failed"); };
			this.disconnect = function() { globalThis.__bugfixH2ObsDisc = (globalThis.__bugfixH2ObsDisc || 0) + 1; };
		`))
		js.Global().Set("__bugfixH2ObsDisc", 0)
		t.Cleanup(func() { js.Global().Delete("__bugfixH2ObsDisc") })

		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		visible := 0
		cleanup := observeDeferViewport(context.Background(), el, func() { visible++ })
		if visible != 1 {
			t.Fatalf("onVisible calls = got %d, want %d", visible, 1)
		}
		cleanup()
		if got := js.Global().Get("__bugfixH2ObsDisc").Int(); got != 1 {
			t.Fatalf("disconnect calls = got %d, want %d", got, 1)
		}
	})
}

func TestBugfixH2ScheduleDeferIdleFallsBackToTimer(t *testing.T) {
	t.Run("requestIdleCallback_throws_uses_setTimeout", func(t *testing.T) {
		bugfixH2SaveGlobal(t, "requestIdleCallback")
		bugfixH2SaveGlobal(t, "setTimeout")
		bugfixH2SaveGlobal(t, "clearTimeout")
		bugfixH2SaveGlobal(t, "__bugfixH2TimerCB")
		bugfixH2SaveGlobal(t, "__bugfixH2Cleared")
		js.Global().Set("requestIdleCallback", js.Global().Get("Function").New(`throw new Error("blocked")`))
		js.Global().Set("setTimeout", js.Global().Get("Function").New("cb", "globalThis.__bugfixH2TimerCB = cb; return 7;"))
		js.Global().Set("clearTimeout", js.Global().Get("Function").New("id", "globalThis.__bugfixH2Cleared = id;"))

		fired := 0
		cleanup := scheduleDeferIdle(context.Background(), func() { fired++ })
		if cleanup == nil {
			t.Fatal("scheduleDeferIdle returned nil cleanup after requestIdleCallback throw")
		}
		if fired != 0 {
			t.Fatalf("fired before timer = got %d, want %d", fired, 0)
		}
		js.Global().Get("__bugfixH2TimerCB").Invoke()
		if fired != 1 {
			t.Fatalf("fired after timer = got %d, want %d", fired, 1)
		}
		cleanup()
		if fired != 1 {
			t.Fatalf("fired after cleanup = got %d, want %d", fired, 1)
		}
	})

	t.Run("cancel_before_timer_clears_timeout", func(t *testing.T) {
		bugfixH2SaveGlobal(t, "requestIdleCallback")
		bugfixH2SaveGlobal(t, "setTimeout")
		bugfixH2SaveGlobal(t, "clearTimeout")
		bugfixH2SaveGlobal(t, "__bugfixH2Cleared")
		js.Global().Set("requestIdleCallback", js.Global().Get("Function").New(`throw new Error("blocked")`))
		js.Global().Set("setTimeout", js.Global().Get("Function").New("cb", "return 9;"))
		js.Global().Set("clearTimeout", js.Global().Get("Function").New("id", "globalThis.__bugfixH2Cleared = id;"))

		fired := 0
		cleanup := scheduleDeferIdle(context.Background(), func() { fired++ })
		cleanup()
		if got := js.Global().Get("__bugfixH2Cleared").Int(); got != 9 {
			t.Fatalf("clearTimeout id = got %d, want %d", got, 9)
		}
		if fired != 0 {
			t.Fatalf("fired after cancel = got %d, want %d", fired, 0)
		}
	})

	t.Run("all_schedulers_throw_returns_safe_noop", func(t *testing.T) {
		bugfixH2SaveGlobal(t, "requestIdleCallback")
		bugfixH2SaveGlobal(t, "setTimeout")
		js.Global().Set("requestIdleCallback", js.Global().Get("Function").New(`throw new Error("blocked")`))
		js.Global().Set("setTimeout", js.Global().Get("Function").New(`throw new Error("blocked")`))

		fired := 0
		cleanup := scheduleDeferIdle(context.Background(), func() { fired++ })
		if cleanup == nil {
			t.Fatal("scheduleDeferIdle returned nil cleanup when all schedulers throw")
		}
		cleanup()
		cleanup()
		if fired != 0 {
			t.Fatalf("fired = got %d, want %d", fired, 0)
		}
	})
}
