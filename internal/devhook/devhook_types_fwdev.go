//go:build fwdev

package devhook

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
	// Auto marks an entry named from its source location, not a DevKey.
	Auto bool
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

// OwnerLifetimeInfo describes a live reactive owner's lifetime and cleanup registrations.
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

type ownerLifetimeEntry struct {
	ownerID       uint64
	parentID      uint64
	label         string
	createdAtMS   int64
	cleanupCount  int
	cleanupLabels []string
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
