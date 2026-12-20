package devtools

// BreakMode selects what devtools.Break does at one labelled break point.
type BreakMode string

const (
	// BreakOff makes the break point do nothing.
	BreakOff BreakMode = "off"
	// BreakRecord stores a pause snapshot and lets the page keep running. It is the
	// default for a break point nobody has configured.
	BreakRecord BreakMode = "record"
	// BreakPause stores a pause snapshot and then runs the dev script's debugger
	// statement, so Chrome stops with DevTools open and carries on without it.
	BreakPause BreakMode = "pause"
)

// Bounds that keep every devtools break and probe buffer small. They hold in fwdev builds.
const (
	// MaxBreakSnapshots is the number of pause snapshots kept; older ones are dropped.
	MaxBreakSnapshots = 64
	// MaxProbeRecords is the number of probe records kept; older ones are dropped.
	MaxProbeRecords = 256
	// MaxSnapshotFields is the number of fields kept per snapshot or probe record.
	MaxSnapshotFields = 16
	// MaxFieldValueBytes is the length a formatted field value is cut to.
	MaxFieldValueBytes = 256
	// MaxSnapshotFrames is the number of stack frames kept per snapshot.
	MaxSnapshotFrames = 32
	// MaxSnapshotCausal is the number of causal events kept per snapshot.
	MaxSnapshotCausal = 16
	// MaxSnapshotSignals is the number of dev-keyed signals kept per snapshot.
	MaxSnapshotSignals = 32
	// MaxOwnerChain is the number of ancestors followed when building an owner chain.
	MaxOwnerChain = 16
	// MaxStackGoroutines is the number of goroutines kept in a stack dump.
	MaxStackGoroutines = 256
	// MaxStackFrames is the number of frames kept per goroutine in a stack dump.
	MaxStackFrames = 64
	// MaxStackTextBytes is the length of the raw goroutine dump text.
	MaxStackTextBytes = 256 << 10
)

// FieldValue is one formatted, redacted field of a snapshot or probe record.
type FieldValue struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// StackFrame is one symbolicated frame of a Go stack.
type StackFrame struct {
	Function string `json:"function"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
}

// OwnerRef names one reactive owner in an owner chain.
type OwnerRef struct {
	ID    uint64 `json:"id"`
	Label string `json:"label,omitempty"`
}

// BreakSnapshot is what a break point stores each time it fires in record or pause mode.
//
// OwnerChain is the ancestry of the newest live reactive owner: the runtime does not
// expose which owner is running, so this names where the page was last mounted, not
// the owner executing the Break call.
type BreakSnapshot struct {
	Seq        uint64        `json:"seq"`
	Label      string        `json:"label"`
	AtMs       float64       `json:"atMs"`
	Mode       BreakMode     `json:"mode"`
	Hit        uint64        `json:"hit"`
	Paused     bool          `json:"paused,omitempty"`
	Fields     []FieldValue  `json:"fields,omitempty"`
	Stack      []StackFrame  `json:"stack,omitempty"`
	OwnerChain []OwnerRef    `json:"ownerChain,omitempty"`
	Signals    []FieldValue  `json:"signals,omitempty"`
	Causal     []CausalEvent `json:"causal,omitempty"`
}

// BreakPoint describes one labelled break point seen or configured so far.
type BreakPoint struct {
	Label     string    `json:"label"`
	Mode      BreakMode `json:"mode"`
	Condition string    `json:"condition,omitempty"`
	HitLimit  int       `json:"hitLimit,omitempty"`
	Hits      uint64    `json:"hits"`
	Recorded  uint64    `json:"recorded"`
}

// BreakConfig changes one break point at run time. A zero Mode keeps the current mode,
// an empty Condition clears the condition and a zero HitLimit means no limit.
type BreakConfig struct {
	Label     string    `json:"label"`
	Mode      BreakMode `json:"mode,omitempty"`
	Condition string    `json:"condition,omitempty"`
	HitLimit  int       `json:"hitLimit,omitempty"`
}

// ProbeRecord is one stored logpoint hit.
type ProbeRecord struct {
	Seq    uint64       `json:"seq"`
	Label  string       `json:"label"`
	AtMs   float64      `json:"atMs"`
	Fields []FieldValue `json:"fields,omitempty"`
}

// GoroutineStack is one parsed goroutine of a StackDump.
type GoroutineStack struct {
	ID     int          `json:"id"`
	State  string       `json:"state"`
	Frames []StackFrame `json:"frames,omitempty"`
}

// StackDump holds the stacks of every goroutine: the raw runtime text and the same
// stacks parsed into frames.
type StackDump struct {
	Text       string           `json:"text"`
	Goroutines []GoroutineStack `json:"goroutines"`
	Truncated  bool             `json:"truncated,omitempty"`
}

// devtoolsError is a constant-friendly error: a string type needs no package
// initializer, so default builds that never reach it carry no code for it.
type devtoolsError string

// Error implements error.
func (e devtoolsError) Error() string { return string(e) }

// errNeedsFWDev is returned by the control calls in a build without -tags fwdev.
const errNeedsFWDev = devtoolsError("devtools: break points and probes need a build with -tags fwdev")
