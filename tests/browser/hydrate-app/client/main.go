//go:build js && wasm

// Command client is the Wasm half of the hydration browser fixture. It hydrates
// or mounts whichever page the server sent, and records every reported error.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	hydrateapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/hydrate-app"
)

func main() {
	g := js.Global()
	errs := g.Get("Array").New()
	g.Set("__errors", errs)
	g.Set("__stepCount", hydrateapp.StepCount())
	a := hydrateapp.NewApp(func(step func(string, int)) {
		g.Set("__step", js.FuncOf(func(_ js.Value, args []js.Value) any {
			step(args[0].String(), args[1].Int())
			return nil
		}))
	}, app.WithOnMount(func(context.Context) {
		g.Set("__mounted", true)
	}), app.WithOnError(func(_ context.Context, err error) {
		errs.Call("push", err.Error())
	}))
	if err := a.Mount("#app"); err != nil {
		errs.Call("push", err.Error())
	}
}
