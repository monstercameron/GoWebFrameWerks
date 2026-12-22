package devserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// issue195Main is a Wasm app with one button whose click handler reads a signal
// with Get(nil), which is the bug in issue #195. The handler is not a reactive
// closure, so nil is the natural argument there.
const issue195Main = `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func main() {
	mux := router.New()
	mux.HandleIndex(func(ctx context.Context, _ *router.Context) h.Node {
		draft := rx.New("draft")
		return h.Div(
			h.Button(
				h.Click(func() {
					_ = draft.Get(nil)
				}),
				h.T("Boom"),
			),
		)
	})
	println("overlay fixture ready")
	_ = app.New(mux).Mount("#app")
}
`

const issue195HTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>overlay fixture</title></head>
<body><div id="app"></div>
<script src="/_fw/dev/client.js"></script>
<script src="/wasm_exec.js"></script>
<script src="/boot.js"></script></body></html>`

// buildIssue195Wasm builds the fixture against this checkout. tags is passed to
// go build as -tags when it is not empty.
func buildIssue195Wasm(t *testing.T, tags string) []byte {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found: cannot build the Wasm fixture")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	gomod := "module fixture\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v0.0.0\n\nreplace github.com/monstercameron/GoWebFrameWerks => " + root + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(issue195Main), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"build"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, "-o", filepath.Join(dir, "main.wasm"), ".")
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=-mod=mod", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the Wasm fixture (tags %q) failed: %v\n%s", tags, err, out)
	}
	wasm, err := os.ReadFile(filepath.Join(dir, "main.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	return wasm
}

// issue195WasmExec returns the toolchain's wasm_exec.js.
func issue195WasmExec(t *testing.T) []byte {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found")
	}
	out, err := exec.Command(goBin, "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("go env GOROOT: %v", err)
	}
	root := strings.TrimSpace(string(out))
	for _, rel := range []string{"lib/wasm/wasm_exec.js", "misc/wasm/wasm_exec.js"} {
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return b
		}
	}
	t.Skip("wasm_exec.js not found in GOROOT")
	return nil
}

// newIssue195Server serves the fixture page, its Wasm loader and the program.
func newIssue195Server(t *testing.T, wasm, wasmExec []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; object-src 'none'")
		_, _ = io.WriteString(w, issue195HTML)
	})
	mux.HandleFunc("/wasm_exec.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(wasmExec)
	})
	mux.HandleFunc("/boot.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, `const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`)
	})
	mux.HandleFunc("/main.wasm", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/wasm")
		_, _ = w.Write(wasm)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestDevOverlayShowsRecoveredHandlerPanic covers issue #195 in a managed
// browser. A click handler that panics in a dev build must show its FW code and
// hint in the dev overlay, not only on the console. A production build must
// carry none of the overlay.
func TestDevOverlayShowsRecoveredHandlerPanic(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	wasmExec := issue195WasmExec(t)
	devWasm := buildIssue195Wasm(t, "fwdev")
	up := newIssue195Server(t, devWasm, wasmExec)
	ss := startFixtureDevServer(t, up.URL)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "overlay-test", "reason": "test", "ttlSec": 300}))
	leaseID, _ := lease["leaseId"].(string)
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID, "url": "/", "viewport": map[string]any{"width": 800, "height": 600}}))
	sid, _ := open["sessionId"].(string)
	t.Cleanup(func() { ss.tool(t, "fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": sid}) })
	mb, ok := ss.srv.hub.browsers.BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %s", sid)
	}

	waitConsoleMatch(t, ss, sid, map[string]any{"contains": "overlay fixture ready"})
	if before := evalIssue195(t, mb.CDP(), `document.getElementById("fw-dev-runtime-overlay") === null`); string(before) != "true" {
		t.Fatalf("overlay shown before any panic: %s", before)
	}
	drive := dataOf(t, ss.tool(t, "fw_drive", map[string]any{"leaseId": leaseID, "sessionId": sid, "actions": []any{
		map[string]any{"type": "click", "selector": "#app button"},
		map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#fw-dev-runtime-overlay", "timeoutMs": 20000},
	}}))
	if drive["passed"] != true {
		t.Fatalf("drive = %v, want the overlay to appear after the click", drive)
	}

	var text string
	if err := json.Unmarshal(evalIssue195(t, mb.CDP(), `document.getElementById("fw-dev-runtime-overlay").textContent`), &text); err != nil {
		t.Fatalf("overlay text: %v", err)
	}
	for _, want := range []string{"[FW-RX-STALE-TRACK]", "Signal.Get called with nil or escaped", "Peek()"} {
		if !strings.Contains(text, want) {
			t.Errorf("overlay text %q does not contain %q", text, want)
		}
	}
	if role := evalIssue195(t, mb.CDP(), `document.getElementById("fw-dev-runtime-overlay").querySelector("[role=alertdialog]") !== null`); string(role) != "true" {
		t.Errorf("overlay has no alertdialog role: %s", role)
	}

	t.Run("production build carries no overlay", func(t *testing.T) {
		prodWasm := buildIssue195Wasm(t, "")
		if bytes.Contains(prodWasm, []byte("fw-dev-runtime-overlay")) {
			t.Error("a production build contains the dev runtime overlay")
		}
		if !bytes.Contains(devWasm, []byte("fw-dev-runtime-overlay")) {
			t.Error("the dev build does not contain the overlay, so the production check proves nothing")
		}
	})
}

// evalIssue195 runs a script in the managed page and returns its JSON value.
func evalIssue195(t *testing.T, page *cdp.Session, script string) json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ev, err := page.Evaluate(ctx, script, false)
	if err != nil || ev.Exception != "" {
		t.Fatalf("evaluate %q: %v %s", script, err, ev.Exception)
	}
	return ev.Value
}
