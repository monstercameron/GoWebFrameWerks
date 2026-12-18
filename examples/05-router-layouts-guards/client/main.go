//go:build js && wasm

package main

import (
	"os"

	routingsample "github.com/monstercameron/GoWebFrameWerks/examples/05-router-layouts-guards"
)

func main() {
	if err := routingsample.NewApp().Mount("#app"); err != nil {
		os.Exit(1)
	}
}
