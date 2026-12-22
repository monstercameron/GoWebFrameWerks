package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestBugfixLoaderCurrentGoInNode runs the real loader in node and checks that
// window.__FW_LOADER__.currentGo() returns the Go instance most recently run,
// both for the boot instance and for an instance passed to runGo later. The dev
// hot swap uses this to cancel the old instance's timers.
func TestBugfixLoaderCurrentGoInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}

	dir := t.TempDir()
	loaderPath := filepath.Join(dir, "loader.js")
	if err := os.WriteFile(loaderPath, []byte(LoaderJS()), 0o644); err != nil {
		t.Fatal(err)
	}

	harness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const code = fs.readFileSync(process.argv[2], "utf8");
const made = [];

const doc = {
  body: { appendChild() {}, getElementById() { return null; } },
  currentScript: { src: "https://example.test/_fw/assets/loader.123.js", getAttribute() { return ""; } },
  addEventListener() {},
  querySelector(sel) {
    if (sel === 'meta[name="fw-wasm"]') return { content: "/_fw/assets/app.deadbeef0123.wasm" };
    if (sel === 'meta[name="fw-wasm-sri"]') return { content: "sha384-scalar" };
    return null;
  },
  getElementById() { return null; },
  createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; }
};

const sandbox = {
  console: { error() {}, warn() {}, log() {} },
  document: doc,
  WebAssembly: {
    validate() { return false; },
    compile: async () => ({}),
    instantiate: async () => ({}),
    instantiateStreaming: async () => ({ module: {}, instance: {} })
  },
  fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new ArrayBuffer(0) }),
  Go: class Go {
    constructor() { this.importObject = {}; made.push(this); }
    exit() {}
    run() { return new Promise(() => {}); }
  },
  URL,
  Blob,
  Promise,
  setTimeout
};
sandbox.window = sandbox;
sandbox.self = sandbox;
vm.runInNewContext(code, sandbox);

(async () => {
  await new Promise((r) => setTimeout(r, 15));
  const loader = sandbox.__FW_LOADER__;
  assert.ok(loader, "loader installed");
  assert.strictEqual(typeof loader.currentGo, "function", "currentGo accessor exists");
  assert.ok(made.length >= 1, "boot instance created");
  assert.strictEqual(loader.currentGo(), made[made.length - 1], "boot instance is current");
  assert.strictEqual(typeof loader.currentRun, "function", "currentRun accessor exists");
  assert.ok(loader.currentRun() && typeof loader.currentRun().then === "function", "boot run promise is recorded");

  const next = new sandbox.Go();
  loader.runGo(next, {});
  assert.strictEqual(loader.currentGo(), next, "runGo updates the current instance");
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
	out, err := exec.Command(nodeBin, harnessPath, loaderPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node loader currentGo harness failed: %v\noutput:\n%s", err, string(out))
	}
}
