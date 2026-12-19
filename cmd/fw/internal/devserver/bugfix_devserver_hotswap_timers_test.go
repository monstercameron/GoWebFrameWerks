package devserver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBugfixDevHotSwapClientCancelsOldGoTimersText checks the shipped dev client
// has the timer cleanup wired into the hot swap, including the boot-instance fallback.
func TestBugfixDevHotSwapClientCancelsOldGoTimersText(t *testing.T) {
	for _, want := range []string{"cancelGoTimers(oldGo)", "_scheduledTimeouts", "currentGoInstance()", "loader.currentGo", "currentRunPromise()", "loader.currentRun"} {
		if !strings.Contains(ClientJS, want) {
			t.Errorf("ClientJS missing %q", want)
		}
	}
}

// TestBugfixDevHotSwapCancelsOldGoTimersInNode runs the real dev client in node.
// The boot instance is torn down with no promise returned (the first swap after load),
// so the loader's run promise must drive the wait. Each instance keeps a pending timer
// that would call into an exited program. Each must be cancelled after its program
// exits and must not throw. An instance without _scheduledTimeouts must not break a swap.
func TestBugfixDevHotSwapCancelsOldGoTimersInNode(t *testing.T) {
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
const made = [];
const fired = [];
const errors = [];
let reloads = 0;
let loaderGo = null;
let loaderRun = null;
let runs = 0;

class Go {
  constructor() {
    this.importObject = {};
    this.exited = false;
    this._scheduledTimeouts = new Map();
    this.done = new Promise((resolve) => {
      this._exit = () => { this.exited = true; resolve(); };
    });
    made.push(this);
  }
  run() { return this.done; }
}

// pendingTimer schedules a timer on g the way wasm_exec.js does for a Go program.
// If the timer fires after g exited, that is the "Go program has already exited" error.
function pendingTimer(g, id, label) {
  g._scheduledTimeouts.set(id, setTimeout(() => {
    if (g.exited) errors.push(label);
    else fired.push(label);
  }, 150));
}

const storage = new Map();
const doc = {
  readyState: "complete",
  body: { appendChild() {} },
  documentElement: {},
  head: { appendChild() {} },
  activeElement: null,
  querySelector(sel) {
    if (sel === 'meta[name="fw-dev-session"]') return { getAttribute: () => "tok-123" };
    if (sel === 'meta[name="fw-dev-state-snapshot"]') return { getAttribute: () => "0" };
    return null;
  },
  getElementById() { return null; },
  getElementsByName() { return []; },
  createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; },
  addEventListener() {}
};
const sseListeners = {};
const sandbox = {
  console,
  setTimeout,
  clearTimeout,
  crypto: { randomUUID: () => "uuid-1" },
  sessionStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  document: doc,
  location: {
    protocol: "http:", host: "127.0.0.1:3000", href: "http://127.0.0.1:3000/", pathname: "/", search: "",
    reload() { reloads++; }, assign() {}
  },
  EventSource: function() { return { addEventListener(name, fn) { sseListeners[name] = fn; } }; },
  WebSocket: Object.assign(function() { return { readyState: 1, send() {}, close() {}, addEventListener() {} }; }, { OPEN: 1 }),
  WebAssembly: { instantiateStreaming: async () => ({ module: {}, instance: {} }) },
  fetch: async () => ({}),
  Go,
  scrollX: 0,
  scrollY: 0,
  scrollTo() {},
  addEventListener() {}
};
sandbox.window = sandbox;
sandbox.self = sandbox;
sandbox.__FW_LOADER__ = {
  currentGo() { return loaderGo; },
  currentRun() { return loaderRun; },
  runGo(go) {
    runs++;
    loaderGo = go;
    loaderRun = go.done;
    if (runs === 1) pendingTimer(go, 2, "swap1-new");
    if (runs === 2) pendingTimer(go, 3, "swap2-new");
    if (runs === 3) delete go._scheduledTimeouts;
    // Programs registered by the app: teardown exits them and returns their run promise.
    sandbox.__FW_HOTSWAP__ = { teardown() { go._exit(); return go.done; }, setRunPromise() {} };
    return go.done;
  }
};

// The boot instance registers no hot-swap handle with a run promise: its teardown returns undefined.
const bootGo = new Go();
pendingTimer(bootGo, 1, "boot");
loaderGo = bootGo;
loaderRun = bootGo.done;
sandbox.__FW_HOTSWAP__ = { teardown() { bootGo._exit(); return undefined; }, setRunPromise() {} };

try { vm.runInNewContext(clientCode, sandbox); } catch (e) { console.error("client load threw:", e); process.exit(1); }
const swap = () => sseListeners["build-ok"]({ data: JSON.stringify({ wasmURL: "/_fw/assets/app.test.wasm", preserveState: false }) });
const settle = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

(async () => {
  swap();
  await settle(30);
  assert.strictEqual(runs, 1, "first swap after load ran the new program");
  assert.strictEqual(bootGo._scheduledTimeouts.size, 0, "boot instance timers cancelled on the first swap");

  swap();
  await settle(30);
  assert.strictEqual(runs, 2, "second swap ran");
  assert.strictEqual(made[1]._scheduledTimeouts.size, 0, "first swapped instance timers cancelled after exit");

  swap();
  await settle(30);
  assert.strictEqual(runs, 3, "third swap ran without _scheduledTimeouts");

  await settle(200);
  assert.deepStrictEqual(errors, [], "no timer fired after its program exited: " + JSON.stringify(errors));
  assert.deepStrictEqual(fired, [], "no cancelled timer fired: " + JSON.stringify(fired));
  assert.strictEqual(reloads, 0, "hot swaps did not fall back to location.reload()");
  console.log("ok");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, clientPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node hot-swap timer harness failed: %v\noutput:\n%s", err, string(out))
	}
}
