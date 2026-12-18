//go:build !js || !wasm

package main

func main() {
	_ = newSiteApp()
	println("GoWebFrameWerks site is a js/wasm showcase. Build with: GOOS=js GOARCH=wasm go build -tags production -trimpath -ldflags=\"-s -w\" -o site-dist/app.wasm ./site")
}
