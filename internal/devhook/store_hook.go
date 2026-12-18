//go:build !fwdev

package devhook

// StoreMutation describes one recorded mutation entry in a named store's timeline (no-op when !fwdev).
type StoreMutation struct {
	Index       int    `json:"index"`
	TimestampNs int64  `json:"timestampNs"`
	Action      string `json:"action"`
	Summary     string `json:"summary,omitempty"`
	Current     bool   `json:"current,omitempty"`
}

// StoreTimeline describes a named store and its bounded mutation timeline (no-op when !fwdev).
type StoreTimeline struct {
	Name    string          `json:"name"`
	Current int             `json:"current"`
	Total   int             `json:"total"`
	Entries []StoreMutation `json:"entries,omitempty"`
}

// RegisterStore registers a named store for devtools timeline tracking and time-travel (no-op when !fwdev).
func RegisterStore(name string, apply func(any) bool, summarize func(any) string, initial any) {}

// UnregisterStore removes a named store from devtools timeline tracking (no-op when !fwdev).
func UnregisterStore(name string) {}

// RecordStoreMutation records a mutation snapshot for a registered named store (no-op when !fwdev).
func RecordStoreMutation(name, action string, snapshot any) {}

// StoreTimelines returns nil when !fwdev.
func StoreTimelines() []StoreTimeline { return nil }

// TimeTravelStore is a no-op returning false when !fwdev.
func TimeTravelStore(name string, index int) bool { return false }

// ResetStoreTimelines clears all registered named store timelines (no-op when !fwdev).
func ResetStoreTimelines() {}
