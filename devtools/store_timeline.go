//go:build !fwdev

package devtools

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

// StoreTimelines returns nil outside -tags fwdev builds.
func StoreTimelines() []StoreSnapshot { return nil }

// TimeTravelStore is a no-op returning false outside -tags fwdev builds.
func TimeTravelStore(_ string, _ int) bool { return false }
