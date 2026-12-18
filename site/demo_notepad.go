package main

import (
	"context"

	notepad "github.com/monstercameron/GoWebFrameWerks/examples/12-notepad-journal"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

// -----------------------------------------------------------------------------
// Demo 11: Classic Notepad Journal (IndexedDB + ARIA + Draft + Multi-Tab Sync)
// -----------------------------------------------------------------------------

func renderDemo11Notepad(ctx context.Context) h.Node {
	return notepad.Embedded(ctx)
}
