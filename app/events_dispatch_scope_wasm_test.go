//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// newDispatchScopeFixture returns a button wired to em with a root context that
// carries a dispatch scope, as MountContext installs on a real application.
func newDispatchScopeFixture(t *testing.T) (*fakeDOM, context.Context, *eventManager, js.Value) {
	t.Helper()
	d := newFakeDOM(t)
	ctx, owner := rx.NewRootContext(jsutil.WithDispatchScope(context.Background()))
	t.Cleanup(owner.Dispose)
	rt := newWasmRuntime(&App{}, owner)
	rt.events.install()
	btn := d.doc.Call("createElement", "button")
	d.body.Call("appendChild", btn)
	return d, ctx, rt.events, btn
}

func TestEventDispatchScopeMarksHandlerContextOnly(t *testing.T) {
	d, ctx, em, btn := newDispatchScopeFixture(t)

	var inHandler, inGo, afterHandler bool
	goDone := make(chan struct{})
	em.attachHandler(ctx, btn, view.EventHandler{
		Event: "click",
		Fn: func(view.EventData) {
			inHandler = jsutil.InEventDispatch(ctx)
			Go(ctx, func(gctx context.Context) {
				inGo = jsutil.InEventDispatch(gctx)
				close(goDone)
			})
			// The handler stays active until the goroutine has looked.
			<-goDone
		},
	})
	d.dispatch(btn, "click", true, nil)
	afterHandler = jsutil.InEventDispatch(ctx)

	if !inHandler {
		t.Error("handler's ctx: InEventDispatch = false, want true")
	}
	if inGo {
		t.Error("ctx given by app.Go inside a handler: InEventDispatch = true, want false")
	}
	if afterHandler {
		t.Error("InEventDispatch = true after the handler returned, want false")
	}
}

func TestEventDispatchScopeBindCallbacks(t *testing.T) {
	d, ctx, em, btn := newDispatchScopeFixture(t)

	var in bool
	em.attachBindChange(ctx, btn, func(js.Value) { in = jsutil.InEventDispatch(ctx) })
	d.dispatch(btn, "change", true, nil)
	if !in {
		t.Error("Bind change callback: InEventDispatch = false, want true")
	}
	if jsutil.InEventDispatch(ctx) {
		t.Error("InEventDispatch = true after the callback returned, want false")
	}
}
