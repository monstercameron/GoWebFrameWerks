//go:build !js || !wasm

package observers

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/pagelife"
)

// OnPageHide registers fn to execute synchronously when the page is hidden
// (pagehide or visibilitychange -> hidden). Listener cleanup is tied to ctx's
// rx.Owner or cancellation.
func OnPageHide(ctx context.Context, fn func()) {
	pagelife.OnPageHide(ctx, fn)
}

// OnBeforeUnload is the low-level browser beforeunload leave-prompt hook.
// Returning true indicates unsaved work that should prompt the user before
// leaving or reloading. Listener cleanup is tied to ctx's rx.Owner or cancellation.
//
// Note: This primitive is distinct from app.OnBeforeUnload(ctx, func()), which
// flushes synchronous state on pagehide and beforeunload without prompting. For
// synchronous state flushing use app.OnBeforeUnload; for unsaved-changes leave
// prompts covering both SPA route navigation and browser unload, prefer
// router.GuardDirty or router.GuardAutoSave.
func OnBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	pagelife.OnBeforeUnload(ctx, fn)
}
