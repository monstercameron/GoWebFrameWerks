//go:build js && wasm

package h_test

import (
	"slices"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Issue #244: the types are known while something is dragged, the files are not.
func TestIssue244TransferWasm(t *testing.T) {
	cases := []struct {
		name  string
		raw   map[string]any
		want  []string
		files bool
	}{
		{"files over the page", map[string]any{"dataTransfer": map[string]any{"types": []any{"Files"}, "files": []any{}}}, []string{"Files"}, true},
		{"a link", map[string]any{"dataTransfer": map[string]any{"types": []any{"text/uri-list", "text/plain"}}}, []string{"text/uri-list", "text/plain"}, false},
		{"a paste", map[string]any{"clipboardData": map[string]any{"types": []any{"text/html", "Files"}}}, []string{"text/html", "Files"}, true},
		{"nothing", map[string]any{"dataTransfer": map[string]any{"types": []any{}}}, nil, false},
		{"no list", map[string]any{"dataTransfer": map[string]any{}}, nil, false},
		{"another event", map[string]any{}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := h.NewEvent(view.EventData{RawVal: js.ValueOf(tc.raw)})
			if got := ev.DataTypes(); !slices.Equal(got, tc.want) {
				t.Errorf("DataTypes got %q, want %q", got, tc.want)
			}
			if got := ev.HasFiles(); got != tc.files {
				t.Errorf("HasFiles got %v, want %v", got, tc.files)
			}
			ev.SetDropEffect(h.DropCopy)
			ev.SetDropEffect("teleport")
			if dt, ok := tc.raw["dataTransfer"]; ok && dt != nil {
				raw, _ := ev.Raw()
				if got := raw.Get("dataTransfer").Get("dropEffect").String(); got != "copy" {
					t.Errorf("dropEffect got %q, want copy", got)
				}
			}
		})
	}
	if zero := h.NewEvent(view.EventData{}); zero.DataTypes() != nil || zero.HasFiles() {
		t.Error("an event without a browser event carries something")
	}
}
