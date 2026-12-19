//go:build fwdev

package devhook

import (
	"encoding/json"
	"reflect"
)

// RegisterSignal records a signal under key so devtools can read and set it.
func RegisterSignal(key string, get func() any, set func(any) bool, typeTag string) {
	if key == "" {
		return
	}
	mu.Lock()
	signals[key] = SignalEntry{Key: key, TypeTag: typeTag, Get: get, Set: set}
	mu.Unlock()
}

// UnregisterSignal removes the signal registered under key.
func UnregisterSignal(key string) {
	if key == "" {
		return
	}
	mu.Lock()
	delete(signals, key)
	mu.Unlock()
}

// Signals returns a snapshot of the registered signals.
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
