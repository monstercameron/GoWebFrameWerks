package devserver

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

// fixtureSecrets are values the tests send in a header, a query parameter and
// a body. None may appear in any tool output.
var fixtureSecrets = []string{"HEADERSECRET1", "HEADERSECRET2", "QUERYSECRET", "BODYSECRET", "COOKIESECRET", "RESPSECRET"}

const fixtureHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>telemetry fixture</title>
</head>
<body><h1 id="title">Fixture</h1><div id="box" style="width:120px;height:40px;background:#c00">box</div>
<script src="/_fw/dev/client.js"></script>
<script src="/fixture.js"></script></body></html>`

const fixtureJS = `console.log("fixture loaded");
window.__FW_DEVTOOLS__ = { signals: function () { return [{ key: "count", value: 3 }]; } };
`

const goFixtureSource = `package main

func main() {
	println("go says hello")
	panic("boom from go fixture")
}
`

// buildGoFixture compiles a Go program that prints and then panics to a Wasm
// file, and returns it with the toolchain's wasm_exec.js. It skips the test
// when the toolchain cannot do that.
func buildGoFixture(t *testing.T) (wasm, wasmExec []byte) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found: cannot build the Wasm fixture")
	}
	out, err := exec.Command(goBin, "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("go env GOROOT: %v", err)
	}
	root := strings.TrimSpace(string(out))
	var exec0 []byte
	for _, rel := range []string{"lib/wasm/wasm_exec.js", "misc/wasm/wasm_exec.js"} {
		if exec0, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			break
		}
	}
	if exec0 == nil {
		t.Skip("wasm_exec.js not found in GOROOT")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(goFixtureSource), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(goBin, "build", "-o", filepath.Join(dir, "main.wasm"), ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOFLAGS=-mod=mod")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("building the Wasm fixture failed: %v\n%s", err, b)
	}
	wasm, err = os.ReadFile(filepath.Join(dir, "main.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	return wasm, exec0
}

// telemetryFixture is an app server the dev server proxies to. It has a Go
// Wasm program that panics, a script, and RPC endpoints, and it records what
// it received so tests can prove a secret really was sent.
type telemetryFixture struct {
	srv     *httptest.Server
	mu      sync.Mutex
	gotAuth string
	gotKey  string
	gotBody string
	gotQ    string
	release chan struct{}
	started chan struct{}
}

func newTelemetryFixture(t *testing.T, wasm, wasmExec []byte) *telemetryFixture {
	t.Helper()
	f := &telemetryFixture{release: make(chan struct{}), started: make(chan struct{}, 4)}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; object-src 'none'")
		_, _ = io.WriteString(w, fixtureHTML)
	})
	mux.HandleFunc("/fixture.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, fixtureJS)
	})
	mux.HandleFunc("/wasm_exec.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(wasmExec)
	})
	mux.HandleFunc("/boot.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, `const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`)
	})
	mux.HandleFunc("/main.wasm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/wasm")
		_, _ = w.Write(wasm)
	})
	mux.HandleFunc("/_fw/rpc/Cart.Add", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.gotAuth, f.gotKey, f.gotBody, f.gotQ = r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), string(body), r.URL.RawQuery
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "COOKIESECRET", HttpOnly: true})
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"status":403,"code":"FW-RPC-FORBIDDEN","message":"csrf token rejected","apiKey":"RESPSECRET"}`)
	})
	mux.HandleFunc("/api/ok", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/api/slow", func(w http.ResponseWriter, r *http.Request) {
		f.started <- struct{}{}
		select {
		case <-f.release:
		case <-r.Context().Done():
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"slow":true}`)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *telemetryFixture) received() (auth, key, body, query string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gotAuth, f.gotKey, f.gotBody, f.gotQ
}

// startFixtureDevServer starts a dev server whose application is the fixture.
func startFixtureDevServer(t *testing.T, upstream string) *startedServer {
	t.Helper()
	dir := t.TempDir()
	root := t.TempDir()
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: dir, Config: cfg, BrowserProfileRoot: root, UpstreamAddr: upstream})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ss := &startedServer{srv: srv, dir: dir, root: root, cancel: cancel, done: make(chan error, 1)}
	go func() { ss.done <- srv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ss.done:
		case <-time.After(stopLimit):
			t.Errorf("dev server did not stop within %v of cancel", stopLimit)
		}
	})
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		if raw, err := os.ReadFile(filepath.Join(dir, ".fw", "dev.json")); err == nil && json.Unmarshal(raw, &ss.info) == nil && ss.info.Port > 0 {
			return ss
		}
		select {
		case <-deadline:
			t.Fatalf("dev.json was not written")
		case <-tick.C:
		}
	}
}

// toolText returns the whole tool result as text, so tests can search it for secrets.
func toolText(env map[string]any) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func assertNoSecrets(t *testing.T, label, text string) {
	t.Helper()
	for _, s := range fixtureSecrets {
		if strings.Contains(text, s) {
			t.Errorf("%s contains the secret %q:\n%s", label, s, text)
		}
	}
}

func entriesOf(t *testing.T, env map[string]any) []map[string]any {
	t.Helper()
	data := dataOf(t, env)
	raw, _ := data["entries"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, e := range raw {
		m, _ := e.(map[string]any)
		out = append(out, m)
	}
	return out
}

func findEntry(entries []map[string]any, pred func(map[string]any) bool) map[string]any {
	for _, e := range entries {
		if pred(e) {
			return e
		}
	}
	return nil
}

func evalOK(t *testing.T, s *cdp.Session, expr string, await bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ev, err := s.Evaluate(ctx, expr, await)
	if err != nil {
		t.Fatalf("evaluate %q: %v", expr, err)
	}
	if ev.Exception != "" {
		t.Fatalf("evaluate %q threw: %s", expr, ev.Exception)
	}
}

// loadGoFixture runs the Go Wasm program that prints and panics.
func loadGoFixture(t *testing.T, page *cdp.Session) {
	t.Helper()
	evalOK(t, page, `(() => {
  for (const src of ["/wasm_exec.js", "/boot.js"]) {
    const s = document.createElement("script"); s.src = src; s.async = false; document.head.appendChild(s);
  }
})()`, false)
}

// fireConsoleCases makes the page raise an uncaught error, a rejected promise,
// an FW-* warning and a CSP violation.
func fireConsoleCases(t *testing.T, page *cdp.Session) {
	t.Helper()
	evalOK(t, page, `setTimeout(() => { throw new Error("uncaught on purpose"); }, 0);
setTimeout(() => { Promise.reject(new Error("rejected on purpose")); }, 0);
console.warn("FW-APP-BLOCKING-HANDLER: simulated framework warning");
const inline = document.createElement("script"); inline.textContent = "window.injected = 1"; document.head.appendChild(inline);`, false)
}

// fireSecretRPC sends an RPC with a secret in a header, the query and the body
// and a plain request, and checks the fixture really received the secrets.
func fireSecretRPC(t *testing.T, page *cdp.Session, fx *telemetryFixture) {
	t.Helper()
	evalOK(t, page, `fetch("/_fw/rpc/Cart.Add?token=QUERYSECRET&page=2", {
  method: "POST",
  headers: { "Authorization": "Bearer HEADERSECRET1", "X-Api-Key": "HEADERSECRET2", "Content-Type": "application/json" },
  body: JSON.stringify({ password: "BODYSECRET", qty: 1 })
}).then((r) => r.status)`, true)
	evalOK(t, page, `fetch("/api/ok").then((r) => r.status)`, true)
	auth, key, body, query := fx.received()
	if auth != "Bearer HEADERSECRET1" || key != "HEADERSECRET2" || !strings.Contains(body, "BODYSECRET") || !strings.Contains(query, "QUERYSECRET") {
		t.Fatalf("the fixture did not receive the secrets (auth=%q key=%q body=%q query=%q): the test proves nothing", auth, key, body, query)
	}
}

// consoleChecks are the entries every capture must show after the Go panic,
// fireConsoleCases and the fixture's own output.
func consoleChecks() []struct {
	name string
	pred func(map[string]any) bool
} {
	return []struct {
		name string
		pred func(map[string]any) bool
	}{
		{"go println", func(e map[string]any) bool { return e["source"] == "go" && e["text"] == "go says hello" }},
		{"go panic", func(e map[string]any) bool {
			s, _ := e["text"].(string)
			return e["source"] == "go" && e["level"] == "error" && strings.HasPrefix(s, "panic: boom from go fixture")
		}},
		{"csp violation", func(e map[string]any) bool { return e["source"] == "csp" && e["level"] == "error" }},
		{"uncaught error", func(e map[string]any) bool {
			s, _ := e["text"].(string)
			return e["source"] == "js" && e["kind"] == "exception" && strings.Contains(s, "uncaught on purpose")
		}},
		{"rejected promise", func(e map[string]any) bool {
			s, _ := e["text"].(string)
			return e["source"] == "js" && e["kind"] == "rejection" && strings.Contains(s, "rejected on purpose")
		}},
		{"framework warning", func(e map[string]any) bool {
			return e["source"] == "framework" && e["code"] == "FW-APP-BLOCKING-HANDLER" && e["level"] == "warn"
		}},
	}
}

// waitConsoleMatch blocks in fw_wait_for until the console has an entry.
func waitConsoleMatch(t *testing.T, ss *startedServer, sid string, args map[string]any) map[string]any {
	t.Helper()
	call := map[string]any{"sessionId": sid, "condition": "consoleMatch", "timeoutMs": 20000}
	for k, v := range args {
		call[k] = v
	}
	return dataOf(t, ss.tool(t, "fw_wait_for", call))
}

// TestTelemetryManagedBrowser drives fw_console, fw_network, fw_wait_for and
// fw_screenshot against a managed browser: a real Go Wasm panic, a CSP
// violation, an uncaught error, a rejected promise and an FW-* warning in the
// console, a 403 RPC with secrets in the header, query and body, waits that
// hold and that time out, and the SSE alerts.
func TestTelemetryManagedBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	wasm, wasmExec := buildGoFixture(t)
	fx := newTelemetryFixture(t, wasm, wasmExec)
	ss := startFixtureDevServer(t, fx.srv.URL)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "telemetry-test", "reason": "test", "ttlSec": 300}))
	leaseID, _ := lease["leaseId"].(string)

	// Watch the dev event stream before anything happens.
	sse := openSSE(t, ss)

	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID, "url": "/", "viewport": map[string]any{"width": 800, "height": 600}}))
	sid, _ := open["sessionId"].(string)
	pid := int(open["pid"].(float64))
	t.Cleanup(func() { ss.tool(t, "fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": sid}) })
	mb, ok := ss.srv.hub.browsers.BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %s", sid)
	}
	page := mb.CDP()

	// The page loaded before any tool was called; its first console line is there.
	if e := findEntry(entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid})), func(e map[string]any) bool {
		return e["text"] == "fixture loaded"
	}); e == nil {
		t.Errorf("the console line logged while the page loaded is missing: capture must start before navigation")
	}

	loadGoFixture(t, page)
	fireConsoleCases(t, page)

	t.Run("console sources", func(t *testing.T) {
		wait := waitConsoleMatch(t, ss, sid, map[string]any{"contains": "boom from go fixture"})
		if wait["matched"] != true || wait["source"] != "cdp" {
			t.Fatalf("fw_wait_for consoleMatch = %v, want matched through cdp", wait)
		}
		waitConsoleMatch(t, ss, sid, map[string]any{"source": "csp"})
		waitConsoleMatch(t, ss, sid, map[string]any{"contains": "rejected on purpose"})
		entries := entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid}))
		res := dataOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid}))
		if res["source"] != "cdp" {
			t.Errorf("result source = %v, want cdp", res["source"])
		}
		checks := consoleChecks()
		for _, c := range checks {
			e := findEntry(entries, c.pred)
			if e == nil {
				t.Errorf("fw_console has no %s entry; entries:\n%s", c.name, toolText(map[string]any{"entries": entries}))
				continue
			}
			if e["seq"] == nil || e["time"] == nil {
				t.Errorf("%s entry %v lacks seq or time", c.name, e)
			}
		}
		if p := findEntry(entries, checks[1].pred); p != nil {
			if p["level"] != "error" {
				t.Errorf("go panic level = %v, want error", p["level"])
			}
		}
		for _, e := range entries {
			if u, _ := e["url"].(string); e["source"] == "go" && strings.HasSuffix(u, "/_fw/dev/client.js") {
				t.Errorf("entry points at the dev client's console wrapper, not the code that logged: %v", e["text"])
			}
		}
		// since and level filters.
		last, _ := res["lastSeq"].(float64)
		for _, e := range entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid, "since": last})) {
			if seq, _ := e["seq"].(float64); seq <= last {
				t.Errorf("fw_console since %v returned the older entry %v", last, e)
			}
		}
		for _, e := range entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid, "level": "error"})) {
			if e["level"] != "error" {
				t.Errorf("level=error returned a %v entry", e["level"])
			}
		}
		for _, e := range entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid, "source": "csp"})) {
			if e["source"] != "csp" {
				t.Errorf("source=csp returned a %v entry", e["source"])
			}
		}
	})

	t.Run("sse alerts", func(t *testing.T) {
		// The go panic, the uncaught error, the rejection and the CSP violation were
		// broadcast as they happened, in a compact payload.
		for _, name := range []string{"csp-violation", "uncaught-exception", "console-error"} {
			ev := sse.wait(t, name, 10*time.Second, func(p map[string]any) bool { return p["sessionId"] == sid })
			if ev == nil {
				t.Errorf("no %s event for session %s on the dev event stream", name, sid)
				continue
			}
			if ev["browserId"] == nil || ev["text"] == nil || ev["seq"] == nil {
				t.Errorf("%s payload = %v, want browserId, seq and text", name, ev)
			}
			if len(toolText(ev)) > 700 {
				t.Errorf("%s payload is %d bytes, want a compact one", name, len(toolText(ev)))
			}
		}
	})

	t.Run("network", func(t *testing.T) {
		fireSecretRPC(t, page, fx)

		var all []string
		for _, args := range []map[string]any{
			{"sessionId": sid},
			{"sessionId": sid, "includeHeaders": true},
			{"sessionId": sid, "includeBodies": true},
			{"sessionId": sid, "includeHeaders": true, "includeBodies": true, "filter": "Cart"},
		} {
			env := ss.tool(t, "fw_network", args)
			all = append(all, toolText(env))
		}
		assertNoSecrets(t, "fw_network output", strings.Join(all, "\n"))

		env := ss.tool(t, "fw_network", map[string]any{"sessionId": sid, "filter": "Cart.Add", "includeHeaders": true, "includeBodies": true})
		entries := entriesOf(t, env)
		if len(entries) != 1 {
			t.Fatalf("fw_network filter Cart.Add = %d entries, want 1: %s", len(entries), toolText(env))
		}
		e := entries[0]
		if e["rpc"] != "Cart.Add" || e["status"] != float64(403) || e["code"] != "FW-RPC-FORBIDDEN" || e["method"] != "POST" {
			t.Errorf("entry = %v, want a POST to rpc Cart.Add, status 403, code FW-RPC-FORBIDDEN", e)
		}
		if u, _ := e["url"].(string); !strings.Contains(u, "page=2") || !strings.Contains(u, "token=%5BREDACTED%5D") && !strings.Contains(u, "token="+telemetry.Redacted) {
			t.Errorf("url = %q, want page kept and token redacted", u)
		}
		reqH, _ := e["requestHeaders"].(map[string]any)
		if reqH["Authorization"] != telemetry.Redacted && reqH["authorization"] != telemetry.Redacted {
			t.Errorf("request headers = %v, want Authorization redacted", reqH)
		}
		if rb, _ := e["responseBody"].(string); !strings.Contains(rb, "FW-RPC-FORBIDDEN") {
			t.Errorf("response body = %q, want it kept (redacted) with includeBodies", rb)
		}
		if res := dataOf(t, env); res["source"] != "cdp" {
			t.Errorf("source = %v, want cdp", res["source"])
		}
		// Default read: no headers and no bodies.
		plain := entriesOf(t, ss.tool(t, "fw_network", map[string]any{"sessionId": sid, "filter": "Cart.Add"}))[0]
		if plain["requestHeaders"] != nil || plain["responseBody"] != nil || plain["requestBody"] != nil {
			t.Errorf("default read has headers or bodies: %v", plain)
		}
		failed := entriesOf(t, ss.tool(t, "fw_network", map[string]any{"sessionId": sid, "failed": true}))
		if findEntry(failed, func(e map[string]any) bool { return e["rpc"] == "Cart.Add" }) == nil || findEntry(failed, func(e map[string]any) bool { return e["path"] == "/api/ok" }) != nil {
			t.Errorf("failed=true returned %v, want the 403 and not the 200", failed)
		}
		for _, e := range entriesOf(t, ss.tool(t, "fw_network", map[string]any{"sessionId": sid})) {
			if p, _ := e["path"].(string); strings.HasPrefix(p, "/_fw/dev") || strings.HasPrefix(p, "/_fw/agent-ws") {
				t.Errorf("dev server traffic %v is in the network ring", e)
			}
		}
		// The dev client is not involved in this read: the rings are the dev server's.
		all = append(all, toolText(ss.tool(t, "fw_console", map[string]any{"sessionId": sid})))
		assertNoSecrets(t, "fw_console output", strings.Join(all, "\n"))
	})

	t.Run("wait for", func(t *testing.T) {
		// Success: an element that appears later.
		evalOK(t, page, `setTimeout(() => { const d = document.createElement("div"); d.id = "late"; d.textContent = "arrived"; document.body.appendChild(d); }, 400)`, false)
		start := time.Now()
		wait := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "#late", "timeoutMs": 10000}))
		if wait["matched"] != true || wait["condition"] != "selectorVisible" || wait["elapsedMs"] == nil {
			t.Errorf("selectorVisible = %v, want matched with elapsedMs", wait)
		}
		if ms, _ := wait["elapsedMs"].(float64); ms < 200 || time.Since(start) > 8*time.Second {
			t.Errorf("selectorVisible took %vms, want about 400ms", ms)
		}
		if got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "textPresent", "text": "arrived"})); got["matched"] != true {
			t.Errorf("textPresent = %v, want matched", got)
		}
		if got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "signalEquals", "key": "count", "value": 3})); got["matched"] != true {
			t.Errorf("signalEquals = %v, want matched", got)
		}

		// Timeouts carry the code and what the page showed.
		for _, tc := range []struct {
			name string
			args map[string]any
		}{
			{"selector", map[string]any{"condition": "selectorVisible", "selector": "#never"}},
			{"text", map[string]any{"condition": "textPresent", "text": "never on this page"}},
			{"signal", map[string]any{"condition": "signalEquals", "key": "count", "value": 99}},
			{"console", map[string]any{"condition": "consoleMatch", "contains": "never logged anywhere"}},
		} {
			args := map[string]any{"sessionId": sid, "timeoutMs": 300}
			for k, v := range tc.args {
				args[k] = v
			}
			env := ss.tool(t, "fw_wait_for", args)
			if env["ok"] != false || env["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
				t.Errorf("%s timeout = %v, want code FW-TELEMETRY-WAIT-TIMEOUT", tc.name, env)
			}
		}
		if env := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible"}); env["code"] != "FW-TELEMETRY-WAIT-INVALID" {
			t.Errorf("selectorVisible without selector = %v, want FW-TELEMETRY-WAIT-INVALID", env)
		}
		if env := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "sleep"}); env["code"] != "FW-TELEMETRY-WAIT-INVALID" {
			t.Errorf("unknown condition = %v, want FW-TELEMETRY-WAIT-INVALID", env)
		}

		// networkIdle waits for an in-flight request.
		evalOK(t, page, `window.__slow = fetch("/api/slow").then((r) => r.status)`, false)
		<-fx.started // the request has reached the server, so it is in flight
		timeoutEnv := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "networkIdle", "quietMs": 100, "timeoutMs": 400})
		if timeoutEnv["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
			t.Errorf("networkIdle with a request in flight = %v, want a timeout", timeoutEnv)
		}
		close(fx.release)
		idle := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "networkIdle", "quietMs": 200, "timeoutMs": 10000}))
		if idle["matched"] != true || idle["source"] != "cdp" {
			t.Errorf("networkIdle = %v, want matched through cdp once the request ended", idle)
		}
	})

	t.Run("screenshot", func(t *testing.T) {
		full := dataOf(t, ss.tool(t, "fw_screenshot", map[string]any{"sessionId": sid}))
		if full["source"] != "cdp" || full["format"] != "png" {
			t.Fatalf("fw_screenshot = %v, want a cdp png", full)
		}
		png := decodePNG(t, full["data"])
		clipped := dataOf(t, ss.tool(t, "fw_screenshot", map[string]any{"sessionId": sid, "selector": "#box"}))
		cpng := decodePNG(t, clipped["data"])
		if len(cpng) >= len(png) {
			t.Errorf("clipped screenshot is %d bytes, full is %d: want the crop smaller", len(cpng), len(png))
		}
		if w, h := clipped["width"], clipped["height"]; w != float64(120) || h != float64(40) {
			t.Errorf("clipped size = %vx%v, want 120x40", w, h)
		}
		if env := ss.tool(t, "fw_screenshot", map[string]any{"sessionId": sid, "selector": "#missing"}); env["code"] != "FW-TELEMETRY-SELECTOR-NOT-FOUND" {
			t.Errorf("missing selector = %v, want FW-TELEMETRY-SELECTOR-NOT-FOUND", env)
		}
		if env := ss.tool(t, "fw_screenshot", map[string]any{"sessionId": sid, "selector": "##bad"}); env["code"] != "FW-TELEMETRY-SELECTOR-NOT-FOUND" {
			t.Errorf("invalid selector = %v, want FW-TELEMETRY-SELECTOR-NOT-FOUND", env)
		}
		if got := dataOf(t, ss.tool(t, "fw_screenshot", map[string]any{"sessionId": sid, "fullPage": true})); got["fullPage"] != true {
			t.Errorf("fullPage screenshot = %v", got)
		}
	})

	t.Run("drive waitFor step", func(t *testing.T) {
		evalOK(t, page, `setTimeout(() => { const d = document.createElement("div"); d.id = "driven"; d.textContent = "driven in"; document.body.appendChild(d); }, 300)`, false)
		res := dataOf(t, ss.tool(t, "fw_drive", map[string]any{"leaseId": leaseID, "sessionId": sid, "actions": []any{
			map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#driven", "timeoutMs": 10000},
			map[string]any{"type": "waitFor", "condition": "textPresent", "text": "driven in"},
			map[string]any{"type": "assertVisible", "selector": "#driven"},
		}}))
		if res["passed"] != true {
			t.Errorf("fw_drive with waitFor steps = %v, want all steps passed", res)
		}
		env := ss.tool(t, "fw_drive", map[string]any{"leaseId": leaseID, "sessionId": sid, "actions": []any{
			map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#never", "timeoutMs": 200},
		}})
		steps, _ := dataOf(t, env)["steps"].([]any)
		if len(steps) != 1 || !strings.Contains(toolText(env), "FW-TELEMETRY-WAIT-TIMEOUT") {
			t.Errorf("a timed-out waitFor step = %v, want a failed step naming FW-TELEMETRY-WAIT-TIMEOUT", env)
		}
	})

	t.Run("capture survives a page that is gone", func(t *testing.T) {
		// Leaving the app takes the dev client, and its agent socket, with it. The
		// protocol capture is independent of both.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := page.Navigate(ctx, "about:blank"); err != nil {
			t.Fatalf("navigate away: %v", err)
		}
		env := ss.tool(t, "fw_console", map[string]any{"sessionId": sid, "source": "go"})
		if res := dataOf(t, env); res["source"] != "cdp" {
			t.Errorf("source = %v, want cdp", res["source"])
		}
		if findEntry(entriesOf(t, env), consoleChecks()[1].pred) == nil {
			t.Errorf("the go panic is gone from fw_console after leaving the page: %s", toolText(env))
		}
		if env := ss.tool(t, "fw_network", map[string]any{"sessionId": sid, "filter": "Cart.Add"}); len(entriesOf(t, env)) != 1 {
			t.Errorf("the 403 is gone from fw_network after leaving the page: %s", toolText(env))
		}
	})

	ss.tool(t, "fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": sid})
	requireNoLeftovers(t, ss.root, pid)
}

func decodePNG(t *testing.T, data any) []byte {
	t.Helper()
	s, _ := data.(string)
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) < 8 || string(raw[1:4]) != "PNG" {
		t.Fatalf("screenshot data is not a base64 PNG (%d bytes, err %v)", len(raw), err)
	}
	return raw
}

// sseWatcher reads the dev event stream in the background.
type sseWatcher struct {
	mu     sync.Mutex
	events map[string][]map[string]any
	wake   chan struct{}
}

func openSSE(t *testing.T, ss *startedServer) *sseWatcher {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ss.info.Addr+"/_fw/dev/events?token="+ss.srv.browserToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open the dev event stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dev event stream status = %d, want 200", resp.StatusCode)
	}
	w := &sseWatcher{events: map[string][]map[string]any{}, wake: make(chan struct{}, 64)}
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		name := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				var payload map[string]any
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload) == nil {
					w.mu.Lock()
					w.events[name] = append(w.events[name], payload)
					w.mu.Unlock()
					select {
					case w.wake <- struct{}{}:
					default:
					}
				}
			}
		}
	}()
	return w
}

// wait returns the first event with the name that pred accepts, or nil after the timeout.
func (w *sseWatcher) wait(t *testing.T, name string, timeout time.Duration, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		w.mu.Lock()
		list := append([]map[string]any(nil), w.events[name]...)
		w.mu.Unlock()
		for _, p := range list {
			if pred(p) {
				return p
			}
		}
		select {
		case <-w.wake:
		case <-deadline:
			return nil
		}
	}
}

// openManualTab starts a browser the dev server does not own, the way a person
// opening the app in their own browser would, and returns its page and the
// session ID the dev client registered. Its profile is deleted and the browser
// stopped by PID on cleanup.
func openManualTab(t *testing.T, ss *startedServer) (*cdp.Session, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := cdp.Launch(ctx, cdp.LaunchOptions{ProfileRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("launch the manual browser: %v", err)
	}
	t.Cleanup(func() {
		if err := b.Stop(); err != nil {
			t.Errorf("stop the manual browser: %v", err)
		}
	})
	page, err := b.AttachFirstPage(ctx)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if _, err := page.Navigate(ctx, "http://"+ss.info.Addr+"/"); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		ev, err := page.Evaluate(ctx, `sessionStorage.getItem("fw_tab_session_id")`, false)
		if err == nil && ev.Exception == "" {
			var sid string
			if json.Unmarshal(ev.Value, &sid) == nil && sid != "" && ss.srv.hub.sessionConnected(sid) {
				return page, sid
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("the manual tab never connected to the agent hub")
		case <-tick.C:
		}
	}
}

// TestTelemetryManualTab runs the same tools against a tab the dev server does
// not own. The dev client in the page captures everything, results say
// source "page", and a screenshot is refused with a coded error. It is the
// real-browser proof of the dev-client JavaScript.
func TestTelemetryManualTab(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	wasm, wasmExec := buildGoFixture(t)
	fx := newTelemetryFixture(t, wasm, wasmExec)
	ss := startFixtureDevServer(t, fx.srv.URL)
	sse := openSSE(t, ss)
	page, sid := openManualTab(t, ss)
	if _, managed := ss.srv.hub.browsers.BySession(sid); managed {
		t.Fatalf("session %s is managed, want a manual tab", sid)
	}

	loadGoFixture(t, page)
	fireConsoleCases(t, page)

	t.Run("console", func(t *testing.T) {
		waitConsoleMatch(t, ss, sid, map[string]any{"contains": "boom from go fixture"})
		waitConsoleMatch(t, ss, sid, map[string]any{"source": "csp"})
		waitConsoleMatch(t, ss, sid, map[string]any{"contains": "rejected on purpose"})
		env := ss.tool(t, "fw_console", map[string]any{"sessionId": sid})
		if res := dataOf(t, env); res["source"] != "page" {
			t.Errorf("result source = %v, want page", res["source"])
		}
		entries := entriesOf(t, env)
		for _, c := range consoleChecks() {
			if findEntry(entries, c.pred) == nil {
				t.Errorf("fw_console has no %s entry; entries:\n%s", c.name, toolText(map[string]any{"entries": entries}))
			}
		}
		if e := findEntry(entries, consoleChecks()[1].pred); e != nil {
			if st, _ := e["stack"].([]any); len(st) == 0 {
				t.Errorf("go panic entry has no stack: %v", e)
			}
		}
		if got := entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid, "source": "csp"})); len(got) == 0 {
			t.Errorf("source=csp returned nothing")
		}
		if got := entriesOf(t, ss.tool(t, "fw_console", map[string]any{"sessionId": sid, "level": "error", "limit": 2})); len(got) != 2 {
			t.Errorf("level=error limit=2 returned %d entries, want 2", len(got))
		}
	})

	t.Run("sse alerts", func(t *testing.T) {
		for _, name := range []string{"csp-violation", "uncaught-exception", "console-error"} {
			ev := sse.wait(t, name, 10*time.Second, func(p map[string]any) bool { return p["sessionId"] == sid })
			if ev == nil {
				t.Errorf("no %s event for session %s", name, sid)
				continue
			}
			if ev["capture"] != "page" || ev["text"] == nil {
				t.Errorf("%s payload = %v, want capture page and text", name, ev)
			}
		}
		// The page cannot forge other event names onto the stream.
		evalOK(t, page, `window.__FW_DEV_TELEMETRY__.sink({ name: "build-ok", payload: { text: "forged" } })`, false)
		if ev := sse.wait(t, "build-ok", 300*time.Millisecond, func(p map[string]any) bool { return p["text"] == "forged" }); ev != nil {
			t.Errorf("a page forged a build-ok event: %v", ev)
		}
	})

	t.Run("network", func(t *testing.T) {
		fireSecretRPC(t, page, fx)
		var all []string
		for _, args := range []map[string]any{
			{"sessionId": sid},
			{"sessionId": sid, "includeHeaders": true},
			{"sessionId": sid, "includeBodies": true},
			{"sessionId": sid, "includeHeaders": true, "includeBodies": true},
		} {
			all = append(all, toolText(ss.tool(t, "fw_network", args)))
		}
		all = append(all, toolText(ss.tool(t, "fw_console", map[string]any{"sessionId": sid})))
		assertNoSecrets(t, "page-captured output", strings.Join(all, "\n"))

		env := ss.tool(t, "fw_network", map[string]any{"sessionId": sid, "filter": "Cart.Add", "includeHeaders": true, "includeBodies": true})
		entries := entriesOf(t, env)
		if len(entries) != 1 {
			t.Fatalf("filter Cart.Add = %d entries, want 1: %s", len(entries), toolText(env))
		}
		e := entries[0]
		if dataOf(t, env)["source"] != "page" || e["rpc"] != "Cart.Add" || e["status"] != float64(403) || e["code"] != "FW-RPC-FORBIDDEN" {
			t.Errorf("entry = %v, want a page-captured 403 on Cart.Add with code FW-RPC-FORBIDDEN", e)
		}
		if h, _ := e["requestHeaders"].(map[string]any); h["Authorization"] != telemetry.Redacted {
			t.Errorf("request headers = %v, want Authorization redacted", h)
		}
		for _, e := range entriesOf(t, ss.tool(t, "fw_network", map[string]any{"sessionId": sid})) {
			if p, _ := e["path"].(string); strings.HasPrefix(p, "/_fw/dev") || strings.HasPrefix(p, "/_fw/agent-ws") {
				t.Errorf("dev server traffic %v is in the page's network ring", e)
			}
		}
	})

	t.Run("an ignored fetch failure is still reported", func(t *testing.T) {
		// The fetch wrapper must not handle the rejection on the app's behalf.
		evalOK(t, page, `setTimeout(() => { fetch("http://127.0.0.1:1/refused"); }, 0)`, false)
		got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "consoleMatch", "contains": "Failed to fetch", "level": "error", "timeoutMs": 10000}))
		entry, _ := got["entry"].(map[string]any)
		if entry["kind"] != "rejection" {
			t.Errorf("entry = %v, want the unhandled rejection", entry)
		}
	})

	t.Run("wait for", func(t *testing.T) {
		evalOK(t, page, `setTimeout(() => { const d = document.createElement("div"); d.id = "late"; d.textContent = "arrived"; document.body.appendChild(d); }, 400)`, false)
		wait := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "#late", "timeoutMs": 10000}))
		if ms, _ := wait["elapsedMs"].(float64); wait["matched"] != true || wait["source"] != "page" || ms < 200 {
			t.Errorf("selectorVisible = %v, want matched through the page after about 400ms", wait)
		}
		if got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "textPresent", "text": "arrived"})); got["matched"] != true {
			t.Errorf("textPresent = %v, want matched", got)
		}
		if got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "signalEquals", "key": "count", "value": 3})); got["matched"] != true {
			t.Errorf("signalEquals = %v, want matched", got)
		}
		if got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "consoleMatch", "level": "error", "contains": "uncaught on purpose"})); got["matched"] != true || got["entry"] == nil {
			t.Errorf("consoleMatch = %v, want matched with the entry", got)
		}
		for name, args := range map[string]map[string]any{
			"selector": {"condition": "selectorVisible", "selector": "#never"},
			"text":     {"condition": "textPresent", "text": "never on this page"},
			"signal":   {"condition": "signalEquals", "key": "count", "value": 99},
			"console":  {"condition": "consoleMatch", "contains": "never logged anywhere"},
		} {
			call := map[string]any{"sessionId": sid, "timeoutMs": 300}
			for k, v := range args {
				call[k] = v
			}
			if env := ss.tool(t, "fw_wait_for", call); env["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
				t.Errorf("%s timeout = %v, want code FW-TELEMETRY-WAIT-TIMEOUT", name, env)
			}
		}
		if env := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "selectorVisible", "selector": "##bad", "timeoutMs": 300}); env["ok"] != false {
			t.Errorf("invalid selector = %v, want a failure", env)
		}
		evalOK(t, page, `window.__slow = fetch("/api/slow").then((r) => r.status)`, false)
		<-fx.started
		if env := ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "networkIdle", "quietMs": 100, "timeoutMs": 400}); env["code"] != "FW-TELEMETRY-WAIT-TIMEOUT" {
			t.Errorf("networkIdle with a request in flight = %v, want a timeout", env)
		}
		close(fx.release)
		if got := dataOf(t, ss.tool(t, "fw_wait_for", map[string]any{"sessionId": sid, "condition": "networkIdle", "quietMs": 200, "timeoutMs": 10000})); got["matched"] != true || got["source"] != "page" {
			t.Errorf("networkIdle = %v, want matched through the page", got)
		}
	})

	t.Run("drive waitFor step", func(t *testing.T) {
		lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "telemetry-test", "reason": "test", "ttlSec": 300}))
		evalOK(t, page, `setTimeout(() => { const d = document.createElement("div"); d.id = "driven"; d.textContent = "driven in"; document.body.appendChild(d); }, 300)`, false)
		env := ss.tool(t, "fw_drive", map[string]any{"leaseId": lease["leaseId"], "sessionId": sid, "actions": []any{
			map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#driven", "timeoutMs": 10000},
			map[string]any{"type": "waitFor", "condition": "signalEquals", "signalKey": "count", "value": "3"},
			map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#never", "timeoutMs": 200},
		}})
		data := dataOf(t, env)
		steps, _ := data["steps"].([]any)
		if data["trusted"] != false || data["passed"] != false || len(steps) != 3 {
			t.Fatalf("got %v, want an untrusted drive whose third step failed", env)
		}
		for i, want := range []bool{true, true, false} {
			step, _ := steps[i].(map[string]any)
			if step["passed"] != want {
				t.Errorf("step %d = %v, want passed %v", i, step, want)
			}
		}
		last, _ := steps[2].(map[string]any)
		if msg, _ := last["error"].(string); !strings.HasPrefix(msg, "[FW-TELEMETRY-WAIT-TIMEOUT] ") {
			t.Errorf("got error %q, want the timeout code first", msg)
		}
	})

	t.Run("screenshot is refused", func(t *testing.T) {
		env := ss.tool(t, "fw_screenshot", map[string]any{"sessionId": sid})
		if env["ok"] != false || env["code"] != "FW-BROWSER-NOT-MANAGED" {
			t.Errorf("fw_screenshot on a manual tab = %v, want FW-BROWSER-NOT-MANAGED", env)
		}
	})
}
