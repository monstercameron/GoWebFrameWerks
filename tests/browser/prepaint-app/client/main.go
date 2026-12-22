//go:build js && wasm

// Command client is the Wasm half of the pre-paint browser fixture. It hydrates
// the server-rendered page and reports that it mounted.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	prepaintapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/prepaint-app"
)

func main() {
	a := prepaintapp.NewApp(app.WithOnMount(func(_ context.Context) {
		js.Global().Set("__FW_MOUNTED__", true)
	}))
	if err := a.Mount("#app"); err != nil {
		js.Global().Set("__FW_MOUNT_ERR__", err.Error())
	}
}
