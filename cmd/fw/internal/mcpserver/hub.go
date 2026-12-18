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
