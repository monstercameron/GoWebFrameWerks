//go:build js && wasm

// Command client is the Wasm half of the external-stylesheet browser fixture. It
// hydrates whichever page the server rendered and reports that it mounted.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	externalcssapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/external-css-app"
)

func main() {
	a := externalcssapp.NewApp(app.WithOnMount(func(_ context.Context) {
		js.Global().Set("__FW_MOUNTED__", true)
	}))
	if err := a.Mount("#app"); err != nil {
		js.Global().Set("__FW_MOUNT_ERR__", err.Error())
	}
}
