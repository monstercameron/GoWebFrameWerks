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
	// Auto is true when the name is the signal's source location, not a DevKey.
	Auto bool `json:"auto,omitempty"`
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

const maxHotEntries = 5

var (
	errMu     sync.RWMutex
	lastError []byte

	platformMu        sync.RWMutex
	installPlatform   func(ctx context.Context)
	wasmLinearBytesFn func() uint64
	overlayToggleHook func(enabled bool)

	// perfTracksDisabled uses inverted polarity so the zero value means enabled (true).
	perfTracksDisabled  atomic.Bool
	traceUpdatesEnabled atomic.Bool
	overlayEnabled      atomic.Bool
	activeOwners        atomic.Int64

	profMu           sync.Mutex
	profHookActive   bool
	profFlushCount   uint64
	profLastFlushMs  float64
	profMaxFlushMs   float64
	profTotalFlushMs float64
	profEffectRuns   uint64
	profHotFlushes   []HotFlush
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
			Auto:    e.Auto,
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

func incActiveOwners() {
	activeOwners.Add(1)
}

func decActiveOwners() {
	for {
		cur := activeOwners.Load()
		if cur <= 0 {
			return
		}
		if activeOwners.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

func resetActiveOwners() {
	activeOwners.Store(0)
}

// ActiveOwnerCount returns the number of currently mounted reactive DOM owners
// tracked by devtools in -tags fwdev builds.
func ActiveOwnerCount() int {
	n := activeOwners.Load()
	if n < 0 {
		return 0
	}
	return int(n)
}

func setOverlayToggleHook(fn func(enabled bool)) {
	platformMu.Lock()
	overlayToggleHook = fn
	platformMu.Unlock()
}

// EnableOverlay enables the in-page DevTools floating overlay in -tags fwdev builds.
// When called before Install(ctx), Install automatically mounts the overlay; when called
// after Install(ctx), the active session mounts and displays the overlay immediately.
func EnableOverlay() {
	overlayEnabled.Store(true)
	platformMu.RLock()
	fn := overlayToggleHook
	platformMu.RUnlock()
	if fn != nil {
		fn(true)
	}
}

// DisableOverlay disables and hides the in-page DevTools floating overlay.
func DisableOverlay() {
	overlayEnabled.Store(false)
	platformMu.RLock()
	fn := overlayToggleHook
	platformMu.RUnlock()
	if fn != nil {
		fn(false)
	}
}

// OverlayEnabled reports whether the in-page DevTools overlay is enabled.
func OverlayEnabled() bool {
	return overlayEnabled.Load()
}

func setProfilerHookActive(active bool) {
	profMu.Lock()
	profHookActive = active
	profMu.Unlock()
}

func parseLeadingUint(s string) (uint64, bool) {
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	start := i
	var n uint64
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + uint64(s[i]-'0')
		i++
	}
	if i == start {
		return 0, false
	}
	return n, true
}

func isFlushSpan(track, label string, marker bool) bool {
	if marker {
		return false
	}
	return track == "Reactivity" || label == "rx.Flush"
}

func insertHotFlush(list []HotFlush, candidate HotFlush) []HotFlush {
	list = append(list, candidate)
	slices.SortFunc(list, func(a, b HotFlush) int {
		if a.DurationMs > b.DurationMs {
			return -1
		}
		if a.DurationMs < b.DurationMs {
			return 1
		}
		if c := strings.Compare(a.Label, b.Label); c != 0 {
			return c
		}
		return strings.Compare(a.Detail, b.Detail)
	})
	if len(list) > maxHotEntries {
		list = list[:maxHotEntries]
	}
	return list
}

func recordProfilerSpan(sp devhook.PerfSpan) {
	if sp.Marker {
		return
	}
	dur := sp.EndMs - sp.StartMs
	if dur < 0 {
		dur = 0
	}
	isFlush := isFlushSpan(sp.Track, sp.Label, sp.Marker)
	isEffectLabel := !isFlush && (strings.Contains(sp.Label, "Effect") || strings.Contains(sp.Label, "effect"))
	if !isFlush && !isEffectLabel {
		return
	}

	profMu.Lock()
	defer profMu.Unlock()
	if isFlush {
		profFlushCount++
		profLastFlushMs = dur
		if dur > profMaxFlushMs {
			profMaxFlushMs = dur
		}
		profTotalFlushMs += dur
		runs, ok := parseLeadingUint(sp.Detail)
		if !ok {
			runs = 1
		}
		profEffectRuns += runs
		profHotFlushes = insertHotFlush(profHotFlushes, HotFlush{
			Label:      sp.Label,
			Detail:     sp.Detail,
			DurationMs: dur,
		})
	} else if isEffectLabel {
		profEffectRuns++
	}
}

// ProfilerSnapshot returns aggregated reactive flush, effect, signal, and owner profiler metrics.
func ProfilerSnapshot() ProfilerStats {
	var stats ProfilerStats

	profMu.Lock()
	hookActive := profHookActive
	if hookActive {
		stats.FlushCount = profFlushCount
		stats.LastFlushMs = profLastFlushMs
		stats.MaxFlushMs = profMaxFlushMs
		stats.TotalFlushMs = profTotalFlushMs
		stats.EffectRunCount = profEffectRuns
		if len(profHotFlushes) > 0 {
			stats.TopHotFlushes = make([]HotFlush, len(profHotFlushes))
			copy(stats.TopHotFlushes, profHotFlushes)
		}
	}
	profMu.Unlock()

	if !hookActive {
		for _, sp := range PerfTrace() {
			if sp.Marker {
				continue
			}
			dur := sp.EndMs - sp.StartMs
			if dur < 0 {
				dur = 0
			}
			if isFlushSpan(sp.Track, sp.Label, sp.Marker) {
				stats.FlushCount++
				stats.LastFlushMs = dur
				if dur > stats.MaxFlushMs {
					stats.MaxFlushMs = dur
				}
				stats.TotalFlushMs += dur
				runs, ok := parseLeadingUint(sp.Detail)
				if !ok {
					runs = 1
				}
				stats.EffectRunCount += runs
				stats.TopHotFlushes = insertHotFlush(stats.TopHotFlushes, HotFlush{
					Label:      sp.Label,
					Detail:     sp.Detail,
					DurationMs: dur,
				})
			} else if strings.Contains(sp.Label, "Effect") || strings.Contains(sp.Label, "effect") {
				stats.EffectRunCount++
			}
		}
	}

	causal := CausalTrace()
	if len(causal) > 0 {
		counts := make(map[string]int, len(causal))
		var causalEffects uint64
		for _, ev := range causal {
			if ev.Kind == "effect" {
				causalEffects++
			}
			if ev.Target != "" && (ev.Kind == "signal" || ev.Kind == "store" || ev.Kind == "keyed_list") {
				counts[ev.Target]++
			}
		}
		if stats.EffectRunCount == 0 && causalEffects > 0 {
			stats.EffectRunCount = causalEffects
		}
		if len(counts) > 0 {
			hot := make([]HotSignal, 0, len(counts))
			for k, c := range counts {
				hot = append(hot, HotSignal{Key: k, Count: c})
			}
			slices.SortFunc(hot, func(a, b HotSignal) int {
				if a.Count > b.Count {
					return -1
				}
				if a.Count < b.Count {
					return 1
				}
				return strings.Compare(a.Key, b.Key)
			})
			if len(hot) > maxHotEntries {
				hot = hot[:maxHotEntries]
			}
			stats.TopHotSignals = hot
		}
	}

	stats.SignalCount = len(Signals())
	stats.ActiveOwners = ActiveOwnerCount()
	return stats
}

// ResetProfiler clears all accumulated reactive profiler metrics, perf spans, and causal events.
func ResetProfiler() {
	profMu.Lock()
	profFlushCount = 0
	profLastFlushMs = 0
	profMaxFlushMs = 0
	profTotalFlushMs = 0
	profEffectRuns = 0
	profHotFlushes = nil
	profMu.Unlock()
	ResetPerfTrace()
	devhook.ResetCausal()
}

// OwnerLifetimes returns a sorted snapshot of live reactive owners, their cleanup counts/labels,
// parent/child relationships, age, and leak-suspect flags in -tags fwdev builds.
func OwnerLifetimes() []OwnerLifetimeSnapshot {
	raw := devhook.OwnerLifetimes()
	if len(raw) == 0 {
		return nil
	}
	out := make([]OwnerLifetimeSnapshot, len(raw))
	for i, info := range raw {
		var labels []string
		if len(info.CleanupLabels) > 0 {
			labels = make([]string, len(info.CleanupLabels))
			copy(labels, info.CleanupLabels)
		}
		out[i] = OwnerLifetimeSnapshot{
			OwnerID:       info.OwnerID,
			ParentID:      info.ParentID,
			Label:         info.Label,
			CreatedAtMS:   info.CreatedAtMS,
			AgeMS:         info.AgeMS,
			CleanupCount:  info.CleanupCount,
			CleanupLabels: labels,
			ChildCount:    info.ChildCount,
			Disposed:      info.Disposed,
			LeakSuspect:   info.LeakSuspect,
		}
	}
	return out
}

// ScaleProfile returns a sorted snapshot of top KeyedList.All(t) copy hotspots
// and slow reactive recomputes recorded in -tags fwdev builds.
func ScaleProfile() ScaleProfileReport {
	raw := devhook.ScaleProfileSnapshot()
	var report ScaleProfileReport
	if len(raw.ListCopies) > 0 {
		report.ListCopies = make([]ListCopyHotspot, len(raw.ListCopies))
		for i, lc := range raw.ListCopies {
			report.ListCopies[i] = ListCopyHotspot{
				Key:       lc.Key,
				Copies:    lc.Copies,
				TotalRows: lc.TotalRows,
				MaxRows:   lc.MaxRows,
			}
		}
	}
	if len(raw.Recomputes) > 0 {
		report.Recomputes = make([]SlowRecompute, len(raw.Recomputes))
		for i, rc := range raw.Recomputes {
			report.Recomputes[i] = SlowRecompute{
				Name:    rc.Name,
				Runs:    rc.Runs,
				TotalMs: rc.TotalMs,
				MaxMs:   rc.MaxMs,
			}
		}
	}
	return report
}

// ResetScaleProfile clears all accumulated scale profile metrics.
func ResetScaleProfile() {
	devhook.ResetScaleProfile()
}
