//go:build js && wasm

// Command client is the WebAssembly entrypoint for example 14.
package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	catalog "github.com/monstercameron/GoWebFrameWerks/examples/14-islands-auto-derived"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := catalog.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
	disposeIslands := app.MountIslands(ctx, catalog.NewRegistry())
	defer disposeIslands()
	select {}
}
