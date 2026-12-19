//go:build js && wasm

package app

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue25InteractionIslandHydratesOnActivation checks that an
// interaction-triggered island hydrates on a bare click (assistive technology,
// el.click()) as well as on the pointer and keyboard events it already handles
// (CL-07).
func TestBugfixIssue25InteractionIslandHydratesOnActivation(t *testing.T) {
	for _, evType := range []string{"pointerdown", "focusin", "keydown", "click"} {
		t.Run(evType, func(t *testing.T) {
			d := newFakeDOM(t)
			el := d.makeDiv("isl-interaction")
			_, owner := rx.NewRootContext(context.Background())
			t.Cleanup(owner.Dispose)
			var disposed atomic.Bool
			hydrated := 0
			scheduleIslandInteraction(owner, el, &disposed, func() { hydrated++ })
			d.dispatch(el, evType, true, nil)
			if hydrated != 1 {
				t.Fatalf("hydrate calls after %s: got %d, want 1", evType, hydrated)
			}
		})
	}
}
