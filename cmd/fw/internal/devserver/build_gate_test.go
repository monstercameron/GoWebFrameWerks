package devserver

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// A dev server that runs no build has nothing to wait for, so a browser or an
// MCP call that opens one is not held up (#180).
func TestAwaitFirstBuildReturnsAtOnceWithoutBuild(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:0", 0, 1)
	hub.markBuildExpected(false)
	if err := hub.awaitFirstBuild(context.Background()); err != nil {
		t.Fatalf("awaitFirstBuild with no build: %v", err)
	}
}

// An MCP call that opens a browser waits while the first build runs, and gets
// the build's error when the build fails, instead of a session that is not ready.
func TestAwaitFirstBuildWaitsForSuccessAndFailsOnError(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:0", 0, 1)
	hub.markBuildExpected(true)
	hub.SetBuildState("building", "", 0, nil)

	done := make(chan error, 1)
	go func() { done <- hub.awaitFirstBuild(context.Background()) }()
	hub.SetBuildState("ready", "h1", 5, nil)
	if err := <-done; err != nil {
		t.Fatalf("awaitFirstBuild after a successful build: %v", err)
	}
	// Once a build has succeeded, a later failure does not hold up a new call.
	hub.BroadcastBuildError(map[string]any{"ok": false, "message": "later failure"})
	hub.SetBuildState("error", "", 5, nil)
	if err := hub.awaitFirstBuild(context.Background()); err != nil {
		t.Fatalf("awaitFirstBuild after the first success: %v", err)
	}

	first := NewAgentHub("tok", "127.0.0.1:0", 0, 1)
	first.markBuildExpected(true)
	first.SetBuildState("building", "", 0, nil)
	done = make(chan error, 1)
	go func() { done <- first.awaitFirstBuild(context.Background()) }()
	first.BroadcastBuildError(map[string]any{"ok": false, "message": "cannot compile ui/app.go"})
	first.SetBuildState("error", "", 5, []diag.Diagnostic{{Code: "FW-X", Severity: "error", Message: "x"}})
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "cannot compile ui/app.go") || !strings.Contains(err.Error(), "FW-BROWSER-NOT-READY") {
		t.Fatalf("awaitFirstBuild after a failed first build: got %v, want the build error", err)
	}
}

// A call that gives up waiting returns its context's error, not a hang.
func TestAwaitFirstBuildHonoursContext(t *testing.T) {
	hub := NewAgentHub("tok", "127.0.0.1:0", 0, 1)
	hub.markBuildExpected(true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := hub.awaitFirstBuild(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("awaitFirstBuild with a canceled context: got %v", err)
	}
}

// A page that connects while the build fails gets the build-error event at once,
// so the error is in the page whenever the page is opened (#180).
func TestSSEReplaysBuildErrorToANewPage(t *testing.T) {
	hub := NewAgentHub("sse-tok", "127.0.0.1:0", 0, 1)
	hub.markBuildExpected(true)
	hub.SetBuildState("error", "", 5, nil)
	hub.BroadcastBuildError(map[string]any{"ok": false, "message": "the build failed: undefined: Home"})

	ts := httptest.NewServer(http.HandlerFunc(hub.HandleSSE))
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/?token=sse-tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	var event, data string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
		}
		// Every stream opens with the build count; the replay comes right after it.
		if strings.HasPrefix(line, "data: ") && event != "build-count" {
			data = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if event != "build-error" || !strings.Contains(data, "undefined: Home") {
		t.Fatalf("first SSE event after the build count = %q %q, want the build-error replay", event, data)
	}
	if !pollUntil(5*time.Second, 10*time.Millisecond, func() bool {
		hub.mu.RLock()
		defer hub.mu.RUnlock()
		return len(hub.sseClients) == 1
	}) {
		t.Fatal("the SSE client was not registered")
	}
	// A successful build clears the replay, so a page that connects later sees none.
	hub.SetBuildState("ready", "h2", 5, nil)
	hub.mu.RLock()
	cleared := hub.buildErrorJSON == nil && hub.buildErrorMsg == ""
	hub.mu.RUnlock()
	if !cleared {
		t.Fatal("a successful build kept the build error")
	}
}
