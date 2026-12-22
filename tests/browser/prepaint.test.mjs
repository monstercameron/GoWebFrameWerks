// Pre-paint attributes (head.PrePaint) in real Chromium: the attribute is set
// before the first paint, it comes from storage only when the stored value is
// allowed, a throwing storage falls back, hydration keeps the value, and the
// page raises no Content-Security-Policy violation.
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
const WASM_URL = `/_fw/assets/app.${BUILD_HASH}.wasm`;

// Browsers and temp dirs started by this file are killed and removed on exit.
const live = new Set();
function killTree(proc) {
  if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return;
  try {
    process.kill(-proc.pid, "SIGKILL");
  } catch {
    try { proc.kill("SIGKILL"); } catch {}
  }
}
process.on("exit", () => {
  for (const e of live) {
    killTree(e.proc);
    if (e.dir) fs.rmSync(e.dir, { recursive: true, force: true });
  }
  live.clear();
});
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => process.exit(130));

function findChromium() {
  const candidates = [
    process.env.FW_CHROME,
    process.env.CHROME_BIN,
    "/usr/bin/google-chrome-stable",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome"
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("no Chrome found: set FW_CHROME or CHROME_BIN");
}

// launchChromium starts headless Chrome and resolves with its DevTools port.
function launchChromium(binary) {
  return new Promise((resolve, reject) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-prepaint-browser-"));
    const args = [
      "--headless=new",
      "--remote-debugging-port=0",
      `--user-data-dir=${dir}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "about:blank"
    ];
    const proc = spawn(binary, args, { stdio: ["ignore", "pipe", "pipe"], detached: true });
    const entry = { proc, dir };
    live.add(entry);
    let stderr = "";
    let settled = false;
    const finish = (err, port) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (err) {
        killTree(proc);
        fs.rmSync(dir, { recursive: true, force: true });
        live.delete(entry);
        reject(err);
      } else {
        resolve({ proc, port, dir, entry });
      }
    };
    const timer = setTimeout(() => finish(new Error(`Chrome did not open DevTools: ${stderr}`)), 15000);
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on ws:\/\/[^:\s]+:(\d+)/);
      if (m) finish(null, Number(m[1]));
    });
    proc.on("error", (err) => finish(err));
    proc.on("close", (code) => finish(new Error(`Chrome exited early (code ${code}): ${stderr}`)));
  });
}

// CDP is a minimal DevTools client over one page target.
class CDP {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.listeners = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const p = this.pending.get(msg.id);
        if (!p) return;
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
        else p.resolve(msg.result);
      } else if (msg.method) {
        for (const fn of this.listeners.get(msg.method) || []) fn(msg.params);
      }
    });
  }

  async send(method, params = {}) {
    await this.ready;
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    if (!this.listeners.has(method)) this.listeners.set(method, []);
    this.listeners.get(method).push(fn);
  }

  // nextEvent resolves with the params of the next method event, once.
  nextEvent(method) {
    return new Promise((resolve) => {
      const fn = (params) => {
        const list = this.listeners.get(method);
        list.splice(list.indexOf(fn), 1);
        resolve(params);
      };
      this.on(method, fn);
    });
  }

  async evaluate(expression) {
    const res = await this.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text);
    }
    return res.result?.value;
  }

  close() {
    this.ws.close();
  }
}

// connectPage attaches to the browser's first page target.
async function connectPage(port) {
  for (let i = 0; i < 50; i++) {
    const res = await fetch(`http://127.0.0.1:${port}/json/list`);
    const page = (await res.json()).find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (page) {
      const cdp = new CDP(page.webSocketDebuggerUrl);
      await cdp.send("Page.enable");
      await cdp.send("Runtime.enable");
      await cdp.send("Log.enable");
      return cdp;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("no page target");
}

// spy runs before any page script. It records when data-theme is first set
// (the mutation callback, which runs right after the pre-paint script), and the
// first-contentful-paint time and the attribute value at that paint. It also
// collects CSP violations.
const SPY = `(function(){
  var st = window.__PP__ = { violations: [], setAt: null, setValue: null, fcpAt: null, fcpValue: null };
  document.addEventListener("securitypolicyviolation", function (e) { st.violations.push(e.violatedDirective); });
  new MutationObserver(function (list) {
    for (var i = 0; i < list.length; i++) {
      if (st.setAt === null && list[i].attributeName === "data-theme") {
        st.setAt = performance.now();
        st.setValue = document.documentElement.getAttribute("data-theme");
      }
    }
  }).observe(document, { attributes: true, subtree: true, attributeFilter: ["data-theme"] });
  new PerformanceObserver(function (list) {
    var es = list.getEntriesByName("first-contentful-paint");
    if (es.length && st.fcpAt === null) {
      st.fcpAt = es[0].startTime;
      st.fcpValue = document.documentElement.getAttribute("data-theme");
    }
  }).observe({ type: "paint", buffered: true });
})();`;

// Breaks localStorage access, as a blocked storage does.
const THROWING_STORAGE = `Object.defineProperty(window, "localStorage", { configurable: true, get: function () { throw new Error("storage blocked"); } });`;

function buildFixture() {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-prepaint-"));
  live.add({ proc: null, dir: workDir });
  const env = { ...process.env, GOOS: "js", GOARCH: "wasm", GOTOOLCHAIN: "local" };
  const wasmOut = path.join(workDir, `app.${BUILD_HASH}.wasm`);
  execFileSync("go", ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./tests/browser/prepaint-app/client"], {
    cwd: REPO_ROOT, env, stdio: "inherit", timeout: 170000
  });
  const nonce = crypto.randomBytes(16).toString("base64url");
  const render = (p) => {
    const out = execFileSync("go", ["run", "./tests/browser/prepaint-app/ssrgen", nonce, BUILD_HASH, p], {
      cwd: REPO_ROOT, encoding: "utf8", timeout: 170000, env: { ...process.env, GOTOOLCHAIN: "local" }
    });
    const sep = out.indexOf("\n---HTML---\n");
    if (sep < 0) throw new Error("ssrgen output has no HTML separator");
    return { csp: out.slice(0, sep).trim(), html: out.slice(sep + "\n---HTML---\n".length) };
  };
  return {
    workDir,
    wasm: fs.readFileSync(wasmOut),
    wasmExec: fs.readFileSync(path.join(execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", env: { ...process.env, GOTOOLCHAIN: "local" } }).trim(), "lib", "wasm", "wasm_exec.js")),
    pages: { "/": render("/"), "/plain": render("/plain") },
    nonce
  };
}

function startServer(fx) {
  const loader = `(async function () {
    var go = new Go();
    var res = await fetch(${JSON.stringify(WASM_URL)});
    var mod = await WebAssembly.compile(await res.arrayBuffer());
    var inst = await WebAssembly.instantiate(mod, go.importObject);
    go.run(inst);
  })();`;
  const server = http.createServer((req, res) => {
    const p = (req.url || "/").split("?")[0];
    const send = (status, type, body, csp) => {
      const headers = { "Content-Type": type };
      if (csp) headers["Content-Security-Policy"] = csp;
      res.writeHead(status, headers);
      res.end(body);
    };
    if (p === "/" || p === "/plain") {
      const page = fx.pages[p];
      return send(200, "text/html; charset=utf-8", page.html, page.csp);
    }
    if (p === "/empty") {
      // A page with no script, used only to set and clear localStorage.
      return send(200, "text/html; charset=utf-8", "<!doctype html><html><head></head><body></body></html>", fx.pages["/"].csp);
    }
    if (p === "/_fw/assets/wasm_exec.js") return send(200, "application/javascript; charset=utf-8", fx.wasmExec);
    if (p === "/_fw/assets/loader.js") return send(200, "application/javascript; charset=utf-8", loader);
    if (p === WASM_URL) return send(200, "application/wasm", fx.wasm);
    send(404, "text/plain", "not found");
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

describe("head.PrePaint in real Chromium", () => {
  let fx;
  let srv;
  let browser;
  let cdp;
  let spyId;
  let throwId;
  let exceptions;
  let cspLog;

  beforeAll(async () => {
    fx = buildFixture();
    srv = await startServer(fx);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    exceptions = [];
    cspLog = [];
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
    cdp.on("Log.entryAdded", (p) => {
      const t = p.entry?.text || "";
      if (p.entry?.level === "error" && (t.includes("Content Security Policy") || t.includes("Refused"))) cspLog.push(t);
    });
    spyId = (await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: SPY })).identifier;
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    if (srv?.server) srv.server.close();
    if (browser) {
      killTree(browser.proc);
      live.delete(browser.entry);
      fs.rmSync(browser.dir, { recursive: true, force: true });
    }
    if (fx?.workDir) fs.rmSync(fx.workDir, { recursive: true, force: true });
  });

  beforeEach(async () => {
    exceptions.length = 0;
    cspLog.length = 0;
    await cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
    if (throwId) {
      await cdp.send("Page.removeScriptToEvaluateOnNewDocument", { identifier: throwId });
      throwId = undefined;
    }
    await navigate(`${srv.base}/empty`);
    await cdp.evaluate(`localStorage.clear()`);
  });

  async function navigate(url) {
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url });
    await loaded;
  }

  async function waitFor(expr, timeoutMs = 15000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (await cdp.evaluate(expr)) return;
      await new Promise((r) => setTimeout(r, 30));
    }
    throw new Error(`timed out waiting for ${expr}`);
  }

  // paint: also wait for Chrome to report the first contentful paint, which can
  // come after the app has mounted.
  async function loadTheme(url, emulatedScheme, { paint = false } = {}) {
    await cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: emulatedScheme }] });
    await navigate(url);
    await waitFor("window.__FW_MOUNTED__ === true || !!window.__FW_MOUNT_ERR__");
    if (paint) await waitFor("window.__PP__.fcpAt !== null");
    return cdp.evaluate(`JSON.stringify({
      st: window.__PP__,
      attr: document.documentElement.getAttribute("data-theme"),
      mountErr: window.__FW_MOUNT_ERR__ || null
    })`).then((s) => JSON.parse(s));
  }

  test("stored dark theme is set before first paint, survives hydration, and raises no CSP violation", async () => {
    await navigate(`${srv.base}/empty`);
    await cdp.evaluate(`localStorage.setItem("theme", "dark")`);
    const r = await loadTheme(`${srv.base}/`, "light", { paint: true });
    expect(r.mountErr).toBe(null);
    expect(r.st.setValue).toBe("dark");
    if (r.st.setAt === null || r.st.setAt > r.st.fcpAt) {
      throw new Error(`theme set at ${r.st.setAt} ms, first paint at ${r.st.fcpAt} ms: want it set before the paint`);
    }
    expect(r.st.fcpValue).toBe("dark");
    expect(r.attr).toBe("dark");
    expect(r.st.violations).toEqual([]);
    expect(cspLog).toEqual([]);
    expect(exceptions).toEqual([]);
  });

  test("a stored value that is not in the allowed list never reaches the DOM", async () => {
    await navigate(`${srv.base}/empty`);
    await cdp.evaluate(`localStorage.setItem("theme", "<img src=x onerror=alert(1)>")`);
    const r = await loadTheme(`${srv.base}/`, "light");
    expect(r.attr).toBe("light");
    expect(r.st.violations).toEqual([]);
    expect(cspLog).toEqual([]);
  });

  test("without a stored value the prefers-color-scheme choice applies", async () => {
    const r = await loadTheme(`${srv.base}/`, "dark");
    expect(r.attr).toBe("dark");
    expect(r.st.setValue).toBe("dark");
    expect(r.st.violations).toEqual([]);
  });

  test("a throwing localStorage falls back without a page error", async () => {
    throwId = (await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: THROWING_STORAGE })).identifier;
    const r = await loadTheme(`${srv.base}/`, "dark");
    expect(r.mountErr).toBe(null);
    expect(r.attr).toBe("dark");
    expect(exceptions).toEqual([]);
    expect(cspLog).toEqual([]);
  });

  test("control: a page without the directive gets no pre-paint attribute", async () => {
    await navigate(`${srv.base}/empty`);
    await cdp.evaluate(`localStorage.setItem("theme", "dark")`);
    const r = await loadTheme(`${srv.base}/plain`, "dark");
    expect(r.attr).toBe(null);
    expect(r.st.setAt).toBe(null);
  });
});
