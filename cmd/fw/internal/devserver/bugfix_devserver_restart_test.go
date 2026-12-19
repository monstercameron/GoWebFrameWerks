package devserver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// bugfixDevRestartServer starts an upstream that answers every request with body.
// The returned close func is idempotent, so a swap can stop the server and Cleanup can close it again.
func bugfixDevRestartServer(t *testing.T, body string) (*httptest.Server, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))
	var once sync.Once
	closeFn := func() { once.Do(srv.Close) }
	t.Cleanup(closeFn)
	return srv, closeFn
}

func bugfixDevRestartAddr(srv *httptest.Server) string {
	return strings.TrimPrefix(srv.URL, "http://")
}

// bugfixDevRestartFetch GETs u and returns the body. It reports any non-200 status or fallback-shell body
// through t.Errorf, so it is safe to call from a helper goroutine.
func bugfixDevRestartFetch(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Errorf("GET %s: %v", u, err)
		return ""
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Errorf("read body of GET %s: %v", u, err)
		return ""
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d (body %q)", resp.StatusCode, http.StatusOK, b)
	}
	if strings.Contains(string(b), "GoWebFrameWerks Dev") {
		t.Errorf("got the fallback shell during a restart")
	}
	return string(b)
}

// TestBugfixDevRestartServesThroughSwap covers the restart window: requests keep
// reaching the old server until the new one is ready, and reach the new server after the swap.
func TestBugfixDevRestartServesThroughSwap(t *testing.T) {
	oldSrv, closeOld := bugfixDevRestartServer(t, "old")
	newSrv, _ := bugfixDevRestartServer(t, "new")

	oldBin := filepath.Join(t.TempDir(), "old-server.bin")
	if err := os.WriteFile(oldBin, []byte("old"), 0o600); err != nil {
		t.Fatalf("write old bin: %v", err)
	}
	oldStopped := make(chan struct{})
	u := newUpstreamManager(t.TempDir(), "")
	u.cur = upstreamProc{addr: bugfixDevRestartAddr(oldSrv), bin: oldBin, stop: func() {
		closeOld()
		close(oldStopped)
	}}
	front := httptest.NewServer(newAppProxyHandler(u.TargetURL, u.Starting, "", "", "", "tok", "localhost", true, false, ""))
	t.Cleanup(front.Close)

	const before, during = 10, 90
	progress := make(chan struct{})
	bodies := make(chan string, before+during)
	go func() {
		for i := 0; i < before+during; i++ {
			bodies <- bugfixDevRestartFetch(t, front.URL+"/")
			if i == before-1 {
				close(progress)
			}
		}
		close(bodies)
	}()

	<-progress
	next := upstreamProc{addr: bugfixDevRestartAddr(newSrv)}
	if err := u.activate(context.Background(), next, func(context.Context, string) bool { return true }); err != nil {
		t.Fatalf("activate: %v", err)
	}

	var old, fresh int
	for b := range bodies {
		switch b {
		case "old":
			old++
		case "new":
			fresh++
		default:
			t.Errorf("body = %q, want old or new", b)
		}
	}
	if old < before {
		t.Errorf("old responses = %d, want at least %d", old, before)
	}
	if got := bugfixDevRestartFetch(t, front.URL+"/"); got != "new" {
		t.Errorf("after swap body = %q, want %q", got, "new")
	}
	if got := u.TargetURL(); got != "http://"+bugfixDevRestartAddr(newSrv) {
		t.Errorf("TargetURL() = %q, want the new server", got)
	}
	<-oldStopped
	if _, err := os.Stat(oldBin); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old binary still present after swap: %v", err)
	}
}

