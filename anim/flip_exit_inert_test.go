package anim

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestFLIPExitRowIsInert checks that a FLIP exit makes the leaving row inert
// for the whole exit animation, so it cannot take clicks meant for the content
// beneath it. Presence already does this; FLIP must match it.
func TestFLIPExitRowIsInert(t *testing.T) {
	tests := []struct {
		name      string
		reduced   bool
		wantExit  bool
		wantInert bool
	}{
		{name: "animated exit marks inert", wantExit: true, wantInert: true},
		{name: "reduced motion removes immediately", reduced: true, wantExit: false, wantInert: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := newFLIPState(FLIPOpts{
				Exit: &Transition{Exit: []Keyframe{{"opacity": "1"}, {"opacity": "0"}}},
			})
			st.reduced = tc.reduced
			el := newMockElHandle(view.Rect{Top: 10, Left: 20, Width: 80, Height: 30})

			got := st.onRowExit("r1", el, func() {})
			if got != tc.wantExit {
				t.Fatalf("onRowExit: got %v, want %v", got, tc.wantExit)
			}
			_, hasInert := el.attr("inert")
			if hasInert != tc.wantInert {
				t.Fatalf("inert attribute present: got %v, want %v", hasInert, tc.wantInert)
			}
			if tc.wantInert {
				if aria, _ := el.attr("aria-hidden"); aria != "true" {
					t.Fatalf("aria-hidden: got %q, want %q", aria, "true")
				}
			}
		})
	}
}
