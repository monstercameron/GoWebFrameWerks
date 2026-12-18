//go:build js && wasm

package main

func main() {
	if err := newSiteApp().Mount("#app"); err != nil {
		println("GoWebFrameWerks site mount error:", err.Error())
	}
}
