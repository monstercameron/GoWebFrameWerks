// app.Enhance and observers.ScrollSpy in real Chromium. Elements already on
// screen are enhanced during the Enhance call, elements below the fold wait for
// a scroll, EnhanceLive enhances matches added later (each node once, also
// when a removed node comes back), dispose stops live matching, and ScrollSpy
// reports the section in view and stops when its owner is disposed.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_HASH = "enhance5e7f";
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
// The machine is shared and slow, so the start allows a generous bound.
function launchChromium(binary) {
  return new Promise((resolve, reject) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-enhance-browser-"));
    const args = [
      "--headless=new",
      "--remote-debugging-port=0",
      `--user-data-dir=${dir}`,
      "--window-size=800,600",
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
    const timer = setTimeout(() => finish(new Error(`Chrome did not open DevTools: ${stderr}`)), 60000);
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
  for (let i = 0; i < 300; i++) {
    const res = await fetch(`http://127.0.0.1:${port}/json/list`);
    const page = (await res.json()).find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (page) {
      const cdp = new CDP(page.webSocketDebuggerUrl);
      await cdp.send("Page.enable");
      await cdp.send("Runtime.enable");
      return cdp;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("no page target");
}

// The page is static. Its layout is fixed so that the test can scroll to known
// positions: #inview is on screen at load, #below starts a viewport below the
// fold (its margin is inside section one), and sections two and three follow.
const PAGE = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>enhance</title>
<style>body{margin:0} nav{height:30px} #top{height:100px} section{height:1000px}</style>
</head><body>
<nav><a id="l1" href="#s1">one</a> <a id="l2" href="#s2">two</a> <a id="l3" href="#s3">three</a></nav>
<div id="top"><div class="reveal" id="inview">in view</div></div>
<section id="s1"><div class="reveal" id="below" style="position:relative;top:1000px">below</div></section>
<section id="s2"></section>
<section id="s3"></section>
<script src="/_fw/assets/wasm_exec.js"></script>
<script>
(async function () {
  var go = new Go();
  var res = await fetch(${JSON.stringify(WASM_URL)});
  var mod = await WebAssembly.compile(await res.arrayBuffer());
  var inst = await WebAssembly.instantiate(mod, go.importObject);
  go.run(inst);
})();
</script>
</body></html>`;

// buildFixture compiles the Wasm client and reads wasm_exec.js from the Go
// toolchain, so the page runs the same runtime the test build was made with.
function buildFixture() {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-enhance-"));
  live.add({ proc: null, dir: workDir });
  const env = { ...process.env, GOOS: "js", GOARCH: "wasm", GOTOOLCHAIN: "local" };
  const wasmOut = path.join(workDir, `app.${BUILD_HASH}.wasm`);
  execFileSync("go", ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./tests/browser/enhance-app/client"], {
    cwd: REPO_ROOT, env, stdio: "inherit", timeout: 170000
  });
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", env: { ...process.env, GOTOOLCHAIN: "local" } }).trim();
  return {
    workDir,
    wasm: fs.readFileSync(wasmOut),
    wasmExec: fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js"))
  };
}

function startServer(fx) {
  const server = http.createServer((req, res) => {
    const p = (req.url || "/").split("?")[0];
    const send = (status, type, body) => {
      res.writeHead(status, { "Content-Type": type });
      res.end(body);
    };
    if (p === "/") return send(200, "text/html; charset=utf-8", PAGE);
    if (p === "/_fw/assets/wasm_exec.js") return send(200, "application/javascript; charset=utf-8", fx.wasmExec);
    if (p === WASM_URL) return send(200, "application/wasm", fx.wasm);
    send(404, "text/plain", "not found");
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

describe("app.Enhance and observers.ScrollSpy in real Chromium", () => {
  let fx;
  let srv;
  let browser;
  let cdp;
  let exceptions;
  let loads = 0;

  beforeAll(async () => {
    fx = buildFixture();
    srv = await startServer(fx);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    exceptions = [];
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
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

  // Every test starts from a fresh load, so each one sees a new Enhance call.
  beforeEach(async () => {
    exceptions.length = 0;
    await cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url: `${srv.base}/?run=${++loads}` });
    await loaded;
    await waitFor("window.__enh && window.__enh.ready === true");
  });

  async function waitFor(expr, timeoutMs = 45000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (await cdp.evaluate(`!!(${expr})`)) return;
      await new Promise((r) => setTimeout(r, 50));
    }
    throw new Error(`timed out waiting for ${expr}`);
  }

  // framesPassed waits for n animation frames, so observer callbacks that
  // were due have run before the caller checks that nothing happened.
  async function framesPassed(n) {
    await cdp.evaluate(`new Promise(function (resolve) {
      var k = 0;
      (function step() { if (++k >= ${n}) resolve(true); else requestAnimationFrame(step); })();
    })`);
  }

  const scrollToSection = (id) => cdp.evaluate(`(function () {
    var el = document.getElementById(${JSON.stringify(id)});
    window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY);
    return true;
  })()`);

  const revealed = (id) => cdp.evaluate(`document.getElementById(${JSON.stringify(id)}).classList.contains("revealed")`);
  const count = (id) => cdp.evaluate(`(window.__enh.byId[${JSON.stringify(id)}] || 0)`);

  test("Enhance enhances an element on screen during the call and leaves one below the fold", async () => {
    const r = await cdp.evaluate(`JSON.stringify({ count: window.__enh.count, sync: window.__enh.syncInview, before: window.__enh.belowBefore })`);
    const st = JSON.parse(r);
    expect(st.count).toBe(2);
    expect(st.sync).toBe(true);
    expect(st.before).toBe(false);
    expect(await count("inview")).toBe(1);
    expect(await revealed("inview")).toBe(true);
    await framesPassed(3);
    expect(await revealed("below")).toBe(false);
    expect(await count("below")).toBe(0);
    expect(exceptions).toEqual([]);
  });

  test("an element below the fold is enhanced once, when a scroll brings it into view", async () => {
    await scrollToSection("s2");
    await waitFor(`document.getElementById("below").classList.contains("revealed")`);
    expect(await count("below")).toBe(1);
    expect(exceptions).toEqual([]);
  });

  test("EnhanceLive enhances a matching element added after the call, once", async () => {
    await cdp.evaluate(`(function () {
      var el = document.createElement("div");
      el.id = "late"; el.className = "reveal"; el.textContent = "late";
      document.getElementById("top").appendChild(el);
      return true;
    })()`);
    await waitFor(`window.__enh.byId.late === 1`);
    expect(await revealed("late")).toBe(true);
    expect(exceptions).toEqual([]);
  });

  test("a removed element is not enhanced again when re-added, and a new node with the same id is enhanced once", async () => {
    // Remove the node, then put the same node back. The sentinel is enhanced in
    // the same rescan as the re-added node, so once it is done the re-add has
    // been seen and the count shows whether it ran again.
    const addSentinel = (id) => cdp.evaluate(`(function () {
      var el = document.createElement("div");
      el.id = ${JSON.stringify(id)}; el.className = "reveal";
      document.getElementById("top").appendChild(el);
      return true;
    })()`);
    await cdp.evaluate(`(function () {
      var el = document.createElement("div");
      el.id = "late"; el.className = "reveal";
      document.getElementById("top").appendChild(el);
      window.__lateNode = el;
      return true;
    })()`);
    await waitFor(`window.__enh.byId.late === 1`);
    await cdp.evaluate(`(function () {
      var node = window.__lateNode;
      node.remove();
      document.getElementById("top").appendChild(node);
      return true;
    })()`);
    await addSentinel("sentinelA");
    await waitFor(`window.__enh.byId.sentinelA === 1`);
    expect(await count("late")).toBe(1);

    // A different node that carries the same id is a new element.
    await cdp.evaluate(`(function () {
      var el = document.createElement("div");
      el.id = "late"; el.className = "reveal";
      document.getElementById("top").appendChild(el);
      return true;
    })()`);
    await addSentinel("sentinelB");
    await waitFor(`window.__enh.byId.sentinelB === 1`);
    expect(await count("late")).toBe(2);
    expect(await count("sentinelA")).toBe(1);
    expect(exceptions).toEqual([]);
  });

  test("disposing Enhance stops live matching", async () => {
    await cdp.evaluate(`window.__enhDispose(), true`);
    await cdp.evaluate(`(function () {
      var el = document.createElement("div");
      el.id = "after"; el.className = "reveal";
      document.getElementById("top").appendChild(el);
      return true;
    })()`);
    await framesPassed(3);
    expect(await count("after")).toBe(0);
    expect(await revealed("after")).toBe(false);
  });

  test("ScrollSpy reports the section in view and moves the current link with scrolling", async () => {
    await scrollToSection("s2");
    await waitFor(`window.__enh.spy === "s2" && document.getElementById("l2").getAttribute("aria-current") === "true"`);
    await scrollToSection("s1");
    await waitFor(`window.__enh.spy === "s1" && document.getElementById("l2").getAttribute("aria-current") === null`);
    expect(await cdp.evaluate(`document.getElementById("l1").getAttribute("aria-current")`)).toBe("true");
    expect(exceptions).toEqual([]);
  });

  test("ScrollSpy stops when its owner is disposed", async () => {
    await scrollToSection("s2");
    await waitFor(`window.__enh.spy === "s2"`);
    await cdp.evaluate(`window.__enhDisposeSpy(), true`);
    await scrollToSection("s3");
    await framesPassed(5);
    expect(await cdp.evaluate(`window.__enh.spy`)).toBe("s2");
    expect(await cdp.evaluate(`document.getElementById("l3").getAttribute("aria-current")`)).toBe(null);
    expect(exceptions).toEqual([]);
  });
});
