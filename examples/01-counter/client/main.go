//go:build js && wasm

package main

import counter "github.com/monstercameron/GoWebFrameWerks/examples/01-counter"

func main() {
	// Mount blocks until context cancellation or hot-swap teardown.
	_ = counter.NewApp().Mount("#app")
}
