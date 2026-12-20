//go:build !js || !wasm

package pagelife

import "context"

// OnPageHide registers fn to execute synchronously when the page is hidden
// (pagehide or visibilitychange -> hidden).
//
// On native targets there is no browser page: fn is forwarded to the Registrar
// that ctx carries (WithRegistrar) and is silently dropped when ctx carries none.
//
// The listener stays registered until the page unloads unless ctx carries an
// rx.Owner or can be cancelled (ctx.Done() is non-nil). A context.Background
// registration is never removed.
func OnPageHide(ctx context.Context, fn func()) {
	if fn == nil || scopeClosed(ctx) {
		return
	}
	if r, ok := explicitRegistrar(ctx); ok && r != nil {
		r.AddPageHide(ctx, fn)
	}
}

// OnBeforeUnload registers a leave-prompt hook invoked on beforeunload.
//
// The hook stays registered until the page unloads unless ctx carries an
// rx.Owner or can be cancelled (ctx.Done() is non-nil). A context.Background
// registration is never removed.
func OnBeforeUnload(ctx context.Context, fn func() (prompt bool)) {
	if fn == nil || scopeClosed(ctx) {
		return
	}
	if r, ok := explicitRegistrar(ctx); ok && r != nil {
		r.AddBeforeUnload(ctx, fn)
	}
}
