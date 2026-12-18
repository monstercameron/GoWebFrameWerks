//go:build fwdev

package devhook

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const Enabled = true

const (
	causalRingSize        = 16
	perfRingSize          = 128
	maxScaleListCopyKeys  = 128
	maxScaleRecomputeKeys = 256
)

// CausalEvent records one step in a reactive transaction chain.
type CausalEvent struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

// SignalEntry tracks a registered dev-keyed signal for hot-reload preservation & devtools.
type SignalEntry struct {
	Key     string
	TypeTag string
	Get     func() any
	Set     func(any) bool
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

// OwnerMeta describes a reactive owner associated with a DOM node.
type OwnerMeta struct {
	ID        uint64   `json:"id"`
	Name      string   `json:"name"`
	ParentID  uint64   `json:"parentId,omitempty"`
	Signals   []string `json:"signals,omitempty"`
	BindCount int      `json:"bindCount,omitempty"`
}

// ListCopyStat tracks KeyedList.All(t) full-list copy hotspots for a single key.
type ListCopyStat struct {
	Key       string `json:"key"`
	Copies    uint64 `json:"copies"`
	TotalRows uint64 `json:"totalRows"`
	MaxRows   int    `json:"maxRows"`
}

// RecomputeStat tracks reactive computation recompute frequency and timing.
type RecomputeStat struct {
	Name    string  `json:"name"`
	Runs    uint64  `json:"runs"`
	TotalMs float64 `json:"totalMs"`
	MaxMs   float64 `json:"maxMs"`
}

// ScaleProfile aggregates sorted KeyedList.All(t) copy hotspots and slowest recomputes.
type ScaleProfile struct {
	ListCopies []ListCopyStat  `json:"listCopies,omitempty"`
	Recomputes []RecomputeStat `json:"recomputes,omitempty"`
}

var (
	bootTime = time.Now()

	mu                 sync.RWMutex
	signals            = make(map[string]SignalEntry)
	ring               [causalRingSize]CausalEvent
	ringHead           int
	ringLen            int
	eventDispatchDepth atomic.Int32

	perfRing        [perfRingSize]PerfSpan
	perfHead        int
	perfLen         int
	nowMsHook       func() float64
	perfHook        func(PerfSpan)
	domFlashHook    func(el any, label string)
	ownerRegHook    func(el any, meta OwnerMeta)
	ownerUnregHook  func(el any)
	ownerLookupHook func(el any) (OwnerMeta, bool)
	ownerDOM        = make(map[any]OwnerMeta)

	scaleMu         sync.Mutex
	scaleListCopies = make(map[string]*ListCopyStat)
	scaleRecomputes = make(map[string]*RecomputeStat)
)

func RegisterSignal(key string, get func() any, set func(any) bool, typeTag string) {
	if key == "" {
		return
	}
	mu.Lock()
	signals[key] = SignalEntry{Key: key, TypeTag: typeTag, Get: get, Set: set}
	mu.Unlock()
}

func UnregisterSignal(key string) {
	if key == "" {
		return
	}
	mu.Lock()
	delete(signals, key)
	mu.Unlock()
}

func Signals() []SignalEntry {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]SignalEntry, 0, len(signals))
	for _, s := range signals {
		out = append(out, s)
	}
	return out
}

type signalSnapshotCell struct {
	Fingerprint string          `json:"fingerprint"`
	Value       json.RawMessage `json:"value"`
}

// SnapshotSignalsJSON serializes all registered dev-keyed signals with per-cell
// schema fingerprints for 3-step .wasm hot-swap state preservation.
func SnapshotSignalsJSON() []byte {
	mu.RLock()
	entries := make([]SignalEntry, 0, len(signals))
	for _, s := range signals {
		entries = append(entries, s)
	}
	mu.RUnlock()

	cells := make(map[string]signalSnapshotCell, len(entries))
	for _, s := range entries {
		if s.Get == nil {
			continue
		}
		raw, err := json.Marshal(s.Get())
		if err != nil {
			continue
		}
		cells[s.Key] = signalSnapshotCell{
			Fingerprint: s.TypeTag,
			Value:       raw,
		}
	}
	b, err := json.Marshal(cells)
	if err != nil {
		return nil
	}
	return b
}

