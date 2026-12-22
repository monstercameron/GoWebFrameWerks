package devserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// gapHub is an AgentHub on a fake clock, served over a real WebSocket, so a test
// can drop a page's socket, leave it down for as long as the clock says, and
// bring it back under the same session ID (#180). No test waits on real time.
type gapHub struct {
	hub   *AgentHub
	ts    *httptest.Server
	clock atomic.Int64 // Unix seconds
}

func newGapHub(t *testing.T) *gapHub {
	t.Helper()
	g := &gapHub{hub: NewAgentHub("gap-tok", "127.0.0.1:0", 0, os.Getpid())}
	g.clock.Store(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC).Unix())
	g.hub.now = func() time.Time { return time.Unix(g.clock.Load(), 0) }
	g.ts = httptest.NewServer(http.HandlerFunc(g.hub.HandleAgentWS))
	t.Cleanup(g.ts.Close)
	return g
}

// advance moves the fake clock forward by d.
func (g *gapHub) advance(d time.Duration) {
	g.clock.Add(int64(d / time.Second))
}

// page connects a page that answers state RPCs with an empty signal list until
// its socket closes. It returns the page's socket.
func (g *gapHub) page(t *testing.T, sid string) net.Conn {
	t.Helper()
	conn, br := dialAgentWSState(t, g.ts.Listener.Addr().String(), "gap-tok", sid, "rpc")
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		for {
			op, payload, err := readWSFrame(br)
			if err != nil {
				return
			}
			if op != 0x1 {
				continue
			}
			var req struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			}
			if json.Unmarshal(payload, &req) != nil || req.Type != "rpc:request" {
				continue
			}
			reply, _ := json.Marshal(map[string]any{
				"type": "rpc:response", "id": req.ID, "ok": true,
				"result": map[string]any{"signals": []any{}},
			})
			_ = writeMaskedClientWSFrame(conn, 0x1, reply)
		}
	}()
	return conn
}

// drop closes the page's socket and waits until the hub has taken the session
// down and holds its ID in the grace window.
func (g *gapHub) drop(t *testing.T, conn net.Conn, sid string) {
	t.Helper()
	_ = conn.Close()
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.sessionInGap(sid) }) {
		t.Fatalf("session %q was not held in its grace window after the drop", sid)
	}
}

// within runs fn and fails the test if it does not return in a bounded time. The
// bound is a safety net for a hang; the assertions do not depend on it.
func within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", what)
	}
}

// TestCallInTheGapWaitsForTheReconnectingPage makes a call after a drop: it waits
// while the page is down, and then runs once against the page that reconnects
// under the same session ID.
func TestCallInTheGapWaitsForTheReconnectingPage(t *testing.T) {
	g := newGapHub(t)
	const sid = "tab-gap-1"
	conn := g.page(t, sid)
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.pageAnswers(sid) }) {
		t.Fatal("the page never answered")
	}
	g.drop(t, conn, sid)

	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err = g.hub.Signals(sid)
	}()
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.gapWaiters.Load() == 1 }) {
		t.Fatal("the call did not wait in the gap")
	}
	g.page(t, sid)
	within(t, "the call in the gap", func() { <-done })
	if err != nil {
		t.Fatalf("a call made in the gap failed: %v, want the reconnected page's answer", err)
	}
}

// TestCallInTheGapFailsWithPageLostWhenTheWindowEnds checks both ends of the
// window: a call that started inside it stops waiting when the window ends, and
// a call after the window fails with the page-lost error, not unknown session.
func TestCallInTheGapFailsWithPageLostWhenTheWindowEnds(t *testing.T) {
	g := newGapHub(t)
	const sid = "tab-gap-2"
	conn := g.page(t, sid)
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.pageAnswers(sid) }) {
		t.Fatal("the page never answered")
	}
	g.drop(t, conn, sid)

	var waited error
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, waited = g.hub.Signals(sid)
	}()
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.gapWaiters.Load() == 1 }) {
		t.Fatal("the call did not wait in the gap")
	}
	g.advance(sessionGraceWindow)
	within(t, "the call waiting in the gap", func() { <-done })
	if waited == nil || !strings.Contains(waited.Error(), "has no active WebSocket connection") {
		t.Fatalf("a call that waited out the window got %v, want the page-lost error", waited)
	}

	var after error
	within(t, "a call after the window", func() { _, after = g.hub.Signals(sid) })
	if after == nil || !strings.Contains(after.Error(), "has no active WebSocket connection") {
		t.Fatalf("a call after the window got %v, want the page-lost error", after)
	}
	if strings.Contains(after.Error(), "unknown session") {
		t.Fatalf("a call after the window got %v, which must not say unknown session", after)
	}
}

// TestCallForAnUnknownSessionFailsAtOnce checks an ID the hub never saw: the call
// fails right away with unknown session and does not wait.
func TestCallForAnUnknownSessionFailsAtOnce(t *testing.T) {
	g := newGapHub(t)
	var err error
	within(t, "a call for an unknown session", func() { _, err = g.hub.Signals("tab-never") })
	if err == nil || !strings.Contains(err.Error(), "unknown session") {
		t.Fatalf("a call for an unknown session got %v, want unknown session", err)
	}
	if n := g.hub.gapWaiters.Load(); n != 0 {
		t.Fatalf("%d calls waited for an unknown session, want none", n)
	}
}

