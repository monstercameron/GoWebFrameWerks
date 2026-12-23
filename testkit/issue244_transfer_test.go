//go:build !js || !wasm

package testkit_test

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// Issue #244: a page can say beforehand what letting go will do, because a drag
// tells its types before the drop.
func TestIssue244DragTellsItsTypes(t *testing.T) {
	var types []string
	var hasFiles bool
	record := func(e h.Event) { types, hasFiles = e.DataTypes(), e.HasFiles() }
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Div(h.TestID("zone"),
			h.OnDragOver(func(e h.Event) {
				record(e)
				e.PreventDefault()
				if e.HasFiles() {
					e.SetDropEffect(h.DropCopy)
				} else {
					e.SetDropEffect(h.DropNone)
				}
			}),
			h.OnDrop(record), h.OnPaste(record), h.OnClick(record),
		)
	})
	zone := dom.ByTestID("zone")
	if got := dom.DropEffect(); got != "" {
		t.Fatalf("drop effect before any drag got %q, want none", got)
	}
	cases := []struct {
		name   string
		do     func()
		want   []string
		files  bool
		effect h.DropEffect
	}{
		{"files over the zone", func() { zone.DispatchEventData("dragover", testkit.EventData{DataTypes: "Files"}) }, []string{"Files"}, true, h.DropCopy},
		{"text over the zone", func() { zone.DispatchEventData("dragover", testkit.EventData{DataTypes: "text/plain, text/uri-list"}) }, []string{"text/plain", "text/uri-list"}, false, h.DropNone},
		{"files dropped", func() { zone.DropFiles(device.NewMemoryFile("a.txt", "", nil)) }, []string{"Files"}, true, h.DropNone},
		{"text pasted", func() { zone.DispatchEventData("paste", testkit.EventData{DataText: "hi"}) }, []string{"text/plain"}, false, h.DropNone},
		{"a click", func() { zone.Click() }, nil, false, h.DropNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			types, hasFiles = []string{"stale"}, !tc.files
			tc.do()
			if !slices.Equal(types, tc.want) || hasFiles != tc.files {
				t.Errorf("types got %q, files %v, want %q, %v", types, hasFiles, tc.want, tc.files)
			}
			if got := dom.DropEffect(); got != tc.effect {
				t.Errorf("drop effect got %q, want %q", got, tc.effect)
			}
		})
	}
}
