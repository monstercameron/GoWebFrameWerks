//go:build !js || !wasm

package app

import "runtime"

func sampleMemoryBytes() (heapAlloc, heapSys, wasmBytes uint64) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc, ms.HeapSys, 0
}
