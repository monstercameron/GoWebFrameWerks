//go:build js && wasm

package main

import jswidgetwrappers "github.com/monstercameron/GoWebFrameWerks/examples/13-js-widget-wrappers"

func main() {
	_ = jswidgetwrappers.NewApp().Mount("#app")
}
