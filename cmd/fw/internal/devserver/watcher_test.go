package devserver

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

func TestIsCSSOnlyChanges(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		want  bool
	}{
		{"empty", nil, false},
		{"single css", []string{"public/app.css"}, true},
		{"multi css uppercase ext", []string{"styles/a.css", "styles/b.CSS"}, true},
		{"single go", []string{"ui/app.go"}, false},
		{"mixed css and go", []string{"public/app.css", "ui/app.go"}, false},
		{"mixed css and html", []string{"public/app.css", "index.html"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCSSOnlyChanges(tc.files); got != tc.want {
				t.Fatalf("isCSSOnlyChanges(%v) = %v, want %v", tc.files, got, tc.want)
			}
		})
	}
}

func TestWatchCoordinatorCSSOnlySkipsBuild(t *testing.T) {
	dir := t.TempDir()
	cssFile := filepath.Join(dir, "app.css")
	goFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(cssFile, []byte("body{color:black}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var builds atomic.Int32
	cssCh := make(chan []string, 8)
	buildCh := make(chan int32, 8)

	wc := newWatchCoordinator(dir, 60, func(ctx context.Context) {
		buildCh <- builds.Add(1)
	})
	wc.SetCSSReloadHandler(func(files []string) {
		cssCh <- files
	})

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- wc.Run(ctx)
	}()
	select {
	case <-wc.ready:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("watcher did not register its directories")
	}

	// 1. CSS-only edit must trigger css-reload WITHOUT invoking the Go builder.
	start := time.Now()
	if err := os.WriteFile(cssFile, []byte("body{color:rebeccapurple}\n"), 0o644); err != nil {
		cancel()
		t.Fatal(err)
	}
	select {
	case files := <-cssCh:
		if len(files) != 1 || files[0] != "app.css" {
			cancel()
			t.Fatalf("css-reload files = %v, want [app.css]", files)
		}
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Logf("note: fsnotify css-reload took %v", elapsed)
		}
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timed out waiting for css-reload")
	}

	// The CSS-only batch returns before startBuild is reachable, and no other
	// batch has been dispatched yet, so the builder count is final here.
	if got := builds.Load(); got != 0 {
		cancel()
		t.Fatalf("Go builder invoked %d times on CSS-only edit, want 0", got)
	}

	// 2. Mixed .css + .go edit in the same debounce window must trigger full rebuild.
	if err := os.WriteFile(cssFile, []byte("body{color:teal}\n"), 0o644); err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := os.WriteFile(goFile, []byte("package main\n// edit\n"), 0o644); err != nil {
		cancel()
		t.Fatal(err)
	}
	select {
	case got := <-buildCh:
		if got != 1 {
			cancel()
			t.Fatalf("expected build count 1 after mixed edit, got %d", got)
		}
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timed out waiting for full rebuild on .go edit")
	}

	// 3. Standalone .go edit still triggers the full rebuild.
	if err := os.WriteFile(goFile, []byte("package main\n// edit 2\n"), 0o644); err != nil {
		cancel()
		t.Fatal(err)
	}
	select {
	case got := <-buildCh:
		if got != 2 {
			cancel()
			t.Fatalf("expected build count 2 after .go edit, got %d", got)
		}
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timed out waiting for full rebuild #2 on .go edit")
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("watchCoordinator.Run exit err: %v", err)
	}
}

func TestDevServerCSSReloadBroadcastAndClientJS(t *testing.T) {
	// Verify AgentHub.BroadcastWS queues css-reload JSON payload.
	hub := NewAgentHub("tok", "127.0.0.1:0", 0, 123)
	hub.RegisterSession(mcpserver.SessionInfo{ID: "tab-css"})
	sent := hub.BroadcastWS(map[string]any{
		"type":  "css-reload",
		"files": []string{"public/app.css"},
		"ts":    int64(1700000000123),
	})
	if sent != 1 {
		t.Fatalf("BroadcastWS sent = %d, want 1", sent)
	}
	hub.mu.RLock()
	ch := hub.sessions["tab-css"].sendCh
	hub.mu.RUnlock()
	select {
	case raw := <-ch:
		var msg struct {
			Type  string   `json:"type"`
			Files []string `json:"files"`
			TS    int64    `json:"ts"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("unmarshal css-reload: %v", err)
		}
		if msg.Type != "css-reload" || len(msg.Files) != 1 || msg.Files[0] != "public/app.css" || msg.TS != 1700000000123 {
			t.Fatalf("unexpected css-reload msg: %+v", msg)
		}
	default:
		t.Fatal("expected css-reload message queued on session sendCh")
	}

	// Verify ClientJS handles msg.type === "css-reload" in-place without reloading.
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
const wsListeners = {};
let reloads = 0;

function makeLink(href) {
  return {
    href,
    getAttribute(k) { return k === "href" ? this.href : ""; },
    setAttribute(k, v) { if (k === "href") this.href = String(v); }
  };
}

const links = [
  makeLink("/styles/app.css"),
  makeLink("/styles/theme.css?v=2&_fwcss=111#section"),
  makeLink("/styles/plain.css?_fwcss=222")
];

const doc = {
  readyState: "complete",
  body: { appendChild() {} },
  head: { appendChild() {} },
  querySelector(sel) {
    if (sel === 'meta[name="fw-dev-session"]') return { getAttribute: () => "tok-css" };
    return null;
  },
  querySelectorAll(sel) {
    return sel === 'link[rel="stylesheet"]' ? links : [];
  },
  getElementById() { return null; },
  createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; },
  addEventListener() {}
};

const sandbox = {
  console,
  setTimeout,
  clearTimeout,
  crypto: { randomUUID: () => "uuid-css" },
  sessionStorage: {
    getItem() { return null; },
    setItem() {},
    removeItem() {}
  },
  document: doc,
  location: {
    protocol: "http:",
    host: "127.0.0.1:3000",
    href: "http://127.0.0.1:3000/",
    pathname: "/",
    search: "",
    reload() { reloads++; },
    assign() {}
  },
  EventSource: function() { return { addEventListener() {} }; },
  WebSocket: Object.assign(function() {
    return {
      readyState: 1,
      send() {},
      close() {},
      addEventListener(name, fn) { wsListeners[name] = fn; }
    };
  }, { OPEN: 1 })
};
sandbox.window = sandbox;
sandbox.self = sandbox;

vm.runInNewContext(clientCode, sandbox);

wsListeners["message"]({ data: JSON.stringify({ type: "css-reload", files: ["styles/app.css"], ts: 987654 }) });
assert.strictEqual(reloads, 0, "css-reload must NOT call location.reload()");
assert.strictEqual(links[0].href, "/styles/app.css?_fwcss=987654");
assert.strictEqual(links[1].href, "/styles/theme.css?v=2&_fwcss=987654#section");
assert.strictEqual(links[2].href, "/styles/plain.css?_fwcss=987654");

// Second save replaces _fwcss cleanly instead of duplicating it.
wsListeners["message"]({ data: JSON.stringify({ type: "css-reload", files: ["styles/app.css"], ts: 999999 }) });
assert.strictEqual(reloads, 0);
assert.strictEqual(links[0].href, "/styles/app.css?_fwcss=999999");
assert.strictEqual(links[1].href, "/styles/theme.css?v=2&_fwcss=999999#section");
assert.strictEqual(links[2].href, "/styles/plain.css?_fwcss=999999");
console.log("CSS_RELOAD_CLIENT_OK");
`
	harnessPath := filepath.Join(dir, "css_harness.cjs")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, clientPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node css-reload harness failed: %v\n%s", err, string(out))
	}
}
