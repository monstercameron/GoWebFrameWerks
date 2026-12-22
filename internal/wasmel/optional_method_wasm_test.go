//go:build js && wasm

package wasmel

import (
	"syscall/js"
	"testing"
)

func TestOptionalMethods(t *testing.T) {
	tests := []struct {
		method string
		call   func(*Handle)
	}{
		{"focus", (*Handle).Focus},
		{"blur", (*Handle).Blur},
		{"showModal", (*Handle).ShowModal},
		{"close", (*Handle).Close},
		{"select", (*Handle).Select},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			el := js.Global().Get("Object").New()
			tc.call(New(el)) // No such method: must not panic.
			tc.call(New(js.Null()))

			calls := 0
			fn := js.FuncOf(func(this js.Value, _ []js.Value) any {
				if this.Equal(el) {
					calls++
				}
				return nil
			})
			defer fn.Release()
			el.Set(tc.method, fn)
			tc.call(New(el))
			if calls != 1 {
				t.Errorf("%s calls on the element got %d, want 1", tc.method, calls)
			}
		})
	}
}
