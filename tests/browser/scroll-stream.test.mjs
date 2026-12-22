import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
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
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-browser-test-"));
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

function ensureWasmArtifacts() {
  const wasmPath = path.join(__dirname, "conformance.wasm");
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
  if (!fs.existsSync(wasmPath)) {
    execFileSync(
      "go",
      ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmPath, "./tests/browser/conformance-app"],
      {
        cwd: REPO_ROOT,
        env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
        stdio: "inherit",
        timeout: 170000
      }
    );
  }
}

function startStaticServer() {
  const indexHtml = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>GoWebFrameWerks Browser Conformance</title>
</head>
<body>
  <div id="app"></div>
  <div id="portal-root"></div>
  <script src="/wasm_exec.js"></script>
  <script src="/boot.js"></script>
</body>
</html>`;

  const bootJs = `(async () => {
  const go = new Go();
  const res = await fetch("/conformance.wasm");
  const mod = await WebAssembly.compile(await res.arrayBuffer());
  const inst = await WebAssembly.instantiate(mod, go.importObject);
  window.__FW_CONFORMANCE_READY__ = true;
  go.run(inst);
})();`;

  const wasmBytes = fs.readFileSync(path.join(__dirname, "conformance.wasm"));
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
    if (urlPath === "/conformance.wasm") {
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

// Testing-Library-style CDP helpers installed in the test page.
function createTestingLibraryHelpers(getCdp) {
  const queryByTestIdExpr = (id) => `document.querySelector('[data-testid=' + ${JSON.stringify(id)} + ']')`;

  async function getByTestId(id) {
    const info = await getCdp().evalAsync(`(() => {
      const el = ${queryByTestIdExpr(id)};
      if (!el) return null;
      return { tag: el.tagName.toLowerCase(), text: el.textContent, value: el.value, checked: !!el.checked };
    })()`);
    if (!info) throw new Error(`getByTestId(${JSON.stringify(id)}) did not find any element`);
    return info;
  }

  async function queryByTestId(id) {
    return getCdp().evalAsync(`(() => {
      const el = ${queryByTestIdExpr(id)};
      if (!el) return null;
      return { tag: el.tagName.toLowerCase(), text: el.textContent, value: el.value, checked: !!el.checked };
    })()`);
  }

  async function getByRole(role, name) {
    const info = await getCdp().evalAsync(`(() => {
      const role = ${JSON.stringify(role)};
      const name = ${JSON.stringify(name ?? "")};
      const tagMap = {
        button: 'button,input[type="button"],input[type="submit"],input[type="reset"]',
        dialog: 'dialog',
        heading: 'h1,h2,h3,h4,h5,h6',
        textbox: 'input:not([type]),input[type="text"],input[type="email"],textarea',
        checkbox: 'input[type="checkbox"]',
        combobox: 'select',
        list: 'ul,ol',
        listitem: 'li'
      };
      const selector = '[role="' + role + '"]' + (tagMap[role] ? ',' + tagMap[role] : '');
      const els = Array.from(document.querySelectorAll(selector));
      const match = els.find((el) => {
        if (!name) return true;
        const lbl = el.getAttribute('aria-label') || el.textContent?.trim() || '';
        return lbl === name || lbl.includes(name);
      });
      if (!match) return null;
      return { tag: match.tagName.toLowerCase(), text: match.textContent, open: !!match.open };
    })()`);
    if (!info) throw new Error(`getByRole(${JSON.stringify(role)}, ${JSON.stringify(name)}) not found`);
    return info;
  }

  async function getByText(text) {
    const info = await getCdp().evalAsync(`(() => {
      const target = ${JSON.stringify(text)};
      const all = Array.from(document.querySelectorAll('*')).filter((el) =>
        el.children.length === 0 && (el.textContent || '').trim().includes(target)
      );
      if (all.length === 0) return null;
      const el = all[all.length - 1];
      return { tag: el.tagName.toLowerCase(), text: el.textContent };
    })()`);
    if (!info) throw new Error(`getByText(${JSON.stringify(text)}) not found`);
    return info;
  }

  const fireEvent = {
    async click(testId) {
      const ok = await getCdp().evalAsync(`(() => {
        const el = ${queryByTestIdExpr(testId)};
        if (!el) return false;
        el.click();
        return true;
      })()`);
      if (!ok) throw new Error(`fireEvent.click: missing data-testid=${testId}`);
    },
    async input(testId, value) {
      const ok = await getCdp().evalAsync(`(() => {
        const el = ${queryByTestIdExpr(testId)};
        if (!el) return false;
        el.value = ${JSON.stringify(value)};
        el.dispatchEvent(new Event('input', { bubbles: true }));
        return true;
      })()`);
      if (!ok) throw new Error(`fireEvent.input: missing data-testid=${testId}`);
    },
    async change(testId, value) {
      const ok = await getCdp().evalAsync(`(() => {
        const el = ${queryByTestIdExpr(testId)};
        if (!el) return false;
        el.value = ${JSON.stringify(value)};
        el.dispatchEvent(new Event('change', { bubbles: true }));
        return true;
      })()`);
      if (!ok) throw new Error(`fireEvent.change: missing data-testid=${testId}`);
    }
  };

  async function waitFor(fnExpr, timeoutMs = 10000) {
    return getCdp().waitFor(fnExpr, timeoutMs);
  }

  return { getByTestId, queryByTestId, getByRole, getByText, fireEvent, waitFor };
}

// The runner has no per-test timeout, so each test here gets one: a wait that
// never ends fails with the test's name instead of stalling the whole run.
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

describe("h.ElRef scroll metrics in real Chromium (#100)", () => {
  let srv = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];
  const tl = createTestingLibraryHelpers(() => cdp);

  const inner = `document.querySelector('[data-testid="scroll-inner"]')`;
  const outer = `document.querySelector('[data-testid="scroll-outer"]')`;
  const metrics = () => cdp.evalAsync(`({
    inner: [${inner}.scrollTop, ${inner}.clientHeight, ${inner}.scrollHeight],
    outer: [${outer}.scrollTop, ${outer}.clientHeight, ${outer}.scrollHeight],
    win: window.scrollY,
    rows: ${inner}.children.length
  })`);
  const readGoMetrics = async () => {
    await tl.fireEvent.click("scroll-read");
    await tl.waitFor(`document.querySelector('[data-testid="scroll-metrics"]')?.textContent !== ""`);
    const parse = async (id) =>
      (await tl.getByTestId(id)).text.split("|").map(Number);
    return { inner: await parse("scroll-metrics"), outer: await parse("scroll-outer-metrics") };
  };
  const appendAndWait = async (testId, wantRows) => {
    await tl.fireEvent.click(testId);
    await tl.waitFor(`${inner}.children.length === ${wantRows}`);
  };
  const resetScroll = async () => {
    await cdp.evalAsync(`(() => { ${inner}.scrollTop = 0; ${outer}.scrollTop = 0; window.scrollTo(0, 0); })()`);
  };

  beforeAll(async () => {
    ensureWasmArtifacts();
    srv = await startStaticServer();
    chrome = await launchChromium(findChromiumBinary());
    cdp = await connectPageCDP(chrome.port);
    cdp.on("Runtime.exceptionThrown", (params) => {
      pageErrors.push(params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown exception");
    });
    cdp.on("Runtime.consoleAPICalled", (params) => {
      if (params.type === "error") pageErrors.push(params.args.map((a) => a.value ?? a.description).join(" "));
    });
    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/` });
    await cdp.waitFor(`!!document.querySelector('[data-testid="scroll-inner"]')`, 10000);
  });

  afterAll(async () => {
    if (cdp) { try { cdp.close(); } catch {} }
    if (chrome) {
      await closeChild(chrome.proc, chrome.userDataDir);
    }
    if (srv) { try { srv.server.close(); } catch {} }
  });

  guarded("ScrollTop, ClientHeight and ScrollHeight match the DOM of a growing container", async () => {
    await cdp.evalAsync(`document.querySelector('[data-testid="sec-scroll"]').scrollIntoView()`);
    await appendAndWait("scroll-append", 4);
    await appendAndWait("scroll-append", 5);
    await cdp.evalAsync(`${inner}.scrollTop = 17`);
    const dom = await metrics();
    const go = await readGoMetrics();
    expect(dom.inner[2]).toBe(150);
    expect(go.inner).toEqual(dom.inner);
    expect(go.outer).toEqual(dom.outer);
  });

  guarded("SetScrollTop moves only the inner container, never the outer container or window", async () => {
    await resetScroll();
    await cdp.evalAsync(`window.scrollTo(0, ${outer}.getBoundingClientRect().top + window.scrollY - 40)`);
    const before = await metrics();
    expect(before.win).toBeGreaterThan(0);
    await tl.fireEvent.click("scroll-to-end");
    await tl.waitFor(`${inner}.scrollTop > 0`);
    const after = await metrics();
    expect(after.inner[0]).toBe(after.inner[2] - after.inner[1]);
    expect(after.outer[0]).toBe(before.outer[0]);
    expect(after.win).toBe(before.win);
    await tl.fireEvent.click("scroll-to-top");
    await tl.waitFor(`${inner}.scrollTop === 0`);
    expect((await metrics()).win).toBe(before.win);
  });

  guarded("follow-new-content keeps a bottom-pinned container at the bottom without moving the window", async () => {
    await tl.fireEvent.click("scroll-to-end");
    await tl.waitFor(`${inner}.scrollTop > 0`);
    const winBefore = (await metrics()).win;
    let rows = (await metrics()).rows;
    for (let i = 0; i < 3; i++) {
      rows++;
      await appendAndWait("scroll-follow", rows);
      await tl.waitFor(`Math.abs(${inner}.scrollTop + ${inner}.clientHeight - ${inner}.scrollHeight) <= 1`);
      const m = await metrics();
      expect(m.win).toBe(winBefore);
      expect(m.outer[0]).toBe(0);
    }
  });

  guarded("appending while the user is scrolled up does not yank the container down", async () => {
    await cdp.evalAsync(`${inner}.scrollTop = 20`);
    const before = await metrics();
    await appendAndWait("scroll-follow", before.rows + 1);
    await appendAndWait("scroll-append", before.rows + 2);
    const after = await metrics();
    expect(after.inner[0]).toBe(20);
    expect(after.inner[2]).toBeGreaterThan(before.inner[2]);
    expect(after.win).toBe(before.win);
  });

  guarded("Zero uncaught page exceptions or console errors (scroll)", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});

