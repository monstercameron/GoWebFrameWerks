//go:build js && wasm

package router

import (
	"syscall/js"
	"testing"
)

func TestBugfixDefaultDirtyConfirmWindowAndGlobal(t *testing.T) {
	t.Run("reads window.confirm when globalThis.confirm absent", func(t *testing.T) {
		saveJSGlobal(t, "window")
		saveJSGlobal(t, "confirm")
		js.Global().Set("confirm", js.Undefined())

		win := js.Global().Get("Object").New()
		var gotMsg string
		confirmFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			gotMsg = args[0].String()
			return true
		})
		t.Cleanup(confirmFn.Release)
		win.Set("confirm", confirmFn)
		js.Global().Set("window", win)

		if got := defaultDirtyConfirm("Discard changes?"); !got || gotMsg != "Discard changes?" {
			t.Fatalf("got (%v, %q), want (true, %q)", got, gotMsg, "Discard changes?")
		}
	})

	t.Run("falls back to globalThis.confirm when window.confirm absent", func(t *testing.T) {
		saveJSGlobal(t, "window")
		saveJSGlobal(t, "confirm")
		js.Global().Set("window", js.Global().Get("Object").New())

		var gotMsg string
		confirmFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			gotMsg = args[0].String()
			return true
		})
		t.Cleanup(confirmFn.Release)
		js.Global().Set("confirm", confirmFn)

		if got := defaultDirtyConfirm("Leave?"); !got || gotMsg != "Leave?" {
			t.Fatalf("got (%v, %q), want (true, %q)", got, gotMsg, "Leave?")
		}
	})

	t.Run("returns false when a replaced confirm gives no boolean", func(t *testing.T) {
		saveJSGlobal(t, "window")
		saveJSGlobal(t, "confirm")
		promise := js.Global().Get("Promise").Call("resolve", true)
		for _, answer := range []js.Value{js.Undefined(), js.Null(), promise} {
			confirmFn := js.FuncOf(func(js.Value, []js.Value) any { return answer })
			t.Cleanup(confirmFn.Release)
			win := js.Global().Get("Object").New()
			win.Set("confirm", confirmFn)
			js.Global().Set("window", win)
			js.Global().Set("confirm", confirmFn)
			if defaultDirtyConfirm("Leave?") {
				t.Errorf("window.confirm answering %v got true, want false", answer)
			}
			js.Global().Set("window", js.Undefined())
			if defaultDirtyConfirm("Leave?") {
				t.Errorf("confirm answering %v got true, want false", answer)
			}
		}
	})

	t.Run("returns false when neither exists", func(t *testing.T) {
		saveJSGlobal(t, "window")
		saveJSGlobal(t, "confirm")
		js.Global().Set("window", js.Global().Get("Object").New())
		js.Global().Set("confirm", js.Undefined())

		if got := defaultDirtyConfirm("Leave?"); got {
			t.Fatalf("got %v, want false", got)
		}
	})
}
