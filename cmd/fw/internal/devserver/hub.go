package devserver

import (
	"bufio"
	"context"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type rpcReply struct {
	OK     bool
	Result json.RawMessage
	Error  string
}

type sessionState struct {
	info    mcpserver.SessionInfo
	signals map[string]mcpserver.SignalSnapshot
	owners  mcpserver.OwnerNode
	causal  []mcpserver.CausalEvent
	crash   *mcpserver.CrashReport
	sendCh  chan []byte
	pending map[string]chan rpcReply
	// delivered holds the IDs of RPC requests that were written, or were about to
	// be written, to the current page's socket (see hub_gap.go).
	delivered map[string]bool
	conn      net.Conn
	// answersState is true when the connected client answers state RPCs.
	answersState bool
	// closing is set when the dev server closes this session's browser on purpose,
	// so its socket closing is not remembered as a drop (see hub_gap.go).
	closing bool
}

var _ mcpserver.AgentObserveHub = (*AgentHub)(nil)
var _ mcpserver.AgentDebugHub = (*AgentHub)(nil)

// AgentHub tracks connected browser dev sessions, stores signal snapshots,
// owner trees, causal traces, and crash reports, and implements mcpserver.RuntimeHub.
type AgentHub struct {
	mu           sync.RWMutex
	upstream     *upstreamManager // the app server this hub reports on; nil when there is none
	browserToken string
	startedAt    time.Time
	addr         string
	port         int
	pid          int
	buildStatus  string
	buildHash    string
	lastBuildMs  int64
	diagnostics  []diag.Diagnostic
	// built is closed once the first build succeeds; builtOnce guards it. buildExpected
	// is set when this dev server runs builds (see build_gate.go).
	built         chan struct{}
	builtOnce     sync.Once
	buildExpected bool
	// buildErrorJSON is the last build-error payload, replayed to a page that
	// connects while the build fails; buildErrorMsg is its message.
	buildErrorJSON []byte
	// buildsOK counts the build-ok events sent, so a page that was away can tell
	// that it missed one (see HandleSSE).
	buildsOK      int
	buildErrorMsg string
	sessions      map[string]*sessionState
	sseClients    map[chan sseEvent]struct{}
	rpcSeq        atomic.Uint64
	// wasmModules serves the Wasm positions of console entries (hub_wasmsymbols.go).
	wasmModules wasmModules
	// recordSeq numbers the trace and CPU profile files.
	recordSeq atomic.Int64
	// browsers owns the headless browsers behind fw_browser_open; nil on a bare hub.
	browsers *BrowserManager
	// projectDir is the app's directory: fw_styles reports source paths relative
	// to it, and traces and CPU profiles go under its .fw/.
	projectDir string
	// pingInterval is how often the hub pings a page socket. Browsers answer a
	// ping with a pong on their own, and every frame refreshes the session.
	pingInterval time.Duration
	// heartbeatTimeout is how long a page socket may stay silent before the hub
	// drops its session, so a tab that is gone or half-open is pruned.
	heartbeatTimeout time.Duration
	// now stamps LastSeenAt; tests replace it.
	now func() time.Time
	// dropped maps the ID of a session whose socket closed to when it closed, so a
	// call in its grace window waits for the page to reconnect (hub_gap.go).
	dropped map[string]time.Time
	// gapWaiters counts the calls waiting for a page in its grace window.
	gapWaiters atomic.Int64
	// beforeAgentRegister, when set by a test, runs once a page's auth frame is
	// accepted and before the page is registered, so a test can hold a reconnect.
	beforeAgentRegister func()
}

// Heartbeat timing for /_fw/agent-ws: the hub pings every agentPingInterval and
// drops a page that sends nothing for agentHeartbeatTimeout (three intervals).
const (
	agentPingInterval     = 10 * time.Second
	agentHeartbeatTimeout = 30 * time.Second
)

type sseEvent struct {
	name string
	data []byte
}

// NewAgentHub constructs an AgentHub authenticated by browserSessionToken.
func NewAgentHub(browserToken, addr string, port, pid int) *AgentHub {
	return &AgentHub{
		browserToken:     browserToken,
		startedAt:        time.Now(),
		addr:             addr,
		port:             port,
		pid:              pid,
		buildStatus:      "idle",
		built:            make(chan struct{}),
		sessions:         make(map[string]*sessionState),
		sseClients:       make(map[chan sseEvent]struct{}),
		pingInterval:     agentPingInterval,
		heartbeatTimeout: agentHeartbeatTimeout,
		now:              time.Now,
	}
}

// stamp returns the time LastSeenAt is recorded with.
func (h *AgentHub) stamp() string {
	if h.now == nil {
		return time.Now().UTC().Format(time.RFC3339)
	}
	return h.now().UTC().Format(time.RFC3339)
}

// heartbeatLimit is the silence allowed on a page socket; a hub built without
// NewAgentHub gets the defaults.
func (h *AgentHub) heartbeatLimit() time.Duration {
	if h.heartbeatTimeout <= 0 {
		return agentHeartbeatTimeout
	}
	return h.heartbeatTimeout
}

// pingEvery is the interval between pings on a page socket.
func (h *AgentHub) pingEvery() time.Duration {
	if h.pingInterval <= 0 {
		return agentPingInterval
	}
	return h.pingInterval
}

// touchSession records that the page of st sent a frame.
func (h *AgentHub) touchSession(st *sessionState) {
	h.mu.Lock()
	st.info.LastSeenAt = h.stamp()
	h.mu.Unlock()
}

// BuildStatus returns the latest build state and, when the build failed, its message.
func (h *AgentHub) BuildStatus() (state, message string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.buildStatus, h.buildErrorMsg
}

// SetBuildState updates the latest build status, hash, duration, and diagnostics.
func (h *AgentHub) SetBuildState(status, buildHash string, durationMs int64, diags []diag.Diagnostic) {
	h.mu.Lock()
	h.buildStatus = status
	if buildHash != "" {
		h.buildHash = buildHash
	}
	if durationMs > 0 {
		h.lastBuildMs = durationMs
	}
	h.diagnostics = append([]diag.Diagnostic(nil), diags...)
	if status == "ready" {
		h.buildErrorJSON, h.buildErrorMsg = nil, ""
		h.mu.Unlock()
		h.markBuilt()
		return
	}
	h.mu.Unlock()
}

// BroadcastSSE sends a named SSE event to all connected dev browser tabs.
func (h *AgentHub) BroadcastSSE(name string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := sseEvent{name: name, data: b}
	// The count and the sends share one lock, so a page that connects either sees
	// the new count or gets the event, never both.
	h.mu.Lock()
	defer h.mu.Unlock()
	if name == "build-ok" {
		h.buildsOK++
	}
	for ch := range h.sseClients {
		select {
		case ch <- ev:
		default:
		}
	}
}

// BroadcastWS sends a JSON message over WebSocket to all connected browser sessions.
// It is non-blocking per session and returns the number of sessions that queued the message.
func (h *AgentHub) BroadcastWS(payload any) int {
	msg, err := json.Marshal(payload)
	if err != nil {
		return 0
	}
	sent := 0
	h.mu.RLock()
	for _, st := range h.sessions {
		if st == nil || st.sendCh == nil {
			continue
		}
		select {
		case st.sendCh <- msg:
			sent++
		default:
		}
	}
	h.mu.RUnlock()
	return sent
}

// RegisterSession adds or updates a browser session (useful in tests and WS auth).
func (h *AgentHub) RegisterSession(info mcpserver.SessionInfo) {
	now := time.Now().UTC().Format(time.RFC3339)
	if info.ConnectedAt == "" {
		info.ConnectedAt = now
	}
	if info.LastSeenAt == "" {
		info.LastSeenAt = now
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if existing, ok := h.sessions[info.ID]; ok {
		existing.info = info
		return
	}
	h.sessions[info.ID] = &sessionState{
		info:    info,
		signals: make(map[string]mcpserver.SignalSnapshot),
		sendCh:  make(chan []byte, 16),
		pending: make(map[string]chan rpcReply),
	}
}

// UpdateSessionSnapshot updates signals, owner tree, causal trace, or crash report for a session.
func (h *AgentHub) UpdateSessionSnapshot(sessionID string, signals []mcpserver.SignalSnapshot, owners *mcpserver.OwnerNode, causal []mcpserver.CausalEvent, crash *mcpserver.CrashReport) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, ok := h.sessions[sessionID]
	if !ok {
		st = &sessionState{
			info: mcpserver.SessionInfo{
				ID:          sessionID,
				ConnectedAt: time.Now().UTC().Format(time.RFC3339),
			},
			signals: make(map[string]mcpserver.SignalSnapshot),
			sendCh:  make(chan []byte, 16),
			pending: make(map[string]chan rpcReply),
		}
		h.sessions[sessionID] = st
	}
	st.info.LastSeenAt = h.stamp()
	for _, s := range signals {
		if s.UpdatedAt == "" {
			s.UpdatedAt = st.info.LastSeenAt
		}
		st.signals[s.Key] = s
	}
	if owners != nil {
		st.owners = *owners
	}
	if causal != nil {
		st.causal = append([]mcpserver.CausalEvent(nil), causal...)
	}
	if crash != nil {
		st.crash = crash
	}
}

// Status implements mcpserver.RuntimeHub.
func (h *AgentHub) Status() mcpserver.RuntimeStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return mcpserver.RuntimeStatus{
		Running:        true,
		Addr:           h.addr,
		Port:           h.port,
		PID:            h.pid,
		BuildStatus:    h.buildStatus,
		BuildHash:      h.buildHash,
		LastBuildMs:    h.lastBuildMs,
		Diagnostics:    append([]diag.Diagnostic(nil), h.diagnostics...),
		ActiveSessions: len(h.sessions),
		UptimeSec:      int64(time.Since(h.startedAt).Seconds()),
	}
}

