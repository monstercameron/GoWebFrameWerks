//go:build js && wasm

// Command client is the WebAssembly browser entrypoint for example 11.
package main

import (
	"github.com/monstercameron/GoWebFrameWerks/examples/11-fullstack-crud-app/ui"
)

func main() {
	a := ui.NewApp()
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
