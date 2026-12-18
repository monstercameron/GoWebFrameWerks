//go:build fwdev

package devtools

import "github.com/monstercameron/GoWebFrameWerks/internal/devhook"

// StoreEntry describes one recorded mutation entry in a named store's timeline.
type StoreEntry struct {
	Index       int    `json:"index"`
	TimestampNs int64  `json:"timestampNs"`
	Action      string `json:"action"`
	Summary     string `json:"summary,omitempty"`
	Current     bool   `json:"current,omitempty"`
}

// StoreSnapshot describes a named store and its bounded mutation timeline.
type StoreSnapshot struct {
	Name    string       `json:"name"`
	Current int          `json:"current"`
	Total   int          `json:"total"`
	Entries []StoreEntry `json:"entries,omitempty"`
}

// StoreTimelines returns all active named stores and their retained mutation entries.
func StoreTimelines() []StoreSnapshot {
	raw := devhook.StoreTimelines()
	if len(raw) == 0 {
		return nil
	}
	out := make([]StoreSnapshot, len(raw))
	for i, st := range raw {
		var entries []StoreEntry
		if len(st.Entries) > 0 {
			entries = make([]StoreEntry, len(st.Entries))
			for j, e := range st.Entries {
				entries[j] = StoreEntry{
					Index:       e.Index,
					TimestampNs: e.TimestampNs,
					Action:      e.Action,
					Summary:     e.Summary,
					Current:     e.Current,
				}
			}
		}
		out[i] = StoreSnapshot{
			Name:    st.Name,
			Current: st.Current,
			Total:   st.Total,
			Entries: entries,
		}
	}
	return out
}

// TimeTravelStore restores the named store directly to the recorded snapshot at index
// without appending a duplicate mutation entry.
func TimeTravelStore(name string, index int) bool {
	return devhook.TimeTravelStore(name, index)
}
