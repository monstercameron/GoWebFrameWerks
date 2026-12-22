//go:build fwdev

package devhook

import (
	"encoding/json"
	"reflect"
	"strconv"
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

// RegisterAutoSignal registers a signal that has no DevKey under key, its
// source-location name. It keeps one entry per creation site: a newer signal
// from the same site replaces the older one, so the registry is bounded by the
// code, not by how often a component renders. An explicit entry under key is
// never replaced.
func RegisterAutoSignal(key string, get func() any, set func(any) bool, typeTag string) {
	if key == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if cur, ok := signals[key]; ok && !cur.Auto {
		return
	}
	signals[key] = SignalEntry{Key: key, TypeTag: typeTag, Get: get, Set: set, Auto: true}
}

// UnregisterAutoSignal removes key only when it holds an automatic entry, so a
// signal that receives an explicit DevKey can drop its source-location name
// without touching a DevKey registered under the same text.
func UnregisterAutoSignal(key string) {
	if key == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if cur, ok := signals[key]; ok && cur.Auto {
		delete(signals, key)
	}
}

var (
	// sitePCs caches the name given to each creating instruction, and siteCalls
	// counts the instructions that share a name under one caller.
	sitePCs   = map[uintptr]string{}
	siteCalls = map[string]int{}
)

// SiteName returns the automatic signal name for the instruction at pc, whose
// source location is loc ("dir/file.go:line") and whose surrounding code is
// identified by parent (the caller and the containing function). Two
// instructions on one line with the same parent are two calls in the source, so
// the second is loc+"#2". Copies that inlining or generic instantiation makes of
// one source call have different parents and share loc.
func SiteName(pc uintptr, loc, parent string) string {
	mu.Lock()
	defer mu.Unlock()
	if name, ok := sitePCs[pc]; ok {
		return name
	}
	group := loc + "|" + parent
	siteCalls[group]++
	name := loc
	if n := siteCalls[group]; n > 1 {
		name += "#" + strconv.Itoa(n)
	}
	sitePCs[pc] = name
	return name
}
