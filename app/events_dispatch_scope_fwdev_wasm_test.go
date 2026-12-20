//go:build js && wasm && fwdev

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestFwdevBlockedHandlerDoesNotPanicOtherGoroutines is the regression test for
// the program-wide counter: while a handler is blocked, work it started with
// app.Go runs the same check every promise-backed call makes (rpc.awaitPromise,
// parallel.Run, web/cache) without FW-APP-BLOCKING-HANDLER. The promise itself
// is not awaited: the fake DOM dispatches synchronously, so the event loop
// cannot resolve it while the handler is blocked.
func TestFwdevBlockedHandlerDoesNotPanicOtherGoroutines(t *testing.T) {
	d, ctx, em, btn := newDispatchScopeFixture(t)

	var goPanic any
	done := make(chan struct{})
	em.attachHandler(ctx, btn, view.EventHandler{
		Event: "click",
		Fn: func(view.EventData) {
			Go(ctx, func(gctx context.Context) {
				defer close(done)
				defer func() { goPanic = recover() }()
				devhook.AssertNotInEventDispatch(gctx, "rpc.awaitPromise")
			})
			<-done
		},
	})
	d.dispatch(btn, "click", true, nil)

	if goPanic != nil {
		t.Fatalf("app.Go work panicked while the handler was blocked: %v", goPanic)
	}
}

// TestFwdevAwaitInsideHandlerStillPanics keeps the guard for real misuse: a
// call that uses the handler's own context.
func TestFwdevAwaitInsideHandlerStillPanics(t *testing.T) {
	d, ctx, em, btn := newDispatchScopeFixture(t)

	var recovered any
	em.attachHandler(ctx, btn, view.EventHandler{
		Event: "click",
		Fn: func(view.EventData) {
			defer func() { recovered = recover() }()
			devhook.AssertNotInEventDispatch(ctx, "rpc.awaitPromise")
		},
	})
	d.dispatch(btn, "click", true, nil)

	err, ok := recovered.(error)
	if !ok {
		t.Fatalf("recovered = %v (%T), want an error", recovered, recovered)
	}
	if code, has := errcode.CodeOf(err); !has || code != errcode.Code("FW-APP-BLOCKING-HANDLER") {
		t.Fatalf("panic code = (%q, %v), want FW-APP-BLOCKING-HANDLER", code, has)
	}
}
