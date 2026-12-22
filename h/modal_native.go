//go:build !js || !wasm

package h

// modalOpen reports false outside the browser, where no dialog is ever shown.
func modalOpen(*ElRef) bool { return false }
