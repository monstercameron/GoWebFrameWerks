//go:build js && wasm

package main

import (
	"context"
	"runtime"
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

	readGoMem := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Truthy() {
			runtime.GC()
		}
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return map[string]any{
			"heapAlloc":   float64(ms.HeapAlloc),
			"heapInuse":   float64(ms.HeapInuse),
			"heapObjects": float64(ms.HeapObjects),
			"sys":         float64(ms.Sys),
			"numGC":       float64(ms.NumGC),
		}
	})
	global.Set("__FW_READ_GO_MEMSTATS__", readGoMem)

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
