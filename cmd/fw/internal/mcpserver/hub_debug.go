package mcpserver

import "context"

// BreakField is one formatted, redacted field of a break snapshot or probe record.
type BreakField struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// BreakFrame is one symbolicated Go stack frame.
type BreakFrame struct {
	Function string `json:"function"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
}

// BreakOwnerRef names one reactive owner in a snapshot's owner chain.
type BreakOwnerRef struct {
	ID    uint64 `json:"id"`
	Label string `json:"label,omitempty"`
}

// BreakSnapshot mirrors devtools.BreakSnapshot returned by fw_breaks.
type BreakSnapshot struct {
	Seq        uint64          `json:"seq"`
	Label      string          `json:"label"`
	AtMs       float64         `json:"atMs"`
	Mode       string          `json:"mode"`
	Hit        uint64          `json:"hit"`
	Paused     bool            `json:"paused,omitempty"`
	Fields     []BreakField    `json:"fields,omitempty"`
	Stack      []BreakFrame    `json:"stack,omitempty"`
	OwnerChain []BreakOwnerRef `json:"ownerChain,omitempty"`
	Signals    []BreakField    `json:"signals,omitempty"`
	Causal     []CausalEvent   `json:"causal,omitempty"`
}

// BreakPointInfo mirrors devtools.BreakPoint: one labelled break point's settings and counters.
type BreakPointInfo struct {
	Label     string `json:"label"`
	Mode      string `json:"mode"`
	Condition string `json:"condition,omitempty"`
	HitLimit  int    `json:"hitLimit,omitempty"`
	Hits      uint64 `json:"hits"`
	Recorded  uint64 `json:"recorded"`
}

// BreaksRequest filters fw_breaks.
type BreaksRequest struct {
	Label string `json:"label,omitempty"`
	Since uint64 `json:"since,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// BreaksReport is the fw_breaks payload.
type BreaksReport struct {
	SessionID   string           `json:"sessionId,omitempty"`
	Route       string           `json:"route,omitempty"`
	Breaks      []BreakSnapshot  `json:"breaks"`
	BreakPoints []BreakPointInfo `json:"breakPoints"`
	Timestamp   string           `json:"timestamp,omitempty"`
}

// BreakConfigRequest is the fw_break_config input.
type BreakConfigRequest struct {
	Label     string `json:"label"`
	Mode      string `json:"mode,omitempty"`
	Condition string `json:"condition,omitempty"`
	HitLimit  int    `json:"hitLimit,omitempty"`
}

// BreakConfigResult is the fw_break_config payload.
type BreakConfigResult struct {
	SessionID   string           `json:"sessionId,omitempty"`
	BreakPoint  BreakPointInfo   `json:"breakPoint"`
	BreakPoints []BreakPointInfo `json:"breakPoints"`
	Timestamp   string           `json:"timestamp,omitempty"`
}

// ProbeRecord mirrors devtools.ProbeRecord returned by fw_probes.
type ProbeRecord struct {
	Seq    uint64       `json:"seq"`
	Label  string       `json:"label"`
	AtMs   float64      `json:"atMs"`
	Fields []BreakField `json:"fields,omitempty"`
}

// ProbesRequest is the fw_probes input. Enable, Disable, DisableAll and Reset change the
// page; Label and Since only filter what is read.
type ProbesRequest struct {
	Label      string   `json:"label,omitempty"`
	Since      uint64   `json:"since,omitempty"`
	Enable     []string `json:"enable,omitempty"`
	Disable    []string `json:"disable,omitempty"`
	DisableAll bool     `json:"disableAll,omitempty"`
	Reset      bool     `json:"reset,omitempty"`
}

// Mutates reports whether the request changes probe state on the page.
func (r ProbesRequest) Mutates() bool {
	return len(r.Enable) > 0 || len(r.Disable) > 0 || r.DisableAll || r.Reset
}

// ProbesReport is the fw_probes payload. LastSeq is the cursor to pass as since next time.
type ProbesReport struct {
	SessionID string        `json:"sessionId,omitempty"`
	Route     string        `json:"route,omitempty"`
	Patterns  []string      `json:"patterns"`
	Records   []ProbeRecord `json:"records"`
	LastSeq   uint64        `json:"lastSeq"`
	Timestamp string        `json:"timestamp,omitempty"`
}

// GoroutineStack is one parsed goroutine of a fw_stack dump.
type GoroutineStack struct {
	ID     int          `json:"id"`
	State  string       `json:"state"`
	Frames []BreakFrame `json:"frames,omitempty"`
}

// StackReport is the fw_stack payload: every goroutine of the live page.
type StackReport struct {
	SessionID  string           `json:"sessionId,omitempty"`
	Route      string           `json:"route,omitempty"`
	Text       string           `json:"text"`
	Goroutines []GoroutineStack `json:"goroutines"`
	Truncated  bool             `json:"truncated,omitempty"`
	Timestamp  string           `json:"timestamp,omitempty"`
}

// AgentBreaksHub is an optional capability interface on RuntimeHub for fw_breaks.
type AgentBreaksHub interface {
	Breaks(ctx context.Context, sessionID string, req BreaksRequest) (BreaksReport, error)
}

// AgentBreakConfigHub is an optional capability interface on RuntimeHub for fw_break_config.
type AgentBreakConfigHub interface {
	ConfigureBreak(ctx context.Context, sessionID string, req BreakConfigRequest) (BreakConfigResult, error)
}

// AgentProbesHub is an optional capability interface on RuntimeHub for fw_probes.
type AgentProbesHub interface {
	Probes(ctx context.Context, sessionID string, req ProbesRequest) (ProbesReport, error)
}

// AgentStackHub is an optional capability interface on RuntimeHub for fw_stack.
type AgentStackHub interface {
	Stack(ctx context.Context, sessionID string) (StackReport, error)
}

// AgentDebugHub combines the Break, Probe and goroutine stack capabilities.
type AgentDebugHub interface {
	AgentBreaksHub
	AgentBreakConfigHub
	AgentProbesHub
	AgentStackHub
}
