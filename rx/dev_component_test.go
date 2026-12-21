//go:build !fwdev

package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestDevNameAndRecordAreNoOpsInProduction pins that builds without -tags fwdev
// register no components, however the framework or an application asks.
func TestDevNameAndRecordAreNoOpsInProduction(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	rx.DevName(ctx, "Totals")
	if id := rxinternal.RecordComponent(ctx, devhook.ComponentMeta{Name: "x", Kind: "page"}); id != 0 {
		t.Errorf("RecordComponent() = %d, want 0 outside fwdev", id)
	}
	if got := devhook.Components(); got != nil {
		t.Errorf("Components() = %v, want none outside fwdev", got)
	}
}
