//go:build js && wasm

package main

import "github.com/monstercameron/GoWebFrameWerks/examples/10-parallel-workers/ui"

func main() {
	if err := ui.NewApp().Mount("#app"); err != nil {
		println(err.Error())
	}
}
