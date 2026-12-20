import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import crypto from "node:crypto";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_HASH = "deadbeef1234";

// Chromium and temp-dir cleanup. The registry lives on globalThis because
// run-jest.mjs imports each test file as a fresh module: the exit and signal
// handlers are installed once per process, and they kill any browser still
// running (by PID, never by image name) and delete its profile directory.
const chromiumRegistry = (globalThis.__fwChromiumRegistry ??= (() => {
  const live = new Set();
  const killTree = (proc) => {
    if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return;
    try {
      if (process.platform === "win32") {
        execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
      } else {
        process.kill(-proc.pid, "SIGKILL");
      }
    } catch {
      try { proc.kill("SIGKILL"); } catch {}
    }
  };
  // Windows keeps the profile locked until the whole browser tree has exited.
  const removeDir = (dir) => {
    try { fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }); } catch {}
  };
  process.on("exit", () => {
    for (const e of live) { killTree(e.proc); removeDir(e.dir); }
    live.clear();
  });
  for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => process.exit(130));
  return { live, killTree, removeDir };
})());

// spawnTracked starts a child that closeChild later kills as a tree. On POSIX the
// child leads its own process group so the group kill reaches its helpers.
function spawnTracked(binary, args, dir, stdio) {
  const proc = spawn(binary, args, { stdio, detached: process.platform !== "win32" });
  const entry = { proc, dir, closed: new Promise((resolve) => { proc.once("close", resolve); proc.once("error", resolve); }) };
  chromiumRegistry.live.add(entry);
  return proc;
}

// closeChild kills proc's whole tree, waits for it to exit, then deletes dir.
async function closeChild(proc, dir) {
  const entry = [...chromiumRegistry.live].find((e) => e.proc === proc);
  chromiumRegistry.killTree(proc);
  if (entry) await Promise.race([entry.closed, new Promise((r) => setTimeout(r, 10000).unref())]);
  if (dir) chromiumRegistry.removeDir(dir);
  if (entry) chromiumRegistry.live.delete(entry);
}

