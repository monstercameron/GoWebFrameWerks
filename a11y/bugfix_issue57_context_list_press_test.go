//go:build !js || !wasm

package a11y_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestBugfixIssue57ContextListInsidePressActivatesOnce covers #57: a real
// mousedown on a ContextMenu.List item must not dismiss the menu before the
// click runs, so the item fires exactly once and then the menu closes.
func TestBugfixIssue57ContextListInsidePressActivatesOnce(t *testing.T) {
	selected := 0
	var cm *a11y.ContextMenu
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		cm = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
			Items: []a11y.MenuItem{
				{Label: "Copy", OnSelect: func() { selected++ }},
				{Label: "Paste"},
			},
		})
		return h.Div(
			h.Button(h.Group(cm.Trigger()), h.TestID("bugfix57-trigger"), h.T("Open")),
			h.Div(
				h.Group(cm.List()),
				h.TestID("bugfix57-menu"),
				h.Button(h.Group(cm.Item(0)), h.TestID("bugfix57-item-0"), h.T("Copy")),
				h.Button(h.Group(cm.Item(1)), h.TestID("bugfix57-item-1"), h.T("Paste")),
			),
		)
	})

	cm.ShowAt(10, 10)
	dom.Flush()
	if !cm.Menu().OpenSignal().Peek() {
		t.Fatal("context menu did not open")
	}

	// A press on the item reaches the item's capture handler first, then the
	// document-level mousedown listener, in that order.
	item := dom.ByTestID("bugfix57-item-0")
	press := view.EventData{Type: "mousedown", Button: 0, Buttons: 1, Detail: 1}
	item.DispatchEvent("mousedown", press)
	dom.DispatchDocumentEvent("mousedown", press)
	dom.Flush()
	if !cm.Menu().OpenSignal().Peek() {
		t.Fatal("mousedown inside the list closed the menu before click")
	}
	item.Click()

	if selected != 1 {
		t.Fatalf("item OnSelect ran %d times, want 1", selected)
	}
	if cm.Menu().OpenSignal().Peek() {
		t.Fatal("menu stayed open after the item was activated")
	}
}
