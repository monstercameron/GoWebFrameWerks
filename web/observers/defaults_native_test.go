//go:build !js || !wasm

package observers

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Without WithMocks there must be no package-level registry: an observation
// made by one caller must not be kept where later callers find it.
func TestObservationsWithoutMocksAreNotKeptProcessWide(t *testing.T) {
	ctx := context.Background()
	none := rx.Untracked()
	if !PageVisibility(ctx)(none) || !WindowFocused(ctx)(none) || MediaQuery(ctx, "(min-width: 1px)")(none) {
		t.Fatal("initial values without Mocks: want visible, focused, query not matching")
	}
	first := mocksFromContext(ctx)
	if first == mocksFromContext(ctx) {
		t.Fatal("calls without Mocks share one registry")
	}
	if len(first.pageVisSigs)+len(first.windowFocusSigs)+len(first.mediaSigs) != 0 {
		t.Fatal("a registry without Mocks already holds earlier observations")
	}
}
