//go:build js && wasm && !fwdev

package app

import "context"

// installDevtools is a no-op outside fwdev builds.
func installDevtools(context.Context) {}
