//go:build js && wasm

// Command client is the Wasm half of the first-load redirect browser fixture.
// Pages under /repo/ use hash routing, as a static export under a base path does.
package main

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	redirectapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/redirect-app"
)

func main() {
	hashMode := strings.HasPrefix(js.Global().Get("location").Get("pathname").String(), "/repo/")
	a := redirectapp.NewApp(hashMode, app.WithOnMount(func(context.Context) {
		js.Global().Set("__FW_MOUNTED__", true)
	}))
	if err := a.Mount("#app"); err != nil {
		js.Global().Set("__FW_MOUNT_ERR__", err.Error())
	}
}