function findChromiumBinary() {
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const candidates = [
    process.env.CHROME_BIN,
    path.join(localAppData, "ms-playwright", "chromium-1234", "chrome-win64", "chrome.exe"),
    path.join(localAppData, "ms-playwright", "chromium-1228", "chrome-win64", "chrome.exe"),
    path.join(localAppData, "ms-playwright", "chromium_headless_shell-1234", "chrome-headless-shell-win64", "chrome-headless-shell.exe"),
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome"
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable (set CHROME_BIN to override).");
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-csp-browser-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-background-timer-throttling",
      "--disable-backgrounding-occluded-windows",
      "--disable-renderer-backgrounding",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "about:blank"
    ];

    const proc = spawnTracked(binaryPath, args, userDataDir, ["ignore", "pipe", "pipe"]);
    let stderr = "";
    let settled = false;
    const timer = setTimeout(() => {
      if (!settled) {
        settled = true;
        closeChild(proc, userDataDir).then(() => reject(new Error(`Timed out waiting for Chromium DevTools port. stderr:\n${stderr}`)));
      }
    }, 15000);

    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        const wsUrl = new URL(m[1]);
        resolve({ proc, port: Number(wsUrl.port), userDataDir });
      }
    });
    const lastStderr = () => stderr.split(/\r?\n/).filter(Boolean).slice(-20).join("\n");
    proc.on("error", (err) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        closeChild(proc, userDataDir).then(() => reject(new Error(`Chromium failed to start (${binaryPath}): ${err.message}`)));
      }
    });
    // "close" fires after stderr is drained, so the last lines are complete.
    proc.on("close", (code, signal) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        closeChild(proc, userDataDir).then(() => reject(new Error(`Chromium exited before DevTools was ready (code ${code}, signal ${signal}). Last stderr lines:\n${lastStderr()}`)));
      }
    });
  });
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.crashed = false;
    this.events = new Map();
    this.ready = new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error("CDP websocket did not open within 15s")), 15000);
      this.ws.addEventListener("open", () => { clearTimeout(timer); resolve(); });
      this.ws.addEventListener("error", (err) => { clearTimeout(timer); reject(err); });
      this.ws.addEventListener("close", () => { clearTimeout(timer); reject(new Error("CDP websocket closed before it opened")); });
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const entry = this.pending.get(msg.id);
        if (entry) {
          this.pending.delete(msg.id);
          if (msg.error) entry.reject(new Error(`CDP error ${msg.error.code}: ${msg.error.message}`));
          else entry.resolve(msg.result);
        }
      } else if (msg.method === "Inspector.targetCrashed") {
        this.failAll(new Error("renderer crashed"));
      } else if (msg.method) {
        const listeners = this.events.get(msg.method);
        if (listeners) {
          for (const fn of listeners) fn(msg.params);
        }
      }
    });
  }

  // failAll marks the renderer as crashed and rejects every pending CDP call at
  // once; later calls fail the same way instead of waiting out their deadline.
  failAll(err) {
    this.crashed = true;
    const entries = [...this.pending.values()];
    this.pending.clear();
    for (const entry of entries) entry.reject(err);
  }

  async send(method, params = {}) {
    await this.ready;
    if (this.crashed) throw new Error("renderer crashed");
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    if (!this.events.has(method)) this.events.set(method, []);
    this.events.get(method).push(fn);
  }

  async evalAsync(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true
    });
    if (res.exceptionDetails) {
      const desc = res.exceptionDetails.exception?.description || res.exceptionDetails.text || "Evaluation failed";
      throw new Error(desc);
    }
    return res.result?.value;
  }

  async waitFor(fnExpr, timeoutMs = 15000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const val = await this.evalAsync(fnExpr);
      if (val) return val;
      await new Promise((r) => setTimeout(r, 30));
    }
    throw new Error(`Timed out after ${timeoutMs}ms waiting for: ${fnExpr}`);
  }

  close() {
    this.ws.close();
  }
}

async function connectPageCDP(debugPort) {
  let pageTarget = null;
  for (let i = 0; i < 20; i++) {
    const res = await fetch(`http://127.0.0.1:${debugPort}/json/list`, { signal: AbortSignal.timeout(10000) });
    const targets = await res.json();
    pageTarget = targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (pageTarget) break;
    await new Promise((r) => setTimeout(r, 100));
  }
  if (!pageTarget) {
    const res = await fetch(`http://127.0.0.1:${debugPort}/json/new?about:blank`, { method: "PUT", signal: AbortSignal.timeout(10000) });
    if (res.ok) pageTarget = await res.json();
  }
  if (!pageTarget || !pageTarget.webSocketDebuggerUrl) {
    throw new Error(`No page target found on CDP port ${debugPort}`);
  }
  const client = new CDPClient(pageTarget.webSocketDebuggerUrl);
  await client.send("Page.enable");
  await client.send("Runtime.enable");
  await client.send("Inspector.enable");
  await client.send("Log.enable");
  return client;
}

function locateWasmExecJS() {
  const localCopy = path.join(__dirname, "wasm_exec.js");
  if (fs.existsSync(localCopy)) return localCopy;
  const goRoot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", timeout: 60000 }).trim();
  const candidates = [
    path.join(goRoot, "lib", "wasm", "wasm_exec.js"),
    path.join(goRoot, "misc", "wasm", "wasm_exec.js")
  ];
  const found = candidates.find((p) => fs.existsSync(p));
  if (!found) throw new Error("Could not locate wasm_exec.js under GOROOT");
  return found;
}

