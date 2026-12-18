//go:build !js || !wasm

package main

import (
	"context"
	"runtime"
)

func readTelemetryNow(frameDeltaMs float64, history []float64) TelemetrySnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var lastPauseMs float64
	if ms.NumGC > 0 {
		lastPauseMs = float64(ms.PauseNs[(ms.NumGC+255)%256]) / 1e6
	}
	dt := frameDeltaMs
	if dt <= 0 {
		dt = 16.6
	}
	cp := make([]float64, len(history))
	copy(cp, history)
	if len(cp) == 0 {
		cp = []float64{16.4, 16.6, 16.5, 16.7}
	}
	return TelemetrySnapshot{
		HeapAllocBytes:  ms.HeapAlloc,
		HeapSysBytes:    ms.HeapSys,
		NumGC:           ms.NumGC,
		LastGCPauseMs:   lastPauseMs,
		WasmLinearBytes: ms.Sys,
		FrameDeltaMs:    dt,
		FPS:             1000.0 / dt,
		FrameHistory:    cp,
	}
}

func startTelemetryLoop(_ context.Context, onSample func(TelemetrySnapshot)) {
	if onSample != nil {
		onSample(readTelemetryNow(16.6, []float64{16.2, 16.5, 16.7, 16.4}))
	}
}

func syncDocumentTheme(_ string) {}
