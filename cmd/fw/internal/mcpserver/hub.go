package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// RuntimeStatus describes the live state of the in-process dev server.
type RuntimeStatus struct {
	Running        bool              `json:"running"`
	Addr           string            `json:"addr,omitempty"`
	Port           int               `json:"port,omitempty"`
	PID            int               `json:"pid,omitempty"`
	BuildStatus    string            `json:"buildStatus"`
	BuildHash      string            `json:"buildHash,omitempty"`
	LastBuildMs    int64             `json:"lastBuildMs,omitempty"`
	Diagnostics    []diag.Diagnostic `json:"diagnostics,omitempty"`
	ActiveSessions int               `json:"activeSessions"`
	UptimeSec      int64             `json:"uptimeSec"`
}

// SessionInfo describes one connected browser tab session in AgentHub.
type SessionInfo struct {
	ID          string `json:"id"`
	Predecessor string `json:"predecessor,omitempty"`
	URL         string `json:"url"`
	ConnectedAt string `json:"connectedAt"`
	LastSeenAt  string `json:"lastSeenAt"`
	UserAgent   string `json:"userAgent,omitempty"`
}

// SignalSnapshot represents a registered dev-keyed signal in a browser session.
type SignalSnapshot struct {
	Key       string `json:"key"`
	TypeTag   string `json:"typeTag,omitempty"`
	Value     any    `json:"value"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	// Auto is true when Key is the source location of an unnamed signal.
	Auto bool `json:"auto,omitempty"`
}

// OwnerNode represents a node in the reactive rx.Owner hierarchy.
type OwnerNode struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Kind     string      `json:"kind,omitempty"`
	Signals  []string    `json:"signals,omitempty"`
	Children []OwnerNode `json:"children,omitempty"`
}

// CausalEvent records one step in a reactive causal chain.
type CausalEvent struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

// CrashReport records a symbolicated runtime panic or error from a browser session.
type CrashReport struct {
	SessionID string            `json:"sessionId"`
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Where     string            `json:"where,omitempty"`
	Stack     diag.StackBuckets `json:"stack"`
	Causal    []CausalEvent     `json:"causal,omitempty"`
	Timestamp string            `json:"timestamp"`
}

// RuntimeHub is the interface implemented by devserver.AgentHub (or a remote
// loopback client) to expose live browser runtime inspection and control to MCP.
type RuntimeHub interface {
	Status() RuntimeStatus
	Sessions() []SessionInfo
	Signals(sessionID string) ([]SignalSnapshot, error)
	GetSignal(sessionID, key string) (SignalSnapshot, error)
	SetSignal(ctx context.Context, sessionID, key string, value any) (SignalSnapshot, error)
	OwnerTree(sessionID string) (OwnerNode, error)
	Navigate(ctx context.Context, sessionID, url string) error
	Reload(ctx context.Context, sessionID string, hard bool) error
	CausalTrace(sessionID string) ([]CausalEvent, error)
	CrashReport(sessionID string) (*CrashReport, error)
}

// MemoryStats mirrors window.__FW_DEVTOOLS__.memory().
type MemoryStats struct {
	HeapAllocBytes  float64 `json:"heapAllocBytes"`
	HeapSysBytes    float64 `json:"heapSysBytes"`
	HeapObjects     float64 `json:"heapObjects"`
	WasmLinearBytes float64 `json:"wasmLinearBytes"`
	NumGC           float64 `json:"numGC"`
	LastGCPauseUs   float64 `json:"lastGCPauseUs"`
	Goroutines      int     `json:"goroutines"`
}

// ListCopyStat records KeyedList.All copy counts for a keyed list.
type ListCopyStat struct {
	Key       string `json:"key"`
	Copies    int64  `json:"copies"`
	TotalRows int64  `json:"totalRows"`
	MaxRows   int    `json:"maxRows"`
	Hint      string `json:"hint,omitempty"`
}

// RecomputeStat records watcher/memo execution timings.
type RecomputeStat struct {
	Name    string  `json:"name"`
	Runs    int64   `json:"runs"`
	TotalMs float64 `json:"totalMs"`
	MaxMs   float64 `json:"maxMs"`
}

// ScaleProfileSnapshot mirrors window.__FW_DEVTOOLS__.scaleProfile().
type ScaleProfileSnapshot struct {
	ListCopies []ListCopyStat  `json:"listCopies"`
	Recomputes []RecomputeStat `json:"recomputes"`
}

// InspectSnapshot is the live runtime inspection payload returned by fw_inspect.
type InspectSnapshot struct {
	SessionID    string               `json:"sessionId,omitempty"`
	Route        string               `json:"route"`
	OwnerCount   int                  `json:"ownerCount"`
	Owners       any                  `json:"owners,omitempty"`
	Signals      []SignalSnapshot     `json:"signals,omitempty"`
	ScaleProfile ScaleProfileSnapshot `json:"scaleProfile"`
	Memory       *MemoryStats         `json:"memory,omitempty"`
	Invariants   any                  `json:"invariants,omitempty"`
	Timestamp    string               `json:"timestamp,omitempty"`
}

// DOMSnapshotNode is a compact accessibility-tree node returned by fw_snapshot.
type DOMSnapshotNode struct {
	Ref      string            `json:"ref,omitempty"`
	Role     string            `json:"role,omitempty"`
	Tag      string            `json:"tag,omitempty"`
	Name     string            `json:"name,omitempty"`
	Text     string            `json:"text,omitempty"`
	Value    string            `json:"value,omitempty"`
	Checked  *bool             `json:"checked,omitempty"`
	Disabled *bool             `json:"disabled,omitempty"`
	Expanded *bool             `json:"expanded,omitempty"`
	Selected *bool             `json:"selected,omitempty"`
	Children []DOMSnapshotNode `json:"children,omitempty"`
	// Description and Properties (focusable, required, level and other states)
	// come from Chrome's tree and are empty in a page-built snapshot.
	Description string         `json:"description,omitempty"`
	Properties  map[string]any `json:"properties,omitempty"`
}

// DOMSnapshot is the compact accessibility tree returned by fw_snapshot.
type DOMSnapshot struct {
	SessionID string            `json:"sessionId,omitempty"`
	Route     string            `json:"route"`
	RefCount  int               `json:"refCount"`
	Nodes     []DOMSnapshotNode `json:"nodes"`
	// Screenshot is a base64-encoded PNG (no data: prefix). It is set only when
	// fw_snapshot is called with includeScreenshot for a browser the dev server owns.
	Screenshot string `json:"screenshot,omitempty"`
	// Source is "chrome" for Chrome's accessibility tree (managed browsers) and
	// "page" for the tree the dev client builds from tags and attributes.
	Source    string `json:"source,omitempty"`
	Note      string `json:"note,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

// OwnerMeta summarizes the reactive owner metadata attached to a DOM node.
type OwnerMeta struct {
	ID        uint64   `json:"id,omitempty"`
	Name      string   `json:"name,omitempty"`
	ParentID  uint64   `json:"parentId,omitempty"`
	BindCount int      `json:"bindCount,omitempty"`
	Signals   []string `json:"signals,omitempty"`
}

// WhyExplanation is the causal explanation payload returned by fw_why.
type WhyExplanation struct {
	SessionID   string        `json:"sessionId,omitempty"`
	Target      string        `json:"target"`
	Found       bool          `json:"found"`
	Tag         string        `json:"tag,omitempty"`
	Role        string        `json:"role,omitempty"`
	Text        string        `json:"text,omitempty"`
	Owner       *OwnerMeta    `json:"owner,omitempty"`
	Causal      []CausalEvent `json:"causal,omitempty"`
	Explanation string        `json:"explanation"`
}

// DriveAction describes one automated browser action for fw_drive.
type DriveAction struct {
	Type     string `json:"type"`
	Ref      string `json:"ref,omitempty"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
	Text     string `json:"text,omitempty"`
	Key      string `json:"key,omitempty"`
	URL      string `json:"url,omitempty"`
	X        *int   `json:"x,omitempty"`
	Y        *int   `json:"y,omitempty"`
	// Condition, SignalKey, Level, Contains, QuietMs and TimeoutMs configure a
	// waitFor step, which uses the fw_wait_for conditions (Selector, Text and
	// Value carry their other fields).
	Condition string `json:"condition,omitempty"`
	SignalKey string `json:"signalKey,omitempty"`
	Level     string `json:"level,omitempty"`
	Contains  string `json:"contains,omitempty"`
	QuietMs   int    `json:"quietMs,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`

	// The fields below drive trusted input in a managed browser.

	// ToRef, ToSelector, ToX and ToY name where a drag ends; DX and DY give a
	// drag, swipe or wheel distance in CSS pixels.
	ToRef      string `json:"toRef,omitempty"`
	ToSelector string `json:"toSelector,omitempty"`
	ToX        *int   `json:"toX,omitempty"`
	ToY        *int   `json:"toY,omitempty"`
	DX         *int   `json:"dx,omitempty"`
	DY         *int   `json:"dy,omitempty"`
	// Steps is how many points a drag or swipe path has (default 10 and 8).
	Steps int `json:"steps,omitempty"`
	// Button is "left" (default), "right" or "middle" for click-like actions.
	Button string `json:"button,omitempty"`
	// PerKey types one key at a time instead of inserting the whole text.
	PerKey bool `json:"perKey,omitempty"`
	// IME types the text through composition updates followed by a commit.
	IME bool `json:"ime,omitempty"`
	// Append types at the end of the current value instead of replacing it.
	Append bool `json:"append,omitempty"`
	// Force sends the input even when another element covers the target.
	Force bool `json:"force,omitempty"`
}

// DriveHit reports what a pointer action reached.
type DriveHit struct {
	// Element describes the element on top at the point, such as `button#save.primary "Save"`.
	Element string `json:"element"`
	// Covered is true when that element is neither the target nor inside it.
	Covered bool `json:"covered"`
	// X and Y are the viewport point the pointer went to, in CSS pixels.
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// DriveFocus reports how document.activeElement changed during an action.
type DriveFocus struct {
	Before  string `json:"before"`
	After   string `json:"after"`
	Changed bool   `json:"changed"`
}

// DriveStepResult records the outcome of a single fw_drive action.
type DriveStepResult struct {
	Index      int    `json:"index"`
	Type       string `json:"type"`
	Target     string `json:"target,omitempty"`
	Passed     bool   `json:"passed"`
	DurationMs int64  `json:"durationMs"`
	Error      string `json:"error,omitempty"`
	Detail     string `json:"detail,omitempty"`
	// Trusted is true when the step's input was sent through the DevTools protocol.
	Trusted bool `json:"trusted,omitempty"`
	// Hit is set for pointer actions in a managed browser.
	Hit *DriveHit `json:"hit,omitempty"`
	// Focus is set for steps that sent trusted input.
	Focus *DriveFocus `json:"focus,omitempty"`
	// ConsoleErrors lists console errors and uncaught exceptions raised during the step.
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	// Causal lists the causal events the step set off (needs a fwdev build).
	Causal []CausalEvent `json:"causal,omitempty"`
}

// DriveResult summarizes an executed fw_drive action sequence.
type DriveResult struct {
	SessionID string `json:"sessionId,omitempty"`
	// Trusted is true when the session is a managed browser, so input events
	// carry isTrusted true. A tab a person opened uses the in-page driver and
	// reports false.
	Trusted    bool              `json:"trusted"`
	Passed     bool              `json:"passed"`
	DurationMs int64             `json:"durationMs"`
	Route      string            `json:"route,omitempty"`
	Steps      []DriveStepResult `json:"steps"`
}

// ProfileRequest configures fw_profile execution.
type ProfileRequest struct {
	Reset   bool          `json:"reset,omitempty"`
	Actions []DriveAction `json:"actions,omitempty"`
	TopN    int           `json:"topN,omitempty"`
}

// ProfileReport summarizes reactive scale hotspots returned by fw_profile.
type ProfileReport struct {
	SessionID     string          `json:"sessionId,omitempty"`
	Route         string          `json:"route,omitempty"`
	Reset         bool            `json:"reset,omitempty"`
	TopWatchers   []RecomputeStat `json:"topWatchers"`
	TopListCopies []ListCopyStat  `json:"topListCopies"`
	Drive         *DriveResult    `json:"drive,omitempty"`
	Summary       string          `json:"summary"`
	Timestamp     string          `json:"timestamp,omitempty"`
}

// AgentInspectHub is an optional capability interface on RuntimeHub for fw_inspect.
type AgentInspectHub interface {
	Inspect(ctx context.Context, sessionID string) (InspectSnapshot, error)
}

// AgentSnapshotHub is an optional capability interface on RuntimeHub for fw_snapshot.
type AgentSnapshotHub interface {
	Snapshot(ctx context.Context, sessionID string, includeScreenshot bool) (DOMSnapshot, error)
}

// AgentWhyHub is an optional capability interface on RuntimeHub for fw_why.
type AgentWhyHub interface {
	Why(ctx context.Context, sessionID, selector string) (WhyExplanation, error)
}

// AgentDriveHub is an optional capability interface on RuntimeHub for fw_drive.
type AgentDriveHub interface {
	Drive(ctx context.Context, sessionID string, actions []DriveAction) (DriveResult, error)
}

// AgentProfileHub is an optional capability interface on RuntimeHub for fw_profile.
type AgentProfileHub interface {
	Profile(ctx context.Context, sessionID string, opts ProfileRequest) (ProfileReport, error)
}

// AgentObserveHub combines all optional live browser observability and driving capabilities.
type AgentObserveHub interface {
	AgentInspectHub
	AgentSnapshotHub
	AgentWhyHub
	AgentDriveHub
	AgentProfileHub
}
