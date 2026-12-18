//go:build fwdev

package devhook

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const Enabled = true

const causalRingSize = 16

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

var (
	mu                 sync.RWMutex
	signals            = make(map[string]SignalEntry)
	ring               [causalRingSize]CausalEvent
	ringHead           int
	ringLen            int
	eventDispatchDepth atomic.Int32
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
		if err := json.Unmarshal(cell.Value, &val); err != nil {
			continue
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
