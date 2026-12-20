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
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-overlays-test-"));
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


// Builds the overlay scenarios into overlays.wasm (git-ignored) on every run, so
// the browser always exercises the framework sources in this checkout.
function buildOverlaysWasm() {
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
    ["build", "-trimpath", "-o", path.join(__dirname, "overlays.wasm"), "./tests/browser/conformance-app"],
    { cwd: REPO_ROOT, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000 }
  );
}

function startStaticServer() {
  const indexHtml = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>GoWebFrameWerks Overlay Scenarios</title>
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
  const res = await fetch("/overlays.wasm");
  const mod = await WebAssembly.compile(await res.arrayBuffer());
  const inst = await WebAssembly.instantiate(mod, go.importObject);
  go.run(inst);
})();`;

  const wasmBytes = fs.readFileSync(path.join(__dirname, "overlays.wasm"));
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
    if (urlPath === "/overlays.wasm") {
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

// Decodes an 8-bit RGB or RGBA PNG into raw pixels (no dependencies needed).
function decodePng(buf) {
  let off = 8;
  let width = 0, height = 0, bpp = 4;
  const idat = [];
  while (off < buf.length) {
    const len = buf.readUInt32BE(off);
    const type = buf.toString("ascii", off + 4, off + 8);
    const body = buf.subarray(off + 8, off + 8 + len);
    if (type === "IHDR") {
      width = body.readUInt32BE(0);
      height = body.readUInt32BE(4);
      bpp = body[9] === 6 ? 4 : 3;
    } else if (type === "IDAT") {
      idat.push(body);
    }
    off += 12 + len;
  }
  const raw = zlib.inflateSync(Buffer.concat(idat));
  const stride = width * bpp;
  const data = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y++) {
    const ft = raw[y * (stride + 1)];
    for (let x = 0; x < stride; x++) {
      const v = raw[y * (stride + 1) + 1 + x];
      const a = x >= bpp ? data[y * stride + x - bpp] : 0;
      const b = y > 0 ? data[(y - 1) * stride + x] : 0;
      const c = x >= bpp && y > 0 ? data[(y - 1) * stride + x - bpp] : 0;
      let add = 0;
      if (ft === 1) add = a;
      else if (ft === 2) add = b;
      else if (ft === 3) add = (a + b) >> 1;
      else if (ft === 4) {
        const p = a + b - c;
        const pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
        add = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
      }
      data[y * stride + x] = (v + add) & 255;
    }
  }
  return { width, height, bpp, data };
}

const PLACEMENT_TOLERANCE_PX = 1.5;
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
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// Page-side helpers, injected after each navigation.
const PAGE_HELPERS = `
window.__q = (id) => document.querySelector('[data-testid="' + id + '"]');
window.__rect = (id) => {
  const el = window.__q(id);
  if (!el) return null;
  const r = el.getBoundingClientRect();
  return { left: r.left, top: r.top, width: r.width, height: r.height };
};
window.__click = (id) => { window.__q(id).click(); };
`;

describe("GoWebFrameWerks overlay placement, motion and pointer capture in Chromium", () => {
  let srv = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];

  const ev = (expr) => cdp.evalAsync(expr);

  async function load(scenario, width = 800, height = 600) {
    await cdp.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });
    await cdp.send("Page.navigate", { url: `${srv.baseUrl}/?scenario=${scenario}` });
    await cdp.waitFor(`document.readyState === 'complete' && !!document.querySelector('#app *')`, 15000);
    await ev(PAGE_HELPERS);
  }

  async function resize(width, height) {
    await cdp.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false });
    await sleep(150);
  }

  // Expected popup box for a bottom-start overlay with offset 8: left edge on the
  // anchor's left edge and 8px below its bottom edge, plus any CSS translate the
  // popup currently animates. Scale animates around the popup's centre.
  const popupVsAnchor = (anchorId, popupId, size = { w: 160, h: 70 }) => `(() => {
    const a = window.__rect(${JSON.stringify(anchorId)});
    const p = window.__rect(${JSON.stringify(popupId)});
    if (!a || !p) return null;
    const cs = getComputedStyle(window.__q(${JSON.stringify(popupId)}));
    const tr = cs.translate === 'none' ? [0, 0] : cs.translate.split(' ').map(parseFloat);
    const sc = cs.scale === 'none' ? 1 : parseFloat(cs.scale);
    const cx = a.left + ${size.w} / 2 + (tr[0] || 0);
    const cy = a.top + a.height + 8 + ${size.h} / 2 + (tr[1] || 0);
    return {
      dx: p.left + p.width / 2 - cx,
      dy: p.top + p.height / 2 - cy,
      scale: sc,
      width: p.width,
      anims: window.__q(${JSON.stringify(popupId)}).getAnimations().length
    };
  })()`;

  async function expectPlaced(anchorId, popupId, size) {
    const m = await ev(popupVsAnchor(anchorId, popupId, size));
    if (m === null || Math.abs(m.dx) > PLACEMENT_TOLERANCE_PX || Math.abs(m.dy) > PLACEMENT_TOLERANCE_PX) {
      throw new Error(`${popupId} is not on ${anchorId} (centre offset in px, scale): ${JSON.stringify(m)}`);
    }
    return m;
  }

  async function waitPlaced(anchorId, popupId, size, ms = 2000) {
    const deadline = Date.now() + ms;
    let m = null;
    while (Date.now() < deadline) {
      m = await ev(popupVsAnchor(anchorId, popupId, size));
      if (m && Math.abs(m.dx) <= PLACEMENT_TOLERANCE_PX && Math.abs(m.dy) <= PLACEMENT_TOLERANCE_PX) return m;
      await sleep(40);
    }
    throw new Error(`${popupId} not placed on ${anchorId}: ${JSON.stringify(m)}`);
  }

  beforeAll(async () => {
    buildOverlaysWasm();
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
      }
    });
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
    // Rebuilt on every run, so nothing should outlive it.
    try { fs.rmSync(path.join(__dirname, "overlays.wasm"), { force: true }); } catch {}
  });

  for (const kind of ["scale", "slide"]) {
    const scenario = `anim-${kind}`;

    guarded(`#118 anim.${kind}: popup stays on its anchor during entry, after entry, on scroll and on resize`, async () => {
      await load(scenario);
      await ev(`window.__click('trigger')`);
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length > 0`, 5000);

      // Pause midway through the entrance and check the placement there.
      await ev(`window.__q('popup').getAnimations().forEach((a) => { a.pause(); a.currentTime = 80; })`);
      const mid = await expectPlaced("trigger", "popup");
      if (kind === "scale") expect(mid.scale < 0.99).toBe(true);

      // Let the entrance finish: nothing may stay applied.
      await ev(`window.__q('popup').getAnimations().forEach((a) => a.play())`);
      await cdp.waitFor(`window.__q('popup').getAnimations().length === 0`, 5000);
      const done = await waitPlaced("trigger", "popup");
      expect(done.anims).toBe(0);
      const style = await ev(`(() => { const cs = getComputedStyle(window.__q('popup')); return { scale: cs.scale, translate: cs.translate, opacity: cs.opacity }; })()`);
      expect(style).toEqual({ scale: "none", translate: "none", opacity: "1" });

      // Scroll the page and resize the viewport: the popup follows its anchor.
      await ev(`window.scrollTo(0, 70)`);
      await waitPlaced("trigger", "popup");
      await resize(500, 500);
      await waitPlaced("trigger", "popup");
      await resize(900, 700);
      await waitPlaced("trigger", "popup");
      expect(await ev(`window.__q('popup').getAnimations().length`)).toBe(0);
    });

    guarded(`#118 anim.${kind}: placement survives a rapid close and reopen, mid-exit and immediate`, async () => {
      await load(scenario);
      await ev(`window.__click('trigger')`);
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length === 0 || false`, 5000).catch(() => {});
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length === 0`, 5000);
      await waitPlaced("trigger", "popup");

      // Close then reopen in the same task.
      await ev(`window.__click('trigger'); window.__click('trigger');`);
      await sleep(100);
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length === 0 && !window.__q('popup').inert`, 5000);
      await waitPlaced("trigger", "popup");

      // Close, wait until the exit is under way, then reopen: placement holds
      // through the reversal and after it.
      await ev(`window.__click('trigger')`);
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length > 0`, 5000);
      await sleep(250);
      await ev(`window.__click('trigger')`);
      await ev(`window.__q('popup').getAnimations().forEach((a) => a.pause())`);
      await expectPlaced("trigger", "popup");
      await ev(`window.__q('popup').getAnimations().forEach((a) => a.play())`);
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length === 0 && !window.__q('popup').inert`, 5000);
      const final = await waitPlaced("trigger", "popup");
      expect(final.anims).toBe(0);
    });

    guarded(`#118 anim.${kind}: focus returns to the trigger after the popup closes`, async () => {
      await load(scenario);
      await ev(`window.__click('trigger')`);
      await cdp.waitFor(`!!window.__q('popup') && window.__q('popup').getAnimations().length === 0`, 5000);
      await ev(`window.__q('popup-close').focus()`);
      expect(await ev(`document.activeElement?.getAttribute('data-testid')`)).toBe("popup-close");
      await ev(`window.__click('popup-close')`);
      await cdp.waitFor(`document.activeElement?.getAttribute('data-testid') === 'trigger'`, 3000);
      await cdp.waitFor(`!window.__q('popup')`, 5000);
      expect(await ev(`document.activeElement?.getAttribute('data-testid')`)).toBe("trigger");
    });
  }

  for (const kind of ["translate", "scale"]) {
    guarded(`#56 anchored overlays line up with their anchors inside a ${kind}d container`, async () => {
      await load(`transformed-${kind}`);
      const t = await ev(`getComputedStyle(window.__q('transformed')).transform`);
      expect(t === "none").toBe(false);

      // The anchor gap is 8 viewport pixels whatever the container's scale.
      const offsetScaled = (anchorId, popupId) => `(() => {
        const a = window.__rect(${JSON.stringify(anchorId)});
        const p = window.__rect(${JSON.stringify(popupId)});
        if (!a || !p) return null;
        return { dx: p.left - a.left, dy: p.top - (a.top + a.height + 8) };
      })()`;
      async function expectAligned(anchorId, popupId) {
        const deadline = Date.now() + 2000;
        let m = null;
        while (Date.now() < deadline) {
          m = await ev(offsetScaled(anchorId, popupId));
          if (m && Math.abs(m.dx) <= PLACEMENT_TOLERANCE_PX && Math.abs(m.dy) <= PLACEMENT_TOLERANCE_PX) break;
          await sleep(40);
        }
        if (!m || Math.abs(m.dx) > PLACEMENT_TOLERANCE_PX || Math.abs(m.dy) > PLACEMENT_TOLERANCE_PX) {
          throw new Error(`${popupId} misaligned with ${anchorId} in ${kind} container: ${JSON.stringify(m)}`);
        }
      }

      const opens = {
        menu: `window.__click('menu-anchor')`,
        combobox: `(() => { const el = window.__q('combobox-anchor'); el.value = 'a'; el.dispatchEvent(new Event('input', { bubbles: true })); })()`,
        portal: `(() => { const el = window.__q('portal-anchor'); el.value = 'a'; el.dispatchEvent(new Event('input', { bubbles: true })); })()`,
        tooltip: async () => {
          const r = await ev(`window.__rect('tooltip-anchor')`);
          await cdp.send("Input.dispatchMouseEvent", { type: "mouseMoved", x: r.left + 5, y: r.top + 5 });
        },
        contextmenu: `(() => { const el = window.__q('contextmenu-anchor'); const r = el.getBoundingClientRect(); el.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: r.left + 5, clientY: r.top + 5 })); })()`
      };
      for (const name of ["menu", "combobox", "portal", "tooltip", "contextmenu"]) {
        if (typeof opens[name] === "function") await opens[name]();
        else await ev(opens[name]);
        await cdp.waitFor(`!!window.__q('${name}-panel')`, 3000);
        await expectAligned(`${name}-anchor`, `${name}-panel`);
        // Scroll the page: the panel follows its anchor.
        await ev(`window.scrollTo(0, 40)`);
        await sleep(150);
        if (name === "tooltip") {
          // Scrolling moves the anchor from under the pointer, which closes a hover
          // tooltip; hover it again at its new position.
          await opens.tooltip();
          await cdp.waitFor(`!!window.__q('tooltip-panel')`, 3000);
        }
        await expectAligned(`${name}-anchor`, `${name}-panel`);
        await ev(`window.scrollTo(0, 0)`);
        await sleep(100);
      }
    });
  }

  guarded("#62 ElRef pointer capture routes real mouse events to the element and releases", async () => {
    await load("pointer");
    const text = (id) => ev(`window.__q('${id}').textContent`);
    const mouse = (type, x, y, extra = {}) =>
      cdp.send("Input.dispatchMouseEvent", { type, x, y, button: "left", buttons: type === "mouseReleased" ? 0 : 1, clickCount: 1, ...extra });

    // A press inside the box (50..150) captures the pointer; moving far outside
    // still reports to the box.
    await mouse("mouseMoved", 100, 100, { button: "none", buttons: 0 });
    await mouse("mousePressed", 100, 100);
    await cdp.waitFor(`window.__q('cap-granted').textContent === 'true'`, 3000);
    expect(await text("cap-has")).toBe("true");
    await mouse("mouseMoved", 600, 500);
    await mouse("mouseMoved", 650, 520);
    await cdp.waitFor(`parseInt(window.__q('cap-moves').textContent) >= 2`, 3000);
    expect(await ev(`document.querySelector('[data-testid="capture-box"]').hasPointerCapture(1)`)).toBe(true);

    // Release on pointerup: capture is gone and the box is told once.
    await mouse("mouseReleased", 650, 520);
    await cdp.waitFor(`window.__q('cap-released').textContent === 'false'`, 3000);
    await cdp.waitFor(`window.__q('cap-lost').textContent === '1'`, 3000);
    const before = await text("cap-moves");
    await mouse("mouseMoved", 700, 540, { button: "none", buttons: 0 });
    await mouse("mouseMoved", 720, 550, { button: "none", buttons: 0 });
    await sleep(100);
    expect(await text("cap-moves")).toBe(before);

    // A pointer id that is not active is refused.
    await ev(`window.__click('bogus-btn')`);
    await cdp.waitFor(`window.__q('cap-bogus').textContent === 'false'`, 3000);
  });

  guarded("#62 css.RangeThumbWebKit and RangeTrackWebKit style an <input type=range> in Chromium", async () => {
    await load("pointer");
    // Blink does not report ::-webkit-slider-* styles through getComputedStyle,
    // so look at the painted pixels: a red 31x31 thumb on a yellow 14px track.
    const rect = await ev(`window.__rect('range')`);
    const shot = await cdp.send("Page.captureScreenshot", {
      format: "png",
      clip: { x: 0, y: rect.top - 40, width: 400, height: 120, scale: 1 }
    });
    const px = decodePng(Buffer.from(shot.data, "base64"));
    const box = (match) => {
      let x0 = 1e9, y0 = 1e9, x1 = -1, y1 = -1, n = 0;
      for (let y = 0; y < px.height; y++) for (let x = 0; x < px.width; x++) {
        const i = (y * px.width + x) * px.bpp;
        if (match(px.data[i], px.data[i + 1], px.data[i + 2])) {
          n++; x0 = Math.min(x0, x); y0 = Math.min(y0, y); x1 = Math.max(x1, x); y1 = Math.max(y1, y);
        }
      }
      return { n, w: x1 - x0 + 1, h: y1 - y0 + 1 };
    };
    const thumb = box((r, g, b) => r === 220 && g === 38 && b === 38);
    const track = box((r, g, b) => r === 250 && g === 204 && b === 21);
    expect(thumb.w).toBe(31);
    expect(thumb.h).toBe(31);
    expect(thumb.n).toBe(31 * 31);
    expect(track.h).toBe(14);
    expect(track.w > 250).toBe(true);
    // Gecko selectors (RangeThumbGecko, RangeTrackGecko) are not checked here:
    // Chromium ignores ::-moz-range-* rules, so only Firefox can assert them.
    const cssText = await ev(`Array.from(document.styleSheets).flatMap((s) => Array.from(s.cssRules)).map((r) => r.cssText).join('\\n')`);
    expect(cssText.includes("::-moz-range-thumb")).toBe(false);
  });

  test("Zero uncaught page exceptions or console errors", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});