// Sessions implements mcpserver.RuntimeHub.
func (h *AgentHub) Sessions() []mcpserver.SessionInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]mcpserver.SessionInfo, 0, len(h.sessions))
	for _, s := range h.sessions {
		out = append(out, s.info)
	}
	return out
}

func (h *AgentHub) resolveSessionLocked(sessionID string) (*sessionState, error) {
	if sessionID == "" {
		if len(h.sessions) == 1 {
			for _, st := range h.sessions {
				return st, nil
			}
		}
		if len(h.sessions) == 0 {
			return nil, errors.New("no active browser sessions")
		}
		return nil, errors.New("multiple active browser sessions; specify sessionId")
	}
	st, ok := h.sessions[sessionID]
	if !ok {
		if _, gone := h.dropped[sessionID]; gone {
			return nil, pageGoneError(sessionID)
		}
		return nil, fmt.Errorf("unknown session %q", sessionID)
	}
	return st, nil
}

// Signals implements mcpserver.RuntimeHub.
func (h *AgentHub) Signals(sessionID string) ([]mcpserver.SignalSnapshot, error) {
	h.awaitSessionGap(context.Background(), sessionID)
	if sid, live, err := h.liveSessionGap(context.Background(), sessionID); err != nil {
		return nil, err
	} else if live {
		return h.pageSignals(sid)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]mcpserver.SignalSnapshot, 0, len(st.signals))
	for _, s := range st.signals {
		out = append(out, s)
	}
	return out, nil
}

