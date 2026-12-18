//go:build js && wasm

package ui

import (
	"runtime"
	"syscall/js"
)

var soakMemFunc js.Func

func init() {
	registerSoakMemHelper()
}

// registerSoakMemHelper exposes a read-only window.__FW_SOAK_MEM__ telemetry
// helper on js/wasm for bench/e2e/soak.mjs to sample Go Wasm heap and GC pause
// statistics without violating Strict CSP.
func registerSoakMemHelper() {
	global := js.Global()
	if global.IsUndefined() || global.IsNull() {
		return
	}
	if !global.Get("__FW_SOAK_MEM__").IsUndefined() {
		return
	}
	soakMemFunc = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return readWasmMemStats()
	})

	objCtor := global.Get("Object")
	if !objCtor.IsUndefined() && !objCtor.IsNull() {
		desc := objCtor.New()
		desc.Set("value", soakMemFunc)
		desc.Set("writable", false)
		desc.Set("enumerable", false)
		desc.Set("configurable", false)
		objCtor.Call("defineProperty", global, "__FW_SOAK_MEM__", desc)
		return
	}
	global.Set("__FW_SOAK_MEM__", soakMemFunc)
}

func readWasmMemStats() map[string]any {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	n := int(ms.NumGC)
	if n > len(ms.PauseNs) {
		n = len(ms.PauseNs)
	}

	var lastPauseNs, maxPauseNs, p95PauseNs uint64
	if n > 0 {
		lastPauseNs = ms.PauseNs[(ms.NumGC+255)%256]

		var pauses [256]uint64
		for i := 0; i < n; i++ {
			idx := (ms.NumGC - 1 - uint32(i)) % 256
			pauses[i] = ms.PauseNs[idx]
		}
		// Insertion sort ascending on stack-allocated buffer (zero heap allocations).
		for i := 1; i < n; i++ {
			key := pauses[i]
			j := i - 1
			for j >= 0 && pauses[j] > key {
				pauses[j+1] = pauses[j]
				j--
			}
			pauses[j+1] = key
		}

		maxPauseNs = pauses[n-1]
		p95Idx := (95*n+99)/100 - 1
		if p95Idx < 0 {
			p95Idx = 0
		}
		if p95Idx >= n {
			p95Idx = n - 1
		}
		p95PauseNs = pauses[p95Idx]
	}

	return map[string]any{
		"heapAllocBytes": float64(ms.HeapAlloc),
		"heapSysBytes":   float64(ms.HeapSys),
		"numGC":          float64(ms.NumGC),
		"lastPauseMs":    float64(lastPauseNs) / 1e6,
		"maxPauseMs":     float64(maxPauseNs) / 1e6,
		"p95PauseMs":     float64(p95PauseNs) / 1e6,
		"totalPauseMs":   float64(ms.PauseTotalNs) / 1e6,
	}
}
