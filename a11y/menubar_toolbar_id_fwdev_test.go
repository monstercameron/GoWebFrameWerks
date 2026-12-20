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

// TestBarIDDiagnostic covers #113: an application h.ID on a menubar or toolbar
// is reported with the matching option, and the ID option stays silent.
func TestBarIDDiagnostic(t *testing.T) {
	cases := []struct {
		name string
		mk   func(ctx context.Context) h.Node
		want string
	}{
		{"menubar conflict", func(ctx context.Context) h.Node {
			mb := a11y.NewMenubar(ctx, a11y.MenubarOptions{})
			return h.Div(mb.Bar(), h.ID("editor-menus"))
		}, "MenubarOptions.ID"},
		{"toolbar conflict", func(ctx context.Context) h.Node {
			tb := a11y.NewToolbar(ctx, a11y.ToolbarOptions{Count: 1})
			return h.Div(tb.Toolbar(), h.ID("editor-tools"))
		}, "ToolbarOptions.ID"},
		{"menubar option", func(ctx context.Context) h.Node {
			mb := a11y.NewMenubar(ctx, a11y.MenubarOptions{ID: "editor-menus"})
			return h.Div(mb.Bar())
		}, ""},
		{"toolbar option", func(ctx context.Context) h.Node {
			tb := a11y.NewToolbar(ctx, a11y.ToolbarOptions{Count: 1, ID: "editor-tools"})
			return h.Div(tb.Toolbar())
		}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			devhook.SetWarnHook(func(msg string) { got = append(got, msg) })
			t.Cleanup(func() { devhook.SetWarnHook(nil) })
			testkit.Mount(t, tc.mk)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("got warnings %q, want none", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tc.want) || strings.Contains(got[0], "MenuOptions.TriggerID") {
				t.Fatalf("got %q, want one warning naming %s", got, tc.want)
			}
		})
	}
}
