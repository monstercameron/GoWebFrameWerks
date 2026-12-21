//go:build fwdev

package rxinternal

import (
	"context"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

var componentRecorder atomic.Pointer[func(context.Context, devhook.ComponentMeta) uint64]

// SetComponentRecorder registers the function RecordComponent calls. Package rx
// sets it once from init; it exists only under -tags fwdev.
func SetComponentRecorder(fn func(context.Context, devhook.ComponentMeta) uint64) {
	componentRecorder.Store(&fn)
}

// RecordComponent registers the Owner in ctx as a component named by meta and
// returns its owner ID, or 0 when ctx has no Owner.
func RecordComponent(ctx context.Context, meta devhook.ComponentMeta) uint64 {
	fn := componentRecorder.Load()
	if fn == nil {
		return 0
	}
	return (*fn)(ctx, meta)
}
