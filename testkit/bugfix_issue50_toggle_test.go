//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// A toggle event carries the target's open state and a presence flag, so a
// handler can read a <details> disclosure without touching the DOM.
func TestIssue50ToggleEventReportsOpenState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		open     bool
		wantOpen bool
	}{
		{name: "open", open: true, wantOpen: true},
		{name: "closed", open: false, wantOpen: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotOpen, gotHas bool
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Details(h.TestID("d"), h.Open(tc.open), h.OnToggle(func(e h.Event) {
					gotOpen = e.Open()
					gotHas = e.HasOpen()
				}))
			})
			dom.ByTestID("d").DispatchEvent("toggle", view.EventData{})
			if gotOpen != tc.wantOpen {
				t.Errorf("Open() = got %v, want %v", gotOpen, tc.wantOpen)
			}
			if !gotHas {
				t.Errorf("HasOpen() = got %v, want %v", gotHas, true)
			}
		})
	}
}

// An unrelated event on the same element reports no open state.
func TestIssue50UnrelatedEventReportsNoOpenState(t *testing.T) {
	var gotHas bool
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Details(h.TestID("d"), h.Open(true), h.OnClick(func(e h.Event) {
			gotHas = e.HasOpen()
		}))
	})
	dom.ByTestID("d").Click()
	if gotHas {
		t.Errorf("HasOpen() on click = got %v, want %v", gotHas, false)
	}
}