// Minimal Strict-CSP-safe __FW_DOM__ bridge matching cmd/fw/internal/builder/builder.go.
const FW_DOM_BRIDGE_JS = `(function() {
  "use strict";
  const __fwBatches = new Map();
  let __fwNextBatchId = 1;
  const __fwTpl = document.createElement("template");
  window.__FW_DOM__ = {
    mountHTML(parent, before, html, needEls, captureChildren) {
      __fwTpl.innerHTML = html;
      const frag = __fwTpl.content;
      let id = 0;
      if (needEls || captureChildren) {
        const arr = needEls ? Array.from(frag.querySelectorAll("*")) : Array.from(frag.children);
        id = __fwNextBatchId++;
        __fwBatches.set(id, arr);
      }
      if (parent) {
        if (before) parent.insertBefore(frag, before);
        else parent.appendChild(frag);
      }
      return id;
    },
    getEl(batchId, idx) {
      const arr = __fwBatches.get(batchId);
      return arr ? arr[idx] : undefined;
    },
    clearParent(parent, batchId) {
      parent.textContent = "";
      if (batchId) __fwBatches.delete(batchId);
    },
    freeBatch(batchId) {
      __fwBatches.delete(batchId);
    },
    removeRow(batchId, startIdx, count) {
      const arr = __fwBatches.get(batchId);
      if (!arr) return;
      const root = arr[startIdx];
      if (root && root.parentNode) root.parentNode.removeChild(root);
      for (let i = 0; i < count; i++) arr[startIdx + i] = null;
    },
    swapRows(bidA, idxA, bidB, idxB) {
      const a = __fwBatches.get(bidA)?.[idxA];
      const b = __fwBatches.get(bidB)?.[idxB];
      if (!a || !b || !a.parentNode || a.parentNode !== b.parentNode) return;
      const p = a.parentNode;
      const aNext = a.nextSibling;
      if (aNext === b) p.insertBefore(b, a);
      else if (b.nextSibling === a) p.insertBefore(a, b);
      else { p.insertBefore(a, b); p.insertBefore(b, aNext); }
    },
    flushOps(opBytes, opCount, strData) {
      if (!opCount) return;
      const ops = new Int32Array(opBytes.buffer, opBytes.byteOffset, opCount * 5);
      for (let i = 0, p = 0; i < opCount; i++, p += 5) {
        const op = ops[p];
        const bid = ops[p + 1];
        if (op === 9) { __fwBatches.delete(bid); continue; }
        const arr = __fwBatches.get(bid);
        if (!arr) continue;
        const el = arr[ops[p + 2]];
        if (!el) continue;
        const off = ops[p + 3];
        const len = ops[p + 4];
        const s = len > 0 ? strData.slice(off, off + len) : "";
        switch (op) {
          case 1: {
            const fc = el.firstChild;
            if (fc && fc.nodeType === 3) fc.nodeValue = s;
            else el.textContent = s;
            break;
          }
          case 2:
            if (el.namespaceURI === "http://www.w3.org/2000/svg") el.setAttribute("class", s);
            else el.className = s;
            break;
          case 3: {
            const sep = s.indexOf("\\0");
            if (sep > 0) el.setAttribute(s.slice(0, sep), s.slice(sep + 1));
            break;
          }
          case 4:
            el.removeAttribute(s);
            break;
          case 5:
            el.classList.add(s);
            break;
          case 6:
            el.classList.remove(s);
            break;
          case 7: {
            const sep = s.indexOf("\\0");
            if (sep > 0) el.style.setProperty(s.slice(0, sep), s.slice(sep + 1));
            break;
          }
          case 8:
            if (el.parentNode) el.parentNode.removeChild(el);
            arr[ops[p + 2]] = null;
            break;
        }
      }
    }
  };
})();`;

function buildTempFixture() {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-csp-virt-app-"));
  chromiumRegistry.live.add({ proc: null, dir: workDir });
  try {
    return buildTempFixtureIn(workDir);
  } catch (err) {
    chromiumRegistry.removeDir(workDir);
    throw err;
  }
}

