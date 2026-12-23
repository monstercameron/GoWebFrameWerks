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

// TestDispatchEventTargetEditable checks that TestEl.DispatchEvent (the
// internal view.EventData entry point) derives TargetEditable from the element
// for keyboard events and leaves non-keyboard events false.
func TestDispatchEventTargetEditable(t *testing.T) {
	cases := []struct {
		name  string
		build func(onEv func(h.Event)) h.Node
		event string
		data  view.EventData
		want  bool
	}{
		{
			name:  "input_keydown",
			build: func(onEv func(h.Event)) h.Node { return h.Input(h.TestID("t"), h.OnKeyDown(onEv)) },
			event: "keydown",
			data:  view.EventData{Key: "a"},
			want:  true,
		},
		{
			name:  "input_click",
			build: func(onEv func(h.Event)) h.Node { return h.Input(h.TestID("t"), h.OnClick(onEv)) },
			event: "click",
			data:  view.EventData{},
			want:  false,
		},
		{
			name:  "div_keydown_explicit",
			build: func(onEv func(h.Event)) h.Node { return h.Div(h.TestID("t"), h.OnKeyDown(onEv)) },
			event: "keydown",
			data:  view.EventData{Key: "a", TargetEditable: true},
			want:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return tc.build(func(e h.Event) { got = e.TargetEditable() })
			})
			dom.ByTestID("t").DispatchEvent(tc.event, tc.data)
			if got != tc.want {
				t.Fatalf("TargetEditable: got %v, want %v", got, tc.want)
			}
		})
	}
}
