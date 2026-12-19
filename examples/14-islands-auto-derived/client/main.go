//go:build js && wasm

// Command client is the WebAssembly entrypoint for example 14. The cart island
// is mounted by the app's WithOnMount hook (see catalog.NewApp), so this
// entrypoint only needs to mount the application.
package main

import (
	catalog "github.com/monstercameron/GoWebFrameWerks/examples/14-islands-auto-derived"
)

func main() {
	if err := catalog.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
}
