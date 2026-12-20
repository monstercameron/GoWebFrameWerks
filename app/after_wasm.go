//go:build js && wasm

package app

import "context"

// After runs fn on js/wasm. The client has no HTTP response to finish first,
// so fn runs synchronously in the caller and receives ctx. A nil fn is ignored.
func After(ctx context.Context, fn func(context.Context)) {
	if fn == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	fn(ctx)
}
