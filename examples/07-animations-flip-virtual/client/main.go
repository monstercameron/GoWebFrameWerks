//go:build js && wasm

package main

import (
	"github.com/monstercameron/GoWebFrameWerks/examples/07-animations-flip-virtual"
)

func main() {
	a := motion.NewApp()
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
