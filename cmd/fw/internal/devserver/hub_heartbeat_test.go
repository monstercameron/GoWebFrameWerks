package devserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// TestAgentHubHeartbeatKeepsAndPrunesSessions checks the page socket liveness
// rule. The hub pings each page; a browser answers with a pong, which refreshes
// the session's LastSeenAt and keeps it listed. A page that stops answering is
// dropped after the timeout even though its socket is still open.
func TestAgentHubHeartbeatKeepsAndPrunesSessions(t *testing.T) {
	hub := NewAgentHub("hb-tok", "127.0.0.1:0", 0, os.Getpid())
	hub.heartbeatTimeout = 300 * time.Millisecond
	hub.pingInterval = 20 * time.Millisecond
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC).Unix())
	hub.now = func() time.Time { return time.Unix(clock.Load(), 0) }

	ts := httptest.NewServer(http.HandlerFunc(hub.HandleAgentWS))
	defer ts.Close()
	conn, br := dialAgentWS(t, ts.Listener.Addr().String(), "hb-tok", "tab-hb")
	defer conn.Close()
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(hub.Sessions()) == 1 }) {
		t.Fatal("session was not registered")
	}

	// The fake browser answers every ping with a pong while answer is set.
	var answer atomic.Bool
	var pongs atomic.Int64
	answer.Store(true)
	go func() {
		for {
			op, payload, err := readWSFrame(br)
			if err != nil {
				return
			}
			if op == 0x9 && answer.Load() {
				if writeMaskedClientWSFrame(conn, 0xA, payload) == nil {
					pongs.Add(1)
				}
			}
		}
	}()

	// A pong refreshes LastSeenAt from the hub clock.
	later := clock.Load() + 90
	clock.Store(later)
	want := time.Unix(later, 0).UTC().Format(time.RFC3339)
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool {
		s := hub.Sessions()
		return len(s) == 1 && s[0].LastSeenAt == want
	}) {
		t.Fatalf("LastSeenAt after a pong = %v, want %s", hub.Sessions(), want)
	}

	// Answering for longer than the timeout keeps the session listed.
	if !pollUntil(3*time.Second, 5*time.Millisecond, func() bool { return pongs.Load() >= 30 }) {
		t.Fatalf("only %d pongs; the hub did not ping regularly", pongs.Load())
	}
	if n := len(hub.Sessions()); n != 1 {
		t.Fatalf("answering session dropped: %d sessions, want 1", n)
	}

	// A page that stops answering is pruned while its socket stays open.
	answer.Store(false)
	if !pollUntil(3*time.Second, 10*time.Millisecond, func() bool { return len(hub.Sessions()) == 0 }) {
		t.Fatal("silent session was not pruned after the heartbeat timeout")
	}
}