// GetSignal implements mcpserver.RuntimeHub.
func (h *AgentHub) GetSignal(sessionID, key string) (mcpserver.SignalSnapshot, error) {
	h.awaitSessionGap(context.Background(), sessionID)
	if sid, live, err := h.liveSessionGap(context.Background(), sessionID); err != nil {
		return mcpserver.SignalSnapshot{}, err
	} else if live {
		sigs, err := h.pageSignals(sid)
		if err != nil {
			return mcpserver.SignalSnapshot{}, err
		}
		for _, sig := range sigs {
			if sig.Key == key {
				return sig, nil
			}
		}
		return mcpserver.SignalSnapshot{}, fmt.Errorf("signal %q not found in session %q", key, sid)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return mcpserver.SignalSnapshot{}, err
	}
	sig, ok := st.signals[key]
	if !ok {
		return mcpserver.SignalSnapshot{}, fmt.Errorf("signal %q not found in session %q", key, st.info.ID)
	}
	return sig, nil
}

// SetSignal implements mcpserver.RuntimeHub.
func (h *AgentHub) SetSignal(ctx context.Context, sessionID, key string, value any) (mcpserver.SignalSnapshot, error) {
	h.awaitSessionGap(ctx, sessionID)
	if sid, live, err := h.liveSessionGap(ctx, sessionID); err != nil {
		return mcpserver.SignalSnapshot{}, err
	} else if live {
		return h.pageSetSignal(ctx, sid, key, value)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return mcpserver.SignalSnapshot{}, err
	}
	sig := st.signals[key]
	sig.Key = key
	sig.Value = value
	sig.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	st.signals[key] = sig

	if msg, err := json.Marshal(map[string]any{
		"type":  "signal:set",
		"key":   key,
		"value": value,
	}); err == nil {
		select {
		case st.sendCh <- msg:
		default:
		}
	}
	return sig, nil
}

// OwnerTree implements mcpserver.RuntimeHub.
func (h *AgentHub) OwnerTree(sessionID string) (mcpserver.OwnerNode, error) {
	h.awaitSessionGap(context.Background(), sessionID)
	if sid, live, err := h.liveSessionGap(context.Background(), sessionID); err != nil {
		return mcpserver.OwnerNode{}, err
	} else if live {
		return h.pageOwnerTree(sid)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return mcpserver.OwnerNode{}, err
	}
	return st.owners, nil
}

