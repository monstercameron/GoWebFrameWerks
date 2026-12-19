//go:build js && wasm

package anim

import (
	"syscall/js"
	"testing"
)

// TestBugfixIssue14MediaMatchesNonBoolean covers #14 item 7: a matches flag
// that is missing or not a boolean reads as false instead of panicking.
func TestBugfixIssue14MediaMatchesNonBoolean(t *testing.T) {
	obj := func(v any) js.Value {
		o := js.Global().Get("Object").New()
		o.Set("matches", v)
		return o
	}
	cases := []struct {
		name string
		mql  js.Value
		want bool
	}{
		{name: "true", mql: obj(true), want: true},
		{name: "false", mql: obj(false), want: false},
		{name: "string", mql: obj("true"), want: false},
		{name: "undefined", mql: obj(js.Undefined()), want: false},
		{name: "missing", mql: js.Global().Get("Object").New(), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mediaMatches(tc.mql); got != tc.want {
				t.Fatalf("mediaMatches(%s) got %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
