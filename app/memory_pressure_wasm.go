//go:build js && wasm

package app

import (
	"runtime"
	"syscall/js"
)

func sampleMemoryBytes() (heapAlloc, heapSys, wasmBytes uint64) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc, ms.HeapSys, readJSWasmMemoryBytes()
}

func readJSWasmMemoryBytes() (n uint64) {
	defer func() { _ = recover() }()
	g := js.Global()
	if jsNil(g) {
		return 0
	}
	if v := readWasmMemoryProp(g.Get("wasmMemoryBytes")); v > 0 {
		return v
	}
	perf := g.Get("performance")
	if !jsNil(perf) {
		if v := readWasmMemoryProp(perf.Get("wasmMemoryBytes")); v > 0 {
			return v
		}
	}
	return 0
}

func readWasmMemoryProp(prop js.Value) uint64 {
	if jsNil(prop) {
		return 0
	}
	if prop.Type() == js.TypeFunction {
		res := prop.Invoke()
		if res.Type() == js.TypeNumber {
			f := res.Float()
			if f > 0 {
				return uint64(f)
			}
		}
		return 0
	}
	if prop.Type() == js.TypeNumber {
		f := prop.Float()
		if f > 0 {
			return uint64(f)
		}
	}
	return 0
}
