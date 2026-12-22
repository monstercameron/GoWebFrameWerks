//go:build js && wasm

// Command client is the Wasm half of the compact-markup browser fixture. It
// hydrates whichever page the server rendered and records how long Mount took
// to report that it mounted, and every hydration fallback.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	compactapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/compact-app"
)

func main() {
	now := func() float64 { return js.Global().Get("performance").Call("now").Float() }
	fallbacks := 0
	js.Global().Set("__FW_FALLBACKS__", 0)
	var start float64
	a := compactapp.NewApp(app.WithOnMount(func(context.Context) {
		js.Global().Set("__FW_HYDRATE_MS__", now()-start)
		js.Global().Set("__FW_MOUNTED__", true)
	}), app.WithOnError(func(_ context.Context, err error) {
		fallbacks++
		js.Global().Set("__FW_FALLBACKS__", fallbacks)
		js.Global().Set("__FW_MOUNT_ERR__", err.Error())
	}))
	start = now()
	if err := a.Mount("#app"); err != nil {
		js.Global().Set("__FW_MOUNT_ERR__", err.Error())
	}
}