// Navigate implements mcpserver.RuntimeHub.
func (h *AgentHub) Navigate(ctx context.Context, sessionID, url string) error {
	h.awaitSessionGap(ctx, sessionID)
	h.awaitManagedPage(ctx, sessionID)
	replaces := h.navigationReplacesPage(ctx, sessionID, url)
	return h.sendPageChange(ctx, sessionID, replaces, map[string]any{"type": "navigate", "url": url}, func(st *sessionState) {
		st.info.URL = url
	})
}

// Reload implements mcpserver.RuntimeHub.
func (h *AgentHub) Reload(ctx context.Context, sessionID string, hard bool) error {
	h.awaitSessionGap(ctx, sessionID)
	h.awaitManagedPage(ctx, sessionID)
	return h.sendPageChange(ctx, sessionID, true, map[string]any{"type": "reload", "hard": hard, "preserveState": !hard}, nil)
}

// CausalTrace implements mcpserver.RuntimeHub.
func (h *AgentHub) CausalTrace(sessionID string) ([]mcpserver.CausalEvent, error) {
	h.awaitSessionGap(context.Background(), sessionID)
	if sid, live, err := h.liveSessionGap(context.Background(), sessionID); err != nil {
		return nil, err
	} else if live {
		return h.pageCausal(context.Background(), sid)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return nil, err
	}
	return append([]mcpserver.CausalEvent(nil), st.causal...), nil
}

// CrashReport implements mcpserver.RuntimeHub.
func (h *AgentHub) CrashReport(sessionID string) (*mcpserver.CrashReport, error) {
	h.awaitSessionGap(context.Background(), sessionID)
	sid, live, err := h.liveSessionGap(context.Background(), sessionID)
	if err != nil {
		return nil, err
	}
	h.mu.RLock()
	var recorded *mcpserver.CrashReport
	if st, ok := h.sessions[sid]; ok {
		recorded = st.crash
	}
	h.mu.RUnlock()
	if recorded != nil || !live {
		return recorded, nil
	}
	return h.consoleCrash(sid)
}

func (h *AgentHub) callSessionRPCOnce(ctx context.Context, sessionID, method string, params any, defaultTimeout time.Duration, out any) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}

	reqID := fmt.Sprintf("rpc-%d", h.rpcSeq.Add(1))
	frame, err := json.Marshal(map[string]any{
		"type":   "rpc:request",
		"id":     reqID,
		"method": method,
		"params": params,
	})
	if err != nil {
		return "", err
	}

	replyCh := make(chan rpcReply, 1)

	h.mu.Lock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		h.mu.Unlock()
		return "", err
	}
	if st.conn == nil {
		sid := st.info.ID
		h.mu.Unlock()
		return sid, fmt.Errorf("session %q has no active WebSocket connection", sid)
	}
	if st.pending == nil {
		st.pending = make(map[string]chan rpcReply)
	}
	sid := st.info.ID
	st.pending[reqID] = replyCh
	select {
	case st.sendCh <- frame:
	default:
		delete(st.pending, reqID)
		h.mu.Unlock()
		return sid, fmt.Errorf("session %q send queue is full", sid)
	}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		if st.pending != nil {
			delete(st.pending, reqID)
		}
		delete(st.delivered, reqID)
		h.mu.Unlock()
	}()

	select {
	case <-ctx.Done():
		return sid, fmt.Errorf("%s RPC timed out for session %q: %w", method, sid, ctx.Err())
	case reply := <-replyCh:
		if !reply.OK {
			if reply.Error == "" {
				return sid, fmt.Errorf("%s RPC failed in session %q", method, sid)
			}
			if reply.Error == errPageDisconnected && h.sentToPage(st, reqID) && !pageReadOnlyRPC[method] {
				return sid, pageLostAfterSend(method, sid)
			}
			return sid, errors.New(reply.Error)
		}
		if out != nil && len(reply.Result) > 0 {
			if err := json.Unmarshal(reply.Result, out); err != nil {
				return sid, fmt.Errorf("decode %s RPC response: %w", method, err)
			}
		}
		return sid, nil
	}
}

