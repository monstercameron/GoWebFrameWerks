//go:build js && wasm

package router

import "syscall/js"

// loadArrival reports how the page of a full load was reached, from the
// browser's PerformanceNavigationTiming.type.
func loadArrival() Arrival {
	perf := js.Global().Get("performance")
	if perf.Type() != js.TypeObject || perf.Get("getEntriesByType").Type() != js.TypeFunction {
		return ArrivedFirst
	}
	entries := perf.Call("getEntriesByType", "navigation")
	if entries.Type() != js.TypeObject || entries.Get("length").Type() != js.TypeNumber || entries.Length() == 0 {
		return ArrivedFirst
	}
	typ := entries.Index(0).Get("type")
	if typ.Type() != js.TypeString {
		return ArrivedFirst
	}
	switch typ.String() {
	case "reload":
		return ArrivedByReload
	case "back_forward":
		return ArrivedByHistory
	}
	return ArrivedFirst
}
