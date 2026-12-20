//go:build !js || !wasm

package a11y_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestContextMenuTriggerIDOption(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
	}{
		{name: "generated"},
		{name: "custom", id: "app-context-trigger"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cm *a11y.ContextMenu
			dom := testkit.Mount(t, func(ctx context.Context) h.Node {
				cm = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
					TriggerID: tc.id,
					Items:     []a11y.MenuItem{{Label: "Copy"}},
				})
				return h.Div(
					h.Button(cm.Trigger(), h.TestID("trigger"), h.T("Canvas")),
					h.Div(cm.List(), h.TestID("panel"), h.Button(cm.Item(0), h.T("Copy"))),
				)
			})
			dom.Flush()

			wantID := tc.id
			if wantID == "" {
				wantID = cm.TriggerID()
			}
			if got := cm.TriggerID(); got != wantID {
				t.Fatalf("TriggerID() = %q, want %q", got, wantID)
			}
			if got, _ := dom.ByTestID("trigger").Attr("id"); got != wantID {
				t.Fatalf("trigger id = %q, want %q", got, wantID)
			}
			if got, _ := dom.ByTestID("trigger").Attr("aria-controls"); got != cm.ID() {
				t.Fatalf("aria-controls = %q, want %q", got, cm.ID())
			}
			if got, _ := dom.ByTestID("panel").Attr("aria-labelledby"); got != wantID {
				t.Fatalf("aria-labelledby = %q, want %q", got, wantID)
			}

			cm.ShowAt(1, 2)
			dom.Flush()
			dom.ByRole("menuitem", "Copy").KeyDown("Escape")
			if got := dom.FocusedID(); got != wantID {
				t.Fatalf("Escape focus = %q, want %q", got, wantID)
			}
		})
	}
}
