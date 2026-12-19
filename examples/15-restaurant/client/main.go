//go:build js && wasm

package main

import restaurant "github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant"

func main() {
	if err := restaurant.NewApp().Mount("#app"); err != nil {
		panic(err)
	}
	select {}
}
