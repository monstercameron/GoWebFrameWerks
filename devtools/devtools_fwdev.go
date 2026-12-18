//go:build fwdev

// Package devtools provides structured reactive/error/performance inspection hooks when built
// with -tags fwdev (and installs Chrome DevTools integrations on js/wasm).
package devtools

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// TrackGroup is the Chrome DevTools Performance panel track group name.
const TrackGroup = "GoWebFrameWerks"

// SignalSnapshot describes a registered dev-keyed signal's current state.
type SignalSnapshot struct {
	Key     string `json:"key"`
	TypeTag string `json:"typeTag,omitempty"`
	Value   any    `json:"value"`
}

// CausalEvent records one step in a reactive transaction chain.
type CausalEvent struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

// PerfSpan records a performance span or instantaneous marker.
type PerfSpan struct {
	Track   string  `json:"track"`
	Label   string  `json:"label"`
	Color   string  `json:"color,omitempty"`
	Detail  string  `json:"detail,omitempty"`
	StartMs float64 `json:"startMs"`
	EndMs   float64 `json:"endMs"`
	Marker  bool    `json:"marker,omitempty"`
}

// MemoryStats describes Go runtime memory, GC, and Wasm linear memory statistics.
type MemoryStats struct {
	HeapAllocBytes  uint64 `json:"heapAllocBytes"`
	HeapSysBytes    uint64 `json:"heapSysBytes"`
	HeapObjects     uint64 `json:"heapObjects"`
	WasmLinearBytes uint64 `json:"wasmLinearBytes"`
	NumGC           uint32 `json:"numGC"`
	LastGCPauseUs   uint64 `json:"lastGCPauseUs"`
	Goroutines      int    `json:"goroutines"`
}

var (
	errMu     sync.RWMutex
	lastError []byte

	platformMu        sync.RWMutex
	installPlatform   func(ctx context.Context)
	wasmLinearBytesFn func() uint64

	// perfTracksDisabled uses inverted polarity so the zero value means enabled (true).
	perfTracksDisabled  atomic.Bool
	traceUpdatesEnabled atomic.Bool
)

func setWasmLinearBytesFn(fn func() uint64) {
	platformMu.Lock()
	wasmLinearBytesFn = fn
	platformMu.Unlock()
}

func getWasmLinearBytesFn() func() uint64 {
	platformMu.RLock()
	fn := wasmLinearBytesFn
	platformMu.RUnlock()
	return fn
}

// Install attaches platform-specific devtools hooks (Chrome DevTools integrations on js/wasm).
func Install(ctx context.Context) {
	platformMu.RLock()
	fn := installPlatform
	platformMu.RUnlock()
	if fn != nil {
		fn(ctx)
	}
}

// Signals returns a deterministic, key-sorted snapshot of all registered dev-keyed signals.
func Signals() []SignalSnapshot {
	entries := devhook.Signals()
	if len(entries) == 0 {
		return nil
	}
	out := make([]SignalSnapshot, 0, len(entries))
	for _, e := range entries {
		var val any
		if e.Get != nil {
			val = e.Get()
		}
		out = append(out, SignalSnapshot{
			Key:     e.Key,
			TypeTag: e.TypeTag,
			Value:   val,
		})
	}
	slices.SortFunc(out, func(a, b SignalSnapshot) int {
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

// CausalTrace returns the recent reactive causal ring buffer entries.
func CausalTrace() []CausalEvent {
	raw := devhook.CausalSnapshot()
	if len(raw) == 0 {
		return nil
	}
	out := make([]CausalEvent, len(raw))
	for i, ev := range raw {
		out[i] = CausalEvent{
			Kind:   ev.Kind,
			Target: ev.Target,
			Detail: ev.Detail,
		}
	}
	return out
}

// RecordLastError stores a copy of the latest serialized error envelope JSON.
func RecordLastError(jsonBytes []byte) {
	errMu.Lock()
	if len(jsonBytes) == 0 {
		lastError = nil
	} else {
		cp := make([]byte, len(jsonBytes))
		copy(cp, jsonBytes)
		lastError = cp
	}
	errMu.Unlock()
}

// LastError returns a copy of the most recently recorded error envelope JSON.
func LastError() []byte {
	errMu.RLock()
	defer errMu.RUnlock()
	if len(lastError) == 0 {
		return nil
	}
	cp := make([]byte, len(lastError))
	copy(cp, lastError)
	return cp
}

// SetSignal updates a registered dev-keyed signal by key.
func SetSignal(key string, val any) bool {
	if key == "" {
		return false
	}
	for _, e := range devhook.Signals() {
		if e.Key == key && e.Set != nil {
			return e.Set(val)
		}
	}
	return false
}

// Memory returns a snapshot of Go heap, GC, goroutine, and Wasm linear memory metrics.
func Memory() MemoryStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var lastPauseUs uint64
	if ms.NumGC > 0 {
		lastPauseUs = ms.PauseNs[(ms.NumGC+255)%256] / 1000
	}

	var wasmBytes uint64
	if fn := getWasmLinearBytesFn(); fn != nil {
		wasmBytes = fn()
		if wasmBytes == 0 {
			wasmBytes = ms.HeapSys
		}
	}

	return MemoryStats{
		HeapAllocBytes:  ms.HeapAlloc,
		HeapSysBytes:    ms.HeapSys,
		HeapObjects:     ms.HeapObjects,
		WasmLinearBytes: wasmBytes,
		NumGC:           ms.NumGC,
		LastGCPauseUs:   lastPauseUs,
		Goroutines:      runtime.NumGoroutine(),
	}
}

// PerfTrace returns the recent performance spans and markers from the ring buffer.
func PerfTrace() []PerfSpan {
	raw := devhook.PerfTraceSnapshot()
	if len(raw) == 0 {
		return nil
	}
	out := make([]PerfSpan, len(raw))
	for i, sp := range raw {
		out[i] = PerfSpan{
			Track:   sp.Track,
			Label:   sp.Label,
			Color:   sp.Color,
			Detail:  sp.Detail,
			StartMs: sp.StartMs,
			EndMs:   sp.EndMs,
			Marker:  sp.Marker,
		}
	}
	return out
}

// ResetPerfTrace clears all recorded performance spans.
func ResetPerfTrace() {
	devhook.ResetPerfTrace()
}

// TraceSpan records a performance span from startMs to NowMs().
func TraceSpan(track, label, color string, startMs float64, detail string) {
	devhook.TraceSpan(track, label, color, startMs, detail)
}

// TraceMarker records an instantaneous performance marker at NowMs().
func TraceMarker(track, label, color, detail string) {
	devhook.TraceMarker(track, label, color, detail)
}

// NowMs returns a monotonic millisecond timestamp.
func NowMs() float64 {
	return devhook.NowMs()
}

// SetPerfTracksEnabled controls whether spans/markers are emitted to Chrome Performance tracks.
func SetPerfTracksEnabled(enabled bool) {
	perfTracksDisabled.Store(!enabled)
}

// PerfTracksEnabled reports whether Chrome Performance track emission is enabled (default true under fwdev).
func PerfTracksEnabled() bool {
	return !perfTracksDisabled.Load()
}

// SetTraceUpdatesEnabled controls whether DOM updates flash a highlight overlay.
func SetTraceUpdatesEnabled(enabled bool) {
	traceUpdatesEnabled.Store(enabled)
}

// TraceUpdatesEnabled reports whether DOM update flashing is enabled (default false).
func TraceUpdatesEnabled() bool {
	return traceUpdatesEnabled.Load()
}