function buildTempFixtureIn(workDir) {
  const repoPosix = REPO_ROOT.replace(/\\/g, "/");

  fs.writeFileSync(
    path.join(workDir, "go.mod"),
    `module cspvirttest

go 1.25.0

require github.com/monstercameron/GoWebFrameWerks v0.0.0

replace github.com/monstercameron/GoWebFrameWerks => ${repoPosix}
`
  );

  fs.mkdirSync(path.join(workDir, "shared"), { recursive: true });
  fs.mkdirSync(path.join(workDir, "client"), { recursive: true });
  fs.mkdirSync(path.join(workDir, "ssrgen"), { recursive: true });

  fs.writeFileSync(
    path.join(workDir, "shared", "ui.go"),
    `package shared

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

const (
	RowCount         = 2000
	RowHeightPx      = 48.0
	ViewportHeightPx = 480.0
)

var (
	rowStyle = css.Style(
		css.Height(css.Px(RowHeightPx)),
		css.BoxSizing("border-box"),
		css.DisplayFlex(),
		css.ItemsCenter(),
	)
	accentBoxStyle = css.Style(
		css.Color("var(--fw-accent)"),
	)
)

func NewApp(extraOpts ...app.Option) *app.App {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		items := make([]int, RowCount)
		for i := range items {
			items[i] = i + 1
		}
		list := rx.NewKeyedList(items, func(v int) int { return v })
		accent := rx.New("#2563eb")
		show := rx.New(true)

		return h.Div(
			h.TestID("page-root"),
			h.Div(
				h.TestID("bound-prop"),
				accentBoxStyle,
				css.BindProp("--fw-accent", accent.Get),
				h.T("Accent"),
			),
			anim.Presence(show.Get, anim.Transition{}, func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
				return h.Fragment(
					h.Span(h.TestID("presence-child"), h.T("present")),
				)
			}),
			virtual.List(
				ctx,
				list,
				virtual.Options{
					ItemHeight:     RowHeightPx,
					ViewportHeight: ViewportHeightPx,
					Overscan:       6,
					Height:         css.Px(ViewportHeightPx),
					ContainerItems: []h.Item{
						h.TestID("virt-container"),
					},
				},
				func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
					return h.Div(
						rowStyle,
						h.TestID("virt-row-"+strconv.Itoa(item.Peek())),
						h.Text(func(t *rx.Track) string {
							return "Row " + strconv.Itoa(item.Get(t))
						}),
					)
				},
			),
		)
	})
	// Intentionally set WithBuildHash to match real examples (e.g. example 14)
	// that both configure WithBuildHash and serve fw-manifest.json hashed assets.
	opts := append([]app.Option{app.WithBuildHash("csp-virt-explicit-v1")}, extraOpts...)
	return app.New(mux, opts...)
}
`
  );

  fs.writeFileSync(
    path.join(workDir, "client", "main.go"),
    `//go:build js && wasm

package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"cspvirttest/shared"
)

func main() {
	a := shared.NewApp(app.WithOnMount(func(_ context.Context) {
		js.Global().Set("__FW_MOUNTED__", true)
	}))
	if err := a.Mount("#app"); err != nil {
		js.Global().Set("__FW_MOUNT_ERR__", err.Error())
	}
}
`
  );

  fs.writeFileSync(
    path.join(workDir, "ssrgen", "main.go"),
    `package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"cspvirttest/shared"
)

func main() {
	nonce := os.Args[1]
	buildHash := os.Args[2]
	assetsFS := fstest.MapFS{
		"fw-manifest.json": {Data: []byte(fmt.Sprintf(` + "`" + `{"schemaVersion":1,"buildHash":%q,"assets":{"wasm":"app.%s.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"}}` + "`" + `, buildHash, buildHash))},
		"app." + buildHash + ".wasm": {Data: []byte("placeholder")},
		"wasm_exec.js":               {Data: []byte("placeholder")},
		"loader.js":                  {Data: []byte("placeholder")},
	}
	hnd := shared.NewApp().Handler(
		app.WithAssets(assetsFS),
		app.WithSSRMode(app.SSRBuffered),
		app.WithCSPNonce(func(*http.Request) string { return nonce }),
	)
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		fmt.Fprintf(os.Stderr, "unexpected status %d\\n", rec.Code)
		os.Exit(1)
	}
	fmt.Print(rec.Header().Get("Content-Security-Policy"))
	fmt.Print("\\n---HTML---\\n")
	fmt.Print(rec.Body.String())
}
`
  );

  const wasmOut = path.join(workDir, `app.${BUILD_HASH}.wasm`);
  execFileSync(
    "go",
    ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./client"],
    {
      cwd: workDir,
      env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
      stdio: "inherit",
      timeout: 170000
    }
  );

  const ssrNonce = crypto.randomBytes(16).toString("base64url");
  const ssrGenOut = execFileSync(
    "go",
    ["run", "./ssrgen", ssrNonce, BUILD_HASH],
    {
      cwd: workDir,
      encoding: "utf8",
      timeout: 170000
    }
  );
  const sepIdx = ssrGenOut.indexOf("\n---HTML---\n");
  if (sepIdx < 0) {
    throw new Error("ssrgen did not emit expected CSP/HTML separator");
  }
  const ssrCSP = ssrGenOut.slice(0, sepIdx).trim();
  const ssrHTML = ssrGenOut.slice(sepIdx + "\n---HTML---\n".length);

  return {
    workDir,
    wasmBytes: fs.readFileSync(wasmOut),
    wasmExecBytes: fs.readFileSync(locateWasmExecJS()),
    ssrCSP,
    ssrNonce,
    ssrHTML
  };
}

