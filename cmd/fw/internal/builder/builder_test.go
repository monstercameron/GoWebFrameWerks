package builder

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestPrecompressFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app.wasm")
	payload := bytes.Repeat([]byte("gowebframewerks-wasm-payload-"), 128)
	if err := os.WriteFile(src, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	stats, _, err := PrecompressFile(context.Background(), src, []string{"br", "gz"})
	if err != nil {
		t.Fatalf("PrecompressFile() err = %v", err)
	}
	if stats.BrotliBytes <= 0 || stats.GzipBytes <= 0 {
		t.Fatalf("expected positive compressed sizes, got %+v", stats)
	}

	// Verify gzip round-trip.
	gzRaw, err := os.ReadFile(src + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzRaw))
	if err != nil {
		t.Fatal(err)
	}
	gotGZ, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !bytes.Equal(gotGZ, payload) {
		t.Fatalf("gzip round-trip mismatch")
	}

	// Verify brotli round-trip.
	brRaw, err := os.ReadFile(src + ".br")
	if err != nil {
		t.Fatal(err)
	}
	gotBR, err := io.ReadAll(brotli.NewReader(bytes.NewReader(brRaw)))
	if err != nil || !bytes.Equal(gotBR, payload) {
		t.Fatalf("brotli round-trip mismatch")
	}
}

