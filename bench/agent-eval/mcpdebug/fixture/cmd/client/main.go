//go:build js && wasm

package main

import (
	"cartfix/cart"
)

func main() {
	a := cart.NewApp()
	_ = a.Mount("#app")
}
