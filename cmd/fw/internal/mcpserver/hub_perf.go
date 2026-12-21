package mcpserver

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

// RecordOptions are the arguments fw_trace and fw_cpu_profile share.
type RecordOptions struct {
	// Actions are fw_drive actions run while recording.
	Actions []DriveAction `json:"actions,omitempty"`
	// DurationMs is the shortest recording time; 0 means until the actions end,
	// or 3000 without actions.
	DurationMs int `json:"durationMs,omitempty"`
	// CPUThrottle slows the CPU by this factor while recording; 0 keeps the
	// emulated rate.
	CPUThrottle float64 `json:"cpuThrottle,omitempty"`
	// Network is a fw_emulate network preset such as "slow-3g"; empty keeps the
	// emulated one.
	Network string `json:"network,omitempty"`
}

// Changes reports whether the recording alters the page, which needs the write lease.
func (o RecordOptions) Changes() bool {
	return len(o.Actions) > 0 || o.CPUThrottle != 0 || o.Network != ""
}

// TraceRequest configures fw_trace.
type TraceRequest struct {
	RecordOptions
	// Categories replaces the default trace categories.
	Categories []string `json:"categories,omitempty"`
}

// TraceReport is the answer of fw_trace.
type TraceReport struct {
	SessionID string `json:"sessionId,omitempty"`
	// Path is the trace file, which Chrome's Performance panel opens.
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	perf.TraceSummary
	Drive *DriveResult `json:"drive,omitempty"`
}

// CPUProfileRequest configures fw_cpu_profile.
type CPUProfileRequest struct {
	RecordOptions
	// TopN bounds each function list (default 10).
	TopN int `json:"topN,omitempty"`
}

// CPUProfileReport is the answer of fw_cpu_profile.
type CPUProfileReport struct {
	SessionID string `json:"sessionId,omitempty"`
	// Path is the gzipped pprof file, for go tool pprof.
	Path string `json:"path"`
	perf.ProfileSummary
	Drive *DriveResult `json:"drive,omitempty"`
}

// AgentPerfHub is an optional capability interface on RuntimeHub for fw_trace,
// fw_cpu_profile and fw_metrics. All three work only on browsers the dev server owns.
type AgentPerfHub interface {
	Trace(ctx context.Context, sessionID string, req TraceRequest) (TraceReport, error)
	CPUProfile(ctx context.Context, sessionID string, req CPUProfileRequest) (CPUProfileReport, error)
	Metrics(ctx context.Context, sessionID string) (perf.Metrics, error)
}
