//go:build js && wasm

// Command client is the Wasm browser entrypoint for example 06.
package main

import (
	"github.com/monstercameron/GoWebFrameWerks/examples/06-fullstack-rpc-ssr/ui"
)

func main() {
	a := ui.NewApp()
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
