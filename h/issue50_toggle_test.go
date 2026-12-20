package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestIssue50ToggleStateSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		data view.EventData
		want bool
		has  bool
	}{
		{name: "open", data: view.EventData{Type: "toggle", Open: true, HasOpen: true}, want: true, has: true},
		{name: "closed", data: view.EventData{Type: "toggle", HasOpen: true}, has: true},
		{name: "unrelated", data: view.EventData{Type: "click"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEvent(tc.data)
			if got := e.Open(); got != tc.want {
				t.Errorf("Open() = got %v, want %v", got, tc.want)
			}
			if got := e.HasOpen(); got != tc.has {
				t.Errorf("HasOpen() = got %v, want %v", got, tc.has)
			}
		})
	}
}
