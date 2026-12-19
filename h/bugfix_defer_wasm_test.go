//go:build js && wasm

package h

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
)

func saveGlobalJS(t *testing.T, name string) {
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

func TestBugfixObserveDeferViewportThrowReturnsNonNilCleanup(t *testing.T) {
	t.Run("constructor_throws", func(t *testing.T) {
		saveGlobalJS(t, "IntersectionObserver")
		js.Global().Set("IntersectionObserver", js.Global().Get("Function").New(`throw new Error("no observer")`))

		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		cleanup := observeDeferViewport(context.Background(), el, func() {})
		if cleanup == nil {
			t.Fatal("observeDeferViewport returned nil cleanup after constructor throw")
		}
		cleanup()
		cleanup()
	})

	t.Run("observe_throws_disconnects_and_returns_non_nil_cleanup", func(t *testing.T) {
		saveGlobalJS(t, "IntersectionObserver")
		obsCtor := js.Global().Get("Function").New("cb", `
			this.observe = function() { throw new Error("observe failed"); };
			this.disconnect = function() { globalThis.__bugfixObsDisc = (globalThis.__bugfixObsDisc || 0) + 1; };
		`)
		js.Global().Set("IntersectionObserver", obsCtor)
		js.Global().Set("__bugfixObsDisc", 0)
		t.Cleanup(func() { js.Global().Delete("__bugfixObsDisc") })

		el := newElRef(wasmel.New(js.Global().Get("Object").New()))
		cleanup := observeDeferViewport(context.Background(), el, func() {})
		if cleanup == nil {
			t.Fatal("observeDeferViewport returned nil cleanup after observe throw")
		}
		cleanup()
		if got := js.Global().Get("__bugfixObsDisc").Int(); got != 1 {
			t.Fatalf("disconnect calls got %d, want 1", got)
		}
	})
}

func TestBugfixScheduleDeferIdleThrowReturnsNonNilCleanup(t *testing.T) {
	t.Run("requestIdleCallback_throws", func(t *testing.T) {
		saveGlobalJS(t, "requestIdleCallback")
		js.Global().Set("requestIdleCallback", js.Global().Get("Function").New(`throw new Error("blocked")`))

		cleanup := scheduleDeferIdle(context.Background(), func() {})
		if cleanup == nil {
			t.Fatal("scheduleDeferIdle returned nil cleanup after requestIdleCallback throw")
		}
		cleanup()
		cleanup()
	})

	t.Run("setTimeout_throws", func(t *testing.T) {
		saveGlobalJS(t, "requestIdleCallback")
		saveGlobalJS(t, "setTimeout")
		js.Global().Set("requestIdleCallback", js.Undefined())
		js.Global().Set("setTimeout", js.Global().Get("Function").New(`throw new Error("blocked")`))

		cleanup := scheduleDeferIdle(context.Background(), func() {})
		if cleanup == nil {
			t.Fatal("scheduleDeferIdle returned nil cleanup after setTimeout throw")
		}
		cleanup()
		cleanup()
	})
}
