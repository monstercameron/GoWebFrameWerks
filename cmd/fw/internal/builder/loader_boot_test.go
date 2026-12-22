package builder

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// bootHarness drives the loader in node with a fake window, document and
// fetch. It prints one JSON object with the attribute state and the events
// the loader dispatched.
const bootHarness = `
const fs = require("fs");
const vm = require("vm");
const crypto = require("crypto");
const cfg = JSON.parse(process.argv[3]);
const src = fs.readFileSync(process.argv[2], "utf8");
const payload = new Uint8Array(Buffer.from(cfg.payloadB64, "base64"));
const attrs = {};
const events = [];
const calls = { compile: 0, streaming: 0, instantiate: 0, fetch: 0 };
const docEl = {
  setAttribute(k, v) { attrs[k] = String(v); },
  getAttribute(k) { return attrs[k] === undefined ? null : attrs[k]; }
};
const win = new EventTarget();
win.__FW_WASM_READY__ = !!cfg.readyBeforeStart;
win.dispatchEvent = EventTarget.prototype.dispatchEvent.bind(win);
const metas = cfg.metas || {};
const fakeEl = () => ({ style: {}, setAttribute() {}, getAttribute() { return null; }, appendChild() {}, addEventListener() {}, removeAttribute() {}, firstElementChild: null });
globalThis.window = win;
globalThis.document = {
  documentElement: docEl,
  currentScript: { src: "https://app.test/_fw/assets/loader.123.js", getAttribute() { return ""; } },
  querySelector(sel) {
    const m = /name="([^"]+)"/.exec(sel);
    if (m && metas[m[1]] !== undefined) return { content: String(metas[m[1]]) };
    return null;
  },
  createElement: fakeEl,
  getElementById() { return null; },
  addEventListener() {},
  removeEventListener() {},
  body: { appendChild() {} },
  head: { appendChild() {} }
};
globalThis.navigator = {};
globalThis.CustomEvent = CustomEvent;
globalThis.Go = class { constructor() { this.importObject = {}; } run() { return new Promise(() => {}); } };
globalThis.WebAssembly = {
  validate() { return true; },
  // Node's own fetch stack compiles wasm through the same global, so only
  // calls made from the loader script are counted.
  compile: async (buf) => { if (fromLoader()) calls.compile++; return { size: buf.byteLength }; },
  instantiate: async () => { if (fromLoader()) calls.instantiate++; return { exports: {} }; },
  instantiateStreaming: cfg.streaming ? async (resp) => {
    calls.streaming++;
    const buf = await resp.arrayBuffer();
    return { module: { size: buf.byteLength }, instance: {} };
  } : undefined
};
function fromLoader() { return /loader\.js:\d+/.test(new Error().stack); }
function bodyStream(bytes, chunk) {
  const parts = [];
  for (let i = 0; i < bytes.length; i += chunk) parts.push(bytes.slice(i, i + chunk));
  let i = 0;
  return new ReadableStream({ pull(c) { if (i >= parts.length) { c.close(); return; } c.enqueue(parts[i++]); } });
}
globalThis.fetch = async (url, opts) => {
  calls.fetch++;
  if (cfg.fetchFails) throw new TypeError("network down");
  return new Response(bodyStream(payload, 10), { status: 200, headers: { "Content-Type": "application/wasm", "Content-Encoding": "br" } });
};
win.addEventListener("fw:boot-progress", (ev) => events.push({ type: "progress", loaded: ev.detail.loaded, total: ev.detail.total }));
win.addEventListener("fw:boot-error", (ev) => events.push({ type: "error", code: ev.detail.code }));
const out = {};
(async () => {
  vm.runInThisContext(src, { filename: "loader.js" });
  const settle = async () => { for (let i = 0; i < 200; i++) await new Promise((r) => setImmediate(r)); };
  await settle();
  out.afterBoot = attrs["data-fw-boot"] || "";
  if (cfg.fireReady) {
    win.dispatchEvent(new Event("fw:ready"));
    await settle();
  }
  out.final = attrs["data-fw-boot"] || "";
  out.events = events;
  out.calls = calls;
  console.log("BOOT_RESULT " + JSON.stringify(out));
  process.exit(0);
})().catch((err) => { console.error(err); process.exit(1); });
`

type bootRun struct {
	AfterBoot string `json:"afterBoot"`
	Final     string `json:"final"`
	Events    []struct {
		Type   string `json:"type"`
		Loaded int64  `json:"loaded"`
		Total  int64  `json:"total"`
		Code   string `json:"code"`
	} `json:"events"`
	Calls struct {
		Compile   int `json:"compile"`
		Streaming int `json:"streaming"`
		Fetch     int `json:"fetch"`
	} `json:"calls"`
}

type bootCase struct {
	name       string
	streaming  bool
	sri        bool
	size       string // fw-wasm-size meta; "" omits it
	fetchFails bool
	ready      bool // readyBeforeStart
	fireReady  bool
}

