//go:build js && wasm

package h

import "syscall/js"

// eventTransferProp returns the named object property of the browser event, or
// undefined when the event has none.
func eventTransferProp(e Event, prop string) js.Value {
	ev, ok := e.Raw()
	if !ok || ev.Type() != js.TypeObject {
		return js.Undefined()
	}
	if v := ev.Get(prop); v.Type() == js.TypeObject {
		return v
	}
	return js.Undefined()
}

func eventDataTypes(e Event) []string {
	transfer := eventTransferProp(e, "dataTransfer")
	if transfer.IsUndefined() {
		transfer = eventTransferProp(e, "clipboardData")
	}
	if transfer.IsUndefined() {
		return nil
	}
	list := transfer.Get("types")
	if list.Type() != js.TypeObject {
		return nil
	}
	length := list.Get("length")
	if length.Type() != js.TypeNumber || length.Int() == 0 {
		return nil
	}
	types := make([]string, 0, length.Int())
	for i := range length.Int() {
		if v := list.Index(i); v.Type() == js.TypeString {
			types = append(types, v.String())
		}
	}
	return types
}

func setEventDropEffect(e Event, effect DropEffect) {
	if transfer := eventTransferProp(e, "dataTransfer"); !transfer.IsUndefined() {
		transfer.Set("dropEffect", string(effect))
	}
}
