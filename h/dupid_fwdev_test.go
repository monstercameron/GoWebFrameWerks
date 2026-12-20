//go:build fwdev

package h

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// TestWarnDuplicateIDs covers #80: an element that receives two id attributes
// reports the conflict once, naming both ids, and stays silent otherwise.
func TestWarnDuplicateIDs(t *testing.T) {
	cases := []struct {
		name  string
		items []Item
		want  []string
	}{
		{name: "no id", items: []Item{Attr("data-x", "y")}},
		{name: "single id", items: []Item{ID("one")}},
		{name: "two ids", items: []Item{ID("menu-4-trigger"), ID("actions")}, want: []string{"menu-4-trigger", "actions", "MenuOptions.TriggerID"}},
		{name: "menubar", items: []Item{Role("menubar"), ID("menubar-1"), ID("mine")}, want: []string{"MenubarOptions.ID"}},
		{name: "toolbar", items: []Item{Role("toolbar"), ID("toolbar-1"), ID("mine")}, want: []string{"ToolbarOptions.ID"}},
		{name: "id inside group", items: []Item{Items(ID("a"), Attr("data-c", "c")), ID("b")}, want: []string{`"a"`, `"b"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			devhook.SetWarnHook(func(msg string) { got = append(got, msg) })
			t.Cleanup(func() { devhook.SetWarnHook(nil) })

			_ = Button(tc.items...)

			if len(tc.want) == 0 {
				if len(got) != 0 {
					t.Fatalf("got %d warnings %q, want none", len(got), got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d warnings %q, want 1", len(got), got)
			}
			for _, sub := range tc.want {
				if !strings.Contains(got[0], sub) {
					t.Fatalf("warning %q, want it to contain %q", got[0], sub)
				}
			}
		})
	}
}
