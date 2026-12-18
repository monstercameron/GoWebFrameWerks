//go:build js && wasm

package main

import notepad "github.com/monstercameron/GoWebFrameWerks/examples/12-notepad-journal"

func main() {
	if err := notepad.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
	select {}
}
