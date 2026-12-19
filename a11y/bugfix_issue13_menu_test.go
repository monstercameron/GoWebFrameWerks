//go:build !js || !wasm

package a11y_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestBugfixIssue13ContextMenuOutsideMouseDownKeepsFocus covers #13 item 1: a
// mousedown outside an open context menu dismisses it without moving focus back
// to the trigger, which would steal focus from the element the user clicked.
func TestBugfixIssue13ContextMenuOutsideMouseDownKeepsFocus(t *testing.T) {
	var cm *a11y.ContextMenu
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		cm = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
			Items: []a11y.MenuItem{{Label: "Copy"}, {Label: "Paste"}},
		})
		return h.Div(
			h.Button(h.Items(cm.Trigger()), h.TestID("bugfix13-trigger"), h.T("Open")),
			h.Button(h.TestID("bugfix13-outside"), h.T("Outside")),
			h.Div(
				h.Items(cm.List()),
				h.TestID("bugfix13-menu"),
				h.Button(h.Items(cm.Item(0)), h.TestID("bugfix13-item-0"), h.T("Copy")),
				h.Button(h.Items(cm.Item(1)), h.TestID("bugfix13-item-1"), h.T("Paste")),
			),
		)
	})

	cm.ShowAt(10, 10)
	dom.Flush()
	if !cm.Menu().OpenSignal().Peek() {
		t.Fatal("context menu did not open")
	}

	// An outside click reaches the document listener; it does not target the trigger.
	dom.DispatchDocumentEvent("mousedown", view.EventData{Type: "mousedown", Button: 0, Buttons: 1, Detail: 1})
	dom.Flush()

	if cm.Menu().OpenSignal().Peek() {
		t.Fatal("outside mousedown left the context menu open")
	}
	if got := dom.FocusedID(); got == cm.TriggerID() {
		t.Fatalf("focus moved to the trigger %q after an outside click, want focus left where the click put it", got)
	}
}

// TestBugfixIssue13MenuTabStopWhenActiveDisabled covers #13 item 2: when the
// active item becomes disabled while the menu is open, the first enabled item
// must take the roving tab stop, so the open menu keeps one reachable stop.
func TestBugfixIssue13MenuTabStopWhenActiveDisabled(t *testing.T) {
	disableFirst := rx.New(false)
	var m *a11y.Menu
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		m = a11y.NewMenu(ctx, a11y.MenuOptions{
			Items: []a11y.MenuItem{
				{Label: "First", DisabledFn: func(tr *rx.Track) bool { return disableFirst.Get(tr) }},
				{Label: "Second"},
			},
		})
		return h.Div(
			h.Button(h.Items(m.Trigger()), h.TestID("bugfix13-menu-trigger"), h.T("Menu")),
			h.Div(
				h.Items(m.Menu()),
				h.TestID("bugfix13-panel"),
				h.Button(h.Items(m.Item(0)), h.TestID("bugfix13-first"), h.T("First")),
				h.Button(h.Items(m.Item(1)), h.TestID("bugfix13-second"), h.T("Second")),
			),
		)
	})

	m.Show()
	dom.Flush()
	disableFirst.Set(true)
	dom.Flush()

	if got, _ := dom.ByTestID("bugfix13-second").Attr("tabindex"); got != "0" {
		t.Fatalf("second item tabindex = %q, want 0 when the active first item is disabled", got)
	}
	if got, _ := dom.ByTestID("bugfix13-first").Attr("tabindex"); got == "0" {
		t.Fatal("disabled first item must not hold the tab stop")
	}
}