func TestExport(t *testing.T) {
	distDir := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.wasm"), []byte("wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.wasm.br"), []byte("br"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "wasm_exec.def.js"), []byte("wasm_exec"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "loader.123.js"), []byte("loader"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.sym.json"), []byte(`{"functions":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate an accidentally present server binary in dist/; Export MUST exclude it.
	if err := os.WriteFile(filepath.Join(distDir, "server"), []byte("ELF-server-secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.EmitManifest(distDir, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "abc",
		Assets: config.ManifestAssets{
			Wasm:     "app.abc.wasm",
			WasmExec: "wasm_exec.def.js",
			Loader:   "loader.123.js",
			SymMap:   "app.abc.sym.json",
		},
	}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"

	outCF := filepath.Join(t.TempDir(), "cf-out")
	res, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  outCF,
		Target:  "cloudflare",
		Config:  cfg,
	})
	if err != nil {
		t.Fatalf("Export(cloudflare) err = %v", err)
	}
	headersBytes, err := os.ReadFile(filepath.Join(outCF, "_headers"))
	if err != nil {
		t.Fatalf("missing _headers: %v", err)
	}
	if strings.Contains(string(headersBytes), "Content-Encoding") {
		t.Fatalf("_headers must not set Content-Encoding on raw .wasm")
	}
	// Assets MUST live under _fw/assets/, never root; server & sym.json MUST be excluded.
	for _, want := range []string{
		filepath.Join(outCF, "_fw", "assets", "app.abc.wasm"),
		filepath.Join(outCF, "_fw", "assets", "wasm_exec.def.js"),
		filepath.Join(outCF, "_fw", "assets", "loader.123.js"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("missing exported asset %s: %v", want, err)
		}
	}
	for _, unwanted := range []string{
		filepath.Join(outCF, "server"),
		filepath.Join(outCF, "_fw", "assets", "server"),
		filepath.Join(outCF, "_fw", "assets", "app.abc.sym.json"),
		filepath.Join(outCF, "_fw", "assets", "app.abc.wasm.br"),
		filepath.Join(outCF, "app.abc.wasm"),
	} {
		if _, err := os.Stat(unwanted); !os.IsNotExist(err) {
			t.Fatalf("unwanted file %s must not be exported", unwanted)
		}
	}
	indexBytes, err := os.ReadFile(filepath.Join(outCF, "index.html"))
	if err != nil {
		t.Fatalf("missing generated index.html: %v", err)
	}
	indexHTML := string(indexBytes)
	for _, want := range []string{"/_fw/assets/wasm_exec.def.js", "/_fw/assets/loader.123.js", "/_fw/assets/app.abc.wasm"} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("index.html missing %q:\n%s", want, indexHTML)
		}
	}
	if len(res.Files) == 0 {
		t.Fatalf("expected exported files list")
	}

	// Verify SSRMode=stream without --allow-csr-fallback fails.
	cfgStream := config.Default()
	if _, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  filepath.Join(t.TempDir(), "fail-out"),
		Target:  "nginx",
		Config:  cfgStream,
	}); err == nil {
		t.Fatalf("expected Export() to fail when ssrMode=stream without --allow-csr-fallback")
	}
}

func TestLoaderJSAndDockerfile(t *testing.T) {
	loader := LoaderJS()
	if !strings.Contains(loader, "WorkerGlobalScope") || !strings.Contains(loader, "instantiateStreaming") {
		t.Fatalf("LoaderJS missing worker or instantiateStreaming support")
	}
	if !strings.Contains(loader, "buildHash") || !strings.Contains(loader, "data-fw-build") || !strings.Contains(loader, `meta("fw-build") ||`) {
		t.Fatalf("LoaderJS must expose buildHash from meta(\"fw-build\"), data-fw-build, or wasm filename")
	}
	for _, want := range []string{"spawnWorker()", "wasmModule", "wasmExecURL", "buildHash", "onExit(", "fw:exit", "__fw_exit_banner", "__FW_HOTSWAPPING__", "sendBeacon", "fw-telemetry", "__FW_TELEMETRY_ENDPOINT__", "FW-RUNTIME-EXIT", "__fwRecentActions", "fw-request-id"} {
		if !strings.Contains(loader, want) {
			t.Fatalf("LoaderJS missing %q in loader runtime", want)
		}
	}
	df := DockerfileTemplate("./cmd/server")
	for _, want := range []string{
		"FROM scratch",
		"CGO_ENABLED=0",
		"USER 65534:65534",
		"HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD [\"/server\", \"--healthcheck\"]",
		"fw release",
		"//go:embed dist/*",
		"COPY --from=builder /src/dist /dist",
		"no curl/wget",
	} {
		if !strings.Contains(df, want) {
			t.Fatalf("DockerfileTemplate missing %q:\n%s", want, df)
		}
	}
}

func TestLoaderJSExitRecoveryBehavior(t *testing.T) {
	runLoaderExitRecovery(t, LoaderJS())
}

// TestLoaderJSMinifiedExitRecoveryBehavior runs the same scenarios against the
// minified loader that release builds ship.
func TestLoaderJSMinifiedExitRecoveryBehavior(t *testing.T) {
	src, err := minifyScript("loader.js", []byte(LoaderJS()))
	if err != nil {
		t.Fatal(err)
	}
	runLoaderExitRecovery(t, string(src))
}

func runLoaderExitRecovery(t *testing.T, loaderSrc string) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available for LoaderJS execution test")
	}
	dir := t.TempDir()
	loaderPath := filepath.Join(dir, "loader.js")
	if err := os.WriteFile(loaderPath, []byte(loaderSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	harness := `
const fs = require("fs");
const vm = require("vm");
const code = fs.readFileSync(process.argv[2], "utf8");

function runScenario(mode) {
  let banner = null;
  let reloaded = false;
  let exitEventDetail = null;
  let hookDetail = null;
  const beaconCalls = [];
  const listeners = new Map();
  const docListeners = new Map();
  const docListenerOpts = {};

  function makeEl(tag) {
    const el = {
      tagName: tag.toUpperCase(),
      id: "",
      textContent: "",
      style: {},
      attrs: {},
      children: [],
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return this.attrs[k] || ""; },
      appendChild(c) {
        this.children.push(c);
        if (c.id === "__fw_exit_banner") banner = c;
        return c;
      },
      addEventListener(ev, fn) {
        if (ev === "click") this.onClick = fn;
      },
      querySelectorAll() { return []; }
    };
    return el;
  }

  const body = makeEl("body");
  const doc = {
    body,
    currentScript: { src: "https://example.test/_fw/assets/loader.123.js", getAttribute() { return ""; } },
    addEventListener(ev, fn, opts) {
      docListenerOpts[ev] = opts;
      const arr = docListeners.get(ev) || [];
      arr.push(fn);
      docListeners.set(ev, arr);
    },
    dispatchDocEvent(ev) {
      for (const fn of (docListeners.get(ev.type) || [])) fn(ev);
    },
    querySelector(sel) {
      if (sel === 'meta[name="fw-wasm"]') return { content: "/_fw/assets/app.deadbeef0123.wasm" };
      if (sel === 'meta[name="fw-exit-message"]') return mode === "custom-msg" ? { content: "Custom crash title" } : null;
      if (sel === 'meta[name="fw-telemetry"]') return (mode === "crash-beacon" || mode === "hotswap") ? { content: "/_fw/telemetry" } : null;
      if (sel === 'meta[name="fw-request-id"]') return mode === "crash-beacon" ? { content: "req-abc-123" } : null;
      return null;
    },
    getElementById(id) { return id === "__fw_exit_banner" ? banner : null; },
    createElement: makeEl
  };

  const sandbox = {
    console: { error() {}, warn() {}, log() {} },
    document: doc,
    CustomEvent: class CustomEvent {
      constructor(type, init) {
        this.type = type;
        this.cancelable = !!(init && init.cancelable);
        this.detail = init ? init.detail : null;
        this.defaultPrevented = false;
      }
      preventDefault() { if (this.cancelable) this.defaultPrevented = true; }
    },
    WebAssembly: {
      instantiateStreaming: async () => ({ module: {}, instance: {} })
    },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new ArrayBuffer(0) }),
    Go: class Go {
      constructor() { this.importObject = {}; }
      exit() {}
      run() {
        if (mode === "exit-code") {
          this.exit(2);
          return Promise.resolve();
        }
        if (mode === "oom") {
          return Promise.reject(new RangeError("WebAssembly.Memory.grow(): out of memory"));
        }
        if (mode === "oom-bounds") {
          return Promise.reject(new Error("RuntimeError: memory access out of bounds"));
        }
        if (mode === "oom-word") {
          return Promise.reject(new Error("wasm OOM crash"));
        }
        if (mode === "crash-beacon") {
          return Promise.reject(new Error("boom"));
        }
        if (mode === "hotswap") {
          sandbox.window.__FW_HOTSWAPPING__ = true;
          return Promise.resolve();
        }
        return Promise.resolve();
      }
    },
    navigator: {
      sendBeacon(url, blob) {
        beaconCalls.push({ url, blob });
        return true;
      }
    },
    URL,
    Blob,
    Promise,
    setTimeout
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.location = { pathname: "/dashboard", search: "?tab=overview", reload() { reloaded = true; } };
  sandbox.addEventListener = (t, fn) => {
    const arr = listeners.get(t) || [];
    arr.push(fn);
    listeners.set(t, arr);
  };
  sandbox.dispatchEvent = (ev) => {
    exitEventDetail = ev.detail;
    for (const fn of (listeners.get(ev.type) || [])) fn(ev);
    return !ev.defaultPrevented;
  };
  if (mode === "event-prevent") {
    sandbox.addEventListener("fw:exit", (ev) => ev.preventDefault());
  }
  if (mode === "hook-suppress" || mode === "crash-beacon") {
    sandbox.__FW_ON_EXIT__ = (info) => { hookDetail = info; return false; };
  }

  vm.runInNewContext(code, sandbox);
  if (mode === "crash-beacon") {
    const makeTarget = (tag, id, attrs, value) => ({
      tagName: tag,
      id: id || "",
      value: value || "",
      getAttribute(k) { return (attrs && attrs[k]) || ""; }
    });
    for (let i = 0; i < 6; i++) {
      doc.dispatchDocEvent({ type: "click", target: makeTarget("BUTTON", "btn-" + i) });
    }
    doc.dispatchDocEvent({ type: "keydown", key: "S", target: makeTarget("INPUT", "pw-field", { type: "password" }, "super-secret-password") });
    doc.dispatchDocEvent({ type: "keydown", key: "x", target: makeTarget("INPUT", "", { "data-testid": "search-box" }, "private-query") });
    doc.dispatchDocEvent({ type: "click", target: makeTarget("BUTTON", "", { "aria-label": "Save changes" }) });
    doc.dispatchDocEvent({ type: "click", target: makeTarget("A", "nav-home") });
    doc.dispatchDocEvent({ type: "click", target: makeTarget("DIV", "", { "data-testid": "card-1" }) });
    doc.dispatchDocEvent({ type: "submit", target: makeTarget("FORM", "checkout-form") });
  }
  return new Promise((resolve) => setTimeout(async () => {
    const decodedBeacons = [];
    for (const c of beaconCalls) {
      decodedBeacons.push({
        url: c.url,
        type: c.blob ? c.blob.type : "",
        body: c.blob && typeof c.blob.text === "function" ? JSON.parse(await c.blob.text()) : null
      });
    }
    resolve({
      hasBanner: !!banner,
      role: banner ? banner.attrs.role : "",
      title: banner ? banner.children[0].children[0].textContent : "",
      detail: banner ? banner.children[0].children[1].textContent : "",
      reloadWorks: banner ? (banner.children[1].onClick(), reloaded) : false,
      exitEventDetail,
      hookDetail,
      docListenerOpts,
      beacons: decodedBeacons
    });
  }, 25));
}

