//go:build !js || !wasm

package h

import "context"

func observeDeferViewport(_ context.Context, _ *ElRef, _ func()) func() {
	return func() {}
}

func scheduleDeferIdle(_ context.Context, _ func()) func() {
	return func() {}
}
