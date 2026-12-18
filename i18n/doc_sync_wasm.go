//go:build js && wasm

package i18n

import "syscall/js"

func applyDocumentLangDir(tag string) {
	if tag == "" {
		return
	}
	defer func() {
		_ = recover()
	}()
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return
	}
	root := doc.Get("documentElement")
	if root.IsUndefined() || root.IsNull() {
		return
	}
	root.Set("lang", tag)
	root.Set("dir", Dir(tag))
}