// TestCallAfterADeliberateCloseDoesNotWait checks a managed browser closed on
// purpose: its ID is not held for a reconnect, so a call for it fails at once
// with unknown session.
func TestCallAfterADeliberateCloseDoesNotWait(t *testing.T) {
	g := newGapHub(t)
	const sid = "tab-gap-closed"
	conn := g.page(t, sid)
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.pageAnswers(sid) }) {
		t.Fatal("the page never answered")
	}
	g.hub.markClosing(sid)
	_ = conn.Close()
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return !g.hub.sessionConnected(sid) }) {
		t.Fatal("the closed session stayed connected")
	}
	if g.hub.sessionInGap(sid) {
		t.Fatal("a session closed on purpose is held in its grace window")
	}
	var err error
	within(t, "a call after a deliberate close", func() { _, err = g.hub.Signals(sid) })
	if err == nil || !strings.Contains(err.Error(), "unknown session") {
		t.Fatalf("a call after a deliberate close got %v, want unknown session", err)
	}
	if n := g.hub.gapWaiters.Load(); n != 0 {
		t.Fatalf("%d calls waited after a deliberate close, want none", n)
	}
}

// TestDeliveredWriteIsNotSentAgain checks the rule from #180's first fix: a write
// that reached a page is not sent again when the page drops. The call gets the
// not-retryable page-lost error, and the page that reconnects is not sent the
// write it already had.
func TestDeliveredWriteIsNotSentAgain(t *testing.T) {
	g := newGapHub(t)
	const sid = "tab-gap-write"
	// The first page takes the write and drops without answering it.
	conn, br := dialAgentWSState(t, g.ts.Listener.Addr().String(), "gap-tok", sid, "rpc")
	defer conn.Close()
	delivered := make(chan string, 1)
	go func() {
		for {
			op, payload, err := readWSFrame(br)
			if err != nil {
				return
			}
			if op != 0x1 {
				continue
			}
			var req struct {
				Type   string `json:"type"`
				ID     string `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(payload, &req) == nil && req.Type == "rpc:request" {
				select {
				case delivered <- req.Method:
				default:
				}
				_ = conn.Close()
				return
			}
		}
	}()
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.pageAnswers(sid) }) {
		t.Fatal("the first page never answered")
	}

	var writeErr error
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		_, writeErr = g.hub.SetSignal(context.Background(), sid, "count", 1)
	}()
	within(t, "the delivered write", func() { <-writeDone })
	if got := <-delivered; got != "signalSet" {
		t.Fatalf("the first page was sent %q, want the write", got)
	}
	if writeErr == nil || !strings.Contains(writeErr.Error(), codePageLost) {
		t.Fatalf("the delivered write got %v, want %s", writeErr, codePageLost)
	}

	// The next page reconnects under the same ID. Its first request must be the
	// read that follows, never the write that was already delivered.
	second, br2 := dialAgentWSState(t, g.ts.Listener.Addr().String(), "gap-tok", sid, "rpc")
	defer second.Close()
	seen := make(chan string, 4)
	go func() {
		for {
			op, payload, err := readWSFrame(br2)
			if err != nil {
				return
			}
			if op != 0x1 {
				continue
			}
			var req struct {
				Type   string `json:"type"`
				ID     string `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(payload, &req) == nil && req.Type == "rpc:request" {
				seen <- req.Method
				reply, _ := json.Marshal(map[string]any{"type": "rpc:response", "id": req.ID, "ok": true, "result": map[string]any{"signals": []any{}}})
				_ = writeMaskedClientWSFrame(second, 0x1, reply)
			}
		}
	}()
	if _, err := g.hub.Signals(sid); err != nil {
		t.Fatalf("the read after the reconnect: %v", err)
	}
	if got := <-seen; got != "signals" {
		t.Fatalf("the reconnected page was first sent %q, want the read only", got)
	}
}

// TestDroppedSessionsAreBounded checks that the hub's memory of dropped IDs stays
// bounded: it keeps at most droppedCap IDs, and an ID past its retention is gone.
func TestDroppedSessionsAreBounded(t *testing.T) {
	g := newGapHub(t)
	h := g.hub
	remember := func(id string) {
		h.mu.Lock()
		h.rememberDroppedLocked(id, &sessionState{})
		h.mu.Unlock()
	}
	for i := range droppedCap + 10 {
		remember("tab-flood-" + string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	h.mu.RLock()
	n := len(h.dropped)
	h.mu.RUnlock()
	if n > droppedCap {
		t.Fatalf("the hub holds %d dropped IDs, want at most %d", n, droppedCap)
	}
	g.advance(droppedRetention)
	remember("tab-after")
	h.mu.RLock()
	n = len(h.dropped)
	h.mu.RUnlock()
	if n != 1 {
		t.Fatalf("after the retention the hub holds %d dropped IDs, want only the new one", n)
	}
}

// TestLiveSessionLookupWaitsForAGappedPage checks the lookup that follows
// awaitSessionGap. A page can drop after the gap check and before the lookup, so
// the lookup itself must wait out the window for the page, not report it gone.
func TestLiveSessionLookupWaitsForAGappedPage(t *testing.T) {
	g := newGapHub(t)
	const sid = "tab-gap-lookup"
	conn := g.page(t, sid)
	if !pollUntil(5*time.Second, time.Millisecond, func() bool { return g.hub.pageAnswers(sid) }) {
		t.Fatal("the page never answered")
	}
	g.drop(t, conn, sid)

	type result struct {
		live bool
		err  error
	}
	done := make(chan result, 1)
	go func() {
		_, live, err := g.hub.liveSessionGap(context.Background(), sid)
		done <- result{live, err}
	}()
	g.page(t, sid)
	var got result
	within(t, "the lookup in the gap", func() { got = <-done })
	if got.err != nil || !got.live {
		t.Fatalf("the lookup in the gap = live %v, %v; want the reconnected page", got.live, got.err)
	}
}
