//go:build !js || !wasm

package ui

// goBack does nothing outside a browser.
func goBack() {}

// raisePageFaults does nothing outside a browser.
func raisePageFaults() {}
