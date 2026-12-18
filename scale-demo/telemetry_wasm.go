//go:build js && wasm

package main

import (
	"context"
	"runtime"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func nowMs() float64 {
	perf := js.Global().Get("performance")
	if !perf.IsUndefined() && !perf.IsNull() {
		nowFn := perf.Get("now")
		if nowFn.Type() == js.TypeFunction {
			return perf.Call("now").Float()
		}
	}
	return float64(time.Now().UnixNano()) / 1e6
}

func readWasmLinearBytes() uint64 {
	mem := js.Global().Get("__FW_WASM_MEMORY__")
	if mem.IsUndefined() || mem.IsNull() {
		win := js.Global().Get("window")
		if !win.IsUndefined() && !win.IsNull() {
			mem = win.Get("__FW_WASM_MEMORY__")
		}
	}
	if mem.IsUndefined() || mem.IsNull() {
		return 0
	}
	buf := mem.Get("buffer")
	if buf.IsUndefined() || buf.IsNull() {
		return 0
	}
	bl := buf.Get("byteLength")
	if bl.Type() != js.TypeNumber {
		return 0
	}
	v := bl.Float()
	if v < 0 {
		return 0
	}
	return uint64(v)
}

func readTelemetryNow(acc *telemetryAccumulator, frameDeltaMs float64, history []float64) TelemetrySnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var lastPauseMs float64
	if ms.NumGC > 0 {
		lastPauseMs = float64(ms.PauseNs[(ms.NumGC+255)%256]) / 1e6
	}

	linear := readWasmLinearBytes()
	if linear == 0 {
		linear = ms.Sys
	}

	dt := frameDeltaMs
	if dt <= 0 {
		dt = 16.6
	}
	fps := 1000.0 / dt
	if fps > 240 {
		fps = 240
	}
	if fps < 1 {
		fps = 1
	}

	cp := make([]float64, len(history))
	copy(cp, history)
	if len(cp) == 0 {
		cp = []float64{dt, dt}
	}

	maxFrameMs, droppedFrames, lastGCWallMs := acc.Snapshot(ms.NumGC, dt, lastPauseMs)

	return TelemetrySnapshot{
		HeapAllocBytes:  ms.HeapAlloc,
		HeapSysBytes:    ms.HeapSys,
		NumGC:           ms.NumGC,
		LastGCPauseMs:   lastPauseMs,
		LastGCWallMs:    lastGCWallMs,
		GCCPUPct:        ms.GCCPUFraction * 100.0,
		WasmLinearBytes: linear,
		FrameDeltaMs:    dt,
		MaxFrameMs:      maxFrameMs,
		DroppedFrames:   droppedFrames,
		FPS:             fps,
		FrameHistory:    cp,
	}
}

func startTelemetryLoop(ctx context.Context, acc *telemetryAccumulator, onSample func(TelemetrySnapshot)) {
	if onSample == nil {
		return
	}

	var (
		mu         sync.Mutex
		disposed   bool
		rafID      js.Value
		hasRAF     bool
		prevTS     float64
		lastEmitTS float64
		emaDelta   = 16.6
		ring       = make([]float64, 0, 48)
		rafFn      js.Func
	)

	// Emit immediate initial telemetry snapshot before first rAF tick.
	onSample(readTelemetryNow(acc, emaDelta, []float64{16.6, 16.6}))

	g := js.Global()
	reqRAF := g.Get("requestAnimationFrame")
	cancelRAF := g.Get("cancelAnimationFrame")
	if reqRAF.Type() != js.TypeFunction {
		return
	}

	rafFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		mu.Lock()
		if disposed {
			mu.Unlock()
			return nil
		}
		var ts float64
		if len(args) > 0 && args[0].Type() == js.TypeNumber {
			ts = args[0].Float()
		}
		emitNow := false
		var snapDelta float64
		var snapHist []float64

		if prevTS > 0 && ts > prevTS {
			dt := ts - prevTS
			if dt > 250 {
				dt = 250
			}
			acc.ObserveFrame(dt)
			emaDelta = emaDelta*0.82 + dt*0.18
			if len(ring) < 48 {
				ring = append(ring, dt)
			} else {
				copy(ring, ring[1:])
				ring[len(ring)-1] = dt
			}
			if lastEmitTS == 0 || ts-lastEmitTS >= 1000 {
				lastEmitTS = ts
				emitNow = true
				snapDelta = emaDelta
				snapHist = make([]float64, len(ring))
				copy(snapHist, ring)
			}
		} else if prevTS == 0 {
			lastEmitTS = ts
		}
		prevTS = ts

		rafID = reqRAF.Invoke(rafFn)
		hasRAF = true
		mu.Unlock()

		if emitNow {
			onSample(readTelemetryNow(acc, snapDelta, snapHist))
		}
		return nil
	})

	mu.Lock()
	rafID = reqRAF.Invoke(rafFn)
	hasRAF = true
	mu.Unlock()

	rx.OnCleanup(ctx, func() {
		mu.Lock()
		if disposed {
			mu.Unlock()
			return
		}
		disposed = true
		id := rafID
		had := hasRAF
		hasRAF = false
		mu.Unlock()

		if had && cancelRAF.Type() == js.TypeFunction {
			cancelRAF.Invoke(id)
		}
		rafFn.Release()
	})
}

func syncDocumentTheme(theme string) {
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return
	}
	root := doc.Get("documentElement")
	if root.IsUndefined() || root.IsNull() {
		return
	}
	root.Call("setAttribute", "data-theme", theme)
}
