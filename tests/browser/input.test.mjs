import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import zlib from "node:zlib";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");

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
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-input-test-"));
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
      // Every CDP call has a deadline, so a page that stops answering fails the
      // test instead of stalling the run.
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`CDP ${method} got no answer within 20s: ${JSON.stringify(params).slice(0, 200)}`));
      }, 20000);
      this.pending.set(id, {
        resolve: (v) => { clearTimeout(timer); resolve(v); },
        reject: (e) => { clearTimeout(timer); reject(e); }
      });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    if (!this.events.has(method)) this.events.set(method, []);
    this.events.get(method).push(fn);
  }

  off(method, fn) {
    const list = this.events.get(method);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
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
  return client;
}


// Builds the conformance scenarios into input.wasm (git-ignored) on every run, so
// the browser always exercises the framework sources in this checkout.
function buildInputWasm() {
  const wasmExecDst = path.join(__dirname, "wasm_exec.js");
  if (!fs.existsSync(wasmExecDst)) {
    const goRoot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", timeout: 60000 }).trim();
    const candidates = [
      path.join(goRoot, "lib", "wasm", "wasm_exec.js"),
      path.join(goRoot, "misc", "wasm", "wasm_exec.js")
    ];
    const src = candidates.find((p) => fs.existsSync(p));
    if (!src) throw new Error("Could not locate wasm_exec.js under GOROOT");
    fs.copyFileSync(src, wasmExecDst);
  }
  execFileSync(
    "go",
    ["build", "-trimpath", "-o", path.join(__dirname, "input.wasm"), "./tests/browser/conformance-app"],
    { cwd: REPO_ROOT, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000 }
  );
}

function startStaticServer() {
  const indexHtml = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>GoWebFrameWerks Input Scenario</title>
</head>
<body style="margin:0">
  <div id="app"></div>
  <div id="portal-root"></div>
  <script src="/wasm_exec.js"></script>
  <script src="/boot.js"></script>
</body>
</html>`;

  const bootJs = `(async () => {
  const go = new Go();
  const res = await fetch("/input.wasm");
  const mod = await WebAssembly.compile(await res.arrayBuffer());
  const inst = await WebAssembly.instantiate(mod, go.importObject);
  go.run(inst);
})();`;

  const wasmBytes = fs.readFileSync(path.join(__dirname, "input.wasm"));
  const wasmExecBytes = fs.readFileSync(path.join(__dirname, "wasm_exec.js"));

  const server = http.createServer((req, res) => {
    const urlPath = (req.url || "/").split("?")[0];
    if (urlPath === "/" || urlPath === "/index.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      res.end(indexHtml);
      return;
    }
    if (urlPath === "/wasm_exec.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" });
      res.end(wasmExecBytes);
      return;
    }
    if (urlPath === "/boot.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" });
      res.end(bootJs);
      return;
    }
    if (urlPath === "/input.wasm") {
      res.writeHead(200, { "Content-Type": "application/wasm" });
      res.end(wasmBytes);
      return;
    }
    res.writeHead(404);
    res.end("Not found");
  });

  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, baseUrl: `http://127.0.0.1:${addr.port}` });
    });
  });
}


const TEST_DEADLINE_MS = 90000;
function guarded(name, fn) {
  test(name, () => {
    let timer;
    const deadline = new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error(`test exceeded ${TEST_DEADLINE_MS / 1000}s: ${name}`)), TEST_DEADLINE_MS);
    });
    return Promise.race([fn(), deadline]).finally(() => clearTimeout(timer));
  });
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

