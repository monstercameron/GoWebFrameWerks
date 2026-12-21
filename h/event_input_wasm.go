//go:build js && wasm

package h

import "syscall/js"

func eventInputData(e Event) string { return eventRawString(e, "data") }

func eventInputType(e Event) string { return eventRawString(e, "inputType") }

// eventRawString reads a string property of the browser event; any other type
// (null data on a deletion, a missing property) reads as "".
func eventRawString(e Event, prop string) string {
	ev, ok := e.Raw()
	if !ok || ev.Type() != js.TypeObject {
		return ""
	}
	if v := ev.Get(prop); v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}
