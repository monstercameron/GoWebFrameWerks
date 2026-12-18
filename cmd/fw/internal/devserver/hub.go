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
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type sessionState struct {
	info    mcpserver.SessionInfo
	signals map[string]mcpserver.SignalSnapshot
	owners  mcpserver.OwnerNode
	causal  []mcpserver.CausalEvent
	crash   *mcpserver.CrashReport
	sendCh  chan []byte
	conn    net.Conn
}

// AgentHub tracks connected browser dev sessions, stores signal snapshots,
// owner trees, causal traces, and crash reports, and implements mcpserver.RuntimeHub.
type AgentHub struct {
	mu           sync.RWMutex
	browserToken string
	startedAt    time.Time
	addr         string
	port         int
	pid          int
	buildStatus  string
	buildHash    string
	lastBuildMs  int64
	diagnostics  []diag.Diagnostic
	sessions     map[string]*sessionState
	sseClients   map[chan sseEvent]struct{}
}

type sseEvent struct {
	name string
	data []byte
}

// NewAgentHub constructs an AgentHub authenticated by browserSessionToken.
func NewAgentHub(browserToken, addr string, port, pid int) *AgentHub {
	return &AgentHub{
		browserToken: browserToken,
		startedAt:    time.Now(),
		addr:         addr,
		port:         port,
		pid:          pid,
		buildStatus:  "idle",
		sessions:     make(map[string]*sessionState),
		sseClients:   make(map[chan sseEvent]struct{}),
	}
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
	h.mu.Unlock()
}

// BroadcastSSE sends a named SSE event to all connected dev browser tabs.
func (h *AgentHub) BroadcastSSE(name string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := sseEvent{name: name, data: b}
	h.mu.RLock()
	for ch := range h.sseClients {
		select {
		case ch <- ev:
		default:
		}
	}
	h.mu.RUnlock()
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
		}
		h.sessions[sessionID] = st
	}
	st.info.LastSeenAt = time.Now().UTC().Format(time.RFC3339)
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
		return nil, fmt.Errorf("unknown session %q", sessionID)
	}
	return st, nil
}

// Signals implements mcpserver.RuntimeHub.
func (h *AgentHub) Signals(sessionID string) ([]mcpserver.SignalSnapshot, error) {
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
func (h *AgentHub) SetSignal(_ context.Context, sessionID, key string, value any) (mcpserver.SignalSnapshot, error) {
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
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return mcpserver.OwnerNode{}, err
	}
	return st.owners, nil
}

// Navigate implements mcpserver.RuntimeHub.
func (h *AgentHub) Navigate(_ context.Context, sessionID, url string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return err
	}
	st.info.URL = url
	msg, err := json.Marshal(map[string]any{"type": "navigate", "url": url})
	if err != nil {
		return err
	}
	select {
	case st.sendCh <- msg:
	default:
	}
	return nil
}

// Reload implements mcpserver.RuntimeHub.
func (h *AgentHub) Reload(_ context.Context, sessionID string, hard bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return err
	}
	msg, err := json.Marshal(map[string]any{"type": "reload", "hard": hard, "preserveState": !hard})
	if err != nil {
		return err
	}
	select {
	case st.sendCh <- msg:
	default:
	}
	return nil
}

// CausalTrace implements mcpserver.RuntimeHub.
func (h *AgentHub) CausalTrace(sessionID string) ([]mcpserver.CausalEvent, error) {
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
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, err := h.resolveSessionLocked(sessionID)
	if err != nil {
		return nil, err
	}
	return st.crash, nil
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
	h.sseClients[ch] = struct{}{}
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
	}
	if err := json.Unmarshal(payload, &authMsg); err != nil || authMsg.Type != "auth" || !h.verifyBrowserToken(authMsg.Token) {
		_ = writeWSClose(conn, 4003, "unauthorized")
		return
	}
	sid := authMsg.SessionID
	if sid == "" {
		sid = fmt.Sprintf("tab-%d", time.Now().UnixNano())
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
		}
		h.sessions[sid] = st
	}
	st.conn = conn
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
		if cur, exists := h.sessions[sid]; exists && cur == st && cur.conn == conn {
			delete(h.sessions, sid)
		}
		h.mu.Unlock()
	}()

	go func() {
		defer close(done)
		for {
			op, data, err := readWSFrame(brw.Reader)
			if err != nil || op == 0x8 {
				return
			}
			if op == 0x9 {
				_ = writeFrame(0xA, data)
				continue
			}
			if op != 0x1 {
				continue
			}
			var msg struct {
				Type    string                     `json:"type"`
				Signals []mcpserver.SignalSnapshot `json:"signals"`
				Owners  *mcpserver.OwnerNode       `json:"owners"`
				Causal  []mcpserver.CausalEvent    `json:"causal"`
				Crash   *mcpserver.CrashReport     `json:"crash"`
			}
			if json.Unmarshal(data, &msg) == nil {
				h.UpdateSessionSnapshot(sid, msg.Signals, msg.Owners, msg.Causal, msg.Crash)
			}
		}
	}()

	for {
		select {
		case <-done:
			return
		case out := <-st.sendCh:
			if err := writeFrame(0x1, out); err != nil {
				return
			}
		}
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
