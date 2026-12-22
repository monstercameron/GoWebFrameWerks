//go:build !fwdev

// Package devhook provides zero-cost compile-time hooks for -tags fwdev
// (devtools, SignalRegistry hot-swap, performance tracing, and the reactive causal ring buffer).
// Outside -tags fwdev every function inlines to a no-op with 0 bytes overhead.
package devhook

import "context"

// Enabled reports whether devhook instrumentation is compiled in; it is false without the fwdev tag.
const Enabled = false

// CausalEvent records one step in a reactive transaction chain (no-op when !fwdev).
type CausalEvent struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

// SignalEntry tracks a registered dev-keyed signal (no-op when !fwdev).
type SignalEntry struct {
	Key     string
	TypeTag string
	Get     func() any
	Set     func(any) bool
	// Auto marks an entry named from its source location, not a DevKey (no-op when !fwdev).
	Auto bool
}

// PerfSpan records a performance span or instantaneous marker (no-op when !fwdev).
type PerfSpan struct {
	Track   string  `json:"track"`
	Label   string  `json:"label"`
	Color   string  `json:"color,omitempty"`
	Detail  string  `json:"detail,omitempty"`
	StartMs float64 `json:"startMs"`
	EndMs   float64 `json:"endMs"`
	Marker  bool    `json:"marker,omitempty"`
}

// OwnerMeta describes a reactive owner associated with a DOM node (no-op when !fwdev).
type OwnerMeta struct {
	ID        uint64   `json:"id"`
	Name      string   `json:"name"`
	ParentID  uint64   `json:"parentId,omitempty"`
	Signals   []string `json:"signals,omitempty"`
	BindCount int      `json:"bindCount,omitempty"`
}