// Inspect implements mcpserver.AgentInspectHub.
func (h *AgentHub) Inspect(ctx context.Context, sessionID string) (mcpserver.InspectSnapshot, error) {
	h.awaitSessionGap(ctx, sessionID)
	var snap mcpserver.InspectSnapshot
	sid, err := h.callSessionRPC(ctx, sessionID, "inspect", map[string]any{}, 10*time.Second, &snap)
	if err != nil {
		return mcpserver.InspectSnapshot{}, err
	}
	snap.SessionID = sid
	if snap.ScaleProfile.ListCopies == nil {
		snap.ScaleProfile.ListCopies = []mcpserver.ListCopyStat{}
	}
	if snap.ScaleProfile.Recomputes == nil {
		snap.ScaleProfile.Recomputes = []mcpserver.RecomputeStat{}
	}
	if snap.Route != "" {
		h.mu.Lock()
		if st, ok := h.sessions[sid]; ok {
			st.info.URL = snap.Route
			st.info.LastSeenAt = h.stamp()
		}
		h.mu.Unlock()
	}
	return snap, nil
}

// Snapshot implements mcpserver.AgentSnapshotHub. A managed browser answers with
// Chrome's accessibility tree; any other tab builds the tree itself.
// includeScreenshot works only for browsers the dev server started, because the
// pixels come from the DevTools protocol (page JavaScript cannot capture them).
// For a tab a person opened it is an FW-BROWSER-NOT-MANAGED error, never
// silently ignored.
func (h *AgentHub) Snapshot(ctx context.Context, sessionID string, includeScreenshot bool) (mcpserver.DOMSnapshot, error) {
	h.awaitSessionGap(ctx, sessionID)
	var shooter *ManagedBrowser
	if includeScreenshot {
		var err error
		if shooter, err = h.managedFor(sessionID); err != nil {
			return mcpserver.DOMSnapshot{}, err
		}
	}
	sid, mb, err := h.sessionBrowser(sessionID)
	if err != nil {
		return mcpserver.DOMSnapshot{}, err
	}
	var snap mcpserver.DOMSnapshot
	if mb != nil {
		if snap, err = h.chromeSnapshot(ctx, mb); err != nil {
			return mcpserver.DOMSnapshot{}, err
		}
	} else {
		if _, err := h.callSessionRPC(ctx, sid, "snapshot", map[string]any{
			"includeScreenshot": includeScreenshot,
		}, 10*time.Second, &snap); err != nil {
			return mcpserver.DOMSnapshot{}, err
		}
		snap.Source, snap.Note = sourcePage, pageSnapshotNote
	}
	snap.SessionID = sid
	if snap.Nodes == nil {
		snap.Nodes = []mcpserver.DOMSnapshotNode{}
	}
	if shooter != nil {
		shot, err := shooter.page.CaptureScreenshot(ctx, cdp.ScreenshotOptions{})
		if err != nil {
			return mcpserver.DOMSnapshot{}, err
		}
		snap.Screenshot = shot
	}
	return snap, nil
}

// managedFor resolves a session ID (empty means the only session) to the
// browser the dev server started for it.
func (h *AgentHub) managedFor(sessionID string) (*ManagedBrowser, error) {
	// A managed browser named by its session stays reachable when its agent
	// socket has dropped, for example while it is emulated offline.
	if sessionID != "" && h.browsers != nil {
		if mb, ok := h.browsers.BySession(sessionID); ok {
			return mb, nil
		}
	}
	h.mu.RLock()
	st, err := h.resolveSessionLocked(sessionID)
	var sid string
	if err == nil {
		sid = st.info.ID
	}
	h.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if h.browsers != nil {
		if mb, ok := h.browsers.BySession(sid); ok {
			return mb, nil
		}
	}
	return nil, newBrowserError(codeBrowserNotManaged,
		"session "+sid+" is a tab a person opened, so this tool needs a managed browser; open a managed browser with fw_browser_open and use its sessionId", nil)
}

// sessionConnected reports whether the hub holds a live agent socket for sessionID.
func (h *AgentHub) sessionConnected(sessionID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, ok := h.sessions[sessionID]
	return ok && st.conn != nil
}

// Why implements mcpserver.AgentWhyHub.
func (h *AgentHub) Why(ctx context.Context, sessionID, selector string) (mcpserver.WhyExplanation, error) {
	h.awaitSessionGap(ctx, sessionID)
	var exp mcpserver.WhyExplanation
	params := map[string]any{"selector": selector}
	if strings.HasPrefix(selector, "ref:") {
		params["ref"] = strings.TrimPrefix(selector, "ref:")
	}
	sid, err := h.callSessionRPC(ctx, sessionID, "why", params, 10*time.Second, &exp)
	if err != nil {
		return mcpserver.WhyExplanation{}, err
	}
	exp.SessionID = sid
	if exp.Target == "" {
		exp.Target = selector
	}
	if exp.Causal == nil {
		exp.Causal = []mcpserver.CausalEvent{}
	}
	return exp, nil
}

