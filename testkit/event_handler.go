//go:build !js || !wasm

package testkit

import (
	"context"
	"runtime/debug"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bindEventHandler captures the owner an h.On* handler was mounted under and
// routes its panics the way the client does (app/events_wasm.go
// execUserHandler and handleRecoveredPanic): the panic is reported to the
// nearest owner error handler, so an h.ErrorBoundary renders its fallback.
// A panic no owner handles is re-raised so the test sees it. Unlike the
// client, a handler of an owner disposed mid-dispatch still runs, which keeps
// the DOM bubbling-path semantics asserted by TestEventBubblingAcrossElementRemoval.
func bindEventHandler(ctx context.Context, hnd view.EventHandler) view.EventHandler {
	if hnd.Fn == nil {
		return hnd
	}
	owner, _ := rx.OwnerFromContext(ctx)
	fn := hnd.Fn
	hnd.Fn = func(data view.EventData) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			pe := &app.PanicError{Value: r, Stack: debug.Stack()}
			if owner != nil && owner.ReportError(pe) {
				return
			}
			panic(r)
		}()
		fn(data)
	}
	return hnd
}
