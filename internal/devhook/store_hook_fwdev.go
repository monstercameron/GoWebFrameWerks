//go:build fwdev

package devhook

import (
	"slices"
	"strings"
	"sync"
	"time"
)

const maxStoreHistory = 200

// StoreMutation describes one recorded mutation entry in a named store's timeline.
type StoreMutation struct {
	Index       int    `json:"index"`
	TimestampNs int64  `json:"timestampNs"`
	Action      string `json:"action"`
	Summary     string `json:"summary,omitempty"`
	Current     bool   `json:"current,omitempty"`
}

// StoreTimeline describes a named store and its bounded mutation timeline.
type StoreTimeline struct {
	Name    string          `json:"name"`
	Current int             `json:"current"`
	Total   int             `json:"total"`
	Entries []StoreMutation `json:"entries,omitempty"`
}

type storeHistoryEntry struct {
	index       int
	timestampNs int64
	action      string
	summary     string
	snapshot    any
}

type storeRecord struct {
	name      string
	apply     func(any) bool
	summarize func(any) string

	ring      [maxStoreHistory]storeHistoryEntry
	head      int
	count     int
	nextIndex int
	current   int
}

var (
	storeMu sync.RWMutex
	stores  = make(map[string]*storeRecord)
)

// RegisterStore registers a named store in the ring-buffered devtools timeline registry
// and records its initial snapshot at index 0 with action "init".
func RegisterStore(name string, apply func(any) bool, summarize func(any) string, initial any) {
	if name == "" {
		return
	}
	var sum string
	if summarize != nil {
		sum = summarize(initial)
	}
	rec := &storeRecord{
		name:      name,
		apply:     apply,
		summarize: summarize,
		head:      1 % maxStoreHistory,
		count:     1,
		nextIndex: 1,
		current:   0,
	}
	rec.ring[0] = storeHistoryEntry{
		index:       0,
		timestampNs: time.Now().UnixNano(),
		action:      "init",
		summary:     sum,
		snapshot:    initial,
	}

	storeMu.Lock()
	stores[name] = rec
	storeMu.Unlock()
}

// UnregisterStore removes a named store and its recorded history from the devtools registry.
func UnregisterStore(name string) {
	if name == "" {
		return
	}
	storeMu.Lock()
	delete(stores, name)
	storeMu.Unlock()
}

// RecordStoreMutation appends a mutation snapshot to a registered named store's ring buffer.
func RecordStoreMutation(name, action string, snapshot any) {
	if name == "" {
		return
	}
	storeMu.RLock()
	rec := stores[name]
	var sumFn func(any) string
	if rec != nil {
		sumFn = rec.summarize
	}
	storeMu.RUnlock()
	if rec == nil {
		return
	}

	var sum string
	if sumFn != nil {
		sum = sumFn(snapshot)
	}

	storeMu.Lock()
	if stores[name] != rec {
		storeMu.Unlock()
		return
	}
	idx := rec.nextIndex
	rec.nextIndex++
	rec.ring[rec.head] = storeHistoryEntry{
		index:       idx,
		timestampNs: time.Now().UnixNano(),
		action:      action,
		summary:     sum,
		snapshot:    snapshot,
	}
	rec.head = (rec.head + 1) % maxStoreHistory
	if rec.count < maxStoreHistory {
		rec.count++
	}
	rec.current = idx
	storeMu.Unlock()
}

// StoreTimelines returns a deterministic, name-sorted snapshot of all registered named stores
// and their retained ring-buffer mutation entries.
func StoreTimelines() []StoreTimeline {
	storeMu.RLock()
	if len(stores) == 0 {
		storeMu.RUnlock()
		return nil
	}
	out := make([]StoreTimeline, 0, len(stores))
	for _, rec := range stores {
		entries := make([]StoreMutation, 0, rec.count)
		start := (rec.head - rec.count + maxStoreHistory) % maxStoreHistory
		for i := 0; i < rec.count; i++ {
			e := rec.ring[(start+i)%maxStoreHistory]
			entries = append(entries, StoreMutation{
				Index:       e.index,
				TimestampNs: e.timestampNs,
				Action:      e.action,
				Summary:     e.summary,
				Current:     e.index == rec.current,
			})
		}
		out = append(out, StoreTimeline{
			Name:    rec.name,
			Current: rec.current,
			Total:   rec.nextIndex,
			Entries: entries,
		})
	}
	storeMu.RUnlock()

	slices.SortFunc(out, func(a, b StoreTimeline) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// TimeTravelStore restores the named store to the recorded snapshot with logical index.
// The store applier is invoked outside storeMu to avoid lock-ordering deadlocks.
func TimeTravelStore(name string, index int) bool {
	if name == "" || index < 0 {
		return false
	}
	storeMu.RLock()
	rec := stores[name]
	if rec == nil || rec.apply == nil || rec.count == 0 {
		storeMu.RUnlock()
		return false
	}
	start := (rec.head - rec.count + maxStoreHistory) % maxStoreHistory
	first := rec.ring[start].index
	offset := index - first
	if offset < 0 || offset >= rec.count {
		storeMu.RUnlock()
		return false
	}
	snap := rec.ring[(start+offset)%maxStoreHistory].snapshot
	apply := rec.apply
	storeMu.RUnlock()

	if !apply(snap) {
		return false
	}

	storeMu.Lock()
	if stores[name] == rec {
		rec.current = index
	}
	storeMu.Unlock()
	return true
}

// ResetStoreTimelines clears all registered named store timelines.
func ResetStoreTimelines() {
	storeMu.Lock()
	clear(stores)
	storeMu.Unlock()
}
