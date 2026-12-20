//go:build fwdev && (!js || !wasm)

package a11y_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestMenuTriggerIDConflictWarns covers #80: an application h.ID on a menu
// trigger that also gets the generated id is reported in fwdev builds, naming
// both ids and pointing at MenuOptions.TriggerID.
func TestMenuTriggerIDConflictWarns(t *testing.T) {
	var got []string
	devhook.SetWarnHook(func(msg string) { got = append(got, msg) })
	t.Cleanup(func() { devhook.SetWarnHook(nil) })

	var m *a11y.Menu
	testkit.Mount(t, func(ctx context.Context) h.Node {
		m = a11y.NewMenu(ctx, a11y.MenuOptions{Items: []a11y.MenuItem{{Label: "One"}}})
		return h.Button(h.Items(m.Trigger()), h.ID("actions"), h.T("Menu"))
	})

	if len(got) != 1 {
		t.Fatalf("got %d warnings %q, want 1", len(got), got)
	}
	for _, sub := range []string{"actions", m.TriggerID(), "MenuOptions.TriggerID"} {
		if !strings.Contains(got[0], sub) {
			t.Fatalf("warning %q, want it to contain %q", got[0], sub)
		}
	}
}