// Profile implements mcpserver.AgentProfileHub.
func (h *AgentHub) Profile(ctx context.Context, sessionID string, opts mcpserver.ProfileRequest) (mcpserver.ProfileReport, error) {
	h.awaitSessionGap(ctx, sessionID)
	return h.profile(ctx, sessionID, opts)
}

// Breaks implements mcpserver.AgentBreaksHub.
func (h *AgentHub) Breaks(ctx context.Context, sessionID string, req mcpserver.BreaksRequest) (mcpserver.BreaksReport, error) {
	h.awaitSessionGap(ctx, sessionID)
	var rep mcpserver.BreaksReport
	sid, err := h.callSessionRPC(ctx, sessionID, "breaks", req, 10*time.Second, &rep)
	if err != nil {
		return mcpserver.BreaksReport{}, err
	}
	rep.SessionID = sid
	if rep.Breaks == nil {
		rep.Breaks = []mcpserver.BreakSnapshot{}
	}
	if rep.BreakPoints == nil {
		rep.BreakPoints = []mcpserver.BreakPointInfo{}
	}
	return rep, nil
}

// ConfigureBreak implements mcpserver.AgentBreakConfigHub.
func (h *AgentHub) ConfigureBreak(ctx context.Context, sessionID string, req mcpserver.BreakConfigRequest) (mcpserver.BreakConfigResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	var res mcpserver.BreakConfigResult
	sid, err := h.callSessionRPC(ctx, sessionID, "breakConfig", req, 10*time.Second, &res)
	if err != nil {
		return mcpserver.BreakConfigResult{}, err
	}
	res.SessionID = sid
	if res.BreakPoints == nil {
		res.BreakPoints = []mcpserver.BreakPointInfo{}
	}
	return res, nil
}

// Probes implements mcpserver.AgentProbesHub.
func (h *AgentHub) Probes(ctx context.Context, sessionID string, req mcpserver.ProbesRequest) (mcpserver.ProbesReport, error) {
	h.awaitSessionGap(ctx, sessionID)
	var rep mcpserver.ProbesReport
	sid, err := h.callSessionRPC(ctx, sessionID, "probes", req, 10*time.Second, &rep)
	if err != nil {
		return mcpserver.ProbesReport{}, err
	}
	rep.SessionID = sid
	if rep.Patterns == nil {
		rep.Patterns = []string{}
	}
	if rep.Records == nil {
		rep.Records = []mcpserver.ProbeRecord{}
	}
	return rep, nil
}

// Stack implements mcpserver.AgentStackHub.
func (h *AgentHub) Stack(ctx context.Context, sessionID string) (mcpserver.StackReport, error) {
	h.awaitSessionGap(ctx, sessionID)
	var rep mcpserver.StackReport
	sid, err := h.callSessionRPC(ctx, sessionID, "stack", map[string]any{}, 10*time.Second, &rep)
	if err != nil {
		return mcpserver.StackReport{}, err
	}
	rep.SessionID = sid
	if rep.Goroutines == nil {
		rep.Goroutines = []mcpserver.GoroutineStack{}
	}
	return rep, nil
}

func (h *AgentHub) verifyBrowserToken(tok string) bool {
	if tok == "" || h.browserToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(h.browserToken)) == 1
}

func isAllowedLoopbackOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return false
	}
	if !isAllowedLoopbackHost(u.Host) {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// HandleSSE serves /_fw/dev/events for live-reload and build error overlays.
func (h *AgentHub) HandleSSE(w http.ResponseWriter, r *http.Request) {
	if !isAllowedLoopbackOrigin(r) {
		http.Error(w, "forbidden Origin header", http.StatusForbidden)
		return
	}
	tok := r.URL.Query().Get("token")
	if !h.verifyBrowserToken(tok) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch := make(chan sseEvent, 16)
	h.mu.Lock()
	// The build count comes first: a page that reopens its stream compares it with
	// the count it knew and reloads when it missed a build.
	ch <- sseEvent{name: "build-count", data: fmt.Appendf(nil, `{"builds":%d}`, h.buildsOK)}
	h.sseClients[ch] = struct{}{}
	if h.buildErrorJSON != nil {
		// A page that connects while the build fails sees the error at once (#180).
		ch <- sseEvent{name: "build-error", data: h.buildErrorJSON}
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.sseClients, ch)
		h.mu.Unlock()
	}()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data)
			flusher.Flush()
		}
	}
}

