package devserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestDevClientReconnectsAtOnceInABrowser runs a page under the dev server in a
// managed browser and breaks its agent socket: first a dropped connection, then
// a hard reload that replaces the document. After each, the page must answer
// under the same session ID without any retry by the caller (#180).
func TestDevClientReconnectsAtOnceInABrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a managed browser; skipped with -short")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><head><title>reconnect</title></head><body><h1>reconnect</h1><script src=\"/_fw/dev/client.js\"></script></body></html>")
	}))
	t.Cleanup(upstream.Close)
	st := startFixtureDevServer(t, upstream.URL)
	hub := st.srv.hub

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	info, err := st.srv.browsers.Open(ctx, mcpserver.BrowserOpenRequest{})
	if err != nil {
		t.Fatalf("open a managed browser: %v", err)
	}
	sid := info.SessionID
	defer func() { _ = st.srv.browsers.Close(context.Background(), sid) }()

	answers := func() bool { return hub.pageAnswers(sid) }
	if !pollUntil(2*time.Minute, 50*time.Millisecond, answers) {
		t.Fatal("the page never answered state RPCs")
	}

	// A dropped connection: the hub's end of the socket closes, as a network
	// failure would close the page's end.
	hub.mu.RLock()
	conn := hub.sessions[sid].conn
	hub.mu.RUnlock()
	_ = conn.Close()
	reconnected := time.Now()
	if err := gapAnswered(hub.Signals(sid)); err != nil {
		t.Fatalf("a call made after the drop: %v, want the reconnected page's answer", err)
	}
	t.Logf("the page answered %s after the drop", time.Since(reconnected).Round(time.Millisecond))

	// A hard reload replaces the document; the new page keeps the session.
	if err := hub.Reload(ctx, sid, true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	reloaded := time.Now()
	if err := gapAnswered(hub.Signals(sid)); err != nil {
		t.Fatalf("a call made after the reload: %v, want the new page's answer", err)
	}
	t.Logf("the reloaded page answered %s after the reload", time.Since(reloaded).Round(time.Millisecond))
	if !answers() {
		t.Fatal("the reloaded page is not connected under the session")
	}
}

// gapAnswered reports the error of a call that failed because the page was
// gone; an answer that is itself an error from the app counts as an answer.
func gapAnswered(_ any, err error) error {
	if err != nil && (strings.Contains(err.Error(), "disconnected") || strings.Contains(err.Error(), "no active WebSocket") || strings.Contains(err.Error(), "timed out")) {
		return err
	}
	return nil
}
