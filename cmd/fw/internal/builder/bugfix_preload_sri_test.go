package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestBugfixExportPreloadHasNoIntegrity covers the exported index.html. The wasm
// preload must not carry integrity: when it differs from the fetch the browser
// warns and downloads the module twice. The SRI value moves to the
// fw-wasm-sri meta that the loader reads.
func TestBugfixExportPreloadHasNoIntegrity(t *testing.T) {
	const wasm = "app.wasm"
	const sri = "sha384-abc"
	m := config.Manifest{
		Assets: config.ManifestAssets{Wasm: wasm, WasmExec: "wasm_exec.js", Loader: "loader.js"},
		SRI:    map[string]string{wasm: sri},
	}
	html := string(buildExportIndexHTML(m, "/_fw/assets/"))
	for _, line := range strings.Split(html, "\n") {
		if strings.Contains(line, `rel="preload"`) && strings.Contains(line, "integrity=") {
			t.Fatalf("wasm preload carries integrity: %q", line)
		}
	}
	if !strings.Contains(html, `<link rel="preload" as="fetch" href="/_fw/assets/app.wasm" crossorigin="anonymous">`) {
		t.Fatalf("wasm preload missing or changed; head:\n%s", html)
	}
	if !strings.Contains(html, `<meta name="fw-wasm-sri" content="`+sri+`">`) {
		t.Fatalf("missing fw-wasm-sri meta; head:\n%s", html)
	}
}

// TestLoaderVerifiesWasmDigestItself covers the Firefox double download: the
// loader fetches the module without integrity (so the request matches the
// preload) and checks the digest with crypto.subtle before compiling.
func TestLoaderVerifiesWasmDigestItself(t *testing.T) {
	loader := LoaderJS()
	for _, want := range []string{"__fwVerifySRI", "crypto.subtle.digest", "valid digest in the 'integrity' attribute"} {
		if !strings.Contains(loader, want) {
			t.Fatalf("LoaderJS missing %q", want)
		}
	}
	primary := loader[strings.Index(loader, "async function bootWasm"):]
	primary = primary[:strings.Index(primary, "} else if (sri) {")]
	if strings.Contains(primary, "integrity:") {
		t.Fatalf("primary wasm fetch passes integrity:\n%s", primary)
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	loaderPath := filepath.Join(dir, "loader.js")
	if err := os.WriteFile(loaderPath, []byte(loader), 0o644); err != nil {
		t.Fatal(err)
	}
	harness := `
const fs = require("fs");
const vm = require("vm");
const nodeCrypto = require("crypto");
const assert = require("assert");
const code = fs.readFileSync(process.argv[2], "utf8");
const bytes = Buffer.from("hello wasm");
const b64 = (alg) => nodeCrypto.createHash(alg).update(bytes).digest("base64");

async function run(sri, withCrypto) {
  const fetches = [];
  const exits = [];
  const doc = {
    body: { appendChild() {}, getElementById() { return null; } },
    currentScript: { src: "https://example.test/_fw/assets/loader.123.js", getAttribute() { return ""; } },
    addEventListener() {},
    querySelector(sel) {
      if (sel === 'meta[name="fw-wasm"]') return { content: "/_fw/assets/app.deadbeef0123.wasm" };
      if (sel === 'meta[name="fw-wasm-sri"]') return { content: sri };
      return null;
    },
    getElementById() { return null; },
    createElement() { return { style: {}, setAttribute() {}, appendChild() {}, addEventListener() {}, remove() {} }; }
  };
  const sandbox = {
    console: { error(...a) { exits.push(a.join(" ")); }, warn() {}, log() {} },
    document: doc,
    WebAssembly: { validate: () => false, compile: async () => ({}), instantiate: async () => ({}) },
    fetch: async (url, init) => {
      fetches.push(init || {});
      return { ok: true, status: 200, arrayBuffer: async () => bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.length) };
    },
    Go: class Go { constructor() { this.importObject = {}; } exit() {} run() { return Promise.resolve(); } },
    btoa: (s) => Buffer.from(s, "latin1").toString("base64"),
    URL, Blob, Promise, setTimeout
  };
  if (withCrypto) sandbox.crypto = nodeCrypto.webcrypto;
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  vm.runInNewContext(code, sandbox);
  // Boot is asynchronous (fetch, then crypto.subtle.digest on a worker
  // thread), so wait for its outcome instead of a fixed delay that a slow
  // runner can outlast. A boot ends by loading the module or logging an error.
  const deadline = Date.now() + 10000;
  while (!(sandbox.__FW_LOADER__ && sandbox.__FW_LOADER__.module) && exits.length === 0 && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 5));
  }
  return { fetches, loaded: !!sandbox.__FW_LOADER__ && !!sandbox.__FW_LOADER__.module, log: exits.join("\n") };
}

(async () => {
  for (const alg of ["sha256", "sha384", "sha512"]) {
    const r = await run(alg + "-" + b64(alg), true);
    assert.strictEqual(r.fetches.length, 1);
    assert.strictEqual(r.fetches[0].integrity, undefined, alg + " fetch must not carry integrity");
    assert.ok(r.loaded, alg + " match must boot: " + r.log);
  }
  // A list is accepted when any token of the strongest algorithm matches.
  let r = await run("sha256-AAAA sha384-" + b64("sha384") + " sha384-BBBB", true);
  assert.ok(r.loaded, "list match: " + r.log);
  r = await run("sha384-" + "A".repeat(64), true);
  assert.ok(!r.loaded, "mismatch must not boot");
  assert.ok(/valid digest/.test(r.log), "mismatch must fail as an integrity error: " + r.log);
  // No crypto.subtle: fall back to the browser's own integrity check.
  r = await run("sha384-" + b64("sha384"), false);
  assert.strictEqual(r.fetches[0].integrity, "sha384-" + b64("sha384"));
  console.log("LOADER_DIGEST_OK");
})().catch((e) => { console.error(e); process.exit(1); });
`
	harnessPath := filepath.Join(dir, "digest.cjs")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, loaderPath).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "LOADER_DIGEST_OK") {
		t.Fatalf("loader digest test failed: err=%v\n%s", err, out)
	}
}
