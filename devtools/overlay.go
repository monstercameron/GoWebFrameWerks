//go:build !js || !wasm || !fwdev

package devtools

import "context"

// MountOverlay is a zero-cost no-op outside js/wasm builds with -tags fwdev.
func MountOverlay(_ context.Context) {}
