package devserver

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestCallAfterNavigateReachesTheNewPage drives a page right after a navigation
// and after a reload, with no wait in between. The server answers slowly, so the
// old document is still connected when the call is made; the call must act on
// the new document.
func TestCallAfterNavigateReachesTheNewPage(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a managed browser; skipped with -short")
	}
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	clicked := make(chan string, 64)
	var loads atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clicked":
			clicked <- r.URL.Query().Get("page")
		case "/page.js":
			// An external script: the dev server's policy blocks inline handlers.
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `document.querySelector("button").onclick = () => fetch("/clicked?page=`+r.URL.Query().Get("page")+`", {keepalive: true});`)
		case "/":
			load := loads.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			page := fmt.Sprintf("%s-%d", r.URL.Query().Get("n"), load)
			if load > 1 {
				select {
				case <-r.Context().Done():
				case <-time.After(300 * time.Millisecond):
				}
			}
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>nav</title></head><body><button>go</button><script src="/page.js?page=`+page+`"></script><script src="/_fw/dev/client.js"></script></body></html>`)
		default:
			http.NotFound(w, r)
		}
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
	if !pollUntil(2*time.Minute, 50*time.Millisecond, func() bool { return hub.pageAnswers(sid) }) {
		t.Fatal("the page never answered state RPCs")
	}
	click := func(step, want string) {
		t.Helper()
		start := time.Now()
		res, err := hub.Drive(ctx, sid, []mcpserver.DriveAction{{Type: "click", Selector: "button"}})
		if err != nil {
			t.Fatalf("%s: drive after %s: %v", step, time.Since(start).Round(time.Millisecond), err)
		}
		requirePassed(t, res)
		select {
		case got := <-clicked:
			if got != want {
				t.Errorf("%s: the click reached page %s, want %s", step, got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the click reached no page", step)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: the drive took %s", step, d.Round(time.Millisecond))
		}
	}
	click("the first page", "-1")
	for i := 2; i <= 6; i++ {
		if err := hub.Navigate(ctx, sid, fmt.Sprintf("/?n=p%d", i)); err != nil {
			t.Fatalf("Navigate: %v", err)
		}
		click(fmt.Sprintf("navigation %d", i), fmt.Sprintf("p%d-%d", i, i))
	}
	if err := hub.Reload(ctx, sid, true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	click("hard reload", "p6-7")

	// A fragment move keeps the document, so nothing reconnects and the call
	// must return without waiting for a new page.
	start := time.Now()
	if err := hub.Navigate(ctx, sid, "/?n=p6#part"); err != nil {
		t.Fatalf("Navigate to a fragment: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("a fragment navigation took %s, want no wait for a new page", d.Round(time.Millisecond))
	}
	click("fragment", "p6-7")

	// Going back restores the previous page. A build that finished meanwhile must
	// still reach it, so it loads again instead of showing the old build.
	if err := hub.Navigate(ctx, sid, "/?n=p7"); err != nil {
		t.Fatalf("Navigate: %v", err)
	}
	click("before going back", "p7-8")
	mb, _ := st.srv.browsers.BySession(sid)
	hub.mu.Lock()
	hub.buildsOK++ // a finished build whose event no open page received
	hub.mu.Unlock()
	if _, err := mb.page.Evaluate(ctx, "history.back()", false); err != nil {
		t.Fatalf("history.back: %v", err)
	}
	if !pollUntil(20*time.Second, 50*time.Millisecond, func() bool { return loads.Load() == 9 }) {
		t.Fatalf("the restored page did not load again after a missed build (%d page loads, want 9)", loads.Load())
	}
}
