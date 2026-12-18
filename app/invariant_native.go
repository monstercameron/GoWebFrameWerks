//go:build !js || !wasm

package app

func syncInvariantGlobalHookLocked(_ bool) {}
