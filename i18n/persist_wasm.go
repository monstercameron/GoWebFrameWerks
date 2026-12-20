//go:build js && wasm

package i18n

import "syscall/js"

// applyLocaleWrites stores the locale in document.cookie and, when configured, in
// localStorage. A browser that refuses either write is not an error for the page.
func applyLocaleWrites(tag string, w localeWrites) {
	defer func() {
		_ = recover()
	}()
	if w.cookie != "" {
		if doc := js.Global().Get("document"); doc.Type() == js.TypeObject {
			doc.Set("cookie", w.cookie)
		}
	}
	if w.storageKey != "" {
		if ls := js.Global().Get("localStorage"); ls.Type() == js.TypeObject {
			ls.Call("setItem", w.storageKey, tag)
		}
	}
}
