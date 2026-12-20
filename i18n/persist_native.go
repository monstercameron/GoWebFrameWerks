//go:build !js || !wasm

package i18n

// applyLocaleWrites has no client storage to write to outside the browser.
func applyLocaleWrites(string, localeWrites) {}