function buildStreamServer() {
  const exeDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-stream-server-"));
  const exe = path.join(exeDir, process.platform === "win32" ? "stream-server.exe" : "stream-server");
  const env = { ...process.env };
  delete env.GOOS;
  delete env.GOARCH;
  chromiumRegistry.live.add({ proc: null, dir: exeDir });
  try {
    execFileSync("go", ["build", "-o", exe, "./tests/browser/stream-server"], { cwd: REPO_ROOT, env, stdio: "inherit", timeout: 170000 });
  } catch (err) {
    chromiumRegistry.removeDir(exeDir);
    throw err;
  }
  return exe;
}

function startStreamServer(exe) {
  return new Promise((resolve, reject) => {
    const proc = spawnTracked(exe, [__dirname], path.dirname(exe), ["ignore", "pipe", "inherit"]);
    let out = "";
    const timer = setTimeout(() => { closeChild(proc, path.dirname(exe)).then(() => reject(new Error("stream-server did not start"))); }, 15000);
    proc.stdout.on("data", (chunk) => {
      out += chunk.toString();
      const m = out.match(/LISTENING (http:\/\/\S+)/);
      if (m) {
        clearTimeout(timer);
        resolve({ proc, baseUrl: m[1] });
      }
    });
    proc.on("error", (err) => { clearTimeout(timer); reject(new Error(`stream-server failed to start: ${err.message}`)); });
    proc.on("exit", (code) => { clearTimeout(timer); reject(new Error(`stream-server exited early with code ${code}`)); });
  });
}

