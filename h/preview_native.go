//go:build !js || !wasm

package h

import "context"

// createPreviewURL returns no URL: there is no browser to create one.
func createPreviewURL(context.Context, any) string { return "" }
