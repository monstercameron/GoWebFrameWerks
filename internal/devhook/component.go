package devhook

// ComponentRead describes one reactive source a component reads: a signal or a
// derived value, with its current value read without tracking.
type ComponentRead struct {
	// Key is the dev key given with Signal.DevKey, or "" for an unkeyed source.
	Key string `json:"key,omitempty"`
	// Ref names an unkeyed source by its kind and address (for example "signal@0x1a2b"),
	// stable for the life of the source and unique within one page.
	Ref string `json:"ref"`
	// Kind is "signal", "derived" or "source" for a source whose value cannot be read.
	Kind  string `json:"kind"`
	Value any    `json:"value,omitempty"`
	// HasValue reports whether Value was read; a source of an unknown type has none.
	HasValue bool `json:"hasValue"`
}

// ComponentEffect describes one reactive computation an owner runs.
type ComponentEffect struct {
	// Name is the dev key of the computation, or "comp#<id>".
	Name string `json:"name"`
	// Kind is "effect", "derived" or "watch".
	Kind string `json:"kind"`
	// Runs counts executions since the computation was created.
	Runs uint32 `json:"runs"`
	// LastRunMs is the NowMs timestamp of the latest execution, 0 if it never ran.
	LastRunMs float64 `json:"lastRunMs"`
	// LastDurationMs is the duration of the latest execution.
	LastDurationMs float64 `json:"lastDurationMs"`
}

// ComponentMeta describes a component instance at the point the framework
// (or rx.DevName) records it.
type ComponentMeta struct {
	// Name is the function name from the symbol table (for example
	// "main.CartList.func1") or the explicit name given to rx.DevName.
	Name string
	// Kind is "root", "page", "layout", "for-row", "if", "else", "switch",
	// "suspense", "boundary", "portal", "await" or "named".
	Kind string
	// File and Line locate the component function ("pkg/file.go", 42).
	File string
	Line int
	// Key is the h.For row key, valid when HasKey is true.
	Key    string
	HasKey bool
	// Route is the route pattern of a router page, "" for other components.
	Route string
	// Reads and Effects snapshot the owner's reactive inputs on demand; they are
	// never called while a devhook lock is held. Either may be nil.
	Reads   func() []ComponentRead
	Effects func() []ComponentEffect
}

// ComponentInfo is one entry of the component tree.
type ComponentInfo struct {
	OwnerID uint64 `json:"ownerId"`
	// ParentID is the owner ID of the nearest ancestor that is also a component, 0 for a top-level one.
	ParentID uint64 `json:"parentId,omitempty"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Key      string `json:"key,omitempty"`
	HasKey   bool   `json:"hasKey,omitempty"`
	// Route is the route pattern of a router page, "" for other components.
	Route string `json:"route,omitempty"`
	// ChildCount is the number of direct component children.
	ChildCount int `json:"childCount"`
	// Seq orders components by creation, so equal siblings keep mount order.
	Seq uint64 `json:"seq"`
}

// ComponentDetail is ComponentInfo plus the component's live reactive inputs.
type ComponentDetail struct {
	ComponentInfo
	Reads   []ComponentRead   `json:"reads,omitempty"`
	Effects []ComponentEffect `json:"effects,omitempty"`
}

// FuncLoc is the symbol-table identity of a function value.
type FuncLoc struct {
	Name string `json:"name,omitempty"`
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
}
