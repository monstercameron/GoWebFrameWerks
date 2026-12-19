//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// h never builds a handler without a function, but the view type can carry one.
// The client attaches nothing for it, so its Prevent flag must not cancel the
// default action in the harness either.
func TestBugfixIssue22NilHandlerDoesNotPrevent(t *testing.T) {
	tests := []struct {
		name string
		fn   func(view.EventData)
		want bool
	}{
		{name: "nil function is not attached", fn: nil, want: false},
		{name: "attached function with Prevent prevents", fn: func(view.EventData) {}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Button(h.TestID("b"), view.EventHandler{Event: "click", Fn: tc.fn, Prevent: true})
			})
			got := dom.ByTestID("b").DispatchEvent("click", view.EventData{})
			if got != tc.want {
				t.Fatalf("prevented = %v, want %v", got, tc.want)
			}
		})
	}
}