(async () => {
  const r1 = await runScenario("exit-code");
  if (!r1.hasBanner || r1.role !== "alert" || !r1.detail.includes("[FW-RUNTIME-EXIT]") || !r1.detail.includes("code 2") || !r1.reloadWorks) {
    throw new Error("exit-code scenario failed: " + JSON.stringify(r1));
  }
  const r2 = await runScenario("oom");
  if (!r2.hasBanner || !r2.title.toLowerCase().includes("memory") || !r2.detail.includes("[FW-RUNTIME-EXIT]") || !r2.detail.includes("out of memory") || !r2.detail.includes("WebAssembly memory") || !r2.exitEventDetail || r2.exitEventDetail.oom !== true) {
    throw new Error("oom scenario failed: " + JSON.stringify(r2));
  }
  const r2b = await runScenario("oom-bounds");
  if (!r2b.hasBanner || !r2b.title.toLowerCase().includes("memory") || !r2b.detail.includes("WebAssembly memory") || !r2b.exitEventDetail || r2b.exitEventDetail.oom !== true) {
    throw new Error("oom-bounds scenario failed: " + JSON.stringify(r2b));
  }
  const r2c = await runScenario("oom-word");
  if (!r2c.hasBanner || !r2c.title.toLowerCase().includes("memory") || !r2c.detail.includes("WebAssembly memory") || !r2c.exitEventDetail || r2c.exitEventDetail.oom !== true) {
    throw new Error("oom-word scenario failed: " + JSON.stringify(r2c));
  }
  const r3 = await runScenario("event-prevent");
  if (r3.hasBanner || !r3.exitEventDetail || r3.exitEventDetail.fwCode !== "FW-RUNTIME-EXIT") {
    throw new Error("event-prevent scenario failed: " + JSON.stringify(r3));
  }
  const r4 = await runScenario("hook-suppress");
  if (r4.hasBanner || !r4.hookDetail || r4.hookDetail.fwCode !== "FW-RUNTIME-EXIT") {
    throw new Error("hook-suppress scenario failed: " + JSON.stringify(r4));
  }
  const r5 = await runScenario("hotswap");
  if (r5.hasBanner || r5.exitEventDetail || r5.beacons.length !== 0) {
    throw new Error("hotswap scenario failed: " + JSON.stringify(r5));
  }
  const r6 = await runScenario("custom-msg");
  if (!r6.hasBanner || r6.title !== "Custom crash title" || !r6.detail.includes("[FW-RUNTIME-EXIT]")) {
    throw new Error("custom-msg scenario failed: " + JSON.stringify(r6));
  }
  const r7 = await runScenario("crash-beacon");
  for (const evName of ["click", "keydown", "submit"]) {
    const opts = r7.docListenerOpts[evName];
    if (!opts || opts.capture !== true || opts.passive !== true) {
      throw new Error("missing passive capture listener for " + evName + ": " + JSON.stringify(r7.docListenerOpts));
    }
  }
  if (r7.hasBanner || r7.beacons.length !== 1 || r7.beacons[0].url !== "/_fw/telemetry" || r7.beacons[0].type !== "application/json") {
    throw new Error("crash-beacon delivery failed: " + JSON.stringify(r7));
  }
  const body = r7.beacons[0].body;
  const evDetail = r7.exitEventDetail;
  const hook = r7.hookDetail;
  const expectedFields = (obj, label) => {
    if (!obj || obj.fwCode !== "FW-RUNTIME-EXIT" || obj.code !== 1 || obj.error !== "Error: boom" || obj.oom !== false || obj.buildHash !== "deadbeef0123" || obj.requestId !== "req-abc-123" || obj.route !== "/dashboard?tab=overview") {
      throw new Error("crash-beacon " + label + " fields mismatch: " + JSON.stringify(obj));
    }
    if (typeof obj.stack !== "string" || !obj.stack.includes("Error: boom")) {
      throw new Error("crash-beacon " + label + " missing stack: " + JSON.stringify(obj));
    }
    if (!Array.isArray(obj.recentActions) || obj.recentActions.length !== 10) {
      throw new Error("crash-beacon " + label + " recentActions not capped at 10: " + JSON.stringify(obj));
    }
    const raw = JSON.stringify(obj);
    if (raw.includes("super-secret-password") || raw.includes("private-query") || raw.includes('"key"')) {
      throw new Error("crash-beacon " + label + " leaked sensitive input data: " + raw);
    }
    const targets = obj.recentActions.map((a) => a.target);
    if (
      targets[0] !== "button#btn-2" ||
      targets[4] !== "input#pw-field" ||
      targets[5] !== 'input[data-testid="search-box"]' ||
      targets[6] !== 'button[aria-label="Save changes"]' ||
      targets[9] !== "form#checkout-form" ||
      obj.recentActions[9].kind !== "submit" ||
      typeof obj.recentActions[9].ts !== "number"
    ) {
      throw new Error("crash-beacon " + label + " unexpected recentActions: " + JSON.stringify(obj.recentActions));
    }
  };
  if (body.type !== "crash" || body.url !== "/dashboard") {
    throw new Error("crash-beacon envelope mismatch: " + JSON.stringify(body));
  }
  expectedFields(body, "beacon");
  expectedFields(evDetail, "event");
  expectedFields(hook, "hook");
  console.log("ALL_LOADER_EXIT_SCENARIOS_OK");
})().catch((err) => { console.error(err); process.exit(1); });
`
	harnessPath := filepath.Join(dir, "test_loader.cjs")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nodeBin, harnessPath, loaderPath)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ALL_LOADER_EXIT_SCENARIOS_OK") {
		t.Fatalf("LoaderJS exit recovery test failed: err=%v\n%s", err, string(out))
	}
}

func TestReleaseServerBinOutsideDistAndDockerForceGuard(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/reltest\n\ngo 1.25.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte("//go:build js && wasm\n\npackage main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "server", "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Build.WasmOpt = "off"
	cfg.Build.Compress = nil

	// Write an existing custom Dockerfile first.
	dfPath := filepath.Join(dir, "Dockerfile")
	customDF := "FROM alpine:3.20\n# custom\n"
	if err := os.WriteFile(dfPath, []byte(customDF), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without --force, Release --docker must refuse to overwrite existing Dockerfile.
	if _, err := Release(context.Background(), ReleaseOptions{
		ProjectDir: dir,
		Config:     cfg,
		Docker:     true,
		Force:      false,
	}); err == nil {
		t.Fatalf("expected Release with Docker=true and Force=false to refuse overwriting existing Dockerfile")
	}
	gotDF, _ := os.ReadFile(dfPath)
	if string(gotDF) != customDF {
		t.Fatalf("existing Dockerfile was overwritten without Force=true")
	}

	// With Force=true, Release succeeds, overwrites Dockerfile, and places server binary outside dist/.
	res, err := Release(context.Background(), ReleaseOptions{
		ProjectDir: dir,
		Config:     cfg,
		Docker:     true,
		Force:      true,
	})
	if err != nil {
		t.Fatalf("Release(Docker=true, Force=true) err = %v", err)
	}
	if strings.Contains(filepath.ToSlash(res.ServerBin), "/dist/") {
		t.Fatalf("ServerBin %q must NOT be inside dist/", res.ServerBin)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "server")); !os.IsNotExist(err) {
		t.Fatalf("dist/server must not exist")
	}
	if _, err := os.Stat(res.ServerBin); err != nil {
		t.Fatalf("expected ServerBin at %s: %v", res.ServerBin, err)
	}
	overwrittenDF, _ := os.ReadFile(dfPath)
	if !strings.Contains(string(overwrittenDF), "FROM scratch") {
		t.Fatalf("expected Dockerfile to be overwritten with Force=true")
	}
}

func TestExportRejectsDistSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	distDir := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkSub := filepath.Join(distDir, "leak")
	if err := os.Symlink(outside, linkSub); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("os.Symlink unavailable on this host: %v", err)
		}
		if jErr := exec.Command("cmd", "/c", "mklink", "/J", linkSub, outside).Run(); jErr != nil {
			t.Skipf("symlink and junction unavailable on this host: %v / %v", err, jErr)
		}
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	if _, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  filepath.Join(t.TempDir(), "out"),
		Target:  "nginx",
		Config:  cfg,
	}); err == nil {
		t.Fatalf("expected Export() to reject symlink/junction inside distDir")
	}
}

func TestWasmBuildEnvSIMD(t *testing.T) {
	lookup := func(env []string, key string) (string, bool) {
		prefix := key + "="
		for _, entry := range env {
			if strings.HasPrefix(entry, prefix) {
				return strings.TrimPrefix(entry, prefix), true
			}
		}
		return "", false
	}

	base := []string{"PATH=/usr/bin", "GOOS=linux", "GOARCH=amd64"}

	// 1. Dev profile without SIMD: no GOEXPERIMENT.
	envDev := wasmBuildEnv(base, BuildOptions{Profile: ProfileDev})
	if v, ok := lookup(envDev, "GOEXPERIMENT"); ok {
		t.Fatalf("dev without SIMD should not set GOEXPERIMENT, got %q", v)
	}
	if v, _ := lookup(envDev, "GOOS"); v != "js" {
		t.Fatalf("GOOS = %q, want js", v)
	}
	if v, _ := lookup(envDev, "GOARCH"); v != "wasm" {
		t.Fatalf("GOARCH = %q, want wasm", v)
	}

	// 2. Dev profile with opts.SIMD: GOEXPERIMENT=simd.
	envDevSIMD := wasmBuildEnv(base, BuildOptions{Profile: ProfileDev, SIMD: true})
	if v, ok := lookup(envDevSIMD, "GOEXPERIMENT"); !ok || v != "simd" {
		t.Fatalf("dev + opts.SIMD GOEXPERIMENT = %q (%v), want simd", v, ok)
	}

	// 3. Dev profile with Config.Build.SIMD: GOEXPERIMENT=simd.
	cfgSIMD := config.Default()
	cfgSIMD.Build.SIMD = true
	envCfgSIMD := wasmBuildEnv(base, BuildOptions{Profile: ProfileDev, Config: cfgSIMD})
	if v, ok := lookup(envCfgSIMD, "GOEXPERIMENT"); !ok || v != "simd" {
		t.Fatalf("dev + config.Build.SIMD GOEXPERIMENT = %q (%v), want simd", v, ok)
	}

	// 4. Release profile with SIMD: merges nojsonv2 and simd cleanly.
	envRelSIMD := wasmBuildEnv(base, BuildOptions{Profile: ProfileRelease, SIMD: true})
	if v, ok := lookup(envRelSIMD, "GOEXPERIMENT"); !ok || v != "nojsonv2,simd" {
		t.Fatalf("release + SIMD GOEXPERIMENT = %q (%v), want nojsonv2,simd", v, ok)
	}

	// 5. Existing GOEXPERIMENT in base env merges cleanly without duplicates.
	baseWithExp := append(append([]string(nil), base...), "GOEXPERIMENT=arenas,simd")
	envMerged := wasmBuildEnv(baseWithExp, BuildOptions{Profile: ProfileRelease, SIMD: true})
	if v, ok := lookup(envMerged, "GOEXPERIMENT"); !ok || v != "arenas,simd,nojsonv2" {
		t.Fatalf("merged GOEXPERIMENT = %q (%v), want arenas,simd,nojsonv2", v, ok)
	}
}

func TestWasmOptArgsSharedFeatureFlags(t *testing.T) {
	hasFlag := func(args []string, want string) bool {
		for _, a := range args {
			if a == want {
				return true
			}
		}
		return false
	}

	shared := []string{
		"--enable-bulk-memory",
		"--enable-sign-ext",
		"--enable-mutable-globals",
		"--enable-nontrapping-float-to-int",
	}

	p1, p2 := wasmOptArgs(false, "app.sym", "raw.wasm", "dbg.wasm", "final.wasm")
	for _, flag := range shared {
		if !hasFlag(p1, flag) {
			t.Errorf("pass1 missing shared flag %q: %v", flag, p1)
		}
		if !hasFlag(p2, flag) {
			t.Errorf("pass2 missing shared flag %q: %v", flag, p2)
		}
	}
	if hasFlag(p1, "--enable-simd") || hasFlag(p2, "--enable-simd") {
		t.Errorf("unexpected --enable-simd when simdEnabled=false: p1=%v p2=%v", p1, p2)
	}

	p1SIMD, p2SIMD := wasmOptArgs(true, "app.sym", "raw.wasm", "dbg.wasm", "final.wasm")
	for _, flag := range append(append([]string(nil), shared...), "--enable-simd") {
		if !hasFlag(p1SIMD, flag) {
			t.Errorf("pass1 (SIMD) missing flag %q: %v", flag, p1SIMD)
		}
		if !hasFlag(p2SIMD, flag) {
			t.Errorf("pass2 (SIMD) missing flag %q: %v", flag, p2SIMD)
		}
	}
}

func TestExportNeverCopiesSymJSONOrWasmMap(t *testing.T) {
	distDir := filepath.Join(t.TempDir(), "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"app.abc123.wasm":     "wasm",
		"app.abc123.sym.json": `{"functions":{"1":"main.secret"}}`,
		"app.abc123.wasm.map": `{"version":3}`,
		"wasm_exec.def456.js": "wasm_exec",
		"loader.789012.js":    "loader",
	} {
		if err := os.WriteFile(filepath.Join(distDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.EmitManifest(distDir, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "abc123",
		Assets: config.ManifestAssets{
			Wasm:     "app.abc123.wasm",
			WasmExec: "wasm_exec.def456.js",
			Loader:   "loader.789012.js",
			SymMap:   "app.abc123.sym.json",
		},
	}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Features.SSRMode = "csr"

	outDir := filepath.Join(t.TempDir(), "public-out")
	res, err := Export(ExportOptions{
		DistDir: distDir,
		OutDir:  outDir,
		Target:  "nginx",
		Config:  cfg,
	})
	if err != nil {
		t.Fatalf("Export() err = %v", err)
	}

	// Ensure neither app.abc123.sym.json nor app.abc123.wasm.map appears anywhere under outDir.
	if walkErr := filepath.WalkDir(outDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if isPrivateSymbolFile(d.Name()) {
			t.Fatalf("private symbol/debug file leaked into export output: %s", p)
		}
		return nil
	}); walkErr != nil {
		t.Fatal(walkErr)
	}
	if len(res.Warnings) < 2 {
		t.Fatalf("expected warnings explaining excluded symbol files, got %v", res.Warnings)
	}
	joinedWarnings := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joinedWarnings, "app.abc123.sym.json") || !strings.Contains(joinedWarnings, ".fw/symbols") {
		t.Fatalf("expected warning mentioning app.abc123.sym.json and .fw/symbols, got:\n%s", joinedWarnings)
	}

	// A manifest that maliciously lists *.sym.json as a public asset MUST be refused.
	badDist := filepath.Join(t.TempDir(), "bad-dist")
	if err := os.MkdirAll(badDist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDist, "app.abc123.sym.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := config.EmitManifest(badDist, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "abc123",
		Assets: config.ManifestAssets{
			Wasm: "app.abc123.sym.json",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(ExportOptions{
		DistDir: badDist,
		OutDir:  filepath.Join(t.TempDir(), "bad-out"),
		Target:  "nginx",
		Config:  cfg,
	}); err == nil {
		t.Fatalf("expected Export() to refuse manifest listing *.sym.json as public asset")
	}
}

func TestDockerfileStripsSymbolsAndDocumentsWasmSource(t *testing.T) {
	df := DockerfileTemplate("./cmd/server")
	for _, want := range []string{
		"OPS-6",
		"rm -f /src/dist/*.sym.json /src/dist/*.wasm.map",
		".fw/symbols/",
		"//go:embed dist/*",
		"/app/dist",
	} {
		if !strings.Contains(df, want) {
			t.Fatalf("DockerfileTemplate missing %q:\n%s", want, df)
		}
	}
}

func TestBuildArgsExperimentalTags(t *testing.T) {
	countTagFlags := func(args []string) (int, string) {
		count := 0
		last := ""
		for _, a := range args {
			if strings.HasPrefix(a, "-tags=") {
				count++
				last = a
			}
		}
		return count, last
	}

	// 1. Default builds (Experimental=false) stay unchanged.
	relDefault := clientWasmBuildArgs(BuildOptions{Profile: ProfileRelease}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(relDefault); n != 1 || flag != "-tags=production" {
		t.Fatalf("release default tags: count=%d flag=%q args=%v", n, flag, relDefault)
	}
	devDefault := clientWasmBuildArgs(BuildOptions{Profile: ProfileDev}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(devDefault); n != 1 || flag != "-tags=fwdev" {
		t.Fatalf("dev default tags: count=%d flag=%q args=%v", n, flag, devDefault)
	}
	srvDefault := serverReleaseBuildArgs(ReleaseOptions{}, "bin/server", "./cmd/server")
	if n, flag := countTagFlags(srvDefault); n != 1 || flag != "-tags=production" {
		t.Fatalf("server default tags: count=%d flag=%q args=%v", n, flag, srvDefault)
	}

	// 2. Experimental=true appends fwexp alongside production and fwdev.
	relExp := clientWasmBuildArgs(BuildOptions{Profile: ProfileRelease, Experimental: true}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(relExp); n != 1 || flag != "-tags=production,fwexp" {
		t.Fatalf("release experimental tags: count=%d flag=%q args=%v", n, flag, relExp)
	}
	devExp := clientWasmBuildArgs(BuildOptions{Profile: ProfileDev, Experimental: true}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(devExp); n != 1 || flag != "-tags=fwdev,fwexp" {
		t.Fatalf("dev experimental tags: count=%d flag=%q args=%v", n, flag, devExp)
	}
	srvExp := serverReleaseBuildArgs(ReleaseOptions{Experimental: true}, "bin/server", "./cmd/server")
	if n, flag := countTagFlags(srvExp); n != 1 || flag != "-tags=production,fwexp" {
		t.Fatalf("server experimental tags: count=%d flag=%q args=%v", n, flag, srvExp)
	}

	// 3. Config.Build.Experimental enables fwexp without CLI flag.
	cfgExp := config.Default()
	cfgExp.Build.Experimental = true
	relCfgExp := clientWasmBuildArgs(BuildOptions{Profile: ProfileRelease, Config: cfgExp}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(relCfgExp); n != 1 || flag != "-tags=production,fwexp" {
		t.Fatalf("release config experimental tags: count=%d flag=%q args=%v", n, flag, relCfgExp)
	}
	srvCfgExp := serverReleaseBuildArgs(ReleaseOptions{Config: cfgExp}, "bin/server", "./cmd/server")
	if n, flag := countTagFlags(srvCfgExp); n != 1 || flag != "-tags=production,fwexp" {
		t.Fatalf("server config experimental tags: count=%d flag=%q args=%v", n, flag, srvCfgExp)
	}

	// 4. Custom -tags= flags merge cleanly with zero duplicates.
	cfgCustom := config.Default()
	cfgCustom.Build.Experimental = true
	cfgCustom.Build.Flags = []string{"-tags=production,fwexp,custom1", "-tags=custom1,custom2", "-a"}
	merged := clientWasmBuildArgs(BuildOptions{Profile: ProfileRelease, Config: cfgCustom, Experimental: true}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(merged); n != 1 || flag != "-tags=production,fwexp,custom1,custom2" {
		t.Fatalf("merged client tags: count=%d flag=%q args=%v", n, flag, merged)
	}
	hasA := false
	for _, a := range merged {
		if a == "-a" {
			hasA = true
		}
	}
	if !hasA {
		t.Fatalf("expected non-tags flag -a to be preserved: %v", merged)
	}

	mergedSrv := serverReleaseBuildArgs(ReleaseOptions{Config: cfgCustom, Experimental: true}, "bin/server", "./cmd/server")
	if n, flag := countTagFlags(mergedSrv); n != 1 || flag != "-tags=production,fwexp,custom1,custom2" {
		t.Fatalf("merged server tags: count=%d flag=%q args=%v", n, flag, mergedSrv)
	}

	// 5. Dev profile with custom tags and Experimental=false does not add fwexp.
	cfgDevCustom := config.Default()
	cfgDevCustom.Build.Flags = []string{"-tags=fwdev,customdev"}
	devMerged := clientWasmBuildArgs(BuildOptions{Profile: ProfileDev, Config: cfgDevCustom}, "out.wasm", "./cmd/client")
	if n, flag := countTagFlags(devMerged); n != 1 || flag != "-tags=fwdev,customdev" {
		t.Fatalf("merged dev tags (no exp): count=%d flag=%q args=%v", n, flag, devMerged)
	}
}

func TestLoaderJSSIMDAutoDetectAndFallback(t *testing.T) {
	loader := LoaderJS()
	if !strings.Contains(loader, "__fwSupportsSIMD") {
		t.Fatal("LoaderJS missing __fwSupportsSIMD helper")
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available for LoaderJS SIMD test")
	}
	dir := t.TempDir()
	loaderPath := filepath.Join(dir, "loader.js")
	if err := os.WriteFile(loaderPath, []byte(loader), 0o644); err != nil {
		t.Fatal(err)
	}

	harness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const code = fs.readFileSync(process.argv[2], "utf8");

async function runCase(opts) {
  const fetches = [];
  const doc = {
    body: { appendChild() {}, getElementById() { return null; } },
    currentScript: { src: "https://example.test/_fw/assets/loader.123.js", getAttribute() { return ""; } },
    addEventListener() {},
    querySelector(sel) {
      if (sel === 'meta[name="fw-wasm"]') return { content: "/_fw/assets/app.deadbeef0123.wasm" };
      if (sel === 'meta[name="fw-wasm-sri"]') return { content: "sha384-scalar" };
      if (opts.metaSimd && sel === 'meta[name="fw-wasm-simd"]') return { content: opts.metaSimd };
      if (opts.metaSimdSri && sel === 'meta[name="fw-wasm-simd-sri"]') return { content: opts.metaSimdSri };
      return null;
    },
    getElementById() { return null; },
    createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; }
  };

  const sandbox = {
    console: { error() {}, warn() {}, log() {} },
    document: doc,
    WebAssembly: {
      validate(bytes) {
        if (opts.validateThrows) throw new Error("validate unsupported");
        return opts.validateResult;
      },
      compile: async () => ({}),
      instantiate: async () => ({}),
      instantiateStreaming: async () => ({ module: {}, instance: {} })
    },
    fetch: async (url, init) => {
      fetches.push({ url, integrity: (init && init.integrity) || "" });
      return { ok: true, status: 200, arrayBuffer: async () => new ArrayBuffer(0) };
    },
    Go: class Go {
      constructor() { this.importObject = {}; }
      exit() {}
      run() { return Promise.resolve(); }
    },
    URL,
    Blob,
    Promise,
    setTimeout
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  if (opts.manifest) sandbox.__FW_MANIFEST__ = opts.manifest;
  if (opts.loaderOpts) sandbox.__FW_LOADER_OPTS__ = opts.loaderOpts;

  vm.runInNewContext(code, sandbox);
  await new Promise((r) => setTimeout(r, 15));
  return { fetches, loader: sandbox.__FW_LOADER__ };
}

(async () => {
  // 1. manifest.wasmSimd selected when WebAssembly.validate returns true.
  const r1 = await runCase({
    validateResult: true,
    manifest: {
      wasmSimd: "/_fw/assets/app.deadbeef0123.simd.wasm",
      wasmSimdIntegrity: "sha384-simd-manifest"
    }
  });
  assert.strictEqual(r1.fetches.length, 1);
  assert.strictEqual(r1.fetches[0].url, "/_fw/assets/app.deadbeef0123.simd.wasm");
  assert.strictEqual(r1.fetches[0].integrity, "sha384-simd-manifest");
  assert.strictEqual(r1.loader.simd, true);
  assert.strictEqual(r1.loader.buildHash, "deadbeef0123");

  // 2. Fallback to scalar when WebAssembly.validate returns false.
  const r2 = await runCase({
    validateResult: false,
    manifest: {
      wasmSimd: "/_fw/assets/app.deadbeef0123.simd.wasm",
      wasmSimdIntegrity: "sha384-simd-manifest"
    }
  });
  assert.strictEqual(r2.fetches.length, 1);
  assert.strictEqual(r2.fetches[0].url, "/_fw/assets/app.deadbeef0123.wasm");
  assert.strictEqual(r2.fetches[0].integrity, "sha384-scalar");
  assert.strictEqual(r2.loader.simd, false);

  // 3. meta("fw-wasm-simd") selected when WebAssembly.validate returns true.
  const r3 = await runCase({
    validateResult: true,
    metaSimd: "/_fw/assets/app.deadbeef0123.simd.wasm",
    metaSimdSri: "sha384-simd-meta"
  });
  assert.strictEqual(r3.fetches[0].url, "/_fw/assets/app.deadbeef0123.simd.wasm");
  assert.strictEqual(r3.fetches[0].integrity, "sha384-simd-meta");

  // 4. opts.wasmSimdUrl overrides manifest and meta.
  const r4 = await runCase({
    validateResult: true,
    metaSimd: "/_fw/assets/meta.simd.wasm",
    loaderOpts: {
      wasmSimdUrl: "/_fw/assets/opts.simd.wasm",
      wasmSimdIntegrity: "sha384-simd-opts"
    }
  });
  assert.strictEqual(r4.fetches[0].url, "/_fw/assets/opts.simd.wasm");
  assert.strictEqual(r4.fetches[0].integrity, "sha384-simd-opts");

  // 5. Fallback to scalar when WebAssembly.validate throws.
  const r5 = await runCase({
    validateThrows: true,
    metaSimd: "/_fw/assets/app.deadbeef0123.simd.wasm",
    metaSimdSri: "sha384-simd-meta"
  });
  assert.strictEqual(r5.fetches[0].url, "/_fw/assets/app.deadbeef0123.wasm");
  assert.strictEqual(r5.fetches[0].integrity, "sha384-scalar");
  assert.strictEqual(r5.loader.simd, false);

  // 6. Real V8 WebAssembly.validate check via the exact probe bytes in LoaderJS.
  const probe = new Uint8Array([0,97,115,109,1,0,0,0,1,5,1,96,0,1,123,3,2,1,0,10,10,1,8,0,65,0,253,15,253,98,11]);
  assert.strictEqual(typeof WebAssembly.validate(probe), "boolean");

  console.log("ALL_LOADER_SIMD_SCENARIOS_OK");
})().catch((err) => { console.error(err); process.exit(1); });
`
	harnessPath := filepath.Join(dir, "test_simd.cjs")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, loaderPath).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ALL_LOADER_SIMD_SCENARIOS_OK") {
		t.Fatalf("LoaderJS SIMD test failed: err=%v\n%s", err, string(out))
	}
}

