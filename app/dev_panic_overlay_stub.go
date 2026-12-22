//go:build !(fwdev && js && wasm)

package app

// showDevPanicOverlay is a no-op outside fwdev Wasm builds. The dev overlay for
// recovered panics exists only under -tags fwdev, so production bundles gain
// nothing from it.
func showDevPanicOverlay(error) {}
