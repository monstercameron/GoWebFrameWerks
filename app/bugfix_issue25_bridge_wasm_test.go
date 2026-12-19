//go:build js && wasm

package app

import (
	"syscall/js"
	"testing"
)

// bugfixIssue25BridgeFuncs lists every __FW_DOM__ member the Go side binds.
var bugfixIssue25BridgeFuncs = []string{
	"mountHTML", "flushOps", "getEl", "clearParent", "freeBatch", "removeRow", "swapRows",
}

// bugfixIssue25FullBridge returns a loader bridge object with every member
// set to a no-op function, then overrides the member named by replace with
// replacement (or deletes it when replacement is js.Undefined()).
func bugfixIssue25FullBridge(replace string, replacement js.Value) js.Value {
	b := js.Global().Get("Object").New()
	noop := js.Global().Call("eval", "(function(){})")
	for _, name := range bugfixIssue25BridgeFuncs {
		b.Set(name, noop)
	}
	if replace != "" {
		if replacement.IsUndefined() {
			b.Delete(replace)
		} else {
			b.Set(replace, replacement)
		}
	}
	return b
}

func TestBugfixIssue25PartialBridgeFallsBack(t *testing.T) {
	prev := js.Global().Get("__FW_DOM__")
	t.Cleanup(func() { js.Global().Set("__FW_DOM__", prev) })

	tests := []struct {
		name        string
		replace     string
		replacement js.Value
	}{
		{name: "full bridge is used", replace: ""},
		{name: "getEl missing", replace: "getEl", replacement: js.Undefined()},
		{name: "clearParent missing", replace: "clearParent", replacement: js.Undefined()},
		{name: "freeBatch missing", replace: "freeBatch", replacement: js.Undefined()},
		{name: "removeRow missing", replace: "removeRow", replacement: js.Undefined()},
		{name: "swapRows missing", replace: "swapRows", replacement: js.Undefined()},
		{name: "swapRows not a function", replace: "swapRows", replacement: js.ValueOf(7)},
		{name: "getEl null", replace: "getEl", replacement: js.Null()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			newFakeDOM(t)
			js.Global().Set("__FW_DOM__", bugfixIssue25FullBridge(tc.replace, tc.replacement))
			var enabled bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("runtime creation panicked: got %v, want no panic", r)
					}
				}()
				_, _, rt := newTestWasmRuntime(t, nil)
				enabled = rt.domBridge.enabled
			}()
			wantEnabled := tc.replace == ""
			if enabled != wantEnabled {
				t.Fatalf("bridge enabled: got %v, want %v", enabled, wantEnabled)
			}
		})
	}
}