func runBootCase(t *testing.T, loaderPath string, payload []byte, c bootCase) bootRun {
	t.Helper()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available for loader boot test")
	}
	dir := t.TempDir()
	harnessPath := filepath.Join(dir, "boot_harness.cjs")
	if err := os.WriteFile(harnessPath, []byte(bootHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	metas := map[string]string{}
	if c.size != "" {
		metas["fw-wasm-size"] = c.size
	}
	if c.sri {
		sum := sha512.Sum384(payload)
		metas["fw-wasm-sri"] = "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
	}
	metas["fw-wasm"] = "/_fw/assets/app.test.wasm"
	cfgJSON, err := json.Marshal(map[string]any{
		"payloadB64":       base64.StdEncoding.EncodeToString(payload),
		"streaming":        c.streaming,
		"metas":            metas,
		"fetchFails":       c.fetchFails,
		"readyBeforeStart": c.ready,
		"fireReady":        c.fireReady,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, loaderPath, string(cfgJSON)).CombinedOutput()
	if err != nil {
		t.Fatalf("boot harness failed: %v\n%s", err, out)
	}
	_, line, found := bytes.Cut(out, []byte("BOOT_RESULT "))
	if !found {
		t.Fatalf("no BOOT_RESULT in harness output:\n%s", out)
	}
	var res bootRun
	if err := json.Unmarshal(bytes.TrimSpace(line), &res); err != nil {
		t.Fatalf("decode harness output: %v\n%s", err, out)
	}
	return res
}

// bootPayload is 30 bytes, streamed in 10-byte chunks.
var bootPayload = bytes.Repeat([]byte("0123456789"), 3)

func TestLoaderBootStateAndProgress(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for loader boot test")
	}
	variants := map[string]string{"readable": LoaderJS()}
	minified, err := minifyScript("loader.js", []byte(LoaderJS()))
	if err != nil {
		t.Fatal(err)
	}
	variants["minified"] = string(minified)

	cases := []bootCase{
		{name: "streaming-sized", streaming: true, size: "30", fireReady: true},
		{name: "sri-sized", sri: true, size: "30", fireReady: true},
		{name: "sri-unknown-total", sri: true, fireReady: false},
		{name: "clamped-to-total", sri: true, size: "20"},
		{name: "failed-fetch", fetchFails: true},
		{name: "already-ready", ready: true, size: "30"},
	}
	for vname, src := range variants {
		loaderPath := filepath.Join(t.TempDir(), "loader.js")
		if err := os.WriteFile(loaderPath, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			t.Run(vname+"/"+c.name, func(t *testing.T) {
				got := runBootCase(t, loaderPath, bootPayload, c)
				switch c.name {
				case "streaming-sized":
					if got.Calls.Streaming != 1 || got.Calls.Compile != 0 {
						t.Fatalf("streaming path not used: %+v", got.Calls)
					}
					wantProgress(t, got, []int64{10, 20, 30}, 30)
					if got.AfterBoot != "loading" || got.Final != "ready" {
						t.Fatalf("boot state = %q then %q, want loading then ready", got.AfterBoot, got.Final)
					}
				case "sri-sized":
					if got.Calls.Compile != 1 {
						t.Fatalf("SRI path must compile after verification: %+v", got.Calls)
					}
					wantProgress(t, got, []int64{10, 20, 30}, 30)
					if got.Final != "ready" {
						t.Fatalf("final state = %q, want ready", got.Final)
					}
				case "sri-unknown-total":
					wantProgress(t, got, []int64{10, 20, 30}, 0)
					if got.Final != "loading" {
						t.Fatalf("final state = %q, want loading before fw:ready", got.Final)
					}
				case "clamped-to-total":
					for _, ev := range got.Events {
						if ev.Type == "progress" && ev.Loaded > ev.Total {
							t.Fatalf("loaded %d exceeds total %d", ev.Loaded, ev.Total)
						}
					}
					wantProgress(t, got, []int64{10, 20, 20}, 20)
				case "failed-fetch":
					if got.Final != "error" {
						t.Fatalf("final state = %q, want error", got.Final)
					}
					if len(got.Events) != 1 || got.Events[0].Type != "error" || got.Events[0].Code != "FW-RUNTIME-EXIT" {
						t.Fatalf("events = %+v, want one fw:boot-error", got.Events)
					}
				case "already-ready":
					if got.AfterBoot != "ready" {
						t.Fatalf("boot state = %q, want ready when Wasm was already ready", got.AfterBoot)
					}
				}
			})
		}
	}
}

func wantProgress(t *testing.T, got bootRun, loaded []int64, total int64) {
	t.Helper()
	var seen []int64
	for _, ev := range got.Events {
		if ev.Type != "progress" {
			continue
		}
		if ev.Total != total {
			t.Fatalf("progress total = %d, want %d", ev.Total, total)
		}
		seen = append(seen, ev.Loaded)
	}
	if len(seen) != len(loaded) {
		t.Fatalf("progress loaded values = %v, want %v", seen, loaded)
	}
	for i := range loaded {
		if seen[i] != loaded[i] {
			t.Fatalf("progress loaded values = %v, want %v", seen, loaded)
		}
	}
}
