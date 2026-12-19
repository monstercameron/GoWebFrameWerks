//go:build !js || !wasm

package testkit

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// The client snapshots the bubbling path before it runs any handler
// (app/events_wasm.go dispatch: "snapshots the propagation path before invoking
// any handlers"). An element removed from the DOM whose owner is still alive
// keeps its slot, so its handler and its ancestors' handlers still run. No
// public API removes a node without disposing its owner, so the button node
// is removed directly with removeNode.
func TestBugfixIssue22RemovedElementWithLiveOwnerStillBubbles(t *testing.T) {
	var (
		order   []string
		dom     *TestDOM
		btnNode *domNode
	)
	dom = Mount(t, func(context.Context) h.Node {
		return h.Div(
			h.TestID("outer"),
			h.OnClick(func(h.Event) { order = append(order, "outer") }),
			h.Div(
				h.TestID("wrap"),
				h.OnClick(func(h.Event) { order = append(order, "wrap") }),
				h.Button(
					h.TestID("btn"),
					h.OnClick(func(h.Event) {
						order = append(order, "btn")
						dom.removeNode(btnNode)
					}),
				),
			),
		)
	})
	btnNode = dom.ByTestID("btn").node

	dom.ByTestID("btn").DispatchEvent("click", view.EventData{})

	if dom.ByTestID("btn").Exists() {
		t.Fatal("expected btn to be removed from the tree during dispatch")
	}
	if got, want := strings.Join(order, ">"), "btn>wrap>outer"; got != want {
		t.Fatalf("handler order = %q, want %q", got, want)
	}
}
