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
  <div id="portal-root" data-fw-a11y-overlay-root></div>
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

  // Exact geometry for a bottom-start overlay with offset 8: dx is the distance
  // between the panel's and the anchor's start edges (left in left-to-right
  // layouts, right in right-to-left ones), dy the gap beyond the anchor's
  // bottom edge less the offset. Both are 0 when the overlay is on its anchor.
  const alignExpr = (anchorId, panelId, rtl) => `(() => {
    const A = window.__rect(${JSON.stringify(anchorId)});
    const P = window.__rect(${JSON.stringify(panelId)});
    if (!A || !P) return null;
    const dx = ${rtl ? "true" : "false"} ? (P.left + P.width) - (A.left + A.width) : P.left - A.left;
    return { dx, dy: P.top - (A.top + A.height + 8), a: A, p: P };
  })()`;

  async function waitAligned(anchorId, panelId, rtl = false, ms = 2500) {
    const deadline = Date.now() + ms;
    let m = null;
    while (Date.now() < deadline) {
      m = await ev(alignExpr(anchorId, panelId, rtl));
      if (m && Math.abs(m.dx) <= PLACEMENT_TOLERANCE_PX && Math.abs(m.dy) <= PLACEMENT_TOLERANCE_PX) return m;
      await sleep(40);
    }
    throw new Error(`${panelId} not aligned with ${anchorId} (rtl=${rtl}): ${JSON.stringify(m)}`);
  }

  // hitsPanel reports whether the topmost element at (x, y) is inside the panel.
  const hitsPanel = (panelId, x, y) => ev(`(() => { const e = document.elementFromPoint(${x}, ${y}); return !!e && !!e.closest('[data-testid="${panelId}"]'); })()`);
  // expectHit fails with the element that is on top at (x, y) instead.
  async function expectHit(panelId, x, y) {
    if (await hitsPanel(panelId, x, y)) return;
    const top = await ev(`(() => { const e = document.elementFromPoint(${x}, ${y}); return e ? e.tagName + ' ' + (e.closest('[data-testid]')?.getAttribute('data-testid') || '') + ' inert=' + !!e.closest('[inert]') : 'none'; })()`);
    throw new Error(`${panelId} is not on top at (${x}, ${y}): ${top}`);
  }

  // pressKey sends a real key press through the browser's input pipeline.
  async function pressKey(key, code, vk) {
    const base = { key, code, windowsVirtualKeyCode: vk, nativeVirtualKeyCode: vk };
    await cdp.send("Input.dispatchKeyEvent", { type: "rawKeyDown", ...base });
    await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", ...base });
  }

  const OPEN_BY_INPUT = (id) => `(() => { const el = window.__q('${id}'); el.focus(); el.value = 'a'; el.dispatchEvent(new Event('input', { bubbles: true })); })()`;

  // addStickyHeader puts a tall sticky header above the app with a z-index
  // higher than an unstyled overlay's.
  const addStickyHeader = () => ev(`(() => {
    const header = document.createElement('div');
    header.setAttribute('data-testid', 'sticky-header');
    header.style.cssText = 'position:sticky;top:0;height:48px;background:#fcd34d;z-index:10';
    document.body.prepend(header);
    document.body.style.paddingBottom = '700px';
  })()`);

  // Under a sticky header every overlay follows its anchor. A container with a
  // transform is its own stacking layer, so only an overlay outside it (the
  // portal one) can be raised above the header; in a plain container all can.
  for (const [scenario, raised] of [["overlays-plain", ["menu", "combobox", "portal"]], ["transformed-translate", ["portal"]]]) {
  guarded(`#56 overlays follow their anchors under a sticky header in ${scenario}, and ${raised.join(", ")} stay above it`, async () => {
    await load(scenario);
    await addStickyHeader();
    const opens = {
      menu: `window.__click('menu-anchor')`,
      combobox: OPEN_BY_INPUT("combobox-anchor"),
      portal: OPEN_BY_INPUT("portal-anchor")
    };
    for (const name of ["menu", "combobox", "portal"]) {
      await ev(`window.scrollTo(0, 0)`);
      await ev(opens[name]);
      await cdp.waitFor(`!!window.__q('${name}-panel')`, 3000);
      await waitAligned(`${name}-anchor`, `${name}-panel`);
      // Scroll the page until the panel's top edge is under the 48px header.
      const top0 = (await ev(`window.__rect('${name}-panel')`)).top;
      for (const y of [top0 - 110, top0 - 60, top0 - 30]) {
        await ev(`window.scrollTo(0, ${y})`);
        const m = await waitAligned(`${name}-anchor`, `${name}-panel`);
        if (raised.includes(name) && m.p.top + 4 < 48 && m.p.top + 4 > 0) {
          // The header is later in paint order than an unstyled fixed popup and
          // has z-index 10: only a stacking fix keeps this point on the panel.
          await expectHit(`${name}-panel`, m.p.left + 4, m.p.top + 4);
        }
      }
      const covered = await ev(`(() => { const r = window.__rect('${name}-panel'); return r.top + 4 < 48 && r.top + 4 > 0; })()`);
      if (raised.includes(name) && !covered) throw new Error(`${name} panel never reached the header: ${JSON.stringify(await ev(`window.__rect('${name}-panel')`))}`);
      await ev(`window.scrollTo(0, 0)`);
      await ev(`(() => { const el = window.__q('${name}-anchor'); el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); })()`);
      await cdp.waitFor(`!window.__q('${name}-panel')`, 3000);
    }
  });
  }

  guarded("#56 logical placement mirrors in a right-to-left layout and stays on the anchor", async () => {
    await load("transformed-translate");
    await ev(`document.documentElement.dir = 'rtl'`);
    for (const [name, open] of [["menu", `window.__click('menu-anchor')`], ["combobox", OPEN_BY_INPUT("combobox-anchor")], ["portal", OPEN_BY_INPUT("portal-anchor")]]) {
      await ev(open);
      await cdp.waitFor(`!!window.__q('${name}-panel')`, 3000);
      // Right-to-left: the popup's start edge is its right edge, on the anchor's.
      const m = await waitAligned(`${name}-anchor`, `${name}-panel`, true);
      expect(m.p.width > m.a.width).toBe(true);
      await ev(`window.scrollTo(0, 40)`);
      await waitAligned(`${name}-anchor`, `${name}-panel`, true);
      await resize(700, 560);
      await waitAligned(`${name}-anchor`, `${name}-panel`, true);
      await resize(800, 600);
      await ev(`window.scrollTo(0, 0)`);
      await ev(`window.__q('${name}-anchor').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))`);
      await cdp.waitFor(`!window.__q('${name}-panel')`, 3000);
    }
  });

  guarded("#56 overlays stay on their anchors under browser zoom and CSS zoom", async () => {
    await load("transformed-translate");
    // Browser zoom: 150% means fewer CSS pixels per device pixel.
    await cdp.send("Emulation.setDeviceMetricsOverride", { width: 534, height: 400, deviceScaleFactor: 1.5, mobile: false });
    for (const [name, open] of [["menu", `window.__click('menu-anchor')`], ["combobox", OPEN_BY_INPUT("combobox-anchor")]]) {
      await ev(open);
      await cdp.waitFor(`!!window.__q('${name}-panel')`, 3000);
      await waitAligned(`${name}-anchor`, `${name}-panel`);
      await ev(`window.scrollTo(0, 50)`);
      await waitAligned(`${name}-anchor`, `${name}-panel`);
      await ev(`window.scrollTo(0, 0)`);
      await ev(`window.__q('${name}-anchor').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))`);
      await cdp.waitFor(`!window.__q('${name}-panel')`, 3000);
    }
    // CSS zoom on an ancestor scales both the anchor and the popup's offsets.
    await load("transformed-translate");
    await ev(`document.body.style.zoom = '1.25'`);
    for (const [name, open] of [["menu", `window.__click('menu-anchor')`], ["combobox", OPEN_BY_INPUT("combobox-anchor")], ["portal", OPEN_BY_INPUT("portal-anchor")]]) {
      await ev(open);
      await cdp.waitFor(`!!window.__q('${name}-panel')`, 3000);
      const m = await waitAligned(`${name}-anchor`, `${name}-panel`, false, 3000).catch((e) => { throw new Error(`css zoom 1.25: ${e.message}`); });
      await ev(`window.scrollTo(0, 50)`);
      await waitAligned(`${name}-anchor`, `${name}-panel`);
      expect(m.p.height > 0).toBe(true);
      await ev(`window.scrollTo(0, 0)`);
      await ev(`window.__q('${name}-anchor').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))`);
      await cdp.waitFor(`!window.__q('${name}-panel')`, 3000);
    }
  });

  guarded("#56 portal overlay escapes overflow clipping that cuts off an in-place overlay", async () => {
    await load("transformed-translate");
    // Cut the transformed container off just below the field rows so a listbox
    // beside its field would be clipped, while the portaled one is not.
    await ev(`(() => { const t = window.__q('transformed'); t.style.overflow = 'hidden'; t.style.height = '370px'; })()`);
    await ev(OPEN_BY_INPUT("combobox-anchor"));
    await ev(OPEN_BY_INPUT("portal-anchor"));
    await cdp.waitFor(`!!window.__q('portal-panel') && !!window.__q('combobox-panel')`, 3000);
    const portal = await waitAligned("portal-anchor", "portal-panel");
    const container = await ev(`window.__rect('transformed')`);
    // The portaled panel extends past the clipping container...
    expect(portal.p.top + portal.p.height > container.top + container.height).toBe(true);
    // ...and its lowest visible pixel is still hit-testable.
    await expectHit("portal-panel", portal.p.left + 10, portal.p.top + portal.p.height - 6);
    // The in-place listbox of a field inside the container is clipped there.
    const inPlace = await waitAligned("combobox-anchor", "combobox-panel");
    const clippedAt = Math.min(container.top + container.height, inPlace.p.top + inPlace.p.height) - 6;
    await expectHit("combobox-panel", inPlace.p.left + 10, clippedAt);
    expect(await hitsPanel("combobox-panel", inPlace.p.left + 10, container.top + container.height + 6)).toBe(false);
  });

  guarded("#56 keyboard alone opens, repositions and dismisses overlays and returns focus", async () => {
    await load("transformed-translate");
    // Menu: ArrowDown on the trigger opens it, Escape closes it and returns focus.
    await ev(`window.__q('menu-anchor').focus()`);
    await pressKey("ArrowDown", "ArrowDown", 40);
    await cdp.waitFor(`!!window.__q('menu-panel')`, 3000);
    await waitAligned("menu-anchor", "menu-panel");
    await ev(`window.scrollTo(0, 40)`);
    await waitAligned("menu-anchor", "menu-panel");
    await resize(640, 480);
    await waitAligned("menu-anchor", "menu-panel");
    await resize(800, 600);
    await pressKey("ArrowDown", "ArrowDown", 40);
    expect(await ev(`!!document.activeElement && !!document.activeElement.closest('[data-testid="menu-panel"]')`)).toBe(true);
    await pressKey("Escape", "Escape", 27);
    await cdp.waitFor(`!window.__q('menu-panel')`, 3000);
    await cdp.waitFor(`document.activeElement?.getAttribute('data-testid') === 'menu-anchor'`, 3000);

    // Combobox: typing opens the list, arrows and Enter choose, Escape closes.
    for (const id of ["combobox", "portal"]) {
      await ev(`window.scrollTo(0, 0)`);
      await ev(`window.__q('${id}-anchor').focus()`);
      await cdp.send("Input.insertText", { text: "a" });
      await cdp.waitFor(`!!window.__q('${id}-panel')`, 3000);
      await waitAligned(`${id}-anchor`, `${id}-panel`);
      await ev(`window.scrollTo(0, 30)`);
      await waitAligned(`${id}-anchor`, `${id}-panel`);
      await pressKey("ArrowDown", "ArrowDown", 40);
      await pressKey("Enter", "Enter", 13);
      await cdp.waitFor(`!window.__q('${id}-panel')`, 3000);
      expect(await ev(`window.__q('${id}-anchor').value`)).toBe("Beta");
      expect(await ev(`document.activeElement?.getAttribute('data-testid')`)).toBe(`${id}-anchor`);
      await pressKey("ArrowDown", "ArrowDown", 40);
      await cdp.waitFor(`!!window.__q('${id}-panel')`, 3000);
      await waitAligned(`${id}-anchor`, `${id}-panel`);
      await pressKey("Escape", "Escape", 27);
      await cdp.waitFor(`!window.__q('${id}-panel')`, 3000);
      expect(await ev(`document.activeElement?.getAttribute('data-testid')`)).toBe(`${id}-anchor`);
    }
  });

  guarded("#56 overlays inside a modal dialog align, receive pointer input and dismiss one layer at a time", async () => {
    await load("modal-overlays");
    await ev(`window.__q('dialog-trigger').focus()`);
    await ev(`window.__click('dialog-trigger')`);
    await cdp.waitFor(`!!window.__q('dialog') && !!window.__q('local-anchor')`, 3000);
    for (const id of ["local", "portal"]) {
      await ev(`window.__q('${id}-anchor').focus()`);
      await cdp.send("Input.insertText", { text: "a" });
      await cdp.waitFor(`!!window.__q('${id}-panel')`, 3000);
      const m = await waitAligned(`${id}-anchor`, `${id}-panel`);
      // The listbox is above the backdrop and receives a real pointer click,
      // even when it lives in #portal-root outside the dialog.
      await expectHit(`${id}-panel`, m.p.left + 10, m.p.top + 10);
      const option = await ev(`(() => { const o = window.__q('${id}-panel').querySelector('[role="option"]'); const r = o.getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
      await cdp.send("Input.dispatchMouseEvent", { type: "mousePressed", x: option.x, y: option.y, button: "left", clickCount: 1 });
      await cdp.send("Input.dispatchMouseEvent", { type: "mouseReleased", x: option.x, y: option.y, button: "left", clickCount: 1 });
      await cdp.waitFor(`!window.__q('${id}-panel')`, 3000);
      expect(await ev(`window.__q('${id}-anchor').value`)).toBe("Alpha");
      // Escape with the list open closes the list only; the dialog stays.
      await ev(`window.__q('${id}-anchor').focus()`);
      await pressKey("ArrowDown", "ArrowDown", 40);
      await cdp.waitFor(`!!window.__q('${id}-panel')`, 3000);
      await pressKey("Escape", "Escape", 27);
      await cdp.waitFor(`!window.__q('${id}-panel')`, 3000);
      expect(await ev(`!!window.__q('dialog')`)).toBe(true);
    }
    // A second Escape closes the dialog and focus returns to its trigger.
    await ev(`window.__q('local-anchor').focus()`);
    await pressKey("Escape", "Escape", 27);
    await cdp.waitFor(`!window.__q('dialog')`, 3000);
    await cdp.waitFor(`document.activeElement?.getAttribute('data-testid') === 'dialog-trigger'`, 3000);
  });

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

  guarded("#62 ElRef pointer capture captures and releases a touch pointer", async () => {
    await load("pointer");
    const touch = (type, points) => cdp.send("Input.dispatchTouchEvent", {
      type,
      touchPoints: points.map(([x, y, id]) => ({ x, y, id, radiusX: 4, radiusY: 4, force: 1 }))
    });
    await touch("touchStart", [[100, 100, 7]]);
    await cdp.waitFor(`window.__q('cap-granted').textContent === 'true'`, 3000);
    expect(await ev(`window.__q('cap-has').textContent`)).toBe("true");
    await touch("touchMove", [[600, 500, 7]]);
    await cdp.waitFor(`parseInt(window.__q('cap-moves').textContent) > 0`, 3000);
    await touch("touchEnd", []);
    await cdp.waitFor(`window.__q('cap-released').textContent === 'false'`, 3000);
    await cdp.waitFor(`window.__q('cap-lost').textContent === '1'`, 3000);
  });

  guarded("#62 ElRef keeps two captured pointers independent", async () => {
    await load("pointer");
    const touch = (type, points) => cdp.send("Input.dispatchTouchEvent", {
      type,
      touchPoints: points.map(([x, y, id]) => ({ x, y, id, radiusX: 4, radiusY: 4, force: 1 }))
    });
    const box = `document.querySelector('[data-testid="capture-box"]')`;
    await ev(`window.__got = new Set(); ${box}.addEventListener('pointerdown', (e) => window.__got.add(e.pointerId));`);
    await touch("touchStart", [[100, 100, 1]]);
    await cdp.waitFor(`window.__got.size === 1`, 3000);
    await touch("touchStart", [[100, 100, 1], [120, 120, 2]]);
    await cdp.waitFor(`window.__got.size === 2`, 3000);
    const [idA, idB] = JSON.parse(await ev(`JSON.stringify([...window.__got])`));
    expect(idA).not.toBe(idB);
    await cdp.waitFor(`${box}.hasPointerCapture(${idA}) && ${box}.hasPointerCapture(${idB})`, 3000);

    // Lifting the second finger releases only its capture; the first still routes
    // moves far outside the box to it.
    await touch("touchEnd", [[120, 120, 2]]);
    await cdp.waitFor(`!${box}.hasPointerCapture(${idB})`, 3000);
    expect(await ev(`${box}.hasPointerCapture(${idA})`)).toBe(true);
    const before = parseInt(await ev(`window.__q('cap-moves').textContent`));
    await touch("touchMove", [[600, 500, 1]]);
    await cdp.waitFor(`parseInt(window.__q('cap-moves').textContent) > ${before}`, 3000);
    await touch("touchEnd", []);
    await cdp.waitFor(`!${box}.hasPointerCapture(${idA})`, 3000);
  });

  guarded("#62 ElRef releases pointer capture when the element unmounts mid-drag", async () => {
    await load("pointer");
    const mouse = (type, x, y, extra = {}) => cdp.send("Input.dispatchMouseEvent", {
      type, x, y, button: "left", buttons: type === "mouseReleased" ? 0 : 1, clickCount: 1, ...extra
    });
    await mouse("mouseMoved", 100, 100, { button: "none", buttons: 0 });
    await mouse("mousePressed", 100, 100);
    await cdp.waitFor(`window.__q('cap-has').textContent === 'true'`, 3000);
    await mouse("mouseMoved", 300, 300);
    await cdp.waitFor(`parseInt(window.__q('cap-moves').textContent) >= 1`, 3000);

    // Unmount the captured element while the button is still down.
    await ev(`window.__click('unmount-btn')`);
    await cdp.waitFor(`document.querySelector('[data-testid="capture-box"]') === null`, 3000);
    const moves = await ev(`window.__q('cap-moves').textContent`);
    const lost = await ev(`window.__q('cap-lost').textContent`);
    await mouse("mouseMoved", 400, 400);
    await mouse("mouseMoved", 450, 420);
    await mouse("mouseReleased", 450, 420);
    await sleep(150);
    expect(await ev(`window.__q('cap-moves').textContent`)).toBe(moves);
    expect(await ev(`window.__q('cap-lost').textContent`)).toBe(lost);
    // The unbound ElRef reports no capture for either pointer.
    await ev(`window.__click('probe-btn')`);
    await cdp.waitFor(`window.__q('cap-probe').textContent === 'false'`, 3000);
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

  guarded("#245 Tab goes round a dialog, its further parts and a toast, and nowhere else", async () => {
    await load("trap-parts");
    const focused = () => ev(`document.activeElement?.getAttribute('data-testid') || document.activeElement?.tagName`);
    const tab = async (shift) => {
      const base = { key: "Tab", code: "Tab", windowsVirtualKeyCode: 9, nativeVirtualKeyCode: 9, modifiers: shift ? 8 : 0 };
      await cdp.send("Input.dispatchKeyEvent", { type: "rawKeyDown", ...base });
      await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", ...base });
      return focused();
    };
    const inert = (id) => ev(`!!window.__q('${id}').closest('[inert]')`);
    await ev(`window.__q('tp-trigger').focus()`);
    await ev(`window.__click('tp-trigger')`);
    await cdp.waitFor(`document.activeElement?.getAttribute('data-testid') === 'tp-first'`, 3000);
    expect(await inert("tp-behind")).toBe(true);
    expect(await inert("tp-also")).toBe(false);
    const around = async (shift, n) => { const out = []; for (let i = 0; i < n; i++) out.push(await tab(shift)); return out; };
    expect(await around(false, 4)).toEqual(["tp-toast", "tp-last", "tp-also", "tp-first"]);

    // The toast comes while the dialog is open.
    await ev(`window.__click('tp-toast')`);
    await cdp.waitFor(`!!window.__q('tp-undo')`, 3000);
    expect(await inert("tp-undo")).toBe(false);
    await ev(`window.__q('tp-first').focus()`);
    expect(await around(false, 5)).toEqual(["tp-toast", "tp-last", "tp-also", "tp-undo", "tp-first"]);
    expect(await around(true, 5)).toEqual(["tp-undo", "tp-also", "tp-last", "tp-toast", "tp-first"]);

    // Undo works from the keyboard. Its button is gone afterwards and the
    // dialog keeps the focus.
    expect(await tab(true)).toBe("tp-undo");
    await ev(`window.__click('tp-undo')`);
    await cdp.waitFor(`window.__q('tp-undone').textContent === 'undone' && !window.__q('tp-undo')`, 3000);
    expect(await tab(false)).toBe("tp-first");
    await pressKey("Escape", "Escape", 27);
    await cdp.waitFor(`!window.__q('tp-first')`, 3000);
    await cdp.waitFor(`document.activeElement?.getAttribute('data-testid') === 'tp-trigger'`, 3000);
    expect(await ev(`document.querySelectorAll('[inert]').length`)).toBe(0);
  });

  guarded("#239 click and contextmenu say which pointer they come from", async () => {
    await load("trap-parts");
    const at = await ev(`(() => { const r = window.__q('tp-behind').getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    const press = async (button) => {
      await cdp.send("Input.dispatchMouseEvent", { type: "mousePressed", ...at, button, clickCount: 1 });
      await cdp.send("Input.dispatchMouseEvent", { type: "mouseReleased", ...at, button, clickCount: 1 });
    };
    await press("left");
    await cdp.waitFor(`window.__q('tp-pointer').textContent === 'click:mouse'`, 3000);
    await press("right");
    await cdp.waitFor(`window.__q('tp-pointer').textContent === 'contextmenu:mouse'`, 3000);
    await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: true });
    await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ ...at, id: 1, radiusX: 4, radiusY: 4, force: 1 }] });
    await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    await cdp.waitFor(`window.__q('tp-pointer').textContent === 'click:touch'`, 3000);
    await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: false });
  });

  test("Zero uncaught page exceptions or console errors", async () => {
    expect(pageErrors).toHaveLength(0);
  });
});
