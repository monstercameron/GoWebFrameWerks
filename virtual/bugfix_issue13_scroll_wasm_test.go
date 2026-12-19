//go:build js && wasm

package virtual

import (
	"syscall/js"
	"testing"
)

// TestBugfixIssue13ScrollNumberNonNumbers covers #13 item 6: a DOM scroll or
// height property that is not a number reads as 0 instead of panicking.
func TestBugfixIssue13ScrollNumberNonNumbers(t *testing.T) {
	cases := []struct {
		name string
		v    js.Value
		want float64
	}{
		{name: "number", v: js.ValueOf(3.5), want: 3.5},
		{name: "string", v: js.ValueOf("12"), want: 0},
		{name: "undefined", v: js.Undefined(), want: 0},
		{name: "null", v: js.Null(), want: 0},
		{name: "object", v: js.Global().Get("Object").New(), want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scrollNumber(tc.v); got != tc.want {
				t.Fatalf("scrollNumber(%s) got %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
