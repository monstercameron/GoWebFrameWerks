//go:build !js || !wasm

package main

import (
	"context"
	"runtime"
	"time"
)

func nowMs() float64 {
	return float64(time.Now().UnixNano()) / 1e6
}

func readTelemetryNow(acc *telemetryAccumulator, frameDeltaMs float64, history []float64) TelemetrySnapshot {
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
	maxFrameMs, droppedFrames, lastGCWallMs := acc.Snapshot(ms.NumGC, dt, lastPauseMs)

	return TelemetrySnapshot{
		HeapAllocBytes:  ms.HeapAlloc,
		HeapSysBytes:    ms.HeapSys,
		NumGC:           ms.NumGC,
		LastGCPauseMs:   lastPauseMs,
		LastGCWallMs:    lastGCWallMs,
		GCCPUPct:        ms.GCCPUFraction * 100.0,
		WasmLinearBytes: ms.Sys,
		FrameDeltaMs:    dt,
		MaxFrameMs:      maxFrameMs,
		DroppedFrames:   droppedFrames,
		FPS:             1000.0 / dt,
		FrameHistory:    cp,
	}
}

func startTelemetryLoop(_ context.Context, acc *telemetryAccumulator, onSample func(TelemetrySnapshot)) {
	if onSample != nil {
		onSample(readTelemetryNow(acc, 16.6, []float64{16.2, 16.5, 16.7, 16.4}))
	}
}

func syncDocumentTheme(_ string) {}