// OwnerLifetimeInfo describes a live reactive owner's lifetime and cleanup registrations (no-op when !fwdev).
type OwnerLifetimeInfo struct {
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

// ListCopyStat tracks KeyedList.All(t) full-list copy hotspots (no-op when !fwdev).
type ListCopyStat struct {
	Key       string `json:"key"`
	Copies    uint64 `json:"copies"`
	TotalRows uint64 `json:"totalRows"`
	MaxRows   int    `json:"maxRows"`
}

// RecomputeStat tracks reactive computation recompute timing (no-op when !fwdev).
type RecomputeStat struct {
	Name    string  `json:"name"`
	Runs    uint64  `json:"runs"`
	TotalMs float64 `json:"totalMs"`
	MaxMs   float64 `json:"maxMs"`
}

// ScaleProfile aggregates sorted KeyedList.All(t) copy hotspots and slow recomputes (no-op when !fwdev).
type ScaleProfile struct {
	ListCopies []ListCopyStat  `json:"listCopies,omitempty"`
	Recomputes []RecomputeStat `json:"recomputes,omitempty"`
}

// RegisterSignal is a no-op without the fwdev tag.
func RegisterSignal(key string, get func() any, set func(any) bool, typeTag string) {}

// RegisterAutoSignal is a no-op without the fwdev tag.
func RegisterAutoSignal(key string, get func() any, set func(any) bool, typeTag string) {}

// UnregisterAutoSignal is a no-op without the fwdev tag.
func UnregisterAutoSignal(key string) {}

// UnregisterSignal is a no-op without the fwdev tag.
func UnregisterSignal(key string) {}

// Signals returns no entries without the fwdev tag.
func Signals() []SignalEntry { return nil }

// SnapshotSignalsJSON returns nothing without the fwdev tag.
func SnapshotSignalsJSON() []byte { return nil }

// RestoreSignalsJSON restores nothing and returns 0 without the fwdev tag.
func RestoreSignalsJSON(raw []byte) int { return 0 }

// RecordCausal discards the event without the fwdev tag.
func RecordCausal(ev CausalEvent) {}

// CausalSnapshot returns nil without the fwdev tag.
func CausalSnapshot() []CausalEvent { return nil }

// ResetCausal does nothing without the fwdev tag.
func ResetCausal() {}

// AssertNotInEventDispatch panics in -tags fwdev if ctx is inside a synchronous DOM event handler (no-op when !fwdev).
func AssertNotInEventDispatch(ctx context.Context, op string) {}

// NowMs returns a monotonic millisecond timestamp (always 0 when !fwdev).
func NowMs() float64 { return 0 }

// SetNowMsHook registers a platform clock hook (no-op when !fwdev).
func SetNowMsHook(fn func() float64) {}

// TraceSpan records a performance span from startMs to NowMs() (no-op when !fwdev).
func TraceSpan(track, label, color string, startMs float64, detail string) {}

// TraceMarker records an instantaneous performance marker (no-op when !fwdev).
func TraceMarker(track, label, color, detail string) {}

// PerfTraceSnapshot returns recent recorded performance spans (nil when !fwdev).
func PerfTraceSnapshot() []PerfSpan { return nil }

// ResetPerfTrace clears the performance span ring buffer (no-op when !fwdev).
func ResetPerfTrace() {}

// SetPerfHook registers a listener invoked for each recorded PerfSpan (no-op when !fwdev).
func SetPerfHook(fn func(PerfSpan)) {}

// NotifyDOMUpdate notifies the devtools DOM flash hook of a DOM update (no-op when !fwdev).
func NotifyDOMUpdate(el any, label string) {}

// SetDOMFlashHook registers a listener invoked on DOM updates (no-op when !fwdev).
func SetDOMFlashHook(fn func(el any, label string)) {}

// RegisterOwnerDOM associates reactive owner metadata with a DOM element (no-op when !fwdev).
func RegisterOwnerDOM(el any, meta OwnerMeta) {}

// UnregisterOwnerDOM removes reactive owner metadata for a DOM element (no-op when !fwdev).
func UnregisterOwnerDOM(el any) {}

// LookupOwnerDOM retrieves reactive owner metadata for a DOM element (always false when !fwdev).
func LookupOwnerDOM(el any) (OwnerMeta, bool) { return OwnerMeta{}, false }

// SetOwnerDOMHooks overrides the DOM owner storage hooks (no-op when !fwdev).
func SetOwnerDOMHooks(reg func(el any, meta OwnerMeta), unreg func(el any), lookup func(el any) (OwnerMeta, bool)) {
}

// RecordOwnerCreate registers a live reactive owner in the lifetime inspector (no-op when !fwdev).
func RecordOwnerCreate(ownerID, parentID uint64, label string) {}

// RecordOwnerCleanup records a cleanup registration on ownerID (no-op when !fwdev).
func RecordOwnerCleanup(ownerID uint64, label string) {}

// RecordOwnerDispose removes a disposed reactive owner from the lifetime inspector (no-op when !fwdev).
func RecordOwnerDispose(ownerID uint64) {}

// OwnerLifetimes returns nil when !fwdev.
func OwnerLifetimes() []OwnerLifetimeInfo { return nil }

// ResetOwnerLifetimes clears tracked owner lifetime entries (no-op when !fwdev).
func ResetOwnerLifetimes() {}

// RecordListCopy records a KeyedList.All(t) full-list copy (no-op when !fwdev).
func RecordListCopy(key string, rows int) {}

// RecordRecompute records a reactive computation execution duration (no-op when !fwdev).
func RecordRecompute(name string, durMs float64) {}

// ScaleProfileSnapshot returns an empty ScaleProfile when !fwdev.
func ScaleProfileSnapshot() ScaleProfile { return ScaleProfile{} }

// ResetScaleProfile clears accumulated scale profile metrics (no-op when !fwdev).
func ResetScaleProfile() {}

// Warn reports a development-only diagnostic (no-op when !fwdev).
func Warn(msg string) {}

// SetWarnHook registers a listener for Warn messages (no-op when !fwdev).
func SetWarnHook(fn func(string)) {}

// RecordComponent registers ownerID as a component (no-op when !fwdev).
func RecordComponent(ownerID, parentComponentID uint64, meta ComponentMeta) {}

// RenameComponent renames the component registered for ownerID (always false when !fwdev).
func RenameComponent(ownerID uint64, name, file string, line int) bool { return false }

// HasComponent reports whether ownerID is a registered component (always false when !fwdev).
func HasComponent(ownerID uint64) bool { return false }

// ResetComponents clears the component registry (no-op when !fwdev).
func ResetComponents() {}

// Components returns the registered components in creation order (nil when !fwdev).
func Components() []ComponentInfo { return nil }

// ComponentByID returns one registered component with its live reactive inputs (always false when !fwdev).
func ComponentByID(ownerID uint64) (ComponentDetail, bool) { return ComponentDetail{}, false }

// FuncPC returns the code pointer of fn (always 0 when !fwdev).
func FuncPC(fn any) uintptr { return 0 }

// FuncLocation returns the symbol-table identity of fn (the zero FuncLoc when !fwdev).
func FuncLocation(fn any) FuncLoc { return FuncLoc{} }

// CallerLocation returns the "pkg/file.go" and line skip frames above its caller (empty when !fwdev).
func CallerLocation(skip int) (file string, line int) { return "", 0 }

// SourcePath returns the absolute path of a recorded source location (always empty when !fwdev).
func SourcePath(file string, line int) string { return "" }

// HasStyle reports whether class is in the dev class map (always false when !fwdev).
func HasStyle(class string) bool { return false }

// HasStyleParts reports whether class has recorded parts (always false when !fwdev).
func HasStyleParts(class string) bool { return false }

// RecordStyle discards the style without the fwdev tag.
func RecordStyle(m StyleMeta) {}

// Styles returns the dev class map (nil when !fwdev).
func Styles() []StyleMeta { return nil }

// ResetStyles clears the dev class map (no-op when !fwdev).
func ResetStyles() {}
