//go:build js && wasm

package interop

import (
	"context"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func newSafeJSFunc(
	ctx context.Context,
	owner *rx.Owner,
	fn func(this any, args []any) any,
) (js.Func, *atomic.Bool) {
	var released atomic.Bool
	jf := js.FuncOf(func(this js.Value, jsArgs []js.Value) (ret any) {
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
		var args []any
		if len(jsArgs) > 0 {
			args = make([]any, len(jsArgs))
			for i, a := range jsArgs {
				args[i] = a
			}
		}
		return safeSetValue(fn(this, args))
	})
	return jf, &released
}

// SafeFunc creates a panic-contained js.Func callback bound to ctx's lifecycle.
//
// Any panic inside fn is recovered, wrapped in *PanicError with a stack trace,
// and escalated to rx.OwnerFromContext(ctx).ReportError without crashing the Go
// WebAssembly runtime (returning nil to JavaScript). Calls execute inside
// jsutil/devhook event-dispatch guards to prevent synchronous Promise deadlocks.
//
// The returned release function is idempotent and automatically registered with
// rx.Owner.OnCleanup and context.AfterFunc. If fn is nil, ctx is already
// canceled, or its rx.Owner is already disposed, SafeFunc returns a safe no-op
// without allocating a js.Func.
func SafeFunc(ctx context.Context, fn func(this any, args []any) any) (jsVal any, release func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if fn == nil || ctx.Err() != nil || (owner != nil && owner.Disposed()) {
		return nil, func() {}
	}
	jf, released := newSafeJSFunc(ctx, owner, fn)
	release = bindSafeFuncCleanup(ctx, owner, func() {
		released.Store(true)
		jf.Release()
	})
	return jf, release
}

func deleteGlobalIfMatch(g js.Value, name string, target js.Value) {
	defer func() { _ = recover() }()
	if cur := g.Get(name); cur.Equal(target) {
		g.Delete(name)
	}
}

// ExposeFunc attaches a panic-contained Go callback onto js.Global() under name
// and automatically deletes the global property and releases the underlying
// js.Func when the returned release function is called, when ctx's rx.Owner is
// disposed, or when ctx is canceled.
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
	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return func() {}
	}
	jf, released := newSafeJSFunc(ctx, owner, func(_ any, args []any) any {
		return fn(args)
	})
	g.Set(name, jf)
	exposed := g.Get("__FW_EXPOSED__")
	if exposed.IsUndefined() || exposed.IsNull() || exposed.Type() != js.TypeObject {
		exposed = g.Get("Object").New()
		g.Set("__FW_EXPOSED__", exposed)
	}
	exposed.Set(name, jf)
	return bindSafeFuncCleanup(ctx, owner, func() {
		released.Store(true)
		deleteGlobalIfMatch(g, name, jf.Value)
		deleteGlobalIfMatch(exposed, name, jf.Value)
		jf.Release()
	})
}
