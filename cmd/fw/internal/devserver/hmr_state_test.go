package devserver

import (
	"bufio"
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

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestDevServerHMRStatePreservationClientScriptAndCSP(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; connect-src 'self'")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>App</title></head><body><div id="app"></div></body></html>`)
	}))
	defer upstream.Close()

	for _, snapEnabled := range []bool{true, false} {
		wantMeta := `<meta name="fw-dev-state-snapshot" content="1">`
		if !snapEnabled {
			wantMeta = `<meta name="fw-dev-state-snapshot" content="0">`
		}
		cfg := config.Default()
		cfg.Dev.Addr = "127.0.0.1:0"
		cfg.Dev.StateSnapshot = snapEnabled
		srv, err := New(Options{
			ProjectDir:   t.TempDir(),
			Config:       cfg,
			UpstreamAddr: upstream.URL,
		})
		if err != nil {
			t.Fatalf("New(stateSnapshot=%v): %v", snapEnabled, err)
		}

		ts := httptest.NewServer(srv.Handler())
		resp, err := http.Get(ts.URL + "/")
		if err != nil {
			ts.Close()
			t.Fatalf("GET /: %v", err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body := string(bodyBytes)

		if !strings.Contains(body, wantMeta) {
			ts.Close()
			t.Errorf("stateSnapshot=%v: missing %s in %q", snapEnabled, wantMeta, body)
		}
		if strings.Contains(body, "<script") || strings.Contains(body, "<style") {
			ts.Close()
			t.Errorf("strict CSP violation: inline <script> or <style> injected: %q", body)
		}
		ts.Close()
	}

	// Verify ClientJS includes strict-CSP-compliant state preservation primitives and zero unsafe eval/innerHTML.
	for _, want := range []string{
		"__fw_hmr_state__",
		"fw-dev-state-snapshot",
		"snapshotSignals",
		"restoreSignals",
		"selectionStart",
		"selectionEnd",
		"setSelectionRange",
		"window.scrollY",
		"window.scrollTo",
		"sessionStorage.setItem",
		"sessionStorage.removeItem",
	} {
		if !strings.Contains(ClientJS, want) {
			t.Errorf("ClientJS missing %q", want)
		}
	}
	for _, forbidden := range []string{"eval(", "new Function", "innerHTML", "outerHTML", "document.write"} {
		if strings.Contains(ClientJS, forbidden) {
			t.Errorf("ClientJS violates strict CSP by containing %q", forbidden)
		}
	}
}

func TestDevServerReloadCoordinatorSSEAndWS(t *testing.T) {
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	cfg.Dev.StateSnapshot = true

	srv, err := New(Options{
		ProjectDir: t.TempDir(),
		Config:     cfg,
		BuildFunc: func(ctx context.Context) (builder.BuildResult, error) {
			return builder.BuildResult{
				BuildHash: "abc123def456",
				WasmFile:  "app.abc123def456.wasm",
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Subscribe to SSE stream and verify build-ok carries wasmURL and preserveState=true.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer sseCancel()

	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/_fw/dev/events?token="+srv.BrowserSessionToken(), nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /_fw/dev/events: %v", err)
	}
	defer resp.Body.Close()

	// The response headers arrive before HandleSSE registers its client, so wait
	// for the registration, then trigger the build asynchronously.
	hub := srv.Hub()
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.sseClients) > 0
	}) {
		t.Fatal("timed out waiting for the SSE client registration")
	}
	go srv.TriggerBuild(context.Background())

	reader := bufio.NewReader(resp.Body)
	var eventName, dataLine string
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatalf("read SSE stream: %v", readErr)
		}
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			dataLine = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		} else if line == "" && eventName != "" && eventName != "build-count" {
			break
		}
	}
	if eventName != "build-ok" {
		t.Fatalf("SSE event = %q, want build-ok", eventName)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(dataLine), &payload); err != nil {
		t.Fatalf("unmarshal SSE payload: %v (raw=%q)", err, dataLine)
	}
	if payload["wasmURL"] != "/_fw/assets/app.abc123def456.wasm" {
		t.Fatalf("SSE wasmURL = %v, want /_fw/assets/app.abc123def456.wasm", payload["wasmURL"])
	}
	if preserve, ok := payload["preserveState"].(bool); !ok || !preserve {
		t.Fatalf("SSE preserveState = %v, want true", payload["preserveState"])
	}

	// 2. Verify AgentHub WS reload frames set preserveState=!hard.
	addr := ts.Listener.Addr().String()
	conn, br := dialAgentWS(t, addr, srv.BrowserSessionToken(), "tab-hmr")
	defer conn.Close()

	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(srv.Hub().Sessions()) > 0 }) {
		t.Fatal("timed out waiting for WS session registration")
	}

	if err := srv.Hub().Reload(context.Background(), "tab-hmr", false); err != nil {
		t.Fatalf("soft Reload: %v", err)
	}
	if err := srv.Hub().Reload(context.Background(), "tab-hmr", true); err != nil {
		t.Fatalf("hard Reload: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for i, wantHard := range []bool{false, true} {
		op, frame, err := readWSFrame(br)
		if err != nil {
			t.Fatalf("readWSFrame #%d: %v", i, err)
		}
		if op != 0x1 {
			t.Fatalf("frame #%d opcode = 0x%x, want 0x1", i, op)
		}
		var msg map[string]any
		if err := json.Unmarshal(frame, &msg); err != nil {
			t.Fatalf("unmarshal reload frame #%d: %v", i, err)
		}
		if msg["type"] != "reload" || msg["hard"] != wantHard || msg["preserveState"] != !wantHard {
			t.Fatalf("reload frame #%d = %+v, want hard=%v preserveState=%v", i, msg, wantHard, !wantHard)
		}
	}
}

func TestDevServerHMRClientScriptBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}

	dir := t.TempDir()
	clientPath := filepath.Join(dir, "client.js")
	if err := os.WriteFile(clientPath, []byte(ClientJS), 0o644); err != nil {
		t.Fatal(err)
	}

	harness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const clientCode = fs.readFileSync(process.argv[2], "utf8");

function createStorage() {
  const map = new Map();
  return {
    getItem(k) { return map.has(k) ? map.get(k) : null; },
    setItem(k, v) { map.set(k, String(v)); },
    removeItem(k) { map.delete(k); },
    _raw: map
  };
}

function runBoot(sharedStorage, opts) {
  const sseListeners = {};
  const wsListeners = {};
  let reloads = 0;
  const scrollCalls = [];
  const restoredSnaps = [];

  const inputEl = {
    id: opts.inputId || "search-box",
    tagName: "INPUT",
    type: "text",
    value: opts.initialValue !== undefined ? opts.initialValue : "",
    selectionStart: opts.selStart !== undefined ? opts.selStart : 0,
    selectionEnd: opts.selEnd !== undefined ? opts.selEnd : 0,
    focused: false,
    selRange: null,
    getAttribute(attr) { return attr === "name" ? (opts.inputName || "q") : ""; },
    focus() { this.focused = true; },
    setSelectionRange(s, e) { this.selRange = [s, e]; this.selectionStart = s; this.selectionEnd = e; }
  };

  const doc = {
    readyState: "complete",
    body: { appendChild() {} },
    documentElement: {},
    head: { appendChild() {} },
    activeElement: opts.focused ? inputEl : null,
    querySelector(sel) {
      if (sel === 'meta[name="fw-dev-session"]') return { getAttribute: () => "tok-123" };
      if (sel === 'meta[name="fw-dev-state-snapshot"]') return { getAttribute: () => opts.stateSnapshotMeta || "1" };
      return null;
    },
    getElementById(id) { return id === inputEl.id ? inputEl : null; },
    getElementsByName(name) { return name === (opts.inputName || "q") ? [inputEl] : []; },
    createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; },
    addEventListener() {}
  };

  const sandbox = {
    console,
    setTimeout,
    clearTimeout,
    crypto: { randomUUID: () => "uuid-1" },
    sessionStorage: sharedStorage,
    document: doc,
    location: {
      protocol: "http:",
      host: "127.0.0.1:3000",
      href: "http://127.0.0.1:3000/items?tab=1",
      pathname: "/items",
      search: "?tab=1",
      reload() { reloads++; },
      assign() {}
    },
    EventSource: function() {
      return {
        addEventListener(name, fn) { sseListeners[name] = fn; }
      };
    },
    WebSocket: Object.assign(function() {
      return {
        readyState: 1,
        send() {},
        close() {},
        addEventListener(name, fn) { wsListeners[name] = fn; }
      };
    }, { OPEN: 1 }),
    scrollX: opts.scrollX || 0,
    scrollY: opts.scrollY || 0,
    scrollTo(x, y) { scrollCalls.push([x, y]); this.scrollX = x; this.scrollY = y; },
    __FW_DEVTOOLS__: {
      snapshotSignals() { return opts.snapshotJSON || ""; },
      restoreSignals(snap) { restoredSnaps.push(snap); return 1; }
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;

  vm.runInNewContext(clientCode, sandbox);
  return {
    sandbox,
    inputEl,
    sseListeners,
    wsListeners,
    getReloads: () => reloads,
    scrollCalls,
    restoredSnaps
  };
}

const storage = createStorage();

// 1. Boot #1: user typed in input, positioned selection, scrolled down, then build-ok triggers reload.
const snapJSON = JSON.stringify({ count: { fingerprint: "int", value: 42 } });
const b1 = runBoot(storage, {
  focused: true,
  initialValue: "hello world",
  selStart: 2,
  selEnd: 7,
  scrollY: 420,
  snapshotJSON: snapJSON
});
b1.sseListeners["build-ok"]({ data: JSON.stringify({ ok: true, preserveState: true }) });
assert.strictEqual(b1.getReloads(), 1, "expected location.reload() on build-ok without wasmURL");
const rawSaved = storage.getItem("__fw_hmr_state__");
assert.ok(rawSaved, "expected __fw_hmr_state__ to be saved in sessionStorage");
const saved = JSON.parse(rawSaved);
assert.strictEqual(saved.signals, snapJSON);
assert.strictEqual(saved.scrollY, 420);
assert.strictEqual(saved.focus.id, "search-box");
assert.strictEqual(saved.focus.value, "hello world");
assert.strictEqual(saved.focus.selectionStart, 2);
assert.strictEqual(saved.focus.selectionEnd, 7);

// 2. Boot #2 (after devserver reload): restores signals, focus/value/selection, scrollY, and clears key (one-shot).
const b2 = runBoot(storage, {
  focused: false,
  initialValue: "",
  scrollY: 0
});
assert.strictEqual(storage.getItem("__fw_hmr_state__"), null, "__fw_hmr_state__ must be removed immediately after restore");
assert.deepStrictEqual(b2.restoredSnaps, [snapJSON], "expected restoreSignals to be called with snapshot");
assert.strictEqual(b2.inputEl.value, "hello world");
assert.strictEqual(b2.inputEl.focused, true);
assert.deepStrictEqual(b2.inputEl.selRange, [2, 7]);
assert.deepStrictEqual(b2.scrollCalls[0], [0, 420]);

// 3. Boot #3 (manual refresh): sessionStorage key is gone, so no state restoration runs.
const b3 = runBoot(storage, { focused: false, initialValue: "", scrollY: 0 });
assert.strictEqual(b3.restoredSnaps.length, 0, "manual refresh must start fresh without restoring signals");
assert.strictEqual(b3.inputEl.value, "");
assert.strictEqual(b3.scrollCalls.length, 0);

// 4. Hard reload via WS clears/skips state snapshot.
const b4 = runBoot(storage, {
  focused: true,
  initialValue: "should-not-persist",
  scrollY: 300,
  snapshotJSON: snapJSON
});
b4.wsListeners["message"]({ data: JSON.stringify({ type: "reload", hard: true, preserveState: false }) });
assert.strictEqual(b4.getReloads(), 1);
assert.strictEqual(storage.getItem("__fw_hmr_state__"), null, "hard reload must not store __fw_hmr_state__");
`

	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(nodeBin, harnessPath, clientPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node HMR state-preservation harness failed: %v\noutput:\n%s", err, string(out))
	}
}
