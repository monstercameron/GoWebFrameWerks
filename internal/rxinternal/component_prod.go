//go:build !fwdev

package rxinternal

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// RecordComponent does nothing outside -tags fwdev, and holds no hook, so a
// production binary carries none of the component inspector's types or code.
func RecordComponent(context.Context, devhook.ComponentMeta) uint64 { return 0 }
