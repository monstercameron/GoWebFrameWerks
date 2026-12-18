//go:build !js || !wasm

package main

func main() {
	_ = newScaleApp()
	println("GoWebFrameWerks Scaling Workbench is a standalone js/wasm bundle.")
	println("Build with: GOOS=js GOARCH=wasm go build -tags production -trimpath -ldflags=\"-s -w\" -o site-dist/scale/scale.wasm ./scale-demo")
}
