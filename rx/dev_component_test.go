//go:build !fwdev

package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestDevNameIsANoOpInProduction pins that a build without -tags fwdev registers
// no component when an application names one.
func TestDevNameIsANoOpInProduction(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	rx.DevName(ctx, "Totals")
	if got := devhook.Components(); got != nil {
		t.Errorf("Components() = %v, want none outside fwdev", got)
	}
}