describe("GoWebFrameWerks beforeinput data and clipboard write, in Chromium", () => {
  let srv = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];

  const ev = (expr) => cdp.evalAsync(expr);
  const q = (id) => `document.querySelector('[data-testid="${id}"]')`;

  beforeAll(async () => {
    buildInputWasm();
    srv = await startStaticServer();
    chrome = await launchChromium(findChromiumBinary());
    cdp = await connectPageCDP(chrome.port);
    cdp.on("Runtime.exceptionThrown", (params) => {
      pageErrors.push(params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown exception");
    });
    cdp.on("Runtime.consoleAPICalled", (params) => {
      if (params.type === "error") pageErrors.push(params.args.map((a) => a.value ?? a.description).join(" "));
    });
    // The clipboard permission is granted through the browser-level target,
    // which the page target does not expose.
    const version = await (await fetch(`http://127.0.0.1:${chrome.port}/json/version`, { signal: AbortSignal.timeout(10000) })).json();
    browserCdp = new CDPClient(version.webSocketDebuggerUrl);
  });

  let browserCdp = null;

  afterAll(async () => {
    if (browserCdp) { try { browserCdp.close(); } catch {} }
    if (cdp) { try { cdp.close(); } catch {} }
    if (chrome) await closeChild(chrome.proc, chrome.userDataDir);
    if (srv) {
      try { srv.server.close(); } catch {}
      try { fs.rmSync(path.join(__dirname, "input.wasm"), { force: true }); } catch {}
    }
  });

  async function load() {
    await cdp.send("Emulation.setDeviceMetricsOverride", { width: 800, height: 600, deviceScaleFactor: 1, mobile: false });
    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/?scenario=input` });
    await cdp.waitFor(`document.readyState === 'complete' && !!${q("field")}`, 15000);
    await cdp.send("Page.bringToFront");
  }

  guarded("an IME composition reaches Go with its data, inputType and isComposing", async () => {
    await load();
    await ev(`${q("field")}.focus()`);
    await cdp.send("Input.imeSetComposition", { text: "\u304b", selectionStart: 1, selectionEnd: 1 });
    await cdp.waitFor(`${q("log")}.textContent.includes("|insertCompositionText|1;")`, 5000);
    await cdp.send("Input.insertText", { text: "\u304b" });
    await cdp.waitFor(`${q("log")}.textContent.split(";").filter(Boolean).length >= 2`, 5000);
    const log = await ev(`${q("log")}.textContent`);
    const entries = log.split(";").filter(Boolean).map((s) => s.split("|"));
    const composing = entries.find((e) => e[1] === "insertCompositionText" && e[2] === "1");
    expect(composing).toBeTruthy();
    expect(composing[0]).toBe("\u304b");
  });

  guarded("a plain insert reports its text, insertText and not composing", async () => {
    await load();
    await ev(`${q("field")}.focus()`);
    await cdp.send("Input.insertText", { text: "z" });
    await cdp.waitFor(`${q("log")}.textContent.includes("z|insertText|0;")`, 5000);
  });

  guarded("device.ClipboardWriteTextAsync writes with the clipboard permission granted", async () => {
    await load();
    await browserCdp.send("Browser.grantPermissions", {
      origin: srv.baseUrl,
      permissions: ["clipboardReadWrite", "clipboardSanitizedWrite"]
    });
    const r = await ev(`(() => { const r = ${q("copy")}.getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    for (const type of ["mousePressed", "mouseReleased"]) {
      await cdp.send("Input.dispatchMouseEvent", { type, x: r.x, y: r.y, button: "left", clickCount: 1 });
    }
    await cdp.waitFor(`${q("status")}.textContent === 'copied'`, 5000);
    expect(await ev(`navigator.clipboard.readText()`)).toBe("bill total 42");
  });

  guarded("a denied clipboard permission reaches the caller as an error", async () => {
    await load();
    await browserCdp.send("Browser.setPermission", {
      origin: srv.baseUrl,
      permission: { name: "clipboard-write" },
      setting: "denied"
    });
    const r = await ev(`(() => { const r = ${q("copy")}.getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    for (const type of ["mousePressed", "mouseReleased"]) {
      await cdp.send("Input.dispatchMouseEvent", { type, x: r.x, y: r.y, button: "left", clickCount: 1 });
    }
    await cdp.waitFor(`${q("status")}.textContent.startsWith('error:')`, 5000);
  });

  test("Zero uncaught page exceptions or console errors", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});
