package devserver

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// stateHub starts an AgentHub behind a test server and returns its address.
func stateHub(t *testing.T) (*AgentHub, string) {
	t.Helper()
	hub := NewAgentHub("state-tok", "127.0.0.1:0", 0, os.Getpid())
	ts := httptest.NewServer(http.HandlerFunc(hub.HandleAgentWS))
	t.Cleanup(ts.Close)
	return hub, ts.Listener.Addr().String()
}

// dialPage connects a fake page and waits until the hub made it the session's
// connection.
func dialPage(t *testing.T, hub *AgentHub, addr, sid string) (net.Conn, *bufio.Reader) {
	t.Helper()
	current := func() net.Conn {
		hub.mu.RLock()
		defer hub.mu.RUnlock()
		if st := hub.sessions[sid]; st != nil {
			return st.conn
		}
		return nil
	}
	before := current()
	conn, br := dialAgentWSState(t, addr, "state-tok", sid, "rpc")
	t.Cleanup(func() { _ = conn.Close() })
	if !pollUntil(5*time.Second, 5*time.Millisecond, func() bool { c := current(); return c != nil && c != before }) {
		t.Fatal("timed out waiting for the page to register")
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	return conn, br
}

type pageRequest struct {
	Type   string         `json:"type"`
	ID     string         `json:"id"`
	Method string         `json:"method"`
	URL    string         `json:"url"`
	Params map[string]any `json:"params"`
}

func readPageRequest(br *bufio.Reader) (pageRequest, error) {
	var req pageRequest
	_, payload, err := readWSFrame(br)
	if err != nil {
		return req, err
	}
	err = json.Unmarshal(payload, &req)
	return req, err
}

// servePage answers each RPC with the result of its method until the
// connection closes.
func servePage(conn net.Conn, br *bufio.Reader, results map[string]string) {
	for {
		req, err := readPageRequest(br)
		if err != nil {
			return
		}
		reply := map[string]any{"type": "rpc:response", "id": req.ID, "ok": false, "error": "unknown method " + req.Method}
		if result, ok := results[req.Method]; ok {
			reply = map[string]any{"type": "rpc:response", "id": req.ID, "ok": true, "result": json.RawMessage(result)}
		}
		data, err := json.Marshal(reply)
		if err != nil || writeMaskedClientWSFrame(conn, 0x1, data) != nil {
			return
		}
	}
}

func TestAgentHubAsksLivePageForState(t *testing.T) {
	hub, addr := stateHub(t)
	conn, br := dialPage(t, hub, addr, "tab")
	go servePage(conn, br, map[string]string{
		"signals":   `{"signals":[{"key":"count","value":3}]}`,
		"signalSet": `{"signal":{"key":"count","value":9}}`,
		"ownerTree": `{"id":"1","name":"Home","kind":"page"}`,
		"causal":    `{"events":[{"kind":"signal.set","target":"count"}]}`,
		"console":   `{"entries":[{"seq":1,"level":"error","source":"go","text":"panic: boom\ngoroutine 1 [running]:"}]}`,
	})

	signals, err := hub.Signals("tab")
	if err != nil || len(signals) != 1 || signals[0].Key != "count" {
		t.Errorf("Signals: got %+v, %v, want the page's count", signals, err)
	}
	if sig, err := hub.GetSignal("tab", "count"); err != nil || sig.Value != float64(3) {
		t.Errorf("GetSignal: got %+v, %v, want 3", sig, err)
	}
	if _, err := hub.GetSignal("tab", "missing"); err == nil {
		t.Error("GetSignal of an unknown key: got no error")
	}
	if sig, err := hub.SetSignal(context.Background(), "tab", "count", 9); err != nil || sig.Value != float64(9) {
		t.Errorf("SetSignal: got %+v, %v, want 9", sig, err)
	}
	if tree, err := hub.OwnerTree("tab"); err != nil || tree.Name != "Home" {
		t.Errorf("OwnerTree: got %+v, %v, want Home", tree, err)
	}
	if events, err := hub.CausalTrace("tab"); err != nil || len(events) != 1 || events[0].Target != "count" {
		t.Errorf("CausalTrace: got %+v, %v, want the write to count", events, err)
	}
	crash, err := hub.CrashReport("tab")
	if err != nil || crash == nil || crash.Message != "panic: boom" || len(crash.Causal) != 1 {
		t.Errorf("CrashReport: got %+v, %v, want the console panic with its causal trace", crash, err)
	}
}

func TestAgentHubCrashReportWithoutPanic(t *testing.T) {
	hub, addr := stateHub(t)
	conn, br := dialPage(t, hub, addr, "tab")
	go servePage(conn, br, map[string]string{"console": `{"entries":[{"seq":1,"level":"error","source":"network","text":"404"}]}`})
	if crash, err := hub.CrashReport("tab"); err != nil || crash != nil {
		t.Errorf("CrashReport: got %+v, %v, want none", crash, err)
	}
}

// A navigation can leave the old page open in the back-forward cache, so the
// newest page must get every frame.
func TestAgentHubNewPageTakesOverSession(t *testing.T) {
	hub, addr := stateHub(t)
	_, oldPage := dialPage(t, hub, addr, "tab")

	failed := make(chan error, 1)
	go func() {
		_, err := hub.SetSignal(context.Background(), "tab", "count", 1)
		failed <- err
	}()
	if req, err := readPageRequest(oldPage); err != nil || req.Method != "signalSet" {
		t.Fatalf("old page: got %+v, %v, want the signalSet request", req, err)
	}

	_, newPage := dialPage(t, hub, addr, "tab")
	if err := <-failed; err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Errorf("RPC pending on the old page: got %v, want a disconnect error", err)
	}
	// Were the channel shared, each frame would go to either writer at random.
	for i := range 20 {
		if err := hub.Navigate(context.Background(), "tab", "/about"); err != nil {
			t.Fatalf("Navigate: %v", err)
		}
		if req, err := readPageRequest(newPage); err != nil || req.Type != "navigate" {
			t.Fatalf("new page, frame %d: got %+v, %v, want the navigation", i, req, err)
		}
	}
}

func TestComponentScreenshotNeedsManagedBrowser(t *testing.T) {
	hub, addr := stateHub(t)
	dialPage(t, hub, addr, "tab")
	_, err := hub.ComponentScreenshot(context.Background(), "tab", mcpserver.ComponentBox{Rect: mcpserver.Rect{Width: 1, Height: 1}})
	if err == nil || err.Error() != "requires managed session" {
		t.Errorf("ComponentScreenshot: got %v, want requires managed session", err)
	}
}