function startStrictCSPServer(fixture) {
  const bootWasmJs = (useBridge, wasmURL) => `
    (function() {
      "use strict";
      window.__FW_CSP_VIOLATIONS__ = [];
      document.addEventListener("securitypolicyviolation", function(ev) {
        window.__FW_CSP_VIOLATIONS__.push({
          directive: ev.violatedDirective,
          effectiveDirective: ev.effectiveDirective,
          blockedURI: ev.blockedURI,
          sample: ev.sample || ""
        });
      });
      var container = document.querySelector('[data-testid="virt-container"]');
      if (container && container.firstElementChild) {
        window.__SSR_SPACER_REF__ = container.firstElementChild;
      }
      window.__FW_LOADER__ = {
        wasmURL: ${JSON.stringify(wasmURL)},
        buildHash: ${JSON.stringify(BUILD_HASH)}
      };
    })();
    ${useBridge ? FW_DOM_BRIDGE_JS : ""}
    (async function() {
      const go = new Go();
      const res = await fetch(${JSON.stringify(wasmURL)});
      const mod = await WebAssembly.compile(await res.arrayBuffer());
      const inst = await WebAssembly.instantiate(mod, go.importObject);
      go.run(inst);
    })();
  `;

  const makeCSRPage = (nonce, loaderPath) => `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Strict CSP virtual.List CSR</title>
  <style data-fw-css nonce="${nonce}"></style>
</head>
<body>
  <div id="app"></div>
  <script src="/_fw/assets/wasm_exec.js" defer></script>
  <script src="${loaderPath}" defer></script>
</body>
</html>`;

  const wasmURL = `/_fw/assets/app.${BUILD_HASH}.wasm`;

  const server = http.createServer((req, res) => {
    const urlPath = (req.url || "/").split("?")[0];
    if (urlPath === "/csr-bridge" || urlPath === "/csr-fallback") {
      const nonce = crypto.randomBytes(16).toString("base64url");
      const csp = `default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'nonce-${nonce}'; style-src 'self' 'nonce-${nonce}'; worker-src 'self'; object-src 'none'; base-uri 'self'`;
      const loaderPath = urlPath === "/csr-bridge" ? "/_fw/assets/loader-bridge.js" : "/_fw/assets/loader-fallback.js";
      res.writeHead(200, {
        "Content-Type": "text/html; charset=utf-8",
        "Content-Security-Policy": csp
      });
      res.end(makeCSRPage(nonce, loaderPath));
      return;
    }
    if (urlPath === "/") {
      // Serve the framework's exact SSR HTML and exact Strict CSP header.
      // Attach our CSP violation listener via a nonced script in <head> before loader runs.
      const spyScript = `<script nonce="${fixture.ssrNonce}">window.__FW_CSP_VIOLATIONS__=[];document.addEventListener("securitypolicyviolation",function(e){window.__FW_CSP_VIOLATIONS__.push({directive:e.violatedDirective,effectiveDirective:e.effectiveDirective,blockedURI:e.blockedURI,sample:e.sample||""});});</script>`;
      const patchedHTML = fixture.ssrHTML.replace("</head>", spyScript + "</head>");
      res.writeHead(200, {
        "Content-Type": "text/html; charset=utf-8",
        "Content-Security-Policy": fixture.ssrCSP
      });
      res.end(patchedHTML);
      return;
    }
    if (urlPath === "/_fw/assets/wasm_exec.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" });
      res.end(fixture.wasmExecBytes);
      return;
    }
    if (urlPath === "/_fw/assets/loader.js" || urlPath === "/_fw/assets/loader-bridge.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" });
      res.end(bootWasmJs(true, wasmURL));
      return;
    }
    if (urlPath === "/_fw/assets/loader-fallback.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" });
      res.end(bootWasmJs(false, wasmURL));
      return;
    }
    if (urlPath === wasmURL) {
      res.writeHead(200, { "Content-Type": "application/wasm" });
      res.end(fixture.wasmBytes);
      return;
    }
    res.writeHead(404);
    res.end("not found");
  });

  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, baseUrl: `http://127.0.0.1:${addr.port}` });
    });
  });
}

