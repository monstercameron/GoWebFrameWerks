package agentbridge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// writeModalApp scaffolds an app with `fw new` and replaces its sources with the
// ModalDialog fixture in testdata/modal.
func writeModalApp(t *testing.T, fw, work string) string {
	t.Helper()
	return scaffoldFixture(t, fw, work, "modal", "ui/app.go", "ui/focus_wasm.go", "ui/focus_native.go", "server/main.go")
}

// scaffoldFixture scaffolds an app with `fw new` in work, copies the named
// files of testdata/<fixture> over it (server/main.go becomes cmd/server/main.go)
// and points the module at this checkout. It returns the app directory.
func scaffoldFixture(t *testing.T, fw, work, fixture string, files ...string) string {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	run(t, work, fw, "new", "app")
	appDir := filepath.Join(work, "app")
	for _, from := range files {
		to := from
		if from == "server/main.go" {
			to = "cmd/server/main.go"
		}
		raw, err := os.ReadFile(filepath.Join("testdata", fixture, filepath.FromSlash(from)))
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(appDir, filepath.FromSlash(to))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(t, appDir, "go", "mod", "edit", "-replace=github.com/monstercameron/GoWebFrameWerks="+repo)
	run(t, appDir, "go", "mod", "tidy")
	pinDevAddr(t, filepath.Join(appDir, "fw.json"), "127.0.0.1:0")
	return appDir
}

// TestModalDialogInManagedBrowser runs the ModalDialog fixture under `fw dev` in
// a managed browser. It proves the signal drives showModal and close, that Escape,
// a form with method="dialog" and ref.Close() write the signal back, that focus
// returns to the opener, that a rapid flip leaves the dialog open, that a dialog
// unmounted while open sets its signal to false without a console error, and that
// an initially open dialog opens after hydration.
func TestModalDialogInManagedBrowser(t *testing.T) {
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
	f := startDevFixtureWith(t, browser, writeModalApp)
	f.info.MCPURL = "http://" + f.info.Addr + "/_fw/mcp"
	s := &session{c: &httpClient{info: f.info}, calls: map[string]int{}}
	var lease struct {
		LeaseID string `json:"leaseId"`
	}
	s.ok(t, "fw_lease_acquire", map[string]any{"holder": "modal-proof", "reason": "test", "ttlSec": 300}, &lease)
	s.lease = lease.LeaseID
	defer s.call(t, "fw_lease_release", nil)
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"viewport": map[string]any{"width": 800, "height": 600}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})

	signal := func(key string, value any) {
		t.Helper()
		s.ok(t, "fw_wait_for", map[string]any{"condition": "signalEquals", "key": key, "value": value}, nil)
	}
	visible := func(selector string) {
		t.Helper()
		s.ok(t, "fw_wait_for", map[string]any{"condition": "selectorVisible", "selector": selector}, nil)
	}

	// An initially open dialog opens after mount and hydration.
	visible("#boot")
	signal("bootOpen", true)
	s.drive(t, map[string]any{"type": "key", "key": "Escape"})
	signal("bootOpen", false)

	// The dialog is mounted by the client, after hydration, so the unmount
	// below exercises a dialog the client created.
	s.drive(t, map[string]any{"type": "click", "selector": "#mount"})
	signal("hostOpen", true)

	// Escape writes false back; focus returns to the opener.
	s.drive(t, map[string]any{"type": "click", "selector": "#open"})
	visible("#dlg")
	signal("open", true)
	s.drive(t, map[string]any{"type": "key", "key": "Escape"})
	signal("open", false)
	signal("activeAfterClose", "open")

	// Rapid toggling inside the dialog leaves it open and shown.
	s.drive(t, map[string]any{"type": "click", "selector": "#open"})
	visible("#dlg")
	s.drive(t, map[string]any{"type": "click", "selector": "#flip"}, map[string]any{"type": "click", "selector": "#flip"})
	signal("flips", 2)
	visible("#dlg")
	signal("open", true)

	// A form with method="dialog" closes it and writes false back.
	s.drive(t, map[string]any{"type": "click", "selector": "#submit"})
	signal("open", false)

	// ref.Close() writes false back through the close event.
	s.drive(t, map[string]any{"type": "click", "selector": "#open"})
	visible("#dlg")
	s.drive(t, map[string]any{"type": "click", "selector": "#closeref"})
	signal("open", false)

	// Unmounting the dialog while it is open closes it and clears the signal.
	s.drive(t, map[string]any{"type": "click", "selector": "#open"})
	visible("#dlg")
	s.drive(t, map[string]any{"type": "click", "selector": "#unmount"})
	signal("hostOpen", false)
	signal("open", false)

	for _, e := range s.console(t, map[string]any{"level": "error"}).Entries {
		if strings.HasPrefix(e.Code, "FW-") || e.Source == "framework" {
			t.Errorf("fw_console reports %s: %s", e.Code, e.Text)
		}
	}
}