describe("rpc stream reader in real Chromium (#86)", () => {
  let exe = null;
  let srv = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];
  const tl = createTestingLibraryHelpers(() => cdp);

  const streamLog = () => cdp.evalAsync(`window.__streamLog || []`);
  const serverState = async () => (await fetch(`${srv.baseUrl}/_state`, { signal: AbortSignal.timeout(20000) })).json();
  const reload = async () => {
    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/` });
    await cdp.waitFor(`!!document.querySelector('[data-testid="stream-split"]')`, 10000);
  };

  beforeAll(async () => {
    ensureWasmArtifacts();
    exe = buildStreamServer();
    srv = await startStreamServer(exe);
    chrome = await launchChromium(findChromiumBinary());
    cdp = await connectPageCDP(chrome.port);
    cdp.on("Runtime.exceptionThrown", (params) => {
      pageErrors.push(params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown exception");
    });
    cdp.on("Runtime.consoleAPICalled", (params) => {
      if (params.type === "error") pageErrors.push(params.args.map((a) => a.value ?? a.description).join(" "));
    });
  });

  afterAll(async () => {
    if (cdp) { try { cdp.close(); } catch {} }
    if (chrome) {
      try { chrome.proc.kill(); } catch {}
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
    if (srv) { srv.proc.removeAllListeners("exit"); await closeChild(srv.proc, path.dirname(exe)); }
    if (exe) chromiumRegistry.removeDir(path.dirname(exe));
  });

  guarded("a Suspense chunk that arrives in two parts is swapped in whole", async () => {
    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/suspense-split` });
    await cdp.waitFor(`location.pathname === "/suspense-split" && document.readyState === "complete"`, 10000);
    expect(await cdp.evalAsync(`document.querySelector("#streamed")?.textContent ?? "(missing) " + document.querySelector("main")?.outerHTML`)).toBe("streamed content");
    expect(await cdp.evalAsync(`document.querySelectorAll("[data-fw-suspense], template[data-fw-chunk]").length`)).toBe(0);
  });

  guarded("events split across TCP writes (field name, JSON, UTF-8 rune, CRLF, end event) decode once and complete", async () => {
    await reload();
    await tl.fireEvent.click("stream-split");
    await tl.waitFor(`(window.__streamLog || []).includes("done|completed")`);
    expect(await streamLog()).toEqual(["msg|1:h\u00e9llo", "msg|2:two", "done|completed"]);
  });

  guarded("a slow consumer receives every event of a fast burst in order, then one completion", async () => {
    await reload();
    await tl.fireEvent.click("stream-slow");
    await tl.waitFor(`(window.__streamLog || []).includes("done|completed")`);
    const log = await streamLog();
    const want = [];
    for (let i = 1; i <= 40; i++) want.push(`msg|${i}:burst`);
    want.push("done|completed");
    expect(log).toEqual(want);
  });

  guarded("a body that ends before the end event reports an error and a truncated outcome exactly once", async () => {
    await reload();
    await tl.fireEvent.click("stream-eof");
    await tl.waitFor(`(window.__streamLog || []).some((l) => l.startsWith("done|"))`);
    await new Promise((r) => setTimeout(r, 200));
    const log = await streamLog();
    expect(log.filter((l) => l.startsWith("done|"))).toEqual(["done|truncated"]);
    expect(log[0]).toBe("msg|1:partial");
  });

  guarded("disposing the owner cancels the request, closes the server connection and runs no callback afterwards", async () => {
    await reload();
    const before = await serverState();
    await tl.fireEvent.click("stream-hold");
    await tl.waitFor(`(window.__streamLog || []).includes("msg|1:held")`);
    expect((await serverState()).opened.hold).toBe((before.opened.hold || 0) + 1);
    await tl.fireEvent.click("stream-dispose");
    await tl.waitFor(`!document.querySelector('[data-testid="stream-mounted"]')`);
    const deadline = Date.now() + 10000;
    let state = await serverState();
    while ((state.closed.hold || 0) < 1 && Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 50));
      state = await serverState();
    }
    expect(state.closed.hold).toBe(1);
    await new Promise((r) => setTimeout(r, 300));
    const log = await streamLog();
    expect(log.filter((l) => l.startsWith("done|"))).toEqual(["done|canceled"]);
    expect(log.filter((l) => l.startsWith("err|"))).toEqual([]);
    expect(log[log.length - 1]).toBe("done|canceled");
  });

  guarded("repeated event IDs are delivered once under ResumeFromCursor, event without an ID always, then one completion", async () => {
    await reload();
    await tl.fireEvent.click("stream-dup");
    await tl.waitFor(`(window.__streamLog || []).some((l) => l.startsWith("done|"))`);
    await new Promise((r) => setTimeout(r, 200));
    expect(await streamLog()).toEqual(["msg|1:dup", "msg|2:dup", "msg|7:dup", "msg|7:dup", "done|completed"]);
  });

  guarded("without ResumeFromCursor every repeated event ID is delivered", async () => {
    await reload();
    await tl.fireEvent.click("stream-dup-plain");
    await tl.waitFor(`(window.__streamLog || []).some((l) => l.startsWith("done|"))`);
    await new Promise((r) => setTimeout(r, 200));
    expect(await streamLog()).toEqual(["msg|1:dup", "msg|2:dup", "msg|1:dup", "msg|7:dup", "msg|2:dup", "msg|7:dup", "done|completed"]);
  });

  // cancelDuringSend starts the flood stream through button, waits for events,
  // cancels through cancelButton and checks the cancel is the only terminal
  // outcome, nothing is delivered afterwards and the server saw the connection
  // close while it was still sending.
  const cancelDuringSend = async (button, cancelButton) => {
    await reload();
    const before = await serverState();
    await tl.fireEvent.click(button);
    await tl.waitFor(`(window.__streamLog || []).filter((l) => l.startsWith("msg|")).length >= 3`);
    if (cancelButton) await tl.fireEvent.click(cancelButton);
    await tl.waitFor(`(window.__streamLog || []).some((l) => l.startsWith("done|"))`);
    const deadline = Date.now() + 10000;
    let state = await serverState();
    while ((state.closed.flood || 0) < (before.closed.flood || 0) + 1 && Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 50));
      state = await serverState();
    }
    expect(state.opened.flood).toBe((before.opened.flood || 0) + 1);
    expect(state.closed.flood).toBe((before.closed.flood || 0) + 1);
    const settled = await streamLog();
    await new Promise((r) => setTimeout(r, 300));
    const log = await streamLog();
    expect(log).toEqual(settled);
    expect(log.filter((l) => l.startsWith("done|"))).toEqual(["done|canceled"]);
    expect(log.filter((l) => l.startsWith("err|"))).toEqual([]);
    expect(log[log.length - 1]).toBe("done|canceled");
    return log;
  };

  guarded("canceling while the server is sending runs no callback afterwards and closes the server connection", async () => {
    await cancelDuringSend("stream-flood", "stream-cancel");
  });

  guarded("a callback that cancels its own subscription gets no further callback", async () => {
    const log = await cancelDuringSend("stream-flood-cb", null);
    expect(log.filter((l) => l.startsWith("msg|"))).toEqual(["msg|1:flood", "msg|2:flood", "msg|3:flood"]);
  });

  guarded("Zero uncaught page exceptions or console errors (stream)", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});