// HandleAgentWS serves /_fw/agent-ws over RFC 6455 WebSocket, requiring
// browserSessionToken in the first JSON auth frame.
func (h *AgentHub) HandleAgentWS(w http.ResponseWriter, r *http.Request) {
	if !isAllowedLoopbackOrigin(r) {
		http.Error(w, "forbidden Origin header", http.StatusForbidden)
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		http.Error(w, "missing Sec-WebSocket-Key", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()

	sum := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := brw.WriteString(resp); err != nil {
		return
	}
	if err := brw.Flush(); err != nil {
		return
	}

	// Read first auth frame.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	op, payload, err := readWSFrame(brw.Reader)
	if err != nil || op != 0x1 {
		_ = writeWSClose(conn, 4001, "auth required")
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	var authMsg struct {
		Type        string `json:"type"`
		Token       string `json:"token"`
		SessionID   string `json:"sessionId"`
		Predecessor string `json:"predecessor"`
		URL         string `json:"url"`
		// State is "rpc" when the client answers the signals, signalSet,
		// ownerTree and causal RPCs.
		State string `json:"state"`
	}
	if err := json.Unmarshal(payload, &authMsg); err != nil || authMsg.Type != "auth" || !h.verifyBrowserToken(authMsg.Token) {
		_ = writeWSClose(conn, 4003, "unauthorized")
		return
	}
	sid := authMsg.SessionID
	if sid == "" {
		sid = fmt.Sprintf("tab-%d", time.Now().UnixNano())
	}
	if h.beforeAgentRegister != nil {
		h.beforeAgentRegister()
	}
	h.RegisterSession(mcpserver.SessionInfo{
		ID:          sid,
		Predecessor: authMsg.Predecessor,
		URL:         authMsg.URL,
		UserAgent:   r.UserAgent(),
	})

	h.mu.Lock()
	st, ok := h.sessions[sid]
	if !ok {
		now := time.Now().UTC().Format(time.RFC3339)
		st = &sessionState{
			info: mcpserver.SessionInfo{
				ID:          sid,
				Predecessor: authMsg.Predecessor,
				URL:         authMsg.URL,
				UserAgent:   r.UserAgent(),
				ConnectedAt: now,
				LastSeenAt:  now,
			},
			signals: make(map[string]mcpserver.SignalSnapshot),
			sendCh:  make(chan []byte, 16),
			pending: make(map[string]chan rpcReply),
		}
		h.sessions[sid] = st
	} else if st.conn != nil {
		// A newer page took the session over (a reload, or a navigation that
		// left the old page in the back-forward cache with its socket open).
		// The old connection keeps its own channel, so it can no longer take
		// frames meant for this one.
		st.sendCh = make(chan []byte, 16)
		failPendingLocked(st)
	}
	st.conn = conn
	delete(h.dropped, sid)
	sendCh := st.sendCh
	st.answersState = authMsg.State == "rpc"
	if st.pending == nil {
		st.pending = make(map[string]chan rpcReply)
	}
	h.mu.Unlock()

	var writeMu sync.Mutex
	writeFrame := func(opcode byte, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeWSFrame(conn, opcode, payload)
	}

	done := make(chan struct{})
	defer func() {
		_ = conn.Close()
		<-done
		h.mu.Lock()
		if st.conn == conn {
			failPendingLocked(st)
			if h.sessions[sid] == st {
				delete(h.sessions, sid)
				h.rememberDroppedLocked(sid, st)
			}
		}
		h.mu.Unlock()
	}()

	go func() {
		defer close(done)
		for {
			// Every frame, including the pong that answers a ping, must arrive within
			// the timeout. A page that stops answering is dropped with its session.
			_ = conn.SetReadDeadline(time.Now().Add(h.heartbeatLimit()))
			op, data, err := readWSFrame(brw.Reader)
			if err != nil || op == 0x8 {
				return
			}
			h.touchSession(st)
			if op == 0x9 {
				_ = writeFrame(0xA, data)
				continue
			}
			if op != 0x1 {
				continue
			}
			var msg struct {
				Type    string                     `json:"type"`
				ID      string                     `json:"id"`
				OK      bool                       `json:"ok"`
				Result  json.RawMessage            `json:"result"`
				Error   string                     `json:"error"`
				Signals []mcpserver.SignalSnapshot `json:"signals"`
				Owners  *mcpserver.OwnerNode       `json:"owners"`
				Causal  []mcpserver.CausalEvent    `json:"causal"`
				Crash   *mcpserver.CrashReport     `json:"crash"`
				Alert   *struct {
					Name    string         `json:"name"`
					Payload map[string]any `json:"payload"`
				} `json:"alert"`
			}
			if json.Unmarshal(data, &msg) == nil {
				if msg.Type == "telemetry:alert" && msg.Alert != nil {
					h.pageAlert(sid, msg.Alert.Name, msg.Alert.Payload)
					continue
				}
				if msg.Type == "rpc:response" && msg.ID != "" {
					h.mu.Lock()
					ch := st.pending[msg.ID]
					if ch != nil {
						delete(st.pending, msg.ID)
					}
					h.mu.Unlock()
					if ch != nil {
						select {
						case ch <- rpcReply{OK: msg.OK, Result: msg.Result, Error: msg.Error}:
						default:
						}
					}
					continue
				}
				h.UpdateSessionSnapshot(sid, msg.Signals, msg.Owners, msg.Causal, msg.Crash)
			}
		}
	}()

	ping := time.NewTicker(h.pingEvery())
	defer ping.Stop()
	for {
		select {
		case <-done:
			return
		case <-ping.C:
			if err := writeFrame(0x9, nil); err != nil {
				return
			}
		case out := <-sendCh:
			// Marked before the write: a close can race the write, and a request
			// that may have reached the page must not be sent again (hub_gap.go).
			h.markDelivered(st, out)
			if err := writeFrame(0x1, out); err != nil {
				return
			}
		}
	}
}

// failPendingLocked answers every RPC still waiting on st's page with a
// disconnect error. The hub's lock must be held.
func failPendingLocked(st *sessionState) {
	for id, ch := range st.pending {
		select {
		case ch <- rpcReply{OK: false, Error: errPageDisconnected}:
		default:
		}
		delete(st.pending, id)
	}
}

func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	opcode := hdr[0] & 0x0F
	masked := (hdr[1] & 0x80) != 0
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if length > 4*1024*1024 {
		return 0, nil, errors.New("ws frame too large")
	}
	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(r, maskKey[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= maskKey[i%4]
		}
	}
	return opcode, payload, nil
}

func writeWSFrame(conn net.Conn, opcode byte, payload []byte) error {
	var hdr []byte
	hdr = append(hdr, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 65535:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, 127)
		hdr = append(hdr, ext[:]...)
	}
	if _, err := conn.Write(hdr); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := conn.Write(payload)
		return err
	}
	return nil
}

