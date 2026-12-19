//go:build !js || !wasm

package pagelife

import "context"

// OnPageHide registers fn to execute synchronously when the page is hidden
// (pagehide or visibilitychange -> hidden).
func OnPageHide(ctx context.Context, fn func()) {
	if fn == nil || scopeClosed(ctx) {
		return
	}
	if r := registrarFromContext(ctx); r != nil {
		r.AddPageHide(ctx, fn)
	}
}

// OnBeforeUnload registers a leave-prompt hook invoked on beforeunload.
func OnBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	if fn == nil || scopeClosed(ctx) {
		return
	}
	if r := registrarFromContext(ctx); r != nil {
		r.AddBeforeUnload(ctx, fn)
	}
}
