//go:build !js || !wasm

package router

import "context"

const isWasmRuntime = false

func defaultHandoffStore() HandoffStore {
	return nil
}

func prefetchBinaryPlatform(_ string) error {
	return nil
}

func defaultLazyNavigate(_ context.Context, _ string) {}
