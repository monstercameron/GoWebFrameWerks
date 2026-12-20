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
      this.pending.set(id, { resolve, reject });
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

describe("GoWebFrameWerks SolidJS + React Browser Conformance", () => {
  let srv = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];
  const tl = createTestingLibraryHelpers(() => cdp);

  beforeAll(async () => {
    ensureWasmArtifacts();
    srv = await startStaticServer();
    const binaryPath = findChromiumBinary();
    chrome = await launchChromium(binaryPath);
    cdp = await connectPageCDP(chrome.port);

    cdp.on("Runtime.exceptionThrown", (params) => {
      const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown exception";
      console.error("[page exception]", desc);
      pageErrors.push(desc);
    });
    cdp.on("Runtime.consoleAPICalled", (params) => {
      const text = params.args.map((a) => a.value ?? a.description).join(" ");
      if (params.type === "error") {
        console.error("[page console.error]", text);
        pageErrors.push(text);
      } else if (text.includes("panic") || text.includes("fatal")) {
        console.error("[page console]", text);
      }
    });

    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/` });
    await cdp.waitFor(`!!document.querySelector('#conformance-root')`, 10000);
  });

  afterAll(async () => {
    if (cdp) {
      try { cdp.close(); } catch {}
    }
    if (chrome) {
      await closeChild(chrome.proc, chrome.userDataDir);
    }
    if (srv) {
      try { srv.server.close(); } catch {}
    }
  });

  test("Signal + Memo diamond counter is glitch-free and evaluates once per update", async () => {
    expect((await tl.getByRole("heading", "GoWebFrameWerks Conformance App")).tag).toBe("h1");
    expect((await tl.getByText("GoWebFrameWerks Conformance App")).text).toBe("GoWebFrameWerks Conformance App");
    expect((await tl.getByTestId("diamond-a")).text).toBe("1");
    expect((await tl.getByTestId("diamond-val")).text).toBe("5");
    expect((await tl.getByTestId("diamond-evals")).text).toBe("1");

    await tl.fireEvent.click("diamond-inc");
    await tl.waitFor(`document.querySelector('[data-testid="diamond-a"]')?.textContent === "2"`);
    expect((await tl.getByTestId("diamond-val")).text).toBe("10");
    expect((await tl.getByTestId("diamond-evals")).text).toBe("2");
  });

  test("h.If and h.Switch toggle branches cleanly", async () => {
    expect((await tl.getByTestId("if-branch")).text).toBe("Visible");
    await tl.fireEvent.click("toggle-if");
    await tl.waitFor(`document.querySelector('[data-testid="else-branch"]')?.textContent === "Hidden"`);
    expect(await tl.queryByTestId("if-branch")).toBe(null);

    expect((await tl.getByTestId("switch-panel")).text).toBe("Panel Alpha");
    await tl.fireEvent.click("switch-beta");
    await tl.waitFor(`document.querySelector('[data-testid="switch-panel"]')?.textContent === "Panel Beta"`);
    await tl.fireEvent.click("switch-gamma");
    await tl.waitFor(`document.querySelector('[data-testid="switch-panel"]')?.textContent === "Panel Default"`);
  });

  test("h.For keyed list append, swap, remove, DOM identity, rx.Selector, and clear", async () => {
    await cdp.evalAsync(`window.__row2Node = document.querySelector('[data-testid="list-row-2"]');`);
    await tl.fireEvent.click("list-append");
    await tl.waitFor(`document.querySelectorAll('[data-testid="for-list"] li').length === 4`);

    await tl.fireEvent.click("list-swap");
    await tl.waitFor(`document.querySelector('[data-testid="for-list"] li:first-child')?.getAttribute('data-row-id') === "4"`);

    await tl.fireEvent.click("list-remove-first");
    await tl.waitFor(`document.querySelectorAll('[data-testid="for-list"] li').length === 3`);

    const identityPreserved = await cdp.evalAsync(
      `window.__row2Node === document.querySelector('[data-testid="list-row-2"]')`
    );
    expect(identityPreserved).toBe(true);

    await tl.fireEvent.click("select-2");
    await tl.waitFor(`document.querySelector('[data-testid="list-row-2"]')?.getAttribute('data-selected') === "true"`);
    const row1Selected = await cdp.evalAsync(
      `document.querySelector('[data-testid="list-row-1"]')?.getAttribute('data-selected')`
    );
    expect(row1Selected).toBe("false");

    await tl.fireEvent.click("list-clear");
    await tl.waitFor(`document.querySelectorAll('[data-testid="for-list"] li').length === 0`);
  });

  test("Controlled input, checkbox, select, and auto-preventDefault h.Submit", async () => {
    await cdp.evalAsync(`window.__didUnload = false; window.addEventListener('beforeunload', () => { window.__didUnload = true; });`);
    await tl.fireEvent.input("ctrl-name", "Alice");
    await tl.fireEvent.click("ctrl-agree");
    await tl.fireEvent.change("ctrl-plan", "pro");
    await tl.fireEvent.click("form-submit");

    await tl.waitFor(`document.querySelector('[data-testid="form-submit-count"]')?.textContent === "1"`);
    expect((await tl.getByTestId("form-output")).text).toBe("Alice|true|pro");
    expect(await cdp.evalAsync(`window.__didUnload`)).toBe(false);
  });

  test("h.ErrorBoundary catches UI panic and recovers on reset", async () => {
    expect((await tl.getByTestId("eb-healthy")).text).toContain("Boundary Healthy");
    await tl.fireEvent.click("eb-trigger");
    await tl.waitFor(`!!document.querySelector('[data-testid="eb-fallback"]')`);
    expect((await tl.getByTestId("eb-fallback")).text).toContain("ui-boom");
    expect(await tl.queryByTestId("eb-healthy")).toBe(null);

    await tl.fireEvent.click("eb-reset");
    await tl.waitFor(`!!document.querySelector('[data-testid="eb-healthy"]')`);
    expect(await tl.queryByTestId("eb-fallback")).toBe(null);
  });

  test("h.Suspense renders fallback while async h.Await is pending and swaps on resolve", async () => {
    expect((await tl.getByTestId("sus-resolved")).text).toBe("Initial Async Ready");
    await tl.fireEvent.click("sus-reload");
    await tl.waitFor(`document.querySelector('[data-testid="sus-fallback"]')?.textContent === "Loading async..."`);
    await tl.waitFor(`document.querySelector('[data-testid="sus-resolved"]')?.textContent === "Async Payload #1"`);
  });

  test("h.Portal mounts into #portal-root preserving context and unmounts cleanly", async () => {
    await tl.fireEvent.click("portal-open");
    await tl.waitFor(`!!document.querySelector('#portal-root [data-testid="portal-modal"]')`);
    const modalText = await cdp.evalAsync(`document.querySelector('#portal-root [data-testid="portal-modal"]')?.textContent`);
    expect(modalText).toContain("Portal Context Active");

    await tl.fireEvent.click("portal-close");
    await tl.waitFor(`!document.querySelector('#portal-root [data-testid="portal-modal"]')`);
  });

  test("a11y.Announce live region and css.When sublayer cascade", async () => {
    await tl.fireEvent.click("a11y-announce-btn");
    await tl.waitFor(`document.querySelector('[data-fw-a11y-live="polite"]')?.textContent === "Announcement #1"`);

    const bgBefore = await cdp.evalAsync(`getComputedStyle(document.querySelector('[data-testid="cascade-box"]')).backgroundColor`);
    expect(bgBefore).toBe("rgb(220, 38, 38)");

    await tl.fireEvent.click("css-cascade-btn");
    await tl.waitFor(`getComputedStyle(document.querySelector('[data-testid="cascade-box"]')).backgroundColor === "rgb(22, 163, 74)"`);
  });

  test("Non-bubbling <dialog> OnClose event fires via capture delegation", async () => {
    await tl.fireEvent.click("dialog-open");
    await tl.waitFor(`document.querySelector('[data-testid="test-dialog"]')?.open === true`);
    const dlgRole = await tl.getByRole("dialog");
    expect(dlgRole.open).toBe(true);

    await tl.fireEvent.click("dialog-close");
    await tl.waitFor(`document.querySelector('[data-testid="dialog-close-count"]')?.textContent === "1"`);
    expect(await cdp.evalAsync(`document.querySelector('[data-testid="test-dialog"]')?.open`)).toBe(false);
  });

  test("Zero uncaught page exceptions or console errors", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});
