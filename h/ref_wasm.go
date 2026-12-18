//go:build js && wasm

package h

import "syscall/js"

// JS returns the underlying js.Value for this mounted element on js/wasm.
func (r *ElRef) JS() (js.Value, bool) {
	h := r.getHandle()
	if h == nil {
		return js.Value{}, false
	}
	raw, ok := h.RawJS()
	if !ok {
		return js.Value{}, false
	}
	v, ok := raw.(js.Value)
	return v, ok
}

// Raw returns the underlying browser DOM Event js.Value on js/wasm.
func (e Event) Raw() (js.Value, bool) {
	if e.data.RawVal == nil {
		return js.Value{}, false
	}
	v, ok := e.data.RawVal.(js.Value)
	return v, ok
}