func writeWSClose(conn net.Conn, code uint16, reason string) error {
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload[:2], code)
	copy(payload[2:], reason)
	return writeWSFrame(conn, 0x8, payload)
}

var _ mcpserver.AgentComponentHub = (*AgentHub)(nil)

// ComponentTree implements mcpserver.AgentComponentHub.
func (h *AgentHub) ComponentTree(ctx context.Context, sessionID string, filter mcpserver.ComponentFilter) (mcpserver.ComponentTree, error) {
	h.awaitSessionGap(ctx, sessionID)
	var tree mcpserver.ComponentTree
	sid, err := h.callSessionRPC(ctx, sessionID, "componentTree", map[string]any{"filter": filter}, 10*time.Second, &tree)
	if err != nil {
		return mcpserver.ComponentTree{}, err
	}
	tree.SessionID = sid
	if tree.Components == nil {
		tree.Components = []mcpserver.ComponentNode{}
	}
	return tree, nil
}

// Component implements mcpserver.AgentComponentHub.
func (h *AgentHub) Component(ctx context.Context, sessionID string, ref mcpserver.ComponentRef) (mcpserver.ComponentDetail, error) {
	h.awaitSessionGap(ctx, sessionID)
	var detail mcpserver.ComponentDetail
	sid, err := h.callSessionRPC(ctx, sessionID, "component", ref, 10*time.Second, &detail)
	if err != nil {
		return mcpserver.ComponentDetail{}, err
	}
	detail.SessionID = sid
	return detail, nil
}

// Highlight implements mcpserver.AgentComponentHub.
func (h *AgentHub) Highlight(ctx context.Context, sessionID string, req mcpserver.HighlightRequest) (mcpserver.HighlightResult, error) {
	h.awaitSessionGap(ctx, sessionID)
	var res mcpserver.HighlightResult
	sid, err := h.callSessionRPC(ctx, sessionID, "highlight", req, 10*time.Second, &res)
	if err != nil {
		return mcpserver.HighlightResult{}, err
	}
	res.SessionID = sid
	if h.browsers != nil {
		if mb, ok := h.browsers.BySession(sid); ok {
			// A managed session gets its outline from CDP Overlay (component_overlay.go).
			if err := drawComponentOverlay(ctx, mb, req, res); err != nil {
				res.Error = "CDP overlay: " + err.Error()
			}
		}
	}
	return res, nil
}
