//go:build js && wasm

package main

func main() {
	if err := newScaleApp().Mount("#app"); err != nil {
		println("GoWebFrameWerks scale workbench mount error:", err.Error())
	}
}
