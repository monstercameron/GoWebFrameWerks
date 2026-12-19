//go:build js && wasm

package observers

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/pagelife"
)

// OnPageHide attaches synchronous browser pagehide and visibilitychange
// (visibilityState === "hidden") listeners that invoke fn. Listeners and
// js.Func handles are released automatically on Owner.Dispose() or ctx.Done().
func OnPageHide(ctx context.Context, fn func()) {
	pagelife.OnPageHide(ctx, fn)
}

// OnBeforeUnload is the low-level browser beforeunload leave-prompt hook. When
// fn returns true, ev.preventDefault() is called and ev.returnValue is set to "".
// The listener and js.Func are released automatically on Owner.Dispose() or ctx.Done().
//
// Note: This primitive is distinct from app.OnBeforeUnload(ctx, func()), which
// flushes synchronous state on pagehide and beforeunload without prompting. For
// synchronous state flushing use app.OnBeforeUnload; for unsaved-changes leave
// prompts covering both SPA route navigation and browser unload, prefer
// router.GuardDirty or router.GuardAutoSave.
func OnBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	pagelife.OnBeforeUnload(ctx, fn)
}
