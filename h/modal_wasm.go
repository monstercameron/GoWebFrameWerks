//go:build js && wasm

package h

// modalOpen reports whether the referenced <dialog> is open.
func modalOpen(el *ElRef) bool {
	v, ok := el.JS()
	return ok && v.Get("open").Bool()
}
