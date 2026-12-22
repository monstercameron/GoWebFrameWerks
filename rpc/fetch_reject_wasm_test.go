//go:build js && wasm

package rpc

import (
	"context"
	"strings"
	"syscall/js"
	"testing"
)

// TestCallSurvivesAnyFetchRejection covers a fetch that page code replaced and
// that rejects with something other than an Error: the call returns an error
// and does not panic.
func TestCallSurvivesAnyFetchRejection(t *testing.T) {
	object := js.Global().Get("Object")
	tests := []struct {
		name   string
		reason js.Value
		want   string
	}{
		{"error", js.Global().Get("Error").New("offline"), "offline"},
		{"string", js.ValueOf("offline"), "offline"},
		{"number", js.ValueOf(503), "503"},
		{"object without a message", object.New(), "[object Object]"},
		{"object without toString", object.Call("create", js.Null()), "js promise rejected"},
		{"undefined", js.Undefined(), "js promise rejected"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := js.Global()
			old := g.Get("fetch")
			fetch := js.FuncOf(func(js.Value, []js.Value) any {
				return g.Get("Promise").Call("reject", tc.reason)
			})
			g.Set("fetch", fetch)
			t.Cleanup(func() {
				g.Set("fetch", old)
				fetch.Release()
			})
			def := Query[string, int](NewRegistry(), "wasm.reject")
			_, err := def.Call(context.Background(), "x")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Call() error got %v, want one containing %q", err, tc.want)
			}
		})
	}
}
