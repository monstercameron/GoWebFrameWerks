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


describe("grpcws build retirement over an open socket in real Chromium (#110)", () => {
  let exe = null;
  let srv = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];

  const serverState = async () => (await fetch(`${srv.baseUrl}/_state`, { signal: AbortSignal.timeout(20000) })).json();
  const retire = async (query) => {
    const res = await fetch(`${srv.baseUrl}/_retire?${query}`, { method: "POST", signal: AbortSignal.timeout(20000) });
    expect(res.status).toBe(204);
  };
  const log = async () => {
    const raw = await cdp.evalAsync(`sessionStorage.getItem("retire-log") || ""`);
    return raw === "" ? [] : raw.split(";");
  };
  const click = (id) => cdp.evalAsync(`document.querySelector('[data-testid="${id}"]').click()`);
  // The update prompt reloads the page, so an evaluation can land on a page
  // that is being replaced; such an attempt is retried until the deadline.
  const waitAcrossReload = async (expr, timeoutMs = 15000) => {
    const deadline = Date.now() + timeoutMs;
    for (;;) {
      try {
        if (await cdp.evalAsync(expr)) return;
      } catch (err) {
        if (!/navigated or closed|Execution context was destroyed|Cannot find context/.test(String(err))) throw err;
      }
      if (Date.now() > deadline) throw new Error(`Timed out waiting for: ${expr}`);
      await new Promise((r) => setTimeout(r, 30));
    }
  };
  const waitLog = (n) => cdp.waitFor(`(sessionStorage.getItem("retire-log") || "").split(";").filter(Boolean).length >= ${n}`);

  beforeAll(async () => {
    ensureWasmArtifacts();
    exe = buildStreamServer();
    srv = await startStreamServer(exe);
    chrome = await launchChromium(findChromiumBinary());
    cdp = await connectPageCDP(chrome.port);
    cdp.on("Runtime.exceptionThrown", (params) => {
      pageErrors.push(params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown exception");
    });
    // Records every update banner the page inserts, in sessionStorage, because
    // the update prompt reloads the page right after showing it.
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", {
      source: `new MutationObserver((muts) => {
        for (const m of muts) for (const n of m.addedNodes) {
          if (n.nodeType === 1 && n.hasAttribute("data-fw-update-banner")) {
            const prev = sessionStorage.getItem("banner-log") || "";
            sessionStorage.setItem("banner-log", prev + "[" + n.textContent + "]");
          }
        }
      }).observe(document, { childList: true, subtree: true });`
    });
    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/?scenario=retire` });
    await cdp.waitFor(`document.querySelector('[data-testid="retire-status"]')?.textContent === "connected"`, 15000);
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

  guarded("a current build, an ordinary FailedPrecondition and a tolerated build never prompt or reload", async () => {
    await click("retire-write");
    await waitLog(1);
    await click("retire-fail");
    await waitLog(2);
    // The page's build b1 is no longer current but is tolerated in the grace period.
    await retire("build=b2&tolerate=b1");
    await click("retire-write");
    await waitLog(3);
    expect(await log()).toEqual(["ok|ok:x", "status|9", "ok|ok:x"]);
    expect(await cdp.evalAsync(`sessionStorage.getItem("banner-log")`)).toBe(null);
    expect(await cdp.evalAsync(`sessionStorage.getItem("retire-loads")`)).toBe("1");
    expect((await serverState()).writes).toBe(2);
  });

  guarded("retiring the build ends the next call with a typed error, shows the banner once, saves state and reloads without replaying the write", async () => {
    await retire("build=b2");
    await click("retire-write");
    await waitAcrossReload(`sessionStorage.getItem("retire-loads") === "2"`);
    await waitAcrossReload(`document.querySelector('[data-testid="retire-status"]')?.textContent === "connected"`);
    expect(await log()).toEqual(["ok|ok:x", "status|9", "ok|ok:x", "update|b1>b2", "reload|b1>b2"]);
    expect(await cdp.evalAsync(`sessionStorage.getItem("banner-log")`)).toBe("[Update available \u2014 ReloadReload]");
    expect(await cdp.evalAsync(`sessionStorage.getItem("fw:update-state")`)).toContain("typed-draft");
    // The retired write never reached its handler, and nothing replayed it.
    expect((await serverState()).writes).toBe(2);
  });

  guarded("Zero uncaught page exceptions (retire)", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});
