package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// A page that disconnects after a read reached it gets the read again from the
// page that reconnects under the same session, so the caller sees the answer.
func TestPageLossResendsARead(t *testing.T) {
	hub, addr := stateHub(t)
	oldConn, oldPage := dialPage(t, hub, addr, "tab")

	got := make(chan error, 1)
	go func() {
		_, err := hub.Signals("tab")
		got <- err
	}()
	if req, err := readPageRequest(oldPage); err != nil || req.Method != "signals" {
		t.Fatalf("old page: got %+v, %v, want the signals request", req, err)
	}
	_ = oldConn.Close()

	newConn, newPage := dialPage(t, hub, addr, "tab")
	go servePage(newConn, newPage, map[string]string{"signals": `{"signals":[{"key":"count","value":3}]}`})
	if err := <-got; err != nil {
		t.Fatalf("Signals after the page reconnected: %v, want the read answered by the new page", err)
	}
}

// A state-changing RPC that reached the page is not sent again when the page
// drops: it may have run already. The caller gets a non-retryable error that
// names the page loss, and the new page receives nothing for it.
func TestPageLossFailsAWriteAfterDelivery(t *testing.T) {
	hub, addr := stateHub(t)
	oldConn, oldPage := dialPage(t, hub, addr, "tab")

	failed := make(chan error, 1)
	go func() {
		_, err := hub.SetSignal(context.Background(), "tab", "count", 1)
		failed <- err
	}()
	if req, err := readPageRequest(oldPage); err != nil || req.Method != "signalSet" {
		t.Fatalf("old page: got %+v, %v, want the signalSet request", req, err)
	}
	_ = oldConn.Close()

	err := <-failed
	var remote *mcpserver.RemoteToolError
	if !errors.As(err, &remote) {
		t.Fatalf("SetSignal after the page dropped: got %v, want a RemoteToolError", err)
	}
	if remote.Code != "FW-MCP-PAGE-LOST" || remote.Retryable || !strings.Contains(remote.Message, "may or may not have run") {
		t.Errorf("error = %+v, want FW-MCP-PAGE-LOST, not retryable, naming the possible run", remote)
	}

	_, newPage := dialPage(t, hub, addr, "tab")
	if err := hub.Navigate(context.Background(), "tab", "/after"); err != nil {
		t.Fatalf("Navigate: %v", err)
	}
	if req, err := readPageRequest(newPage); err != nil || req.Type != "navigate" {
		t.Fatalf("new page: got %+v, %v, want the navigation and not the lost signalSet", req, err)
	}
}

// A state-changing RPC still queued for a page, and never written to it, is sent
// to the page that reconnects, once: it did not run before.
func TestPageLossResendsAWriteQueuedBeforeDelivery(t *testing.T) {
	hub := NewAgentHub("q-tok", "127.0.0.1:0", 0, 1)
	oldSide, oldFake := net.Pipe()
	defer oldSide.Close()
	defer oldFake.Close()
	old := &sessionState{
		info:         mcpserver.SessionInfo{ID: "q"},
		sendCh:       make(chan []byte, 16),
		pending:      make(map[string]chan rpcReply),
		conn:         oldFake,
		answersState: true,
	}
	hub.mu.Lock()
	hub.sessions["q"] = old
	hub.mu.Unlock()

	failed := make(chan error, 1)
	go func() {
		_, err := hub.SetSignal(context.Background(), "q", "count", 1)
		failed <- err
	}()
	// The frame is queued on the old page's channel, and no writer takes it.
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return len(old.sendCh) == 1 }) {
		t.Fatal("the signalSet frame was never queued")
	}

	// The page is gone: this is the teardown a closed socket runs, which also
	// holds the ID in its grace window (HandleAgentWS).
	hub.mu.Lock()
	failPendingLocked(old)
	old.conn = nil
	delete(hub.sessions, "q")
	hub.rememberDroppedLocked("q", old)
	hub.mu.Unlock()

	newSide, newFake := net.Pipe()
	defer newSide.Close()
	defer newFake.Close()
	fresh := &sessionState{
		info:         mcpserver.SessionInfo{ID: "q"},
		sendCh:       make(chan []byte, 16),
		pending:      make(map[string]chan rpcReply),
		conn:         newFake,
		answersState: true,
	}
	hub.mu.Lock()
	hub.sessions["q"] = fresh
	hub.mu.Unlock()

	var frame []byte
	select {
	case frame = <-fresh.sendCh:
	case <-time.After(10 * time.Second):
		t.Fatal("the queued signalSet was not sent to the new page")
	}
	var req struct {
		ID     string `json:"id"`
		Method string `json:"method"`
	}
	if err := json.Unmarshal(frame, &req); err != nil || req.Method != "signalSet" {
		t.Fatalf("new page frame = %s, want the signalSet", frame)
	}
	hub.mu.Lock()
	fresh.pending[req.ID] <- rpcReply{OK: true, Result: json.RawMessage(`{"signal":{"key":"count","value":1}}`)}
	hub.mu.Unlock()
	if err := <-failed; err != nil {
		t.Fatalf("SetSignal after the resend: %v", err)
	}
	if n := len(old.sendCh); n != 1 {
		t.Errorf("the old page's queue holds %d frames, want its one stale frame only", n)
	}
}
