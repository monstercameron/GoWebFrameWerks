//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestDocumentShortcutSkipEditable drives a mounted Shortcut through the
// document dispatch path: the slash key is handled on a page target and left
// alone (not prevented, not handled) when the target is editable.
func TestDocumentShortcutSkipEditable(t *testing.T) {
	calls := 0
	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(
			h.TestID("root"),
			h.Shortcut("/", func(h.Event) { calls++ }, h.SkipEditable()),
		)
	})

	cases := []struct {
		name        string
		ev          view.EventData
		wantCalls   int
		wantPrevent bool
	}{
		{name: "page_target", ev: view.EventData{Key: "/"}, wantCalls: 1, wantPrevent: true},
		{name: "editable_target", ev: view.EventData{Key: "/", TargetEditable: true}, wantCalls: 0, wantPrevent: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls = 0
			prevented := dom.DispatchDocumentEvent("keydown", tc.ev)
			if calls != tc.wantCalls {
				t.Fatalf("handler calls: got %d, want %d", calls, tc.wantCalls)
			}
			if prevented != tc.wantPrevent {
				t.Fatalf("prevented: got %v, want %v", prevented, tc.wantPrevent)
			}
		})
	}
}
