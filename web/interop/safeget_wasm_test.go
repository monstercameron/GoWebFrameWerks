//go:build js && wasm

package interop_test

import (
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func TestSafeGetAndSafeSetWasmGuardsThrowingGetter(t *testing.T) {
	obj := js.Global().Get("Object").New()
	obj.Set("ok", "hello")

	got, err := interop.SafeGet(obj, "ok")
	if err != nil {
		t.Fatalf("SafeGet(ok) unexpected error: %v", err)
	}
	if v, ok := got.(js.Value); !ok || v.String() != "hello" {
		t.Fatalf("SafeGet(ok) = %v, want hello", got)
	}

	// Define a JS getter that throws a genuine JS Error (like window.indexedDB
	// in a sandboxed iframe) to prove SafeGet converts JS exceptions into Go
	// errors without crashing the Wasm runtime.
	desc := js.Global().Get("Object").New()
	getter := js.Global().Get("Function").New(`throw new Error("SecurityError: blocked getter");`)
	desc.Set("get", getter)
	desc.Set("configurable", true)
	js.Global().Get("Object").Call("defineProperty", obj, "blocked", desc)

	val, err := interop.SafeGet(obj, "blocked")
	if err == nil {
		t.Fatalf("SafeGet(blocked) expected error, got val=%v", val)
	}

	if err := interop.SafeSet(obj, "written", 42); err != nil {
		t.Fatalf("SafeSet(written) unexpected error: %v", err)
	}
	if obj.Get("written").Int() != 42 {
		t.Fatalf("obj.written = %v, want 42", obj.Get("written"))
	}
}
