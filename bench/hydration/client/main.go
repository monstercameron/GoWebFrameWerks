//go:build js && wasm

package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/bench/hydration"
)

func main() {
	global := js.Global()
	perf := global.Get("performance")
	errs := global.Get("Array").New()
	global.Set("__FW_HYDRATE_ERRORS__", errs)
	global.Set("__FW_MOUNT_START_MS__", perf.Call("now"))

	a := hydration.NewApp(
		app.WithOnMount(func(_ context.Context) {
			global.Set("__FW_HYDRATE_DONE_MS__", perf.Call("now"))
			doc := global.Get("document")
			if !doc.IsUndefined() && !doc.IsNull() {
				body := doc.Get("body")
				if !body.IsUndefined() && !body.IsNull() {
					body.Get("dataset").Set("hydrated", "true")
				}
			}
		}),
		app.WithOnError(func(_ context.Context, err error) {
			if err != nil {
				errs.Call("push", err.Error())
				println("FW_HYDRATE_ERROR:", err.Error())
			}
		}),
	)

	if err := a.Mount("#app"); err != nil {
		errs.Call("push", err.Error())
		println("FW_HYDRATE_ERROR:", err.Error())
	}
}