// RestoreSignalsJSON restores matching dev-keyed signals from a JSON snapshot.
// Corrupt JSON or mismatched fingerprints are safely skipped to prevent hot-swap wedges.
func RestoreSignalsJSON(raw []byte) int {
	if len(raw) == 0 || !json.Valid(raw) {
		return 0
	}
	var cells map[string]signalSnapshotCell
	if err := json.Unmarshal(raw, &cells); err != nil {
		return 0
	}
	mu.RLock()
	entries := make(map[string]SignalEntry, len(signals))
	for k, v := range signals {
		entries[k] = v
	}
	mu.RUnlock()

	restored := 0
	for k, cell := range cells {
		entry, ok := entries[k]
		if !ok || entry.Set == nil {
			continue
		}
		if entry.TypeTag != "" && cell.Fingerprint != "" && entry.TypeTag != cell.Fingerprint {
			continue
		}
		if !json.Valid(cell.Value) {
			continue
		}
		var val any
		var cur any
		if entry.Get != nil {
			cur = entry.Get()
		}
		if t := reflect.TypeOf(cur); t != nil {
			ptr := reflect.New(t)
			if err := json.Unmarshal(cell.Value, ptr.Interface()); err != nil {
				continue
			}
			val = ptr.Elem().Interface()
		} else {
			if err := json.Unmarshal(cell.Value, &val); err != nil {
				continue
			}
		}
		if entry.Set(val) {
			restored++
		}
	}
	return restored
}

func RecordCausal(ev CausalEvent) {
	mu.Lock()
	ring[ringHead] = ev
	ringHead = (ringHead + 1) % causalRingSize
	if ringLen < causalRingSize {
		ringLen++
	}
	mu.Unlock()
}

func CausalSnapshot() []CausalEvent {
	mu.RLock()
	defer mu.RUnlock()
	if ringLen == 0 {
		return nil
	}
	out := make([]CausalEvent, 0, ringLen)
	start := (ringHead - ringLen + causalRingSize) % causalRingSize
	for i := 0; i < ringLen; i++ {
		out = append(out, ring[(start+i)%causalRingSize])
	}
	return out
}

func ResetCausal() {
	mu.Lock()
	ringHead = 0
	ringLen = 0
	mu.Unlock()
}

// EnterEventDispatch increments the active synchronous event-dispatch nesting depth.
func EnterEventDispatch() {
	eventDispatchDepth.Add(1)
}

