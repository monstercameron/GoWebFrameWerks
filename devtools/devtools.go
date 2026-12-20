//go:build !fwdev

// Package devtools provides zero-cost no-op stubs in default/production builds
// and structured reactive/error/performance inspection hooks when built with -tags fwdev.
package devtools

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TrackGroup is the Chrome DevTools Performance panel track group name.
const TrackGroup = "GoWebFrameWerks"

// SignalSnapshot describes a registered dev-keyed signal's current state.
type SignalSnapshot struct {
	Key     string
	TypeTag string
	Value   any
}

// CausalEvent records one step in a reactive transaction chain.
type CausalEvent struct {
	Kind   string
	Target string
	Detail string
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

// HotSignal describes a frequently updated dev-keyed signal recorded by the profiler.
type HotSignal struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// HotFlush describes a slow reactive flush span recorded by the profiler.
type HotFlush struct {
	Label      string  `json:"label"`
	Detail     string  `json:"detail,omitempty"`
	DurationMs float64 `json:"durationMs"`
}

// ProfilerStats aggregates reactive flush, effect, signal, and owner metrics.
type ProfilerStats struct {
	FlushCount     uint64      `json:"flushCount"`
	LastFlushMs    float64     `json:"lastFlushMs"`
	MaxFlushMs     float64     `json:"maxFlushMs"`
	TotalFlushMs   float64     `json:"totalFlushMs"`
	EffectRunCount uint64      `json:"effectRunCount"`
	SignalCount    int         `json:"signalCount"`
	ActiveOwners   int         `json:"activeOwners"`
	TopHotSignals  []HotSignal `json:"topHotSignals,omitempty"`
	TopHotFlushes  []HotFlush  `json:"topHotFlushes,omitempty"`
}

// OwnerLifetimeSnapshot describes a live reactive owner's lifetime and cleanup registrations.
type OwnerLifetimeSnapshot struct {
	OwnerID       uint64   `json:"ownerId"`
	ParentID      uint64   `json:"parentId,omitempty"`
	Label         string   `json:"label"`
	CreatedAtMS   int64    `json:"createdAtMs"`
	AgeMS         int64    `json:"ageMs"`
	CleanupCount  int      `json:"cleanupCount"`
	CleanupLabels []string `json:"cleanupLabels,omitempty"`
	ChildCount    int      `json:"childCount"`
	Disposed      bool     `json:"disposed,omitempty"`
	LeakSuspect   bool     `json:"leakSuspect,omitempty"`
}

// ListCopyHotspot describes a KeyedList.All(t) full-list copy hotspot recorded by the scale profiler.
type ListCopyHotspot struct {
	Key       string `json:"key"`
	Copies    uint64 `json:"copies"`
	TotalRows uint64 `json:"totalRows"`
	MaxRows   int    `json:"maxRows"`
}

// SlowRecompute describes a slow or dev-keyed reactive computation recorded by the scale profiler.
type SlowRecompute struct {
	Name    string  `json:"name"`
	Runs    uint64  `json:"runs"`
	TotalMs float64 `json:"totalMs"`
	MaxMs   float64 `json:"maxMs"`
}

// ScaleProfileReport summarizes top KeyedList.All(t) copy hotspots and slowest reactive recomputes.
type ScaleProfileReport struct {
	ListCopies []ListCopyHotspot `json:"listCopies,omitempty"`
	Recomputes []SlowRecompute   `json:"recomputes,omitempty"`
}

// Install is a zero-cost no-op outside -tags fwdev builds.
func Install(_ context.Context) {}

// Signals returns nil outside -tags fwdev builds.
func Signals() []SignalSnapshot { return nil }

// CausalTrace returns nil outside -tags fwdev builds.
func CausalTrace() []CausalEvent { return nil }

// LastError returns nil outside -tags fwdev builds.
func LastError() []byte { return nil }

// RecordLastError is a no-op outside -tags fwdev builds.
func RecordLastError(_ []byte) {}

// SetSignal is a no-op outside -tags fwdev builds.
func SetSignal(_ string, _ any) bool { return false }

// Memory returns zero MemoryStats outside -tags fwdev builds.
func Memory() MemoryStats { return MemoryStats{} }

// PerfTrace returns nil outside -tags fwdev builds.
func PerfTrace() []PerfSpan { return nil }

// ResetPerfTrace is a no-op outside -tags fwdev builds.
func ResetPerfTrace() {}

// TraceSpan is a no-op outside -tags fwdev builds.
func TraceSpan(_, _, _ string, _ float64, _ string) {}

// TraceMarker is a no-op outside -tags fwdev builds.
func TraceMarker(_, _, _, _ string) {}

// NowMs returns 0 outside -tags fwdev builds.
func NowMs() float64 { return 0 }

// SetPerfTracksEnabled is a no-op outside -tags fwdev builds.
func SetPerfTracksEnabled(_ bool) {}

// PerfTracksEnabled returns false outside -tags fwdev builds.
func PerfTracksEnabled() bool { return false }

// SetTraceUpdatesEnabled is a no-op outside -tags fwdev builds.
func SetTraceUpdatesEnabled(_ bool) {}

// TraceUpdatesEnabled returns false outside -tags fwdev builds.
func TraceUpdatesEnabled() bool { return false }

// ActiveOwnerCount returns 0 outside -tags fwdev builds.
func ActiveOwnerCount() int { return 0 }

// ProfilerSnapshot returns zero ProfilerStats outside -tags fwdev builds.
func ProfilerSnapshot() ProfilerStats { return ProfilerStats{} }

// ResetProfiler is a no-op outside -tags fwdev builds.
func ResetProfiler() {}

// EnableOverlay is a no-op outside -tags fwdev builds.
func EnableOverlay() {}

// DisableOverlay is a no-op outside -tags fwdev builds.
func DisableOverlay() {}

// OverlayEnabled returns false outside -tags fwdev builds.
func OverlayEnabled() bool { return false }

// OwnerLifetimes returns nil outside -tags fwdev builds.
func OwnerLifetimes() []OwnerLifetimeSnapshot { return nil }

// ScaleProfile returns an empty ScaleProfileReport outside -tags fwdev builds.
func ScaleProfile() ScaleProfileReport { return ScaleProfileReport{} }

// ResetScaleProfile is a no-op outside -tags fwdev builds.
func ResetScaleProfile() {}

// Field is one named value passed to Break or Probe. Outside -tags fwdev it is an empty
// struct, so building one and passing it costs nothing.
type Field struct{}

// Int builds an integer Field; it compiles to nothing outside -tags fwdev.
func Int(_ string, _ int) Field { return Field{} }

// Str builds a string Field; it compiles to nothing outside -tags fwdev.
func Str(_, _ string) Field { return Field{} }

// Bool builds a boolean Field; it compiles to nothing outside -tags fwdev.
func Bool(_ string, _ bool) Field { return Field{} }

// Float builds a floating-point Field; it compiles to nothing outside -tags fwdev.
func Float(_ string, _ float64) Field { return Field{} }

// Any builds a Field from a value of any type; it compiles to nothing outside -tags fwdev.
// Under -tags fwdev it formats only the types listed in the fwdev documentation of Any.
func Any(_ string, _ any) Field { return Field{} }

// Break is a no-op outside -tags fwdev builds.
func Break(_ string, _ ...Field) {}

// Probe is a no-op outside -tags fwdev builds.
func Probe(_ string, _ ...Field) {}

// Breaks returns nil outside -tags fwdev builds.
func Breaks() []BreakSnapshot { return nil }

// BreakPoints returns nil outside -tags fwdev builds.
func BreakPoints() []BreakPoint { return nil }

// ConfigureBreak does nothing outside -tags fwdev builds and returns an error saying so.
func ConfigureBreak(_ BreakConfig) (BreakPoint, error) {
	return BreakPoint{}, errcode.New(errcode.DevtoolsUnavailable, "break points and probes need a build with -tags fwdev", nil)
}

// ResetBreaks is a no-op outside -tags fwdev builds.
func ResetBreaks() {}

// EnableProbes is a no-op outside -tags fwdev builds.
func EnableProbes(_ string) {}

// DisableProbes is a no-op outside -tags fwdev builds.
func DisableProbes(_ string) {}

// ProbePatterns returns nil outside -tags fwdev builds.
func ProbePatterns() []string { return nil }

// Probes returns nil outside -tags fwdev builds.
func Probes(_ string, _ uint64) []ProbeRecord { return nil }

// ResetProbes is a no-op outside -tags fwdev builds.
func ResetProbes() {}

// Stacks returns an empty StackDump outside -tags fwdev builds.
func Stacks() StackDump { return StackDump{} }