describe("Strict CSP virtual.List & css.Bind* (real Chromium)", () => {
  let fixture;
  let serverInfo;
  let browser;
  let cdp;
  let consoleErrors = [];

  beforeAll(async () => {
    fixture = buildTempFixture();
    serverInfo = await startStrictCSPServer(fixture);
    browser = await launchChromium(findChromiumBinary());
    cdp = await connectPageCDP(browser.port);
    cdp.on("Runtime.consoleAPICalled", (params) => {
      if (params.type === "error") {
        const text = (params.args || []).map((a) => a.value ?? a.description ?? "").join(" ");
        consoleErrors.push(text);
      }
    });
    cdp.on("Log.entryAdded", (params) => {
      const entry = params.entry;
      if (entry && (entry.level === "error" || (entry.text || "").includes("Content Security Policy"))) {
        consoleErrors.push(entry.text || "");
      }
    });
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    if (serverInfo?.server) serverInfo.server.close();
    if (browser?.proc) await closeChild(browser.proc, browser.userDataDir);
    if (fixture?.workDir) {
      try {
        chromiumRegistry.removeDir(fixture.workDir);
      } catch {}
    }
  });

  async function loadAndVerifyVirtualList(urlPath, expectHydratedInPlace) {
    consoleErrors = [];
    await cdp.send("Page.navigate", { url: `${serverInfo.baseUrl}${urlPath}` });
    await cdp.waitFor("Boolean(window.__FW_MOUNTED__)", 20000);
    await new Promise((r) => setTimeout(r, 100));

    const initial = await cdp.evalAsync(`(() => {
      const container = document.querySelector('[data-testid="virt-container"]');
      const spacer = container ? container.firstElementChild : null;
      const winEl = spacer ? spacer.firstElementChild : null;
      const boundProp = document.querySelector('[data-testid="bound-prop"]');
      const presenceChild = document.querySelector('[data-testid="presence-child"]');
      const presenceWrapper = presenceChild ? presenceChild.parentElement : null;
      return {
        mountErr: window.__FW_MOUNT_ERR__ || "",
        violations: window.__FW_CSP_VIOLATIONS__ || [],
        spacerHeight: spacer ? getComputedStyle(spacer).height : "",
        scrollHeight: container ? container.scrollHeight : 0,
        virtTotalVar: spacer ? getComputedStyle(spacer).getPropertyValue("--fw-virt-total").trim() : "",
        virtOffsetVar: winEl ? getComputedStyle(winEl).getPropertyValue("--fw-virt-offset").trim() : "",
        accentVar: boundProp ? getComputedStyle(boundProp).getPropertyValue("--fw-accent").trim() : "",
        presenceDisplay: presenceWrapper ? getComputedStyle(presenceWrapper).display : "",
        spacerPreserved: Boolean(window.__SSR_SPACER_REF__ && spacer === window.__SSR_SPACER_REF__),
        rowCount: winEl ? winEl.children.length : 0
      };
    })()`);

    expect(initial.mountErr).toBe("");
    expect(initial.violations).toEqual([]);
    expect(consoleErrors.filter((e) => e.includes("Content Security Policy"))).toEqual([]);
    expect(initial.spacerHeight).toBe("96000px");
    expect(initial.scrollHeight).toBe(96000);
    expect(initial.virtTotalVar).toBe("96000px");
    expect(initial.virtOffsetVar).toBe("0px");
    expect(initial.accentVar).toBe("#2563eb");
    expect(initial.presenceDisplay).toBe("contents");
    expect(initial.rowCount).toBeGreaterThan(0);
    if (expectHydratedInPlace) {
      expect(initial.spacerPreserved).toBe(true);
    }

    // Scroll deep into the 2,000-row list (row 500 is at 24000px) and verify
    // CSSOM updates --fw-virt-offset with zero CSP violations and renders later rows.
    await cdp.evalAsync(`(() => {
      const container = document.querySelector('[data-testid="virt-container"]');
      container.scrollTop = 24000;
      container.dispatchEvent(new Event("scroll"));
    })()`);
    await cdp.waitFor(`Boolean(document.querySelector('[data-testid="virt-row-501"]'))`, 5000);

    const afterScroll = await cdp.evalAsync(`(() => {
      const container = document.querySelector('[data-testid="virt-container"]');
      const spacer = container ? container.firstElementChild : null;
      const winEl = spacer ? spacer.firstElementChild : null;
      return {
        violations: window.__FW_CSP_VIOLATIONS__ || [],
        scrollTop: container ? container.scrollTop : 0,
        scrollHeight: container ? container.scrollHeight : 0,
        virtOffsetVar: winEl ? getComputedStyle(winEl).getPropertyValue("--fw-virt-offset").trim() : "",
        hasRow501: Boolean(document.querySelector('[data-testid="virt-row-501"]'))
      };
    })()`);

    expect(afterScroll.violations).toEqual([]);
    expect(consoleErrors.filter((e) => e.includes("Content Security Policy"))).toEqual([]);
    expect(afterScroll.scrollHeight).toBe(96000);
    expect(afterScroll.hasRow501).toBe(true);
    expect(afterScroll.virtOffsetVar).not.toBe("0px");
  }

  test("CSR mount with __FW_DOM__ bridge has 0 CSP violations and full 96000px virtual spacer", async () => {
    await loadAndVerifyVirtualList("/csr-bridge", false);
  });

  test("CSR mount without __FW_DOM__ bridge (fallback) has 0 CSP violations and full 96000px virtual spacer", async () => {
    await loadAndVerifyVirtualList("/csr-fallback", false);
  });

  test("SSR + Hydration with WithBuildHash and hashed wasmURL hydrates in place with 0 CSP violations", async () => {
    expect(fixture.ssrHTML.toLowerCase()).not.toContain(" style=");
    expect(fixture.ssrHTML).toContain("--fw-virt-total:96000px");
    expect(fixture.ssrHTML).toContain("--fw-virt-offset:0px");
    await loadAndVerifyVirtualList("/", true);
  });
});