// LeaveEventDispatch decrements the active synchronous event-dispatch nesting depth, clamped at 0.
func LeaveEventDispatch() {
	for {
		cur := eventDispatchDepth.Load()
		if cur <= 0 {
			return
		}
		if eventDispatchDepth.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// InEventDispatch reports whether code is currently executing inside a synchronous DOM event handler.
func InEventDispatch() bool {
	return eventDispatchDepth.Load() > 0
}

// AssertNotInEventDispatch panics with FW-APP-BLOCKING-HANDLER if called inside a synchronous DOM event handler.
func AssertNotInEventDispatch(op string) {
	if !InEventDispatch() {
		return
	}
	msg := "blocking operation inside synchronous DOM event handler"
	if op != "" {
		msg = op + " called synchronously inside DOM event handler; wrap in app.Go or rx.Action"
	}
	panic(errcode.New(errcode.Code("FW-APP-BLOCKING-HANDLER"), msg, nil))
}

// NowMs returns a monotonic millisecond timestamp from nowMsHook if registered,
// or elapsed milliseconds since package initialization.
func NowMs() float64 {
	mu.RLock()
	fn := nowMsHook
	mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return float64(time.Since(bootTime).Nanoseconds()) / 1e6
}

// SetNowMsHook registers a platform clock hook for NowMs.
func SetNowMsHook(fn func() float64) {
	mu.Lock()
	nowMsHook = fn
	mu.Unlock()
}

// TraceSpan records a performance span ending at NowMs() into the 128-entry ring buffer
// and invokes the registered perf hook outside the mutex.
func TraceSpan(track, label, color string, startMs float64, detail string) {
	endMs := NowMs()
	if endMs < startMs {
		endMs = startMs
	}
	span := PerfSpan{
		Track:   track,
		Label:   label,
		Color:   color,
		Detail:  detail,
		StartMs: startMs,
		EndMs:   endMs,
	}
	recordPerfSpan(span)
}

// TraceMarker records an instantaneous performance marker at NowMs() into the 128-entry
// ring buffer and invokes the registered perf hook outside the mutex.
func TraceMarker(track, label, color, detail string) {
	now := NowMs()
	span := PerfSpan{
		Track:   track,
		Label:   label,
		Color:   color,
		Detail:  detail,
		StartMs: now,
		EndMs:   now,
		Marker:  true,
	}
	recordPerfSpan(span)
}

func recordPerfSpan(span PerfSpan) {
	mu.Lock()
	perfRing[perfHead] = span
	perfHead = (perfHead + 1) % perfRingSize
	if perfLen < perfRingSize {
		perfLen++
	}
	hook := perfHook
	mu.Unlock()

	if hook != nil {
		hook(span)
	}
}

// PerfTraceSnapshot returns a chronological copy of recorded performance spans.
func PerfTraceSnapshot() []PerfSpan {
	mu.RLock()
	defer mu.RUnlock()
	if perfLen == 0 {
		return nil
	}
	out := make([]PerfSpan, 0, perfLen)
	start := (perfHead - perfLen + perfRingSize) % perfRingSize
	for i := 0; i < perfLen; i++ {
		out = append(out, perfRing[(start+i)%perfRingSize])
	}
	return out
}

// ResetPerfTrace clears all recorded performance spans.
func ResetPerfTrace() {
	mu.Lock()
	perfRing = [perfRingSize]PerfSpan{}
	perfHead = 0
	perfLen = 0
	mu.Unlock()
}

// SetPerfHook registers a callback invoked for every recorded PerfSpan.
func SetPerfHook(fn func(PerfSpan)) {
	mu.Lock()
	perfHook = fn
	mu.Unlock()
}

// NotifyDOMUpdate notifies the registered DOM flash hook that el was updated.
func NotifyDOMUpdate(el any, label string) {
	mu.RLock()
	fn := domFlashHook
	mu.RUnlock()
	if fn != nil {
		fn(el, label)
	}
}

// SetDOMFlashHook registers a callback invoked by NotifyDOMUpdate.
func SetDOMFlashHook(fn func(el any, label string)) {
	mu.Lock()
	domFlashHook = fn
	mu.Unlock()
}

// SetOwnerDOMHooks overrides the DOM owner registry hooks (e.g. a JS WeakMap on wasm).
func SetOwnerDOMHooks(reg func(el any, meta OwnerMeta), unreg func(el any), lookup func(el any) (OwnerMeta, bool)) {
	mu.Lock()
	ownerRegHook = reg
	ownerUnregHook = unreg
	ownerLookupHook = lookup
	mu.Unlock()
}

func cloneOwnerMeta(meta OwnerMeta) OwnerMeta {
	if len(meta.Signals) > 0 {
		cp := make([]string, len(meta.Signals))
		copy(cp, meta.Signals)
		meta.Signals = cp
	}
	return meta
}

// RegisterOwnerDOM associates reactive owner metadata with a DOM element.
func RegisterOwnerDOM(el any, meta OwnerMeta) {
	if el == nil {
		return
	}
	cloned := cloneOwnerMeta(meta)
	mu.RLock()
	fn := ownerRegHook
	mu.RUnlock()
	if fn != nil {
		fn(el, cloned)
		return
	}
	safeOwnerSet(el, cloned)
}

// UnregisterOwnerDOM removes reactive owner metadata associated with a DOM element.
func UnregisterOwnerDOM(el any) {
	if el == nil {
		return
	}
	mu.RLock()
	fn := ownerUnregHook
	mu.RUnlock()
	if fn != nil {
		fn(el)
		return
	}
	safeOwnerDelete(el)
}

// LookupOwnerDOM looks up reactive owner metadata associated with a DOM element.
func LookupOwnerDOM(el any) (OwnerMeta, bool) {
	if el == nil {
		return OwnerMeta{}, false
	}
	mu.RLock()
	fn := ownerLookupHook
	mu.RUnlock()
	if fn != nil {
		meta, ok := fn(el)
		if !ok {
			return OwnerMeta{}, false
		}
		return cloneOwnerMeta(meta), true
	}
	meta, ok := safeOwnerLookup(el)
	if !ok {
		return OwnerMeta{}, false
	}
	return cloneOwnerMeta(meta), true
}

func safeOwnerSet(el any, meta OwnerMeta) {
	defer func() { _ = recover() }()
	mu.Lock()
	defer mu.Unlock()
	ownerDOM[el] = meta
}

func safeOwnerDelete(el any) {
	defer func() { _ = recover() }()
	mu.Lock()
	defer mu.Unlock()
	delete(ownerDOM, el)
}

func safeOwnerLookup(el any) (meta OwnerMeta, ok bool) {
	defer func() {
		if recover() != nil {
			meta = OwnerMeta{}
			ok = false
		}
	}()
	mu.RLock()
	defer mu.RUnlock()
	meta, ok = ownerDOM[el]
	return meta, ok
}

// RecordListCopy records a KeyedList.All(t) full-list copy hotspot into a bounded map.
func RecordListCopy(key string, rows int) {
	if key == "" {
		key = "(unnamed KeyedList)"
	}
	if rows < 0 {
		rows = 0
	}
	scaleMu.Lock()
	st, ok := scaleListCopies[key]
	if !ok {
		if len(scaleListCopies) >= maxScaleListCopyKeys {
			scaleMu.Unlock()
			return
		}
		st = &ListCopyStat{Key: key}
		scaleListCopies[key] = st
	}
	st.Copies++
	st.TotalRows += uint64(rows)
	if rows > st.MaxRows {
		st.MaxRows = rows
	}
	scaleMu.Unlock()
}

// RecordRecompute records a reactive computation execution duration into a bounded map.
func RecordRecompute(name string, durMs float64) {
	if name == "" {
		name = "(unnamed comp)"
	}
	if durMs < 0 {
		durMs = 0
	}
	scaleMu.Lock()
	st, ok := scaleRecomputes[name]
	if !ok {
		if len(scaleRecomputes) >= maxScaleRecomputeKeys {
			scaleMu.Unlock()
			return
		}
		st = &RecomputeStat{Name: name}
		scaleRecomputes[name] = st
	}
	st.Runs++
	st.TotalMs += durMs
	if durMs > st.MaxMs {
		st.MaxMs = durMs
	}
	scaleMu.Unlock()
}

// ScaleProfileSnapshot returns sorted top KeyedList.All(t) copy hotspots and slowest recomputes.
func ScaleProfileSnapshot() ScaleProfile {
	scaleMu.Lock()
	var listCopies []ListCopyStat
	if len(scaleListCopies) > 0 {
		listCopies = make([]ListCopyStat, 0, len(scaleListCopies))
		for _, st := range scaleListCopies {
			listCopies = append(listCopies, *st)
		}
	}
	var recomputes []RecomputeStat
	if len(scaleRecomputes) > 0 {
		recomputes = make([]RecomputeStat, 0, len(scaleRecomputes))
		for _, st := range scaleRecomputes {
			recomputes = append(recomputes, *st)
		}
	}
	scaleMu.Unlock()

	if len(listCopies) > 1 {
		slices.SortFunc(listCopies, func(a, b ListCopyStat) int {
			if a.TotalRows > b.TotalRows {
				return -1
			}
			if a.TotalRows < b.TotalRows {
				return 1
			}
			if a.Copies > b.Copies {
				return -1
			}
			if a.Copies < b.Copies {
				return 1
			}
			if a.MaxRows > b.MaxRows {
				return -1
			}
			if a.MaxRows < b.MaxRows {
				return 1
			}
			return strings.Compare(a.Key, b.Key)
		})
	}
	if len(recomputes) > 1 {
		slices.SortFunc(recomputes, func(a, b RecomputeStat) int {
			if a.MaxMs > b.MaxMs {
				return -1
			}
			if a.MaxMs < b.MaxMs {
				return 1
			}
			if a.TotalMs > b.TotalMs {
				return -1
			}
			if a.TotalMs < b.TotalMs {
				return 1
			}
			if a.Runs > b.Runs {
				return -1
			}
			if a.Runs < b.Runs {
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
	}

	return ScaleProfile{
		ListCopies: listCopies,
		Recomputes: recomputes,
	}
}

// ResetScaleProfile clears all accumulated scale profile metrics.
func ResetScaleProfile() {
	scaleMu.Lock()
	clear(scaleListCopies)
	clear(scaleRecomputes)
	scaleMu.Unlock()
}
