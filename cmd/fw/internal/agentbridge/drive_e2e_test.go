package agentbridge_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/drivecases"
)

// writeDriveApp scaffolds the bridge fixture app and adds the devserver's
// trusted-drive page at /drive.html. The script and stylesheet are public files;
// the app server serves the page itself, because fw dev adds the session markers
// its client needs to the app server's HTML, not to public files.
func writeDriveApp(t *testing.T, fw, work string) string {
	t.Helper()
	appDir := writeFixtureApp(t, fw, work)
	fixture := func(name string) []byte {
		raw, err := os.ReadFile(filepath.Join("..", "devserver", "testdata", "drive_fixture", name))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	write := func(path string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"fixture.js", "fixture.css"} {
		write(filepath.Join(appDir, "public", name), fixture(name))
	}
	write(filepath.Join(appDir, "cmd", "server", "drive.go"), []byte("//go:build !js || !wasm\n\npackage main\n\nconst drivePage = "+strconv.Quote(string(fixture("index.html")))+"\n"))
	mainPath := filepath.Join(appDir, "cmd", "server", "main.go")
	main, err := os.ReadFile(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	const root = `mux.Handle("/", `
	if !strings.Contains(string(main), root) {
		t.Fatalf("the fixture server has no %q to add the drive page before", root)
	}
	write(mainPath, []byte(strings.Replace(string(main), root, `mux.HandleFunc("/drive.html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(drivePage))
	})
	`+root, 1)))
	return appDir
}

// TestTrustedDriveOverTheBridge runs the trusted-drive cases through fw_drive
// against `fw dev`, as an agent reaches them: over MCP, on a page the dev server
// serves, reading what the page saw from fw_console.
func TestTrustedDriveOverTheBridge(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs an app in a browser; skipped with -short")
	}
	browser := cdp.FindBrowser()
	if browser == "" {
		if os.Getenv("FW_REQUIRE_BROWSER") == "1" {
			t.Fatal("FW_REQUIRE_BROWSER=1 but no Chrome, Chromium or Edge was found (set FW_CHROME)")
		}
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	f := startDevFixtureWith(t, browser, writeDriveApp)
	s := &session{c: &httpClient{info: f.info}, calls: map[string]int{}}
	var lease struct {
		LeaseID string `json:"leaseId"`
	}
	s.ok(t, "fw_lease_acquire", map[string]any{"holder": "drive-e2e", "reason": "test", "ttlSec": 300}, &lease)
	s.lease = lease.LeaseID
	defer s.call(t, "fw_lease_release", nil)
	t.Run("on a framework app", func(t *testing.T) { testDriveOnAnApp(t, s) })

	for i, c := range drivecases.Cases() {
		t.Run(c.Name, func(t *testing.T) {
			// A fresh tab per case, set up by its query. fw_browser_open returns
			// once the page's dev client has connected; fw_navigate does not wait,
			// and a command sent while a page is being replaced can be lost.
			tag := fmt.Sprintf("case%d", i)
			query := url.Values{"report": {tag}}
			if c.Backdrop {
				query.Set("backdrop", "1")
			}
			if c.Moves {
				query.Set("moves", "1")
			}
			if c.IME != "" {
				query.Set("ime", c.IME)
			}
			var opened struct {
				SessionID string `json:"sessionId"`
			}
			s.ok(t, "fw_browser_open", map[string]any{"url": "/drive.html?" + query.Encode(), "viewport": map[string]any{"width": 800, "height": 600}}, &opened)
			s.sid = opened.SessionID
			defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})
			// The script reports once when it has run.
			latestReport(t, s, tag, func(drivecases.Observed) []string { return nil })

			var res drivecases.Result
			s.ok(t, "fw_drive", map[string]any{"actions": c.Actions}, &res)
			for _, bad := range c.CheckResult(res) {
				t.Error(bad)
			}
			latestReport(t, s, tag, c.CheckPage)
		})
	}
}

// testDriveOnAnApp drives a page the framework rendered: an h.Input whose
// beforeinput handler rejects digits and an animated list reordered by a drag.
func testDriveOnAnApp(t *testing.T, s *session) {
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"url": "/input", "viewport": map[string]any{"width": 800, "height": 600}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})
	want := func(key, value string) {
		t.Helper()
		s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": key, "value": value}, nil)
	}
	want("order", "A,B,C")
	s.drive(t, map[string]any{"type": "type", "selector": "#nodigit", "text": "a1b2c", "perKey": true})
	want("letters", "abc")
	s.drive(t, map[string]any{"type": "assertText", "selector": "#nodigit", "text": "abc"})
	// Dropped on the last row's middle, the first row moves to the end.
	s.drive(t, map[string]any{"type": "drag", "selector": "#rowA", "toSelector": "#rowC", "steps": 6})
	want("order", "B,C,A")
}

// latestReport waits until the fixture's newest report for tag passes check.
// The page reports shortly after its events, so the first reads may be old.
func latestReport(t *testing.T, s *session, tag string, check func(drivecases.Observed) []string) {
	t.Helper()
	prefix := "fixture:" + tag + ":"
	deadline := time.Now().Add(10 * time.Second)
	for {
		bad := []string{"the page reported nothing"}
		entries := s.console(t, map[string]any{"limit": 500}).Entries
		for i := len(entries) - 1; i >= 0; i-- {
			raw, ok := strings.CutPrefix(entries[i].Text, prefix)
			if !ok {
				continue
			}
			var seen drivecases.Observed
			if err := json.Unmarshal([]byte(raw), &seen); err != nil {
				t.Fatalf("fixture report: %v in %.300s", err, raw)
			}
			bad = check(seen)
			break
		}
		if len(bad) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Error(strings.Join(bad, "\n"))
			return
		}
		<-time.After(100 * time.Millisecond)
	}
}
