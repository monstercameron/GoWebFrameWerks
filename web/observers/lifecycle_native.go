//go:build !js || !wasm

package observers

import "context"

// OnPageHide registers fn to execute synchronously when the page is hidden
// (pagehide or visibilitychange -> hidden). Listener cleanup is tied to ctx's
// rx.Owner or cancellation.
func OnPageHide(ctx context.Context, fn func()) {
	if fn == nil || lifecycleScopeClosed(ctx) {
		return
	}
	lifecycleHooksFromContext(ctx).addPageHide(ctx, fn)
}

// OnBeforeUnload registers fn to execute synchronously on beforeunload.
// Returning true indicates unsaved work that should prompt the user before
// leaving or reloading. Listener cleanup is tied to ctx's rx.Owner or cancellation.
func OnBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	if fn == nil || lifecycleScopeClosed(ctx) {
		return
	}
	lifecycleHooksFromContext(ctx).addBeforeUnload(ctx, fn)
}
