//go:build !js || !wasm

package offlinepwa

// reloadPage does nothing outside a browser.
func reloadPage() {}
