//go:build js && wasm

package app

import (
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue25DelegatedClickInsideShadowRoot mounts a handler on an element
// inside a shadow root (modelled as a parentless node whose host is in the
// document, which exposes it as shadowRoot). The event reaches document
// retargeted to the host and carries the composed path; the framework's
// delegated handler must still reach the inner element (CL-10).
func TestBugfixIssue25DelegatedClickInsideShadowRoot(t *testing.T) {
	d := newFakeDOM(t)
	ctx, _, rt := newTestWasmRuntime(t, nil)
	em := rt.events

	host := d.makeDiv("shadow-host")
	shadowRoot := d.doc.Call("createElement", "div")
	shadowRoot.Set("host", host)
	host.Set("shadowRoot", shadowRoot)
	inner := d.doc.Call("createElement", "button")
	shadowRoot.Call("appendChild", inner)

	clicks := 0
	subCtx, subOwner := rx.NewRootContext(ctx)
	t.Cleanup(subOwner.Dispose)
	em.attachHandler(subCtx, inner, view.EventHandler{
		Event: "click",
		Fn:    func(view.EventData) { clicks++ },
	})

	composed := js.FuncOf(func(js.Value, []js.Value) any {
		return js.Global().Get("Array").New(inner, shadowRoot, host)
	})
	t.Cleanup(composed.Release)
	init := js.Global().Get("Object").New()
	init.Set("bubbles", true)
	ev := d.bootstrap.Call("createEvent", "click", init)
	ev.Set("composedPath", composed)
	host.Call("dispatchEvent", ev)

	if clicks != 1 {
		t.Fatalf("handler calls inside shadow root: got %d, want 1", clicks)
	}
}
