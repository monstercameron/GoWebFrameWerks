package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Go spawns a non-blocking, panic-contained goroutine scoped to ctx. The ctx
// passed to fn is not marked as running inside a DOM event handler, so fn may
// await promise-backed calls (rpc, web/cache, parallel) even when the handler
// that called Go is still running.
// If ctx is nil, context.Background() is used. If ctx.Err() != nil or its
// associated rx.Owner is already disposed before start, Go returns immediately
// without running fn.
//
// Any panic inside fn is recovered, captured with runtime.Stack (avoiding
// runtime/debug so zero fmt/reflect bloat enters js/wasm), wrapped in
// *PanicError, and routed to rx.OwnerFromContext(ctx).ReportError(err) if a
// non-disposed owner exists.
//
// DOM event handlers (h.Click, h.Submit, h.On, etc.) execute
// synchronously inside js.FuncOf on the browser main thread so e.Prevent() and
// e.Stop() take effect in the native event tick. Blocking operations or
// Promise awaits inside an event handler are forbidden; use app.Go(ctx, ...)
// or rpc.Action.Submit(...) for async or blocking work instead.
//
// Important on js/wasm: WebAssembly runs Go goroutines cooperatively on the
// single browser main thread. app.Go provides concurrency (yielding across
// timers, channels, HTTP/RPC calls, and Promise awaits), not CPU parallelism.
// A long synchronous CPU loop inside app.Go will still freeze the UI; offload
// CPU-bound work (such as sorting, filtering, or parsing large datasets) to a
// Web Worker pool with package parallel, or yield cooperatively between chunks
// with web/scheduler (scheduler.Yield).
func Go(ctx context.Context, fn func(context.Context)) {
	if fn == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if owner != nil && owner.Disposed() {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				pe := &PanicError{Value: r, Stack: captureStack()}
				if owner != nil && !owner.Disposed() && ctx.Err() == nil {
					owner.ReportError(pe)
				}
			}
		}()
		if ctx.Err() != nil || (owner != nil && owner.Disposed()) {
			return
		}
		// The work outlives the handler that started it; it must not be
		// counted as running inside that handler.
		fn(jsutil.WithoutEventDispatch(ctx))
	}()
}