// TestBugfixDevRestartFirstStartWaitsForUpstream covers the first start: a request
// that arrives while a managed upstream is starting waits for it rather than getting the shell.
func TestBugfixDevRestartFirstStartWaitsForUpstream(t *testing.T) {
	newSrv, _ := bugfixDevRestartServer(t, "new")

	u := newUpstreamManager(t.TempDir(), "")
	u.mu.Lock()
	u.restarting = true
	u.mu.Unlock()
	if !u.Starting() {
		t.Fatalf("Starting() = false, want true while the first start is in flight")
	}

	front := httptest.NewServer(newAppProxyHandler(u.TargetURL, u.Starting, "", "", "", "tok", "localhost", true, false, ""))
	t.Cleanup(front.Close)

	release := make(chan struct{})
	ready := func(ctx context.Context, addr string) bool {
		select {
		case <-release:
			return true
		case <-ctx.Done():
			return false
		}
	}

	got := make(chan string, 1)
	go func() { got <- bugfixDevRestartFetch(t, front.URL+"/") }()

	activated := make(chan error, 1)
	go func() {
		activated <- u.activate(context.Background(), upstreamProc{addr: bugfixDevRestartAddr(newSrv)}, ready)
	}()
	close(release)

	if err := <-activated; err != nil {
		t.Fatalf("activate: %v", err)
	}
	if body := <-got; body != "new" {
		t.Fatalf("first-start body = %q, want %q", body, "new")
	}
}

// TestBugfixDevRestartFailedReadyKeepsOldServing covers a new server that never becomes ready:
// the old server keeps serving, and the new process is torn down.
func TestBugfixDevRestartFailedReadyKeepsOldServing(t *testing.T) {
	oldSrv, _ := bugfixDevRestartServer(t, "old")
	newSrv, closeNew := bugfixDevRestartServer(t, "new")
	closeNew()

	oldStopped := make(chan struct{}, 1)
	u := newUpstreamManager(t.TempDir(), "")
	u.cur = upstreamProc{addr: bugfixDevRestartAddr(oldSrv), stop: func() { oldStopped <- struct{}{} }}

	nextBin := filepath.Join(t.TempDir(), "next-server.bin")
	if err := os.WriteFile(nextBin, []byte("next"), 0o600); err != nil {
		t.Fatalf("write next bin: %v", err)
	}
	nextStopped := make(chan struct{}, 1)
	next := upstreamProc{addr: bugfixDevRestartAddr(newSrv), bin: nextBin, stop: func() { nextStopped <- struct{}{} }}

	err := u.activate(context.Background(), next, func(context.Context, string) bool { return false })
	if err == nil {
		t.Fatalf("activate error = nil, want a not-ready error")
	}
	if got := u.TargetURL(); got != "http://"+bugfixDevRestartAddr(oldSrv) {
		t.Fatalf("TargetURL() = %q, want the old server to keep serving", got)
	}
	if body := bugfixDevRestartFetch(t, "http://"+bugfixDevRestartAddr(oldSrv)+"/"); body != "old" {
		t.Fatalf("body = %q, want %q", body, "old")
	}
	select {
	case <-nextStopped:
	default:
		t.Fatalf("the not-ready process was not torn down")
	}
	if _, statErr := os.Stat(nextBin); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("not-ready binary still present: %v", statErr)
	}
	select {
	case <-oldStopped:
		t.Fatalf("the old process was stopped although the new one never became ready")
	default:
	}
}

// TestBugfixDevRestartStoppedManagerRefusesSwap covers shutdown racing a restart: after Stop, a
// ready replacement is torn down instead of being installed.
func TestBugfixDevRestartStoppedManagerRefusesSwap(t *testing.T) {
	newSrv, _ := bugfixDevRestartServer(t, "new")
	u := newUpstreamManager(t.TempDir(), "")
	u.Stop()

	nextStopped := make(chan struct{}, 1)
	next := upstreamProc{addr: bugfixDevRestartAddr(newSrv), stop: func() { nextStopped <- struct{}{} }}
	if err := u.activate(context.Background(), next, func(context.Context, string) bool { return true }); err == nil {
		t.Fatalf("activate after Stop error = nil, want an error")
	}
	if got := u.TargetURL(); got != "" {
		t.Fatalf("TargetURL() = %q, want empty after Stop", got)
	}
	select {
	case <-nextStopped:
	default:
		t.Fatalf("replacement started after Stop was not torn down")
	}
}
