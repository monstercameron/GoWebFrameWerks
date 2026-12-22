//go:build !js || !wasm

package a11y_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestMenuTriggerIDOption covers #13: an application that sets the trigger id
// through MenuOptions.TriggerID must see that id on the trigger element and in
// the menu's aria-labelledby, with no generated id left behind.
func TestMenuTriggerIDOption(t *testing.T) {
	const want = "app-menu-trigger"
	var m *a11y.Menu
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		m = a11y.NewMenu(ctx, a11y.MenuOptions{
			TriggerID: want,
			Items:     []a11y.MenuItem{{Label: "One"}},
		})
		return h.Div(
			h.Button(h.Group(m.Trigger()), h.TestID("trigger"), h.T("Menu")),
			h.Div(
				h.Group(m.Menu()),
				h.TestID("panel"),
				h.Button(h.Group(m.Item(0)), h.T("One")),
			),
		)
	})
	dom.Flush()

	if got := m.TriggerID(); got != want {
		t.Fatalf("TriggerID() = %q, want %q", got, want)
	}
	if got, _ := dom.ByTestID("trigger").Attr("id"); got != want {
		t.Fatalf("trigger id = %q, want %q", got, want)
	}
	if got, _ := dom.ByTestID("panel").Attr("aria-labelledby"); got != want {
		t.Fatalf("aria-labelledby = %q, want %q", got, want)
	}
}
