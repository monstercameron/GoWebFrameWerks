//go:build !js || !wasm

package interop

import (
	"context"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	exposedSeq    atomic.Uint64
	exposedTokens map[string]uint64
)

func newSafeNativeFunc(
	ctx context.Context,
	owner *rx.Owner,
	fn func(this any, args []any) any,
) (func(this any, args []any) any, *atomic.Bool) {
	var released atomic.Bool
	wrapped := func(this any, args []any) (ret any) {
		if released.Load() || ctx.Err() != nil || (owner != nil && owner.Disposed()) {
			return nil
		}
		jsutil.EnterEventDispatch()
		defer jsutil.ExitEventDispatch()
		if devhook.Enabled {
			devhook.EnterEventDispatch()
			defer devhook.LeaveEventDispatch()
		}
		defer func() {
			if r := recover(); r != nil {
				ret = nil
				pe := recoverToPanicError(r)
				reportCallbackError(ctx, owner, pe)
			}
		}()
		return fn(this, args)
	}
	return wrapped, &released
}

// SafeFunc creates a panic-contained Go->JS callback bound to ctx's lifecycle.
//
// On native (!js || !wasm) builds it returns a callable func(this any, args []any) any
// wrapper with identical panic recovery, *PanicError escalation to
// rx.OwnerFromContext(ctx).ReportError, event-dispatch guards, and idempotent
// release() semantics so applications and unit tests can verify callback
// containment without a browser.
func SafeFunc(ctx context.Context, fn func(this any, args []any) any) (jsVal any, release func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if fn == nil || ctx.Err() != nil || (owner != nil && owner.Disposed()) {
		return func(any, []any) any { return nil }, func() {}
	}
	wrapped, released := newSafeNativeFunc(ctx, owner, fn)
	release = bindSafeFuncCleanup(ctx, owner, func() {
		released.Store(true)
	})
	return wrapped, release
}

// ExposeFunc attaches a panic-contained Go callback under name. On native
// (!js || !wasm) builds it registers the wrapped func(this any, args []any) any
// in the mock global registry (accessible via JSGlobal(name)) and removes it
// while releasing the callback when release(), rx.Owner.Dispose(), or ctx.Done()
// triggers.
func ExposeFunc(ctx context.Context, name string, fn func(args []any) any) (release func()) {
	if name == "" || fn == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if ctx.Err() != nil || (owner != nil && owner.Disposed()) {
		return func() {}
	}
	wrapped, released := newSafeNativeFunc(ctx, owner, func(_ any, args []any) any {
		return fn(args)
	})

	tok := exposedSeq.Add(1)
	mockGlobalMu.Lock()
	if mockGlobals == nil {
		mockGlobals = make(map[string]any)
	}
	if exposedTokens == nil {
		exposedTokens = make(map[string]uint64)
	}
	mockGlobals[name] = wrapped
	exposedTokens[name] = tok
	mockGlobalMu.Unlock()

	return bindSafeFuncCleanup(ctx, owner, func() {
		released.Store(true)
		mockGlobalMu.Lock()
		if exposedTokens[name] == tok {
			delete(exposedTokens, name)
			delete(mockGlobals, name)
		}
		mockGlobalMu.Unlock()
	})
}
