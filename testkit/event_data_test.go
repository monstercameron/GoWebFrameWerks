//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// pointerSnapshot records the h.Event accessors a pointermove handler sees.
type pointerSnapshot struct {
	clientX, clientY, pageX, pageY float64
	offsetX, offsetY               float64
	pointerID                      int
	pointerType                    string
	button, buttons                int
}

func snapshotEvent(e h.Event) pointerSnapshot {
	return pointerSnapshot{
		clientX: e.ClientX(), clientY: e.ClientY(),
		pageX: e.PageX(), pageY: e.PageY(),
		offsetX: e.OffsetX(), offsetY: e.OffsetY(),
		pointerID: e.PointerID(), pointerType: e.PointerType(),
		button: e.Button(), buttons: e.Buttons(),
	}
}

// TestEventDataPointerMoveFromExternalPackage dispatches a nonzero pointermove
// through the public testkit.EventData type and checks that element, document
// and window handlers observe the same coordinates, pointer type and buttons.
func TestEventDataPointerMoveFromExternalPackage(t *testing.T) {
	want := testkit.EventData{
		ClientX: 120.5, ClientY: 44, PageX: 130.5, PageY: 54,
		OffsetX: 12.25, OffsetY: 9.5, PointerID: 7, PointerType: "pen",
		Button: 0, Buttons: 1,
	}
	wantSnap := pointerSnapshot{
		clientX: 120.5, clientY: 44, pageX: 130.5, pageY: 54,
		offsetX: 12.25, offsetY: 9.5, pointerID: 7, pointerType: "pen",
		button: 0, buttons: 1,
	}

	var elGot, docGot, winGot []pointerSnapshot
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.TestID("chart"),
			h.OnPointerMove(func(e h.Event) { elGot = append(elGot, snapshotEvent(e)) }),
			h.OnDocument("pointermove", func(e h.Event) { docGot = append(docGot, snapshotEvent(e)) }),
			h.OnWindow("pointermove", func(e h.Event) { winGot = append(winGot, snapshotEvent(e)) }),
		)
	})

	dom.ByTestID("chart").DispatchEventData("pointermove", want)
	dom.DispatchDocumentEventData("pointermove", want)
	dom.DispatchWindowEventData("pointermove", want)

	tests := []struct {
		name string
		got  []pointerSnapshot
	}{
		{name: "element", got: elGot},
		{name: "document", got: docGot},
		{name: "window", got: winGot},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.got) != 1 {
				t.Fatalf("handler calls = %d, want 1", len(tc.got))
			}
			if got := tc.got[0]; got != wantSnap {
				t.Fatalf("snapshot = %+v, want %+v", got, wantSnap)
			}
		})
	}
}

// TestEventDataZeroValueDispatchesPointerMove checks that the zero EventData
// still runs a pointermove handler and reports the type from the event name.
func TestEventDataZeroValueDispatchesPointerMove(t *testing.T) {
	var gotType string
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.TestID("zone"),
			h.OnPointerMove(func(e h.Event) { gotType = e.Type() }),
		)
	})
	dom.ByTestID("zone").DispatchEventData("PointerMove", testkit.EventData{})
	if gotType != "pointermove" {
		t.Fatalf("event type = %q, want %q", gotType, "pointermove")
	}
}