func TestReleaseDualSIMDEmitsBothVariantsAndManifest(t *testing.T) {
	probe := exec.Command("go", "env", "GOARCH")
	probe.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOEXPERIMENT=simd")
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("toolchain rejects GOEXPERIMENT=simd for js/wasm (needs a newer Go than the 1.25.0 floor): %s", strings.TrimSpace(string(out)))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/dualsimd\n\ngo 1.25.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte("//go:build js && wasm\n\npackage main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "server", "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Build.WasmOpt = "off"
	cfg.Build.Compress = []string{"br", "gz"}

	res, err := Release(context.Background(), ReleaseOptions{
		ProjectDir: dir,
		Config:     cfg,
		DualSIMD:   true,
	})
	if err != nil {
		t.Fatalf("Release(DualSIMD=true) err = %v", err)
	}
	wantSIMD := "app." + res.Wasm.BuildHash + ".simd.wasm"
	if res.Wasm.WasmSIMD != wantSIMD {
		t.Fatalf("WasmSIMD = %q, want %q", res.Wasm.WasmSIMD, wantSIMD)
	}
	if !strings.HasPrefix(res.Wasm.WasmSIMDIntegrity, "sha384-") {
		t.Fatalf("WasmSIMDIntegrity = %q, want sha384- prefix", res.Wasm.WasmSIMDIntegrity)
	}
	for _, name := range []string{
		res.Wasm.WasmFile,
		res.Wasm.WasmFile + ".br",
		res.Wasm.WasmFile + ".gz",
		res.Wasm.WasmSIMD,
		res.Wasm.WasmSIMD + ".br",
		res.Wasm.WasmSIMD + ".gz",
	} {
		fi, statErr := os.Stat(filepath.Join(res.Wasm.OutDir, name))
		if statErr != nil || fi.Size() == 0 {
			t.Fatalf("expected non-empty release artifact %s (err=%v)", name, statErr)
		}
	}

	rawManifest, err := os.ReadFile(filepath.Join(res.Wasm.OutDir, "fw-manifest.json"))
	if err != nil {
		t.Fatalf("read fw-manifest.json: %v", err)
	}
	var m config.Manifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		t.Fatalf("unmarshal fw-manifest.json: %v", err)
	}
	if m.Assets.WasmSIMD != wantSIMD {
		t.Fatalf("manifest wasmSimd = %q, want %q", m.Assets.WasmSIMD, wantSIMD)
	}
	if m.Assets.WasmSIMDIntegrity != res.Wasm.WasmSIMDIntegrity {
		t.Fatalf("manifest wasmSimdIntegrity = %q, want %q", m.Assets.WasmSIMDIntegrity, res.Wasm.WasmSIMDIntegrity)
	}
	if m.SRI[wantSIMD] != res.Wasm.WasmSIMDIntegrity {
		t.Fatalf("manifest sri[%s] = %q, want %q", wantSIMD, m.SRI[wantSIMD], res.Wasm.WasmSIMDIntegrity)
	}
}
