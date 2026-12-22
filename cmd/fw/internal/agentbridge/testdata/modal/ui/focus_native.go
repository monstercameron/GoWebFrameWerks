//go:build !js || !wasm

package ui

// activeElementID runs only in the browser.
func activeElementID() string { return "" }
