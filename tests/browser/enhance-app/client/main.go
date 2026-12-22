//go:build js && wasm

// Command client is the Wasm half of the enhance browser fixture
// (tests/browser/enhance.test.mjs). It runs app.Enhance and observers.ScrollSpy
// on a static page and publishes what it did on window.__enh, where the test
// reads it. It also exposes the dispose functions, so the test can check that
// they stop the observers.
package main

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func hasClass(v js.Value, class string) bool {
	return v.Get("classList").Call("contains", class).Bool()
}

func main() {
	doc := js.Global().Get("document")
	state := js.Global().Get("Object").New()
	byID := js.Global().Get("Object").New()
	state.Set("byId", byID)
	js.Global().Set("__enh", state)

	ctx := context.Background()
	counts := map[string]int{}
	reveal := func(_ context.Context, el *h.ElRef) {
		v, ok := el.JS()
		if !ok {
			return
		}
		id := v.Get("id").String()
		counts[id]++
		byID.Set(id, counts[id])
		v.Get("classList").Call("add", "revealed")
	}

	// Recorded at call time: an element already on screen must be enhanced
	// during the Enhance call, and one below the fold must not be.
	count, disposeEnhance := app.Enhance(ctx, ".reveal", reveal, app.EnhanceOnViewport("0px"), app.EnhanceLive())
	state.Set("count", count)
	state.Set("syncInview", hasClass(doc.Call("getElementById", "inview"), "revealed"))
	state.Set("belowBefore", hasClass(doc.Call("getElementById", "below"), "revealed"))
	js.Global().Set("__enhDispose", js.FuncOf(func(js.Value, []js.Value) any {
		disposeEnhance()
		return nil
	}))

	spyCtx, spyOwner := rx.NewRootContext(ctx)
	observers.ScrollSpy(spyCtx, []string{"s1", "s2", "s3", "missing"}, func(id string) {
		state.Set("spy", id)
		for _, n := range []string{"1", "2", "3"} {
			doc.Call("getElementById", "l"+n).Call("removeAttribute", "aria-current")
		}
		doc.Call("getElementById", "l"+strings.TrimPrefix(id, "s")).Call("setAttribute", "aria-current", "true")
	})
	js.Global().Set("__enhDisposeSpy", js.FuncOf(func(js.Value, []js.Value) any {
		spyOwner.Dispose()
		return nil
	}))

	state.Set("ready", true)
	select {}
}
