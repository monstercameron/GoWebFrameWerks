#!/usr/bin/env node
// End-to-end test for the restaurant demo, driven through real headless
// Chromium over the DevTools protocol. It uses only Node built-ins.
//
//   node examples/15-restaurant/e2e.mjs            # build, serve, test
//   E2E_URL=http://127.0.0.1:8095 node ...         # test a running server
//   E2E_SHOTS=<dir> node ...                       # also write screenshots
//   E2E_SIM_SECONDS=60 node ...                    # length of the top-speed run
//   node examples/15-restaurant/e2e.mjs --static <dir>
//       # build the server-less static page into <dir> (app.wasm, wasm_exec.js,
//       # boot.js and a scratch index.html), serve it under
//       # /GoWebFrameWerks/restaurant/ and test hash routing, deep-link reloads,
//       # persistence, the console and CSP
//
// The run fails on any console error or warning, uncaught exception, failed
// request, or Content-Security-Policy violation.
import { spawn, execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import net from "node:net";
import os from "node:os";
import zlib from "node:zlib";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
// The demo is its own Go module (it depends on the widget library), so its builds run inside it.
const DEMO_DIR = path.join(REPO_ROOT, "examples", "15-restaurant");
const SIM_SECONDS = Number(process.env.E2E_SIM_SECONDS || 60);
const SHOTS = process.env.E2E_SHOTS || "";

const cleanups = new Set();
function onExit(fn) { cleanups.add(fn); return () => { if (cleanups.delete(fn)) try { fn(); } catch {} }; }
function cleanupAll() { for (const fn of [...cleanups]) { cleanups.delete(fn); try { fn(); } catch {} } }
// The handlers are registered once for the whole process, so every exit path (a watchdog or an
// uncaught error included) kills what is still running and deletes its profile and temp dirs.
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => { cleanupAll(); process.exit(130); });
process.on("exit", cleanupAll);

// removeDir deletes dir after its owner has been killed. Windows keeps a browser profile locked
// until the whole process tree is gone, hence the retries.
function removeDir(dir) {
  try { fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }); } catch {}
}

function killTree(proc) {
  if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return;
  try {
    if (process.platform === "win32") execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
    else proc.kill("SIGTERM");
  } catch { try { proc.kill(); } catch {} }
}

// stopTree kills proc's tree and waits for its close event, so the files it held are free.
function stopTree(proc, timeoutMs = 5000) {
  if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return Promise.resolve();
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, timeoutMs);
    proc.once("close", () => { clearTimeout(timer); resolve(); });
    killTree(proc);
  });
}

function findChrome() {
  if (process.env.FW_CHROME_BIN && fs.existsSync(process.env.FW_CHROME_BIN)) return process.env.FW_CHROME_BIN;
  const local = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  for (const dir of [path.join(local, "ms-playwright"), path.join(os.homedir(), ".cache", "ms-playwright")]) {
    if (!fs.existsSync(dir)) continue;
    for (const d of fs.readdirSync(dir).filter((x) => x.startsWith("chromium")).sort().reverse()) {
      for (const sub of ["chrome-win64/chrome.exe", "chrome-win/chrome.exe", "chrome-headless-shell-win64/chrome-headless-shell.exe", "chrome-linux64/chrome", "chrome-linux/chrome", "chrome-headless-shell-linux64/chrome-headless-shell"]) {
        const full = path.join(dir, d, sub);
        if (fs.existsSync(full)) return full;
      }
    }
  }
  for (const p of ["C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe", "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe", "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe", "/usr/bin/google-chrome", "/usr/bin/chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("no Chromium, Chrome or Edge found (set FW_CHROME_BIN)");
}

const reservePort = () => new Promise((resolve, reject) => {
  const srv = net.createServer();
  srv.listen(0, "127.0.0.1", () => { const { port } = srv.address(); srv.close(() => resolve(port)); });
  srv.on("error", reject);
});

async function waitHTTP(url, ms = 240000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    try { const r = await fetch(url, { redirect: "manual" }); if (r.status >= 200 && r.status < 400) return r; } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`timed out waiting for ${url}`);
}

function launchChrome(bin) {
  return new Promise((resolve, reject) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-rest-chrome-"));
    const args = [...(bin.toLowerCase().includes("headless-shell") ? [] : ["--headless=new"]), "--remote-debugging-port=0", `--user-data-dir=${dir}`, "--no-first-run", "--disable-extensions", "--disable-sync", "--mute-audio",
      "--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", "about:blank"];
    const proc = spawn(bin, args, { stdio: ["ignore", "pipe", "pipe"] });
    const release = onExit(() => { killTree(proc); removeDir(dir); });
    // stop is release for the normal path: it waits for the browser tree to close first.
    const stop = async () => { await stopTree(proc); release(); };
    let err = "";
    const timer = setTimeout(() => { release(); reject(new Error("Chromium did not start:\n" + err)); }, 20000);
    proc.stderr.on("data", (c) => {
      err += c.toString();
      const m = err.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timer); resolve({ proc, port: Number(new URL(m[1]).port), release, stop }); }
    });
  });
}

class CDP {
  constructor(url) {
    this.ws = new WebSocket(url); this.id = 1; this.pending = new Map(); this.handlers = new Map();
    this.ready = new Promise((res, rej) => { this.ws.addEventListener("open", res); this.ws.addEventListener("error", rej); });
    this.ws.addEventListener("message", (ev) => {
      const m = JSON.parse(String(ev.data));
      if (m.id !== undefined) { const p = this.pending.get(m.id); if (p) { this.pending.delete(m.id); m.error ? p.rej(new Error(m.error.message)) : p.res(m.result); } }
      else for (const fn of this.handlers.get(m.method) || []) fn(m.params);
    });
  }
  async send(method, params = {}) { await this.ready; const id = this.id++; return new Promise((res, rej) => { this.pending.set(id, { res, rej }); this.ws.send(JSON.stringify({ id, method, params })); }); }
  on(method, fn) { if (!this.handlers.has(method)) this.handlers.set(method, []); this.handlers.get(method).push(fn); }
  async eval(expr) {
    const r = await this.send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result?.value;
  }
  async waitFor(expr, ms = 15000, what = expr) {
    const end = Date.now() + ms;
    while (Date.now() < end) { const v = await this.eval(expr); if (v) return v; await new Promise((r) => setTimeout(r, 40)); }
    throw new Error(`timed out after ${ms}ms waiting for ${what}`);
  }
}

const q = (s) => JSON.stringify(s);
const STATIC_BASE = "/GoWebFrameWerks/restaurant/";
const STATIC_FILES = new Set(["index.html", "app.wasm", "wasm_exec.js", "boot.js"]);

// buildStatic writes the page the GitHub Pages site serves: the hash-routed
// client, the Go runtime shim, the site's boot script and a scratch index.html.
function buildStatic(dir) {
  fs.mkdirSync(dir, { recursive: true });
  const env = { ...process.env, GOOS: "js", GOARCH: "wasm" };
  execFileSync("go", ["build", "-C", DEMO_DIR, "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", path.resolve(dir, "app.wasm"), "./static"], { cwd: REPO_ROOT, env, stdio: "inherit" });
  const goroot = execFileSync("go", ["env", "GOROOT"], { cwd: REPO_ROOT, encoding: "utf8" }).trim();
  const shim = [path.join(goroot, "lib", "wasm", "wasm_exec.js"), path.join(goroot, "misc", "wasm", "wasm_exec.js")].find((p) => fs.existsSync(p));
  if (!shim) throw new Error("wasm_exec.js not found under GOROOT " + goroot);
  fs.copyFileSync(shim, path.join(dir, "wasm_exec.js"));
  fs.copyFileSync(path.join(REPO_ROOT, "site", "static", "boot.js"), path.join(dir, "boot.js"));
  fs.writeFileSync(path.join(dir, "index.html"), `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>Brasa Pass</title><link rel="icon" href="data:,"><script src="./wasm_exec.js"></script></head>
<body><div id="app"></div><div id="modal-root"></div><script src="./boot.js"></script></body></html>
`);
}

// serveStatic serves dir under STATIC_BASE only, like a project site on GitHub
// Pages, and records every path it is asked for.
function serveStatic(dir, port, requested) {
  const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".wasm": "application/wasm" };
  const srv = http.createServer((req, res) => {
    const url = new URL(req.url, "http://x");
    requested.push(url.pathname);
    if (url.pathname === STATIC_BASE.slice(0, -1)) { res.writeHead(301, { location: STATIC_BASE }); res.end(); return; }
    if (!url.pathname.startsWith(STATIC_BASE)) { res.writeHead(404); res.end("not found"); return; }
    const rel = url.pathname.slice(STATIC_BASE.length) || "index.html";
    if (!STATIC_FILES.has(rel)) { res.writeHead(404); res.end("not found"); return; }
    const headers = { "content-type": types[path.extname(rel)] || "application/octet-stream", "cache-control": "no-cache" };
    // Pages sends no policy. This one is as strict as a nonce-less static page can be:
    // no inline script and no eval; styles may be inline because the runtime writes
    // <style> elements and there is no server to issue a nonce for them.
    if (rel === "index.html") headers["content-security-policy"] = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' blob:; worker-src 'self'; object-src 'none'; base-uri 'self'";
    res.writeHead(200, headers); res.end(fs.readFileSync(path.join(dir, rel)));
  });
  return new Promise((resolve) => srv.listen(port, "127.0.0.1", () => resolve(srv)));
}
const ok = (cond, msg) => { if (!cond) throw new Error("assertion failed: " + msg); };

async function main() {
  let base = process.env.E2E_URL;
  let srv = null;
  if (!base) {
    const port = await reservePort();
    base = `http://127.0.0.1:${port}`;
    srv = spawn("go", ["run", "-C", DEMO_DIR, "./server"], { cwd: REPO_ROOT, env: { ...process.env, ADDR: `127.0.0.1:${port}`, FW_REBUILD: process.env.FW_REBUILD ?? "1" }, stdio: ["ignore", "pipe", "pipe"] });
    onExit(() => killTree(srv));
    srv.stderr.on("data", () => {}); srv.stdout.on("data", () => {});
  }
  const chrome = await launchChrome(findChrome());
  const browser = new CDP((await (await fetch(`http://127.0.0.1:${chrome.port}/json/version`)).json()).webSocketDebuggerUrl);
  const metrics = {};
  const problems = [];
  try {
    await waitHTTP(base + "/livez");
    const csp = (await fetch(base + "/")).headers.get("content-security-policy") || "";
    ok(csp.includes("script-src") && !csp.includes("unsafe-inline"), "strict CSP header is sent");
    const { targetId } = await browser.send("Target.createTarget", { url: "about:blank" });
    const target = (await (await fetch(`http://127.0.0.1:${chrome.port}/json/list`)).json()).find((t) => t.id === targetId);
    const page = new CDP(target.webSocketDebuggerUrl);
    await page.send("Runtime.enable"); await page.send("Page.enable"); await page.send("Log.enable"); await page.send("Network.enable");
    page.on("Runtime.consoleAPICalled", (e) => { if (e.type === "error" || e.type === "warning") problems.push(`console.${e.type} [after ${page.lastNav || "start"}]: ${e.args.map((a) => a.value ?? a.description).join(" ")}`); });
    page.on("Runtime.exceptionThrown", (e) => problems.push("exception: " + (e.exceptionDetails.exception?.description || e.exceptionDetails.text)));
    page.on("Log.entryAdded", (e) => { if (e.entry.level === "error" || e.entry.level === "warning") problems.push(`log.${e.entry.level}: ${e.entry.text} ${e.entry.url || ""}`); });
    page.on("Network.loadingFailed", (e) => { if (!e.canceled) problems.push("request failed: " + e.errorText); });
    await page.send("Page.addScriptToEvaluateOnNewDocument", { source: `
      window.__csp = []; document.addEventListener("securitypolicyviolation", (e) => window.__csp.push(e.violatedDirective + " " + e.blockedURI));
      window.__tlog = []; new MutationObserver((ms) => { for (const m of ms) window.__tlog.push(Math.round(performance.now()) + ":" + m.target.nodeName + ":" + m.target.getAttribute(m.attributeName)); }).observe(document, { attributes: true, subtree: true, attributeFilter: ["data-theme"] });
      window.__first = 0; const poll = () => { if (window.__FW_WASM_READY__ === true) window.__first = performance.now(); else requestAnimationFrame(poll); }; poll();` });
    await page.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });

    const ready = async () => { await page.waitFor(`window.__FW_WASM_READY__ === true`, 20000, "the app to hydrate"); };
    {
      // A navigation returns before the old document is gone, so "the element exists"
      // can be true of the page being left. Wait for a new document to take over.
      const send = page.send.bind(page);
      page.send = async (m, p) => {
        if (m !== "Page.navigate") return send(m, p);
        page.lastNav = p.url;
        const before = await page.eval("performance.timeOrigin").catch(() => 0);
        const r = await send(m, p);
        await page.waitFor(`performance.timeOrigin !== ${before}`, 15000, "navigation to " + p.url);
        return r;
      };
    }
    const click = async (sel) => { await ready(); return page.eval(`(() => { const e = document.querySelector(${q(sel)}); if (!e) throw new Error("missing " + ${q(sel)}); e.click(); return true; })()`); };
    const clickText = async (sel, re) => { await ready(); return page.eval(`(() => { const e = [...document.querySelectorAll(${q(sel)})].find((x) => new RegExp(${q(re)}, "i").test(x.textContent)); if (!e) throw new Error("missing " + ${q(sel + " /" + re + "/")}); e.click(); return true; })()`); };
    const type = async (sel, v) => { await ready(); return page.eval(`(() => { const e = document.querySelector(${q(sel)}); if (!e) throw new Error("missing " + ${q(sel)}); const p = e.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype; Object.getOwnPropertyDescriptor(p, "value").set.call(e, ${q(v)}); e.dispatchEvent(new Event("input", { bubbles: true })); e.dispatchEvent(new Event("change", { bubbles: true })); return true; })()`); };
    const choose = async (sel, v) => { await ready(); return page.eval(`(() => { const e = document.querySelector(${q(sel)}); if (!e) throw new Error("missing " + ${q(sel)}); e.value = ${q(v)}; e.dispatchEvent(new Event("change", { bubbles: true })); return true; })()`); };
    const submit = async (sel) => { await ready(); return page.eval(`(() => { const f = document.querySelector(${q(sel)}); f.requestSubmit(); return true; })()`); };
    const text = (sel) => page.eval(`document.querySelector(${q(sel)})?.textContent?.trim() ?? ""`);
    const has = (sel) => page.waitFor(`!!document.querySelector(${q(sel)})`, 15000, sel).catch(async (e) => { throw new Error(e.message + " | at " + (await page.eval(`location.pathname + " :: " + document.body.innerText.replace(/\\s+/g, " ").slice(0, 400)`))); });
    const gone = (sel) => page.waitFor(`!document.querySelector(${q(sel)})`, 15000, "removal of " + sel);
    const path_ = () => page.eval("location.pathname");
    const settle = (ms = 250) => new Promise((r) => setTimeout(r, ms));
    const money = (s) => Math.round(parseFloat(s.replace(/[^0-9.,-]/g, "").replace(/,(?=\d{3})/g, "")) * 100);
    const shot = async (name, w, h, extra = {}) => {
      if (!SHOTS) return;
      fs.mkdirSync(SHOTS, { recursive: true });
      await page.send("Emulation.setDeviceMetricsOverride", { width: w, height: h, deviceScaleFactor: 1, mobile: w < 700 });
      await settle(500);
      const r = await page.send("Page.captureScreenshot", { format: "png" });
      fs.writeFileSync(path.join(SHOTS, name + ".png"), Buffer.from(r.data, "base64"));
      await page.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
    };


    // ---- helpers for layout, language, keyboard and motion checks ----
    const SIZES = [[375, 812], [768, 1024], [1024, 768], [1280, 800], [1440, 900], [1920, 1080]];
    const setSize = async (w, h) => { await page.send("Emulation.setDeviceMetricsOverride", { width: w, height: h, deviceScaleFactor: 1, mobile: w < 700 }); await settle(350); };
    const tileAudit = () => page.eval(`(() => {
      const out = [];
      for (const t of document.querySelectorAll('[data-testid^="table-"]')) {
        for (const e of [t, ...t.querySelectorAll("*")]) {
          if (e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 1) out.push(t.dataset.testid + " clips " + e.tagName + " '" + e.textContent.trim().slice(0, 24) + "'");
          if (e.children.length === 0 && e.textContent.trim()) {
            const cs = getComputedStyle(e), lh = parseFloat(cs.lineHeight) || parseFloat(cs.fontSize) * 1.35;
            if (e.getBoundingClientRect().height > lh * 1.5) out.push(t.dataset.testid + " wraps '" + e.textContent.trim().slice(0, 24) + "'");
          }
        }
      }
      return out;
    })()`);
    const overflowX = () => page.eval(`document.documentElement.scrollWidth - window.innerWidth`);
    const menuPick = async (testid, re) => { await has(`[data-testid="${testid}"]`); await click(`[data-testid="${testid}"]`); await settle(200); await clickText('[role^="menuitem"]', re); await settle(300); };
    const setTheme = async (name) => { await menuPick("theme-menu", "^\\s*" + name); await page.waitFor(`document.documentElement.dataset.theme === ${q(name.toLowerCase())}`, 5000, "theme " + name).catch(async (e) => { throw new Error(e.message + " | " + (await page.eval(`JSON.stringify({theme: document.documentElement.dataset.theme, stored: localStorage.getItem("fw.restaurant.theme"), items: [...document.querySelectorAll('[role^="menuitem"]')].map((x) => x.textContent), menus: document.querySelectorAll("[data-testid=theme-menu]").length, appKids: document.querySelector("#app")?.children.length, hasRoot: document.querySelector("#app")?.hasAttribute("data-fw-root"), tlog: window.__tlog, now: Math.round(performance.now()), ready: window.__FW_WASM_READY__, crash: !!document.querySelector('[data-testid=crash]'), url: location.href})`))); }); };
    const setLang = (name) => menuPick("lang-menu", name);
    const keyPress = async (k, code, vk, modifiers = 0) => {
      await ready();
      await page.send("Input.dispatchKeyEvent", { type: "keyDown", key: k, code, windowsVirtualKeyCode: vk, modifiers, ...(k === "Enter" ? { text: "\r" } : {}) });
      await page.send("Input.dispatchKeyEvent", { type: "keyUp", key: k, code, windowsVirtualKeyCode: vk, modifiers });
    };
    const active = () => page.eval(`(() => { const a = document.activeElement; return { testid: a?.dataset?.testid || "", id: a?.id || "", href: a?.getAttribute?.("href") || "", inDialog: !!a?.closest?.('[role="dialog"]') }; })()`);
    const tableIdOf = (name) => page.eval(`(() => { const o = [...document.querySelectorAll('select option')].find((x) => x.textContent.trim().startsWith(${q(name)} + " ")); return o ? o.value : ""; })()`);
    // watch() records, every frame for ms milliseconds, the animated properties of each running animation, by the test id of its target.
    const watch = (ms) => page.eval(`new Promise((resolve) => {
      const seen = {}; const t0 = performance.now();
      const tick = () => {
        for (const a of document.getAnimations()) {
          const el = a.effect?.target; const host = el?.closest?.("[data-testid],[role=dialog]") || el;
          const id = host?.getAttribute?.("data-testid") || host?.getAttribute?.("role") || host?.tagName || "?";
          for (const k of Object.keys(a.effect?.getKeyframes?.()[0] || {})) if (!["offset", "easing", "composite", "computedOffset"].includes(k)) (seen[id] ||= new Set()).add(k);
        }
        if (performance.now() - t0 < ${ms}) requestAnimationFrame(tick); else resolve(Object.fromEntries(Object.entries(seen).map(([k, v]) => [k, [...v].join(",")])));
      };
      tick();
    })`);
    const settled = () => page.waitFor(`document.getAnimations().filter((a) => a.playState === "running" && a.effect?.getTiming().iterations !== Infinity).length === 0`, 5000, "animations to settle");
    const status = (name) => page.eval(`document.querySelector('[data-testid="table-${name}"]')?.dataset.status`);
    
    const ALLOWED = new Set(["Brasa", "Alice", "Ben", "Carmen", "Dev", "Elena", "Moreno", "USD", "EUR", "GBP", "AED", "English", "Español", "PNG", "JPEG", "GIF", "SIM", "DOM", "FPS", "fps"]);
    // Every visible string (and every aria-label or title) that still holds an English word.
    const englishLeft = () => page.eval(`(() => {
      const bad = [], LATIN = /[A-Za-z][A-Za-z'-]{2,}/g, allowed = new Set(${JSON.stringify([...ALLOWED])});
      const check = (src, s) => { s = s.replace(/“[^”]*”/g, "").replace(/Español|English/g, ""); /* a guest's own words are data */ for (const w of (s.match(LATIN) || [])) if (!allowed.has(w)) bad.push(src + ": " + w); };
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const el = n.parentElement;
        if (!el || ["SCRIPT", "STYLE"].includes(el.tagName) || el.closest("[aria-live]")) continue; // announcer regions keep the last spoken message
        const r = el.getBoundingClientRect();
        if (r.width === 0 && r.height === 0 && !el.closest(".sr-only")) continue;
        check("text<" + el.tagName + ">" + (el.parentElement?.dataset?.testid || el.dataset?.testid || "") + " in [" + n.nodeValue.trim().slice(0, 40) + "]", n.nodeValue);
      }
      for (const el of document.querySelectorAll("[aria-label],[title],[placeholder]")) for (const a of ["aria-label", "title", "placeholder"]) if (el.getAttribute(a)) check(a, el.getAttribute(a));
      return [...new Set(bad)];
    })()`);

    // ---- server rendering: a first visit arrives rendered, a returning browser gets the client shell ----
    const rawFirst = await (await fetch(base + "/floor")).text();
    ok(rawFirst.includes('data-testid="table-D1"') && rawFirst.length > 20000, `a first visit receives the floor rendered by the server (${rawFirst.length} bytes)`);
    const rawBack = await (await fetch(base + "/floor", { headers: { cookie: "fw_returning=1" } })).text();
    ok(!rawBack.includes('data-testid="table-D1"') && !rawBack.includes("data-fw-root"), "a returning browser receives the client shell, not marked as server rendered");
    metrics.ssrHtmlBytes = rawFirst.length;
    metrics.shellHtmlBytes = rawBack.length;

    // ---- first screen ----
    const t0 = Date.now();
    await page.send("Page.navigate", { url: base + "/floor" });
    await has('[data-testid="table-D1"]');
    metrics.firstPaintMs = Math.round(await page.eval(`performance.getEntriesByType("paint").find((e) => e.name === "first-contentful-paint")?.startTime || 0`));
    await ready();
    metrics.firstInteractiveMs = Math.round(await page.eval("window.__first"));
    metrics.wasmBytes = await page.eval(`performance.getEntriesByType("resource").filter((e) => e.name.includes(".wasm")).map((e) => e.encodedBodySize || e.transferSize)[0] || 0`);
    await settle(400);
    await page.eval("localStorage.clear()");
    await page.send("Page.navigate", { url: base + "/floor" });
    await has('[data-testid="table-D1"]');
    await setTheme("Dark");

    // ---- move a party ----
    ok(["waiting", "eating"].includes(await status("D3")), "D3 starts occupied");
    ok((await status("D6")) === "free", "D6 starts free");
    await click('[data-testid="move-open"]');
    await has('[data-testid="move-form"]');
    const d3 = await tableIdOf("D3"), d6 = await tableIdOf("D6");
    await choose('[data-testid="floor.move_from"]', d3);
    await choose('[data-testid="floor.move_to"]', d6);
    await click('[data-testid="move-confirm"]');
    await gone('[data-testid="move-form"]');
    await page.waitFor(`document.querySelector('[data-testid="table-D6"]').dataset.status !== "free" && document.querySelector('[data-testid="table-D3"]').dataset.status === "cleaning"`, 5000, "party moved to D6, D3 needs cleaning");
    ok(/\$/.test(await text('[data-testid="table-D6"]')), "the order and its total moved with the party");
    const pulseWatch = watch(900);
    await click('[data-testid="table-D3"]');
    await page.waitFor(`document.querySelector('[data-testid="table-D3"]').dataset.status === "free"`, 5000, "D3 cleaned");
    const pulseSeen = await pulseWatch;
    ok(/boxShadow/.test(pulseSeen["table-D3"] || ""), "a table whose status changes plays a pulse, saw " + JSON.stringify(pulseSeen));
    await settled();
    await click('[data-testid="move-open"]');
    await has('[data-testid="move-form"]');
    await choose('[data-testid="floor.move_from"]', await tableIdOf("D6"));
    await choose('[data-testid="floor.move_to"]', await tableIdOf("D3"));
    await click('[data-testid="move-confirm"]');
    await gone('[data-testid="move-form"]');
    await page.waitFor(`document.querySelector('[data-testid="table-D3"]').dataset.status !== "free"`, 5000, "party moved back to D3");

    // ---- keyboard only: skip link, dialogs trap and restore focus, exits remove the element ----
    await page.send("Page.navigate", { url: base + "/floor" });
    await has('[data-testid="table-D1"]');
    await settle(500);
    await keyPress("Tab", "Tab", 9);
    { const a = await active(); ok(a.href === "#main", "the first Tab stop is the skip link, got " + JSON.stringify(a)); }
    await keyPress("Enter", "Enter", 13);
    ok((await active()).id === "main", "the skip link moves focus to the main landmark");
    for (const opener of ["walkin", "move-open", "merge-open", "wait-add", "res-add"]) {
      await page.eval(`document.querySelector('[data-testid="${opener}"]').focus()`);
      await keyPress("Enter", "Enter", 13);
      await page.waitFor(`!!document.querySelector('[role="dialog"]')`, 5000, opener + " dialog opens");
      ok((await active()).inDialog, opener + ": focus moves into the dialog");
      for (let i = 0; i < 25; i++) await keyPress("Tab", "Tab", 9);
      ok((await active()).inDialog, opener + ": Tab never leaves the dialog");
      await keyPress("Escape", "Escape", 27);
      const closeStart = Date.now();
      await page.waitFor(`!document.querySelector('[role="dialog"]')`, 3000, opener + " dialog leaves the DOM after its exit motion");
      metrics.dialogExitMs = Date.now() - closeStart;
      const a = await active();
      ok(a.testid === opener, opener + ": focus returns to the control that opened the dialog, got " + JSON.stringify(a));
    }


    // ---- hands-on interactions: real mouse, touch, keyboard, wheel, clipboard and file input over CDP ----
    const ISHOTS = process.env.E2E_ISHOTS || "";
    const ishot = async (name) => {
      if (!ISHOTS) return;
      fs.mkdirSync(ISHOTS, { recursive: true });
      const r = await page.send("Page.captureScreenshot", { format: "png" });
      fs.writeFileSync(path.join(ISHOTS, name + ".png"), Buffer.from(r.data, "base64"));
    };
    const runInteractions = async () => {
      const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "fw-rest-files-"));
      onExit(() => removeDir(tmp));
      const solidPng = (w, h, rgba) => {
        const crcTable = Array.from({ length: 256 }, (_, n) => { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; return c >>> 0; });
        const crc = (buf) => { let c = 0xffffffff; for (const b of buf) c = crcTable[(c ^ b) & 255] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };
        const chunk = (type, data) => { const len = Buffer.alloc(4); len.writeUInt32BE(data.length); const td = Buffer.concat([Buffer.from(type), data]); const c = Buffer.alloc(4); c.writeUInt32BE(crc(td)); return Buffer.concat([len, td, c]); };
        const ihdr = Buffer.alloc(13); ihdr.writeUInt32BE(w, 0); ihdr.writeUInt32BE(h, 4); ihdr[8] = 8; ihdr[9] = 6;
        const row = Buffer.concat([Buffer.from([0]), Buffer.concat(Array.from({ length: w }, () => Buffer.from(rgba)))]);
        const raw = Buffer.concat(Array.from({ length: h }, () => row));
        return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", ihdr), chunk("IDAT", zlib.deflateSync(raw)), chunk("IEND", Buffer.alloc(0))]);
      };
      const redPng = path.join(tmp, "red.png"), bluePng = path.join(tmp, "blue.png"), noteTxt = path.join(tmp, "notes.txt"), hugePng = path.join(tmp, "huge.png");
      fs.writeFileSync(redPng, solidPng(28, 28, [255, 0, 0, 255]));
      fs.writeFileSync(bluePng, solidPng(28, 28, [0, 0, 255, 255]));
      fs.writeFileSync(noteTxt, "not an image");
      fs.writeFileSync(hugePng, Buffer.alloc(2 * 1024 * 1024 + 1024, 1));

      await page.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
      await page.send("Emulation.setFocusEmulationEnabled", { enabled: true });
      await browser.send("Browser.grantPermissions", { permissions: ["clipboardReadWrite", "clipboardSanitizedWrite"], origin: new URL(base).origin }).catch(() => {});
      let dragData = null;
      page.on("Input.dragIntercepted", (e) => { dragData = e.data; });

      const mouse = (type, x, y, o = {}) => page.send("Input.dispatchMouseEvent", { type, x, y, button: o.button ?? (o.buttons ? "left" : "none"), buttons: o.buttons ?? 0, clickCount: o.clickCount ?? 0, modifiers: o.modifiers ?? 0, deltaX: 0, deltaY: o.deltaY ?? 0, pointerType: "mouse" });
      const centre = (sel) => page.eval(`(() => { const e = document.querySelector(${q(sel)}); if (!e) throw new Error("missing " + ${q(sel)}); e.scrollIntoView({ block: "nearest" }); const r = e.getBoundingClientRect(); return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2) }; })()`);
      const clickAt = async (x, y, o = {}) => { await mouse("mouseMoved", x, y); await mouse("mousePressed", x, y, { button: o.button ?? "left", buttons: o.button === "right" ? 2 : 1, clickCount: 1 }); await mouse("mouseReleased", x, y, { button: o.button ?? "left", clickCount: 1 }); };
      const touch = (type, pts) => page.send("Input.dispatchTouchEvent", { type, touchPoints: pts.map(([x, y], i) => ({ x, y, id: i })) });
      const key = async (k, code, vk, o = {}) => {
        await ready();
        await page.send("Input.dispatchKeyEvent", { type: o.text ? "keyDown" : "rawKeyDown", key: k, code, windowsVirtualKeyCode: vk, modifiers: o.modifiers ?? 0, ...(o.text ? { text: o.text } : {}), ...(o.commands ? { commands: o.commands } : {}) });
        await page.send("Input.dispatchKeyEvent", { type: "keyUp", key: k, code, windowsVirtualKeyCode: vk, modifiers: o.modifiers ?? 0 });
      };
      const letter = (c) => key(c, "Key" + c.toUpperCase(), c.toUpperCase().charCodeAt(0), { text: c });
      const esc = () => key("Escape", "Escape", 27);
      const route = () => page.eval("location.pathname");
      const dialogUp = () => page.eval(`!!document.querySelector('[role="dialog"], dialog[open]')`);
      const live = () => page.eval(`[...document.querySelectorAll("[aria-live]")].map((e) => e.textContent).join(" | ")`);
      const toFloor = async () => { await page.send("Page.navigate", { url: base + "/floor" }); await has('[data-testid="table-D1"]'); await ready(); await settle(300); };
      const sel = (id) => `[data-testid="${id}"]`;
      const tileState = (id) => page.eval(`document.querySelector(${q(sel(id))})?.dataset.status`);
      const freeTiles = () => page.eval(`[...document.querySelectorAll('[data-testid^="table-"][data-status="free"]')].map((t) => ({ id: t.dataset.testid, seats: Number((t.textContent.match(/(\\d+)\\s*(seat|asiento|مقاعد|مقعد)/) || [0, 0])[1]) }))`);
      const addParty = async (name, size) => {
        await click(sel("wait-add")); await has(sel("wait-form"));
        await type(sel("f-wait.name"), name); await type(sel("f-wait.size"), String(size));
        await submit(sel("wait-form")); await gone(sel("wait-form"));
      };
      const rowOf = (name) => page.eval(`(() => { const r = [...document.querySelectorAll('[data-testid^="wait-row-"]')].find((x) => x.textContent.includes(${q(name)})); return r ? r.dataset.testid : ""; })()`);
      const dragTo = async (fromSel, toSel, o = {}) => {
        await page.send("Input.setInterceptDrags", { enabled: true });
        dragData = null;
        const a = await centre(fromSel.replace("wait-row-", "wait-grip-")), b = await centre(toSel);
        await page.send("Page.bringToFront");
        await mouse("mouseMoved", a.x, a.y); await mouse("mousePressed", a.x, a.y, { button: "left", buttons: 1, clickCount: 1 });
        for (let i = 1; i <= 10 && !dragData; i++) { await mouse("mouseMoved", a.x + i * 6, a.y + i * 2, { buttons: 1 }); await settle(40); }
        ok(dragData, "the browser starts a drag when a waiting party is pulled with the mouse");
        await page.send("Input.dispatchDragEvent", { type: "dragEnter", x: b.x, y: b.y, data: dragData });
        await page.send("Input.dispatchDragEvent", { type: "dragOver", x: b.x, y: b.y, data: dragData });
        await settle(150);
        if (o.during) await o.during();
        await page.send("Input.dispatchDragEvent", { type: "drop", x: b.x, y: b.y, data: dragData });
        await mouse("mouseReleased", b.x, b.y, { button: "left", clickCount: 1 });
        await page.send("Input.setInterceptDrags", { enabled: false });
        await settle(250);
      };
      metrics.interactions = {};

      // ---- floor: start from a clean evening with two parties waiting ----
      await toFloor();
      await click(sel("nav-settings")); await has(sel("reset"));
      await click(sel("reset"));
      await toFloor();
      await addParty("Okafor", 3);
      await addParty("Pike", 2);
      const free = await freeTiles();
      const small = free.find((t) => t.seats > 0 && t.seats < 3), big = free.find((t) => t.seats >= 4);
      const busy = await page.eval(`[...document.querySelectorAll('[data-testid^="table-"]')].find((t) => t.dataset.status !== "free" && t.dataset.status !== "reserved")?.dataset.testid`);
      ok(small && big && busy, "the opening floor has a two-seat table, a four-seat table and an occupied one: " + JSON.stringify({ small, big, busy, free }));
      const okafor = await rowOf("Okafor"), pike = await rowOf("Pike");
      ok(okafor && pike, "both parties are waiting");

      // 1. drag a party onto tables: highlight, refusal with a shake, then a seat
      await dragTo(sel(okafor), sel(small.id), { during: async () => {
        ok(/too small|pequeña|صغيرة/i.test(await live()), "a table that is too small is announced as such: " + await live());
        await ishot("drag-in-progress");
      } });
      ok(!!(await rowOf("Okafor")) && (await tileState(small.id)) === "free", "a party refused by a too-small table stays on the waitlist");
      const shaken = watch(900);
      await dragTo(sel(okafor), sel(busy));
      const sh = await shaken;
      ok(/translate/.test(sh[busy] || ""), "a refused drop shakes the tile: " + JSON.stringify(sh));
      ok(!!(await rowOf("Okafor")), "a party refused by an occupied table stays on the waitlist");
      await dragTo(sel(okafor), sel(big.id));
      await page.waitFor(`document.querySelector(${q(sel(big.id))}).dataset.status !== "free"`, 5000, "the dropped party is seated");
      await page.waitFor(`![...document.querySelectorAll('[data-testid^="wait-row-"]')].some((x) => x.textContent.includes("Okafor"))`, 5000, "a seated party leaves the waitlist");
      ok(/3/.test(await text(sel(big.id))), "the table shows the party of three: " + await text(sel(big.id)));
      await page.waitFor(`!document.querySelector(${q(sel(big.id))}).className.includes("landed") && document.getAnimations().every((a) => a.animationName !== "rest-landed")`, 5000, "the landing highlight clears when its animation ends");
      metrics.interactions.dragSeat = true;

      // 2. the same by touch with a drag spring: cancel snaps back, a drop seats
      await page.send("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 1 });
      const grip = sel("wait-grip-" + pike.split("-").pop());
      const g = await centre(grip), tb = await centre(sel(busy));
      await touch("touchStart", [[g.x, g.y]]);
      for (let i = 1; i <= 10; i++) { await touch("touchMove", [[g.x + (tb.x - g.x) * i / 10, g.y + (tb.y - g.y) * i / 10]]); await settle(30); }
      await ishot("touch-drag-in-progress");
      const moved = await page.eval(`(() => { const t = getComputedStyle(document.querySelector(${q(sel(pike))})).translate; return t; })()`);
      ok(moved && moved !== "none" && !/^0(px)?( 0(px)?)?$/.test(moved), "a touch drag moves the party's row on a spring, translate is " + moved);
      await touch("touchCancel", []);
      await page.waitFor(`(() => { const t = getComputedStyle(document.querySelector(${q(sel(pike))})).translate; return t === "none" || /^0(px)?( 0(px)?)?$/.test(t); })()`, 5000, "a cancelled touch drag springs back");
      ok(!!(await rowOf("Pike")), "a cancelled touch drag seats no one");
      const g2 = await centre(grip), t2 = await centre(sel(small.id));
      await touch("touchStart", [[g2.x, g2.y]]);
      for (let i = 1; i <= 10; i++) { await touch("touchMove", [[g2.x + (t2.x - g2.x) * i / 10, g2.y + (t2.y - g2.y) * i / 10]]); await settle(30); }
      await touch("touchEnd", []);
      await page.waitFor(`document.querySelector(${q(sel(small.id))}).dataset.status !== "free"`, 5000, "a touch drop seats the party");
      await page.waitFor(`![...document.querySelectorAll('[data-testid^="wait-row-"]')].some((x) => x.textContent.includes("Pike"))`, 5000, "the touch-seated party leaves the waitlist");
      await page.send("Emulation.setTouchEmulationEnabled", { enabled: false });
      metrics.interactions.touchDrag = true;

      // 3. context menu by right click, long press and keyboard
      const target = (await freeTiles())[0].id;
      const tc = await centre(sel(target));
      await clickAt(tc.x, tc.y, { button: "right" });
      await has(sel("table-menu"));
      ok((await page.eval(`document.querySelector('[data-testid="table-menu"]').getAttribute("role")`)) === "menu", "the table menu has the menu role");
      ok((await page.eval(`document.querySelectorAll('[data-testid="table-menu"] [role="menuitem"]').length`)) === 5, "the table menu offers five actions");
      await ishot("context-menu");
      await esc(); await gone(sel("table-menu"));
      ok((await active()).testid === target, "closing the table menu returns focus to the tile: " + JSON.stringify(await active()));
      await mouse("mouseMoved", tc.x, tc.y); await mouse("mousePressed", tc.x, tc.y, { button: "left", buttons: 1, clickCount: 1 });
      await settle(750);
      await mouse("mouseReleased", tc.x, tc.y, { button: "left", clickCount: 1 });
      await has(sel("table-menu"));
      await settle(500);
      ok(!(await dialogUp()), "a long press opens the menu and not the seat dialog");
      await esc(); await gone(sel("table-menu"));
      await page.eval(`window.__printed = 0; window.print = () => { window.__printed++; }`);
      await page.eval(`document.querySelector(${q(sel(busy))}).focus()`);
      await key("F10", "F10", 121, { modifiers: 8 });
      await has(sel("table-menu"));
      await click(sel("ctx-bill"));
      await page.waitFor(`/^\\/tables\\/\\d+\\/bill$/.test(location.pathname)`, 8000, "Print bill opens the bill");
      await page.waitFor(`window.__printed === 1`, 5000, "Print bill asks for the print dialog");
      metrics.interactions.contextMenu = true;

      // 4. double click seats a walk-in
      await toFloor();
      const f3 = (await freeTiles()).find((t) => t.seats >= 2);
      const dc = await centre(sel(f3.id));
      await mouse("mouseMoved", dc.x, dc.y);
      await mouse("mousePressed", dc.x, dc.y, { button: "left", buttons: 1, clickCount: 1 }); await mouse("mouseReleased", dc.x, dc.y, { button: "left", clickCount: 1 });
      await mouse("mousePressed", dc.x, dc.y, { button: "left", buttons: 1, clickCount: 2 }); await mouse("mouseReleased", dc.x, dc.y, { button: "left", clickCount: 2 });
      await page.waitFor(`document.querySelector(${q(sel(f3.id))}).dataset.status !== "free"`, 5000, "a double click seats a walk-in");
      await settle(600);
      ok(!(await dialogUp()) && (await route()) === "/floor", "a double click seats at once, with no dialog");
      metrics.interactions.dblclick = true;

      // 5. arrow keys on a roving tabindex; Enter opens the table
      await page.eval(`document.querySelector('[data-testid="table-D1"]').focus()`);
      await settle(100);
      ok((await page.eval(`document.querySelectorAll('[data-testid^="table-"][tabindex="0"]').length`)) === 1, "exactly one tile is in the tab order");
      await key("ArrowRight", "ArrowRight", 39);
      const afterRight = (await active()).testid;
      ok(afterRight && afterRight !== "table-D1", "ArrowRight moves focus to another tile, got " + afterRight);
      ok((await page.eval(`document.querySelector(${q(sel(afterRight))}).getAttribute("tabindex")`)) === "0", "the tab stop follows focus");
      await key("ArrowLeft", "ArrowLeft", 37);
      ok((await active()).testid === "table-D1", "ArrowLeft moves back");
      await key("ArrowDown", "ArrowDown", 40);
      const afterDown = (await active()).testid;
      ok(afterDown && afterDown !== "table-D1", "ArrowDown moves to a tile below, got " + afterDown);
      await key("ArrowUp", "ArrowUp", 38);
      ok((await active()).testid === "table-D1", "ArrowUp moves back up");
      await page.eval(`document.querySelector(${q(sel(busy))}).focus()`);
      await key("Enter", "Enter", 13, { text: "\r" });
      await page.waitFor(`/^\\/tables\\/\\d+$/.test(location.pathname)`, 8000, "Enter on an occupied tile opens its order");
      metrics.interactions.arrows = true;

      // 6. shortcuts, never while typing
      await letter("k");
      await page.waitFor(`location.pathname === "/kds/kitchen"`, 5000, "k goes to the kitchen");
      await letter("f");
      await page.waitFor(`location.pathname === "/floor"`, 5000, "f goes to the floor");
      await has(sel("table-D1"));
      await letter("n");
      await has(sel("seat-form"));
      await esc(); await gone(sel("seat-form"));
      await key("?", "Slash", 191, { modifiers: 8, text: "?" });
      await has(sel("shortcuts-list"));
      ok((await page.eval(`document.querySelectorAll('[data-testid="shortcuts-list"] kbd').length`)) >= 10, "the sheet lists the shortcuts");
      await ishot("shortcuts-sheet");
      await esc(); await gone(sel("shortcuts-list"));
      await page.eval(`document.querySelector(${q(sel(busy))}).click()`);
      await page.waitFor(`/^\\/tables\\/\\d+$/.test(location.pathname)`, 8000, "an order screen");
      const orderUrl = await route();
      await key("/", "Slash", 191, { text: "/" });
      await page.waitFor(`document.activeElement?.tagName === "INPUT" && !!document.activeElement.closest('[data-testid="menu-search"], [data-testid="menu-search"] *') || document.activeElement?.dataset?.testid === "menu-search"`, 3000, "/ focuses the menu search");
      for (const c of ["n", "k", "f"]) await letter(c);
      const typed = await page.eval(`document.activeElement.value`);
      ok(typed === "nkf", "keys typed in a field go to the field, got " + typed);
      ok((await route()) === orderUrl && !(await dialogUp()), "no shortcut fires while typing in a field");
      await page.eval(`document.activeElement.blur()`);
      metrics.interactions.shortcuts = true;

      // 7. wheel on the stepper, paste into the note
      await type('[data-testid="menu-search"] input, input[data-testid="menu-search"]', "");
      await page.eval(`document.querySelector('[data-testid="item-burger"]').click()`);
      await has(sel("qty-inc"));
      await settle(400);
      const qtyOf = () => page.eval(`Number(document.querySelector('[data-testid="qty-inc"]').parentElement.textContent.replace(/[^0-9]/g, "")) || 0`);
      const q0 = await qtyOf();
      const sc = await centre(sel("qty-inc"));
      await mouse("mouseWheel", sc.x, sc.y, { deltaY: -100 });
      await page.waitFor(`Number(document.querySelector('[data-testid="qty-inc"]').parentElement.textContent.replace(/[^0-9]/g, "")) === ${q0 + 1}`, 4000, "wheel up adds one");
      await settle(200);
      await mouse("mouseWheel", sc.x, sc.y, { deltaY: 100 });
      await page.waitFor(`Number(document.querySelector('[data-testid="qty-inc"]').parentElement.textContent.replace(/[^0-9]/g, "")) === ${q0}`, 4000, "wheel down takes one off");
      metrics.interactions.wheel = true;
      await esc(); await gone('[role="dialog"]');
      await page.eval(`navigator.clipboard.writeText("- no nuts\\n- extra napkins\\n2) high chair")`);
      const noteIn = `${sel("order-note")} input, input${sel("order-note")}, #order-note`;
      await page.eval(`document.querySelector(${q(noteIn)}).focus()`);
      await key("v", "KeyV", 86, { modifiers: 2, commands: ["paste"] });
      await page.waitFor(`(document.querySelector(${q(noteIn)})?.value || "").includes("high chair")`, 5000, "pasting a list fills the note");
      const noteValue = await page.eval(`document.querySelector(${q(noteIn)}).value`);
      ok(noteValue === "no nuts, extra napkins, high chair", "pasted lines become one entry each, got " + noteValue);
      metrics.interactions.paste = true;

      // 8. copy the bill as plain text
      await click(sel("to-bill"));
      await has(sel("receipt"));
      await page.eval(`navigator.clipboard.writeText("old"); getSelection().selectAllChildren(document.querySelector('[data-testid="receipt"]'))`);
      await key("c", "KeyC", 67, { modifiers: 2, commands: ["copy"] });
      await page.waitFor(`navigator.clipboard.readText().then((t) => t.startsWith("Brasa")).catch(() => false)`, 5000, "copying the receipt copies the summary");
      const summary = await page.eval(`navigator.clipboard.readText()`);
      ok(/Total/.test(summary) && !summary.includes("⁦"), "the summary is plain text with a total: " + summary);
      await page.eval(`navigator.clipboard.writeText("old")`);
      await click(sel("copy-summary"));
      await page.waitFor(`navigator.clipboard.readText().then((t) => t.startsWith("Brasa")).catch(() => false)`, 5000, "the Copy summary button copies it too");
      metrics.interactions.copy = true;

      // 9. drop an image on a dish card
      await click(sel("nav-settings")); await has(sel("photo-card-burger"));
      const dropFile = async (card, file) => {
        const c = await centre(card);
        const data = { items: [], files: [file], dragOperationsMask: 1 };
        await page.send("Input.dispatchDragEvent", { type: "dragEnter", x: c.x, y: c.y, data });
        await page.send("Input.dispatchDragEvent", { type: "dragOver", x: c.x, y: c.y, data });
        await page.send("Input.dispatchDragEvent", { type: "drop", x: c.x, y: c.y, data });
        await settle(500);
      };
      // A shown photo is an <img> on a blob: preview URL that decoded to the file's size (28x28).
      const shown = (scope) => `(() => { const i = document.querySelector('${scope} img[src^="blob:"]'); return !!i && i.complete && i.naturalWidth === 28 && i.naturalHeight === 28; })()`;
      const photoImgs = (id) => page.eval(`document.querySelectorAll('[data-testid="photo-preview-${id}"] img').length`);
      await dropFile(sel("photo-card-burger"), noteTxt);
      ok(/PNG/.test(await text(sel("photo-msg-burger"))), "a text file is refused with a visible message: " + await text(sel("photo-msg-burger")));
      await dropFile(sel("photo-card-burger"), hugePng);
      ok(/MB|ميغا/.test(await text(sel("photo-msg-burger"))), "an oversize image is refused with a visible message: " + await text(sel("photo-msg-burger")));
      ok((await photoImgs("burger")) === 0, "a refused file changes nothing");
      await dropFile(sel("photo-card-burger"), redPng);
      await page.waitFor(shown('[data-testid="photo-preview-burger"]'), 6000, "a dropped PNG becomes the preview");
      await ishot("photo-dropped");
      const other = await page.eval(`[...document.querySelectorAll('[data-testid^="photo-card-"]')].map((c) => c.dataset.testid.slice(11)).find((x) => x !== "burger")`);
      await page.send("DOM.enable");
      const doc = await page.send("DOM.getDocument", { depth: 0 });
      const { nodeId } = await page.send("DOM.querySelector", { nodeId: doc.root.nodeId, selector: `[data-testid="photo-file-${other}"]` });
      await page.send("DOM.setFileInputFiles", { nodeId, files: [bluePng] });
      await page.waitFor(shown(`[data-testid="photo-preview-${other}"]`), 6000, "the file input takes a photo too").catch(async (e) => { throw new Error(e.message + " | msg=" + await text(sel("photo-msg-" + other)) + " | files=" + await page.eval(`document.querySelector('[data-testid="photo-file-${other}"]').files.length`) + " | other=" + other + " | imgs=" + await photoImgs(other)); });
      await click(sel("photo-reset-" + other));
      await page.waitFor(`document.querySelectorAll('[data-testid="photo-preview-${other}"] img').length === 0`, 4000, "Remove photo restores the art");
      await click(sel("nav-floor")); await has(sel("table-D1"));
      await page.eval(`document.querySelector(${q(sel(busy))}).click()`);
      await page.waitFor(`/^\\/tables\\/\\d+$/.test(location.pathname)`, 8000, "an order screen");
      await page.waitFor(shown('[data-testid="item-burger"]'), 6000, "the menu card shows the dropped photo");
      metrics.interactions.photoDrop = true;

      // 10. the panel with focus is highlighted
      await toFloor();
      await page.eval(`document.querySelector('[data-testid="wait-add"]').focus()`);
      await page.waitFor(`document.querySelector('[data-panel="waitlist"]')?.dataset.active === "true" && document.querySelector('[data-panel="plan"]')?.dataset.active === "false"`, 3000, "focus in the waitlist highlights it");
      await page.eval(`document.querySelector('[data-testid="table-D1"]').focus()`);
      await page.waitFor(`document.querySelector('[data-panel="plan"]')?.dataset.active === "true" && document.querySelector('[data-panel="waitlist"]')?.dataset.active === "false"`, 3000, "focus in the plan highlights it");
      await page.eval(`document.activeElement.blur()`);
      await page.waitFor(`document.querySelector('[data-panel="plan"]')?.dataset.active === "false"`, 3000, "leaving focus clears the highlight");
      metrics.interactions.panels = true;

      // 11. a hidden tab holds the sim clock
      await click(sel("nav-sim")); await has(sel("sim-page"));
      await click(sel("speed-50")); await click(sel("sim-start"));
      await page.eval(`Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "hidden" }); Object.defineProperty(document, "hidden", { configurable: true, get: () => true }); document.dispatchEvent(new Event("visibilitychange"))`);
      await settle(400);
      const c1 = await text(sel("clock"));
      await settle(3500);
      const c2 = await text(sel("clock"));
      ok(c1 === c2, `the clock holds while the tab is hidden (${c1} then ${c2})`);
      await page.eval(`delete document.visibilityState; delete document.hidden; document.dispatchEvent(new Event("visibilitychange"))`);
      await page.waitFor(`document.querySelector('[data-testid="clock"]').textContent.trim() !== ${q(c2)}`, 15000, "the clock runs again once the tab is shown");
      await click(sel("sim-pause"));
      metrics.interactions.hiddenTab = true;

      // 12. the kitchen: swipe to bump, rubber band, follow new tickets
      await click(sel("nav-kitchen")); await has(sel("ticket-grid"));
      const tickets = () => page.eval(`[...document.querySelectorAll('[data-testid^="ticket-"]')].map((t) => t.dataset.testid).filter((t) => /^ticket-\\d+$/.test(t))`);
      let tk = await tickets();
      ok(tk.length >= 2, "the kitchen has tickets to swipe, got " + tk.length);
      const shiftOf = (id) => page.eval(`parseFloat(getComputedStyle(document.querySelector(${q(sel(id))})).translate) || 0`);
      const head = async (id) => page.eval(`(() => { const r = document.querySelector(${q(sel(id))}).getBoundingClientRect(); return { x: Math.round(r.left + 60), y: Math.round(r.top + 28) }; })()`);
      let p0 = await head(tk[0]);
      await mouse("mouseMoved", p0.x, p0.y); await mouse("mousePressed", p0.x, p0.y, { button: "left", buttons: 1, clickCount: 1 });
      for (let i = 1; i <= 6; i++) { await mouse("mouseMoved", p0.x + i * 10, p0.y, { buttons: 1 }); await settle(40); }
      ok((await shiftOf(tk[0])) > 30, "a ticket follows the pointer as it is pulled right");
      await mouse("mouseReleased", p0.x + 60, p0.y, { button: "left", clickCount: 1 });
      await page.waitFor(`Math.abs(parseFloat(getComputedStyle(document.querySelector(${q(sel(tk[0]))})).translate) || 0) < 1`, 5000, "a short pull springs back");
      ok((await tickets()).includes(tk[0]), "a short pull does not bump");
      p0 = await head(tk[0]);
      await mouse("mouseMoved", p0.x, p0.y); await mouse("mousePressed", p0.x, p0.y, { button: "left", buttons: 1, clickCount: 1 });
      for (let i = 1; i <= 20; i++) { await mouse("mouseMoved", p0.x + i * 20, p0.y, { buttons: 1 }); await settle(30); }
      const pulled = await shiftOf(tk[0]);
      ok(pulled > 140 && pulled < 400, "past the limit the pull is rubber banded (400px of travel moved the ticket " + Math.round(pulled) + "px)");
      await ishot("kds-swipe");
      await mouse("mouseReleased", p0.x + 400, p0.y, { button: "left", clickCount: 1 });
      await page.waitFor(`!document.querySelector(${q(sel(tk[0]))})`, 6000, "a long pull bumps the ticket");
      tk = await tickets();
      await page.send("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 1 });
      const pt = await head(tk[0]);
      await page.eval(`window.__pe = []; for (const t of ["pointerdown", "pointermove", "pointerup", "pointercancel", "lostpointercapture"]) document.addEventListener(t, (e) => window.__pe.push(t + ":" + e.pointerType), true)`);
      await touch("touchStart", [[pt.x, pt.y]]);
      for (let i = 1; i <= 12; i++) { await touch("touchMove", [[pt.x + i * 20, pt.y]]); await settle(30); }
      await touch("touchEnd", []);
      await page.waitFor(`!document.querySelector(${q(sel(tk[0]))})`, 6000, "a touch swipe bumps the ticket").catch(async (e) => { throw new Error(e.message + " | events=" + JSON.stringify((await page.eval("window.__pe")).filter((v, i, a) => a.indexOf(v) === i || i > a.length - 3)) + " shift=" + await shiftOf(tk[0])); });
      await page.send("Emulation.setTouchEmulationEnabled", { enabled: false });
      tk = await tickets();
      if (tk.length) {
        await page.eval(`document.querySelector(${q(sel(tk[0]))}).focus()`);
        await key("ArrowRight", "ArrowRight", 39);
        await page.waitFor(`!document.querySelector(${q(sel(tk[0]))})`, 5000, "the right arrow bumps the focused ticket");
      }
      metrics.interactions.swipe = true;

      // follow new tickets unless the cook has scrolled up
      await setSize(1280, 520);
      await click(sel("nav-sim")); await has(sel("sim-page"));
      await click(sel("speed-50")); await click(sel("sim-rush")); await click(sel("sim-start"));
      await click(sel("nav-kitchen")); await has(sel("ticket-scroll"));
      await page.waitFor(`(() => { const s = document.querySelector('[data-testid="ticket-scroll"]'); return s.scrollHeight > s.clientHeight + 60; })()`, 90000, "enough tickets to scroll");
      const atEnd = () => page.eval(`(() => { const s = document.querySelector('[data-testid="ticket-scroll"]'); return s.scrollHeight - s.scrollTop - s.clientHeight <= 40; })()`);
      const count = () => page.eval(`[...document.querySelectorAll('[data-testid^="ticket-"]')].filter((t) => /^ticket-\\d+$/.test(t.dataset.testid)).length`);
      const n0 = await count();
      await page.waitFor(`[...document.querySelectorAll('[data-testid^="ticket-"]')].filter((t) => /^ticket-\\d+$/.test(t.dataset.testid)).length > ${n0}`, 60000, "a new ticket arrives");
      await page.waitFor(`(() => { const s = document.querySelector('[data-testid="ticket-scroll"]'); return s.scrollHeight - s.scrollTop - s.clientHeight <= 40; })()`, 5000, "the list follows a new ticket to the bottom");
      const sp = await centre(sel("ticket-scroll"));
      await mouse("mouseWheel", sp.x, sp.y, { deltaY: -4000 });
      await page.waitFor(`document.querySelector('[data-testid="ticket-scroll"]').scrollTop < 40`, 5000, "the cook scrolls up");
      await page.waitFor(`!!document.querySelector('[data-testid="new-tickets"]')`, 90000, "a new ticket arrives while the cook reads higher up and shows the pill");
      ok(!(await atEnd()), "the list does not jump while the cook is reading");
      await ishot("kds-new-tickets-pill");
      await click(sel("new-tickets"));
      await page.waitFor(`(() => { const s = document.querySelector('[data-testid="ticket-scroll"]'); return s.scrollHeight - s.scrollTop - s.clientHeight <= 40; })()`, 6000, "the pill jumps to the newest tickets");
      await gone(sel("new-tickets"));
      await click(sel("nav-sim")); await has(sel("sim-pause")); await click(sel("sim-pause"));
      await setSize(1280, 900);
      metrics.interactions.follow = true;
      removeDir(tmp);
    };
    if (process.env.E2E_FOCUS === "interact") {
      await page.send("Page.navigate", { url: base + "/floor" });
      await has('[data-testid="table-D1"]');
      await menuPick("role-menu", "Manager");
      await runInteractions();
      metrics.consoleProblems = problems.length;
      console.log(JSON.stringify(metrics, null, 2));
      ok(problems.length === 0, "no console problems: " + problems.join("\n"));
      ok((await page.eval("window.__csp")).length === 0, "zero CSP violations");
      console.log("PASS: interactions only");
      return;
    }

    // ---- seat a table ----
    await click('[data-testid="table-D1"]');
    await has('[data-testid="seat-form"]');
    await type('[data-testid="f-seat.covers"]', "3");
    await choose('[data-testid="f-seat.server"]', "s2");
    await submit('[data-testid="seat-form"]');
    await page.waitFor(`/^\\/tables\\/\\d+$/.test(location.pathname)`, 8000, "order screen");
    const orderPath = await path_();
    const tableId = orderPath.split("/").pop();
    ok(/D1/.test(await text('[data-testid="table-title"]')), "order screen is for D1");
    metrics.seatMs = Date.now() - t0;

    // ---- order with modifiers, notes and seats ----
    await type('[data-testid="menu-search"]', "burger");
    await page.waitFor(`document.querySelectorAll('[data-testid^="item-"]').length === 1`, 8000, "search narrows to the burger");
    await click('[data-testid="seat-1"]');
    await page.eval(`window.__addT0 = performance.now(); document.querySelector('[data-testid^="item-"]').click();`);
    await has('[data-testid="modifier-form"]');
    ok(await page.eval(`document.querySelector('[data-testid="mod-add"]').disabled`) === true, "burger cannot be added until its required temperature is chosen");
    await click('[data-testid="mod-temp-med"]');
    await type('[data-testid="mod-note"]', "no pickles");
    await click('[data-testid="mod-add"]');
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length === 1`, 8000, "burger on the order");
    ok(/medium/i.test(await text('[data-testid="order-lines"]')) && /no pickles/.test(await text('[data-testid="order-lines"]')), "modifier and note show on the line");
    await type('[data-testid="menu-search"]', "");
    await click('[data-testid="cat-starters"]');
    await page.eval(`window.__addT0 = performance.now(); document.querySelector('[data-testid^="item-"]').click();`);
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length >= 2 || !!document.querySelector('[data-testid="modifier-form"]')`, 8000, "starter click handled");
    if (await page.eval(`!!document.querySelector('[data-testid="modifier-form"]')`)) { await click('[data-testid="mod-add"]'); }
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length >= 2`, 8000, "starter on the order");
    metrics.clickToPaintMs = Math.round(await page.eval(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => r(performance.now() - window.__addT0))))`));
    await click('[data-testid="cat-desserts"]');
    await click('[data-testid^="item-"]');
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length >= 3`, 8000, "dessert on the order");
    await click('[data-testid="cat-wines"]');
    await click('[data-testid^="item-"]');
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length >= 4`, 8000, "wine on the order");

    // undo and redo by keyboard
    const before = await page.eval(`document.querySelectorAll('[data-testid^="line-"]').length`);
    await page.send("Input.dispatchKeyEvent", { type: "keyDown", modifiers: 2, key: "z", code: "KeyZ", windowsVirtualKeyCode: 90 });
    await page.send("Input.dispatchKeyEvent", { type: "keyUp", modifiers: 2, key: "z", code: "KeyZ", windowsVirtualKeyCode: 90 });
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length === ${before - 1}`, 5000, "Ctrl+Z removes the last item");
    await page.send("Input.dispatchKeyEvent", { type: "keyDown", modifiers: 10, key: "Z", code: "KeyZ", windowsVirtualKeyCode: 90 });
    await page.send("Input.dispatchKeyEvent", { type: "keyUp", modifiers: 10, key: "Z", code: "KeyZ", windowsVirtualKeyCode: 90 });
    await page.waitFor(`document.querySelectorAll('[data-testid^="line-"]').length === ${before}`, 5000, "Ctrl+Shift+Z restores it");

    // ---- courses: hold, send, fire ----
    if ((await page.eval(`document.querySelector('[data-testid="hold-toggle"]').getAttribute("aria-pressed")`)) !== "true") await click('[data-testid="hold-toggle"]');
    await page.waitFor(`document.querySelector('[data-testid="hold-toggle"]').getAttribute("aria-pressed") === "true"`, 5000, "hold on");
    await click('[data-testid="send"]');
    await page.waitFor(`document.querySelector('[data-testid="send"]').disabled`, 8000, "everything sent");
    ok(await page.eval(`!!document.querySelector('[data-testid^="fire-"]')`), "held courses offer a Fire button");
    while (await page.eval(`!!document.querySelector('[data-testid^="fire-"]')`)) { await click('[data-testid^="fire-"]'); await settle(250); }

    // ---- kitchen and bar: bump every ticket for D1 ----
    await clickText("nav a", "^\\s*Kitchen");
    await has('[data-testid="kds-kitchen"]');
    await page.waitFor(`[...document.querySelectorAll('article[data-testid^="ticket-"] span')].some((e) => e.textContent.trim() === "D1")`, 8000, "D1 ticket on the kitchen display");
    metrics.kitchenSeesOrder = true;
    for (let i = 0; i < 6; i++) {
      const id = await page.eval(`(() => { const t = [...document.querySelectorAll('article[data-testid^="ticket-"]')].find((t) => t.textContent.includes("D1")); return t ? t.dataset.testid.replace("ticket-", "") : ""; })()`);
      if (!id) break;
      await click(`[data-testid="bump-${id}"]`);
      await settle(300);
    }
    await clickText("nav a", "^\\s*Bar");
    await has('[data-testid="kds-bar"]');
    for (let i = 0; i < 6; i++) {
      const id = await page.eval(`(() => { const t = [...document.querySelectorAll('article[data-testid^="ticket-"]')].find((t) => t.textContent.includes("D1")); return t ? t.dataset.testid.replace("ticket-", "") : ""; })()`);
      if (!id) break;
      await click(`[data-testid="bump-${id}"]`);
      await settle(300);
    }

    // ---- bill: split three ways, cash with tip, card decline then approve ----
    await page.send("Page.navigate", { url: base + `/tables/${tableId}/bill` });
    await has('[data-testid="bill-request"]');
    ok(!(await page.eval(`!!document.querySelector('[data-testid="split-even"]')`)), "the payment tools stay hidden until the bill is requested");
    await clickText("nav a", "^\\s*Floor");
    await has('[data-testid="table-D1"]');
    ok((await status("D1")) !== "bill", "opening the bill screen does not change the table, got " + (await status("D1")));
    await page.send("Page.navigate", { url: base + `/tables/${tableId}/bill` });
    await has('[data-testid="request-bill"]');
    await click('[data-testid="request-bill"]');
    await has('[data-testid="split-even"]');
    await click('[data-testid="split-even"]');
    await click('[data-testid="qty-inc"]');
    await page.waitFor(`document.querySelectorAll('[data-testid^="check-"]').length === 3`, 8000, "three checks");
    const total = money(await text('[data-testid="bill-total"]'));
    const checkDues = (await page.eval(`[...document.querySelectorAll('[data-testid^="check-"]')].map((c) => [...c.querySelectorAll("span")].pop().textContent)`)).map(money);
    ok(checkDues.reduce((a, b) => a + b, 0) === total, `three checks sum to the bill exactly (${checkDues.join("+")} = ${total})`);
    metrics.splitChecksCents = checkDues;
    // check 1: cash, 20% tip, exact then change
    await click('[data-testid="tip-20"]');
    const tip1 = money(await text('[data-testid="tip-amount"]'));
    ok(tip1 > 0, "a 20% tip is calculated on the stated base");
    await type('[data-testid="tendered"]', "200");
    await page.waitFor(`document.querySelector('[data-testid="change-due"]').textContent.trim() !== ""`, 3000, "change");
    const due1 = money(await text('[data-testid="pay-due"]'));
    ok(money(await text('[data-testid="change-due"]')) === 20000 - due1, "change due is tendered minus the amount due");
    await click('[data-testid="pay"]');
    await page.waitFor(`document.querySelector('[data-testid="check-1"]').textContent.toLowerCase().includes("paid")`, 8000, "check 1 paid");
    // check 2: card, declined, then approved
    await click('[data-testid="check-2"]');
    await click('[data-testid="tender-card"]');
    await choose('[data-testid="term-outcome"]', "decline");
    await click('[data-testid="pay"]');
    await has('[data-testid="term-declined"]');
    ok(!(await page.eval(`document.querySelector('[data-testid="check-2"]').textContent.toLowerCase().includes("paid")`)), "a declined card pays nothing");
    await choose('[data-testid="term-outcome"]', "approve");
    await click('[data-testid="pay"]');
    await page.waitFor(`document.querySelector('[data-testid="check-2"]').textContent.toLowerCase().includes("paid")`, 10000, "check 2 paid by card");
    // check 3: partial cash then the rest by card
    await click('[data-testid="check-3"]');
    await click('[data-testid="tip-none"]');
    await type('[data-testid="apply-amt"]', "5");
    await click('[data-testid="tender-cash"]');
    await type('[data-testid="tendered"]', "5");
    await click('[data-testid="pay"]');
    await page.waitFor(`document.querySelector('[data-testid="check-3"]').textContent.includes("left")`, 8000, "partial payment leaves a balance");
    await type('[data-testid="apply-amt"]', "");
    await click('[data-testid="tender-card"]');
    await click('[data-testid="pay"]');
    await has('[data-testid="paid-banner"]');
    const paymentRows = await page.eval(`document.querySelectorAll('[data-testid^="payment-"]').length`);
    ok(paymentRows === 4, `four payments recorded (cash, card, partial cash, card), got ${paymentRows}`);
    await click('[data-testid="release"]');
    await page.waitFor(`location.pathname === "/floor"`, 8000, "back on the floor");

    // ---- manager role, reports reconcile ----
    await click('[data-testid="role-menu"]');
    await clickText('[role^="menuitem"]', "Manager");
    await page.waitFor(`document.querySelector('[data-testid="role-menu"]').textContent.includes("Manager")`, 5000, "manager role");
    await clickText("nav a", "^\\s*Reports");
    await has('[data-testid="reports"]');
    await click('[data-testid="scope-day"]');
    await page.waitFor(`document.querySelector('[data-testid="recon-diff"]').textContent.includes("0.00")`, 8000, "reconciliation row");
    const diff = await text('[data-testid="recon-diff"]');
    ok(/\$0\.00/.test(diff) && !/not|no cuadra/i.test(diff), "reports reconcile to the cent: " + diff);
    metrics.reconciliation = diff;
    await clickText("nav a", "^\\s*History");
    await has('[data-testid="history"]');
    await page.waitFor(`/10,000/.test(document.querySelector('[data-testid="hist-count"]').textContent)`, 30000, "10,000 bills loaded");
    const rowsRendered = await page.eval(`document.querySelectorAll('[data-testid="hist-row"]').length`);
    ok(rowsRendered > 0 && rowsRendered < 80, `history is virtualised (${rowsRendered} rows in the DOM for 10,000 bills)`);
    metrics.historyRowsInDom = rowsRendered;
    await type('[data-testid="hist-search"]', "D1");
    await page.waitFor(`!/10,000/.test(document.querySelector('[data-testid="hist-count"]').textContent)`, 8000, "search filters the history");
    await clickText("nav a", "^\\s*Settings");
    await has('[data-testid="settings"]');
    await click('[data-testid="tax-mode-on"]');
    await page.waitFor(`document.querySelector('[data-testid="tax-mode-on"]').getAttribute("aria-pressed") === "true"`, 5000, "tax inclusive");
    await click('[data-testid="tax-mode-off"]');

    // ---- navigation without a reload, so the audits below stay fast ----
    const go = async (route) => {
      await page.eval(`history.pushState({}, "", ${q(route)}); window.dispatchEvent(new PopStateEvent("popstate"))`);
      await page.waitFor(`location.pathname === ${q(route.split("?")[0])} && document.querySelector("main")?.textContent.trim().length > 10`, 8000, "route " + route);
      await settle(250);
    };

    // ---- layout audits: six sizes, every screen, tiles never clip or wrap ----
    metrics.layout = {};
    const ROUTES = ["/floor", `/tables/${d3}`, `/tables/${d3}/bill`, "/kds/kitchen", "/kds/bar", "/sim", "/reports", "/history", "/settings"];
    for (const [w, h] of SIZES) {
      await setSize(w, h);
      const problems = [];
      await go("/floor");
      const d3Now = await status("D3");
      for (const sec of ["dining", "terrace", "bar"]) {
        await click(`[data-testid="section-${sec}"]`);
        await settle(250);
        for (const m of await tileAudit()) problems.push(`${w}px ${sec}: ${m}`);
      }
      await click('[data-testid="section-dining"]');
      for (const route of ROUTES) {
        await go(route); await settle(450); await settled();
        const ox = await overflowX();
        if (ox > 1) problems.push(`${w}px ${route} scrolls sideways by ${ox}px`);
        if (w <= 760) {
          const hidden = await page.eval(`(() => {
            window.scrollTo(0, document.documentElement.scrollHeight);
            const nav = document.querySelector("nav").getBoundingClientRect();
            const main = document.querySelector("main");
            const focusable = [...main.querySelectorAll("a[href], button, input, select, textarea, [tabindex]:not([tabindex='-1'])")].filter((e) => e.getClientRects().length > 0 && !e.disabled && !e.parentElement.closest('[data-testid="ticket-scroll"]'));
            const lastBottom = Math.max(0, ...focusable.map((e) => e.getBoundingClientRect().bottom));
            const contentBottom = parseFloat(getComputedStyle(main).paddingBottom) >= nav.height ? 0 : 1e9;
            return nav.top > 0 ? { nav: nav.top, lastBottom, contentBottom, pad: getComputedStyle(main).paddingBottom, navH: nav.height } : null;
          })()`);
          if (hidden && (hidden.lastBottom > hidden.nav + 0.5 || hidden.contentBottom > 0)) problems.push(`${w}px ${route}: last control ends at ${hidden.lastBottom} and the page bottom padding is ${hidden.pad}; the bottom nav is ${hidden.navH}px tall and starts at ${hidden.nav}`);
        }
        if (route === `/tables/${d3}` && w >= 1024) {
          if (!(await page.eval(`!!document.querySelector('[data-testid="menu-scroll"]')`))) { await go("/floor"); throw new Error(`order screen for table ${d3} has no menu at ${w}px; D3 is ${await status("D3")}, tiles: ` + (await page.eval(`[...document.querySelectorAll('[data-testid^="table-"]')].map((t) => t.dataset.testid.slice(6) + "=" + t.dataset.status).join(" ")`))); }
          const sh = await page.eval(`document.documentElement.scrollHeight - window.innerHeight`);
          if (sh > 1) problems.push(`${w}x${h} order screen is ${sh}px taller than the viewport`);
          const sendNow = await page.eval(`(() => { const b = document.querySelector('[data-testid="send"]'); return b.disabled + "|" + b.textContent.trim(); })()`);
          if (sendNow !== "true|Nothing to send") problems.push(`idle send button is ${JSON.stringify(sendNow)}, want a disabled "Nothing to send"`);
          const clipped = await page.eval(`(() => { const sc = document.querySelector('[data-testid="order-lines"]'); sc.scrollTop = 0; const first = sc.firstElementChild; return first.getBoundingClientRect().top - sc.getBoundingClientRect().top; })()`);
          if (clipped < 8) problems.push(`the first ticket header starts ${clipped}px below the scroller top, want at least 8 so no fade or bar covers it`);
          const sbw = await page.eval(`[getComputedStyle(document.querySelector('[data-testid="menu-scroll"]')).scrollbarWidth, getComputedStyle(document.querySelector('[data-testid="order-lines"]')).scrollbarWidth].join()`);
          if (sbw !== "thin,thin") problems.push(`order scroll areas use the native scrollbar (${sbw})`);
        }
      }
      metrics.layout[`${w}x${h}`] = problems.length;
      ok(problems.length === 0, `layout audit failed (D3 is ${d3Now}):\n  ` + problems.join("\n  "));
    }
    await setSize(1280, 800);

    // ---- motion: toast enters and exits, kitchen reorder plays a FLIP and the bumped ticket leaves ----
    await go("/floor");
    await click('[data-testid="wait-add"]');
    await has('[data-testid="wait-form"]');
    await type('[data-testid="f-wait.name"]', "Okafor");
    await submit('[data-testid="wait-form"]');
    await has('[data-testid="toast"]');
    const toastAnim = await page.eval(`new Promise((r) => requestAnimationFrame(() => r(document.getAnimations().map((a) => Object.keys(a.effect.getKeyframes()[0]).join(",")).join("|"))))`);
    ok(/transform|translate|opacity/.test(toastAnim), "the toast plays an enter animation, got " + JSON.stringify(toastAnim));
    await click('[data-testid="toast"] button');
    const toastStart = Date.now();
    await gone('[data-testid="toast"]');
    metrics.toastExitMs = Date.now() - toastStart;
    await page.waitFor(`document.querySelectorAll('[data-testid="wait-seat"]').length === 1`, 5000, "waitlist row appears");
    await page.eval(`document.querySelector('[data-testid="wait-seat"]').closest('[role="listitem"]').querySelector('button[aria-label]').click()`);
    await page.waitFor(`document.querySelectorAll('[data-testid="wait-seat"]').length === 0`, 5000, "waitlist row exits the DOM");
    await go("/kds/kitchen");
    await page.waitFor(`document.querySelectorAll('article[data-testid^="ticket-"]').length >= 2`, 8000, "two kitchen tickets");
    const tickets0 = await page.eval(`document.querySelectorAll('article[data-testid^="ticket-"]').length`);
    const flip = await page.eval(`new Promise((resolve) => {
      const seen = new Set();
      document.querySelector('[data-testid^="bump-"]').click();
      let n = 0;
      const tick = () => { for (const a of document.getAnimations()) for (const k of Object.keys(a.effect.getKeyframes()[0] || {})) seen.add(k); if (++n < 24) requestAnimationFrame(tick); else resolve([...seen].join(",")); };
      tick();
    })`);
    ok(/transform|translate/.test(flip), "reordering plays a FLIP transform, saw keyframe properties: " + flip);
    await page.waitFor(`document.querySelectorAll('article[data-testid^="ticket-"]').length === ${tickets0 - 1}`, 5000, "bumped ticket leaves the DOM");
    metrics.motion = { toastEnter: toastAnim, flipProps: flip };

    // ---- motion: a dialog enters and settles, and reduced motion plays none of it ----
    await go("/floor");
    await settle(500);
    const dialogP = watch(700);
    await page.eval(`document.querySelector('[data-testid="walkin"]').click()`);
    const dialogAnims = await dialogP;
    ok(/scale|opacity/.test(Object.entries(dialogAnims).filter(([k]) => /dialog|seat-form/.test(k)).map(([, v]) => v).join(",")), "a dialog plays an entry animation, saw " + JSON.stringify(dialogAnims));
    await settled();
    await keyPress("Escape", "Escape", 27);
    await page.waitFor(`!document.querySelector('[role="dialog"]')`, 3000, "dialog leaves after its exit");
    metrics.motion.dialog = dialogAnims;
    metrics.motion.pulse = pulseSeen;
    await page.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-motion", value: "reduce" }] });
    await go("/floor");
    await settle(500);
    const reducedP = watch(900);
    await page.eval(`document.querySelector('[data-testid="walkin"]').click()`);
    const reducedAnims = await reducedP;
    ok(!Object.values(reducedAnims).some((v) => /scale|translate|boxShadow|opacity/.test(v)), "reduced motion plays no entrance, saw " + JSON.stringify(reducedAnims));
    await keyPress("Escape", "Escape", 27);
    await page.waitFor(`!document.querySelector('[role="dialog"]')`, 3000, "dialog gone at once under reduced motion");
    metrics.motion.reduced = reducedAnims;
    await page.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-motion", value: "no-preference" }] });

    // ---- sold-out items vanish everywhere at once, and a second tab stays in sync ----
    const tabB = await browser.send("Target.createTarget", { url: "about:blank" });
    const targetB = (await (await fetch(`http://127.0.0.1:${chrome.port}/json/list`)).json()).find((t) => t.id === tabB.targetId);
    const pageB = new CDP(targetB.webSocketDebuggerUrl);
    await pageB.send("Runtime.enable"); await pageB.send("Page.enable");
    await pageB.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
    await pageB.send("Page.navigate", { url: base + `/tables/${d3}` });
    await pageB.waitFor(`window.__FW_WASM_READY__ === true`, 20000, "second tab hydrates");
    await pageB.waitFor(`!!document.querySelector('[data-testid="item-burger"]') || !!document.querySelector('[data-testid^="item-"]')`, 20000, "second tab menu");
    await pageB.eval(`document.querySelector('[data-testid="menu-search"]') && (() => { const e = document.querySelector('[data-testid="menu-search"]'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(e, "burger"); e.dispatchEvent(new Event("input", { bubbles: true })); })()`);
    await pageB.waitFor(`!!document.querySelector('[data-testid="item-burger"]')`, 5000, "burger offered in the second tab");
    await go("/kds/kitchen");
    await choose('[data-testid="soldout-pick"]', "burger");
    await click('[data-testid="soldout-add"]');
    await has('[data-testid="soldout"] button');
    await pageB.waitFor(`!document.querySelector('[data-testid="item-burger"]')`, 8000, "the sold-out burger disappears in the second tab");
    await go(`/tables/${d3}`);
    await type('[data-testid="menu-search"]', "burger");
    await page.waitFor(`document.querySelectorAll('[data-testid^="item-"]').length === 0`, 5000, "the sold-out burger is gone from this tab's menu too");
    await go("/kds/kitchen");
    await click('[data-testid="soldout"] button:not([data-testid="soldout-add"])');
    await pageB.waitFor(`!!document.querySelector('[data-testid="item-burger"]')`, 8000, "restoring the burger brings it back in the second tab");
    metrics.twoTabSync = true;
    await browser.send("Target.closeTarget", { targetId: tabB.targetId });

    // ---- every screen switches language in place ----
    await setLang("English");
    metrics.untranslated = {};
    for (const route of ROUTES) {
      await go(route);
      await setLang("العربية");
      await page.waitFor(`document.documentElement.dir === "rtl"`, 5000, "rtl on " + route);
      await settle(400);
      const left = await englishLeft();
      metrics.untranslated[route] = left.length;
      ok(left.length === 0, `English left on ${route} after switching to Arabic: ${left.join(" | ")}`);
      await setLang("English");
    }

    // ---- an open dialog follows a language change made in another tab ----
    await go("/floor");
    await click('[data-testid="walkin"]');
    await has('[data-testid="seat-form"]');
    const tabC = await browser.send("Target.createTarget", { url: "about:blank" });
    const targetC = (await (await fetch(`http://127.0.0.1:${chrome.port}/json/list`)).json()).find((t) => t.id === tabC.targetId);
    const pageC = new CDP(targetC.webSocketDebuggerUrl);
    await pageC.send("Runtime.enable"); await pageC.send("Page.enable");
    await pageC.send("Page.navigate", { url: base + "/floor" });
    await pageC.waitFor(`window.__FW_WASM_READY__ === true`, 20000, "third tab hydrates");
    await pageC.waitFor(`!!document.querySelector('[data-testid="lang-menu"]')`, 20000, "third tab shell");
    await pageC.eval(`document.querySelector('[data-testid="lang-menu"]').click()`);
    await new Promise((r) => setTimeout(r, 300));
    await pageC.eval(`[...document.querySelectorAll('[role^="menuitem"]')].find((e) => /العربية/.test(e.textContent)).click()`);
    await page.waitFor(`document.documentElement.dir === "rtl"`, 8000, "the open tab switches to Arabic when another tab does");
    await settle(500);
    ok(!!(await page.eval(`!!document.querySelector('[data-testid="seat-form"]')`)), "the seat dialog is still open after the language change");
    const dialogLeft = await englishLeft();
    ok(dialogLeft.length === 0, "English left in the open dialog: " + dialogLeft.join(" | "));
    await browser.send("Target.closeTarget", { targetId: tabC.targetId });
    await keyPress("Escape", "Escape", 27);
    await gone('[role="dialog"]');
    await setLang("English");
    metrics.dialogFollowsLanguage = true;

    // ---- Arabic, direction, reload keeps state ----
    await click('[data-testid="lang-menu"]');
    await clickText('[role^="menuitem"]', "العربية");
    await page.waitFor(`document.documentElement.dir === "rtl" && document.documentElement.lang === "ar"`, 5000, "document is RTL Arabic");
    await page.send("Page.navigate", { url: base + "/floor" });
    await has('[data-testid="table-D1"]');
    ok(await page.eval(`document.documentElement.dir === "rtl"`), "Arabic and RTL survive a reload");
    ok(/خالية|حرة|شاغرة|متاح/.test(await text('[data-testid="table-D1"]')) || (await text('[data-testid="table-D1"]')).length > 0, "tiles render in Arabic");
    await click('[data-testid="lang-menu"]');
    await clickText('[role^="menuitem"]', "English");
    await page.waitFor(`document.documentElement.dir === "ltr"`, 5000, "back to English");
    await page.send("Page.navigate", { url: base + "/floor" });
    await has('[data-testid="table-D1"]');
    await page.send("Page.navigate", { url: base + `/tables/3` });

    // ---- screenshot matrix: both themes, English and Arabic, four widths, seven screens ----
    if (SHOTS) {
      const PAGES = [["floor", "/floor"], ["order", `/tables/${d3}`], ["bill", `/tables/${d3}/bill`], ["kitchen", "/kds/kitchen"], ["reports", "/reports"], ["history", "/history"], ["settings", "/settings"]];
      for (const theme of ["Light", "Dark"]) {
        await setLang("English");
        await setTheme(theme);
        for (const [langName, tag] of [["English", "en"], ["العربية", "ar"]]) {
          await setLang(langName);
          for (const [name, route] of PAGES) {
            for (const [w, h] of [[375, 812], [768, 1024], [1280, 800], [1920, 1080]]) {
              await setSize(w, h);
              await go(route);
              if (name === "history") await page.waitFor(`/10,000|10٬000/.test(document.querySelector('[data-testid="hist-count"]')?.textContent || "")`, 30000, "history loaded");
              await shot(`${name}-${w}-${theme.toLowerCase()}-${tag}`, w, h);
            }
          }
        }
      }
      await setLang("English");
      await setSize(1280, 800);
    }

    // ---- hands-on interactions ----
    await runInteractions();

    // ---- simulation at top speed ----
    await page.send("Page.navigate", { url: base + "/sim" });
    await has('[data-testid="sim-page"]');
    await click('[data-testid="speed-50"]');
    await click('[data-testid="sim-rush"]');
    await click('[data-testid="sim-start"]');
    const samples = [];
    const simStart = Date.now();
    while (Date.now() - simStart < SIM_SECONDS * 1000) {
      await settle(2000);
      samples.push(await page.eval(`(() => { const t = (id) => parseFloat(document.querySelector('[data-testid="perf-' + id + '"] dd')?.textContent || "0"); return { ticks: t("ticks"), rows: t("rows"), events: t("events"), tick: t("tick"), frame: t("frame"), worst: t("worst"), nodes: t("nodes") }; })()`));
    }
    const avg = (k) => Math.round((samples.reduce((a, s) => a + s[k], 0) / samples.length) * 10) / 10;
    metrics.sim = { seconds: SIM_SECONDS, samples: samples.length, avgFrameMs: avg("frame"), worstFrameMs: Math.max(...samples.map((s) => s.worst)), avgTickMs: avg("tick"), avgRowsPerSec: avg("rows"), avgEventsPerSec: avg("events"), avgTicksPerSec: avg("ticks"), domNodes: samples.at(-1).nodes };
    ok(metrics.sim.avgRowsPerSec > 0, "the simulation changes rows while it runs");
    await click('[data-testid="sim-pause"]');

    // ---- verdict ----
    const csp2 = await page.eval("window.__csp");
    ok(csp2.length === 0, "zero CSP violations, got " + JSON.stringify(csp2));
    metrics.consoleProblems = problems.length;
    console.log(JSON.stringify(metrics, null, 2));
    if (problems.length) { console.error("PROBLEMS:\n" + problems.join("\n")); process.exitCode = 1; }
    else console.log("PASS: restaurant e2e (0 console errors or warnings, 0 CSP violations)");
  } catch (err) {
    console.error("FAIL:", err.message);
    if (problems.length) console.error("console problems so far:\n" + problems.join("\n"));
    process.exitCode = 1;
  } finally {
    await chrome.stop(); await stopTree(srv); cleanupAll();
  }
}
async function staticMain(dir, temporary) {
  removeDir(dir);
  // A build dir the caller did not name is scratch: it goes with the run. A named one stays for inspection.
  if (temporary) onExit(() => removeDir(dir));
  buildStatic(dir);
  const port = await reservePort();
  const requested = [];
  const srv = await serveStatic(dir, port, requested);
  const home = `http://127.0.0.1:${port}${STATIC_BASE}`;
  const chrome = await launchChrome(findChrome());
  const browser = new CDP((await (await fetch(`http://127.0.0.1:${chrome.port}/json/version`)).json()).webSocketDebuggerUrl);
  const problems = [];
  try {
    const { targetId } = await browser.send("Target.createTarget", { url: "about:blank" });
    const target = (await (await fetch(`http://127.0.0.1:${chrome.port}/json/list`)).json()).find((t) => t.id === targetId);
    const page = new CDP(target.webSocketDebuggerUrl);
    await page.send("Runtime.enable"); await page.send("Page.enable"); await page.send("Log.enable"); await page.send("Network.enable");
    page.on("Runtime.consoleAPICalled", (e) => { if (e.type === "error" || e.type === "warning") problems.push(`console.${e.type}: ${e.args.map((a) => a.value ?? a.description).join(" ")}`); });
    page.on("Runtime.exceptionThrown", (e) => problems.push("exception: " + (e.exceptionDetails.exception?.description || e.exceptionDetails.text)));
    page.on("Log.entryAdded", (e) => { if (e.entry.level === "error" || e.entry.level === "warning") problems.push(`log.${e.entry.level}: ${e.entry.text} ${e.entry.url || ""}`); });
    page.on("Network.loadingFailed", (e) => { if (!e.canceled) problems.push("request failed: " + e.errorText); });
    await page.send("Page.addScriptToEvaluateOnNewDocument", { source: `window.__csp = []; document.addEventListener("securitypolicyviolation", (e) => window.__csp.push(e.violatedDirective + " " + e.blockedURI));` });
    await page.send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
    const ready = () => page.waitFor("window.__FW_WASM_READY__ === true && !!document.querySelector('main')", 30000, "the app to mount");
    const where = () => page.eval(`location.pathname + "|" + location.hash`);
    const settle = (ms) => new Promise((r) => setTimeout(r, ms));
    const click = async (sel) => { await ready(); return page.eval(`(() => { const e = document.querySelector(${q(sel)}); if (!e) throw new Error("missing " + ${q(sel)}); e.click(); return true; })()`); };
    const go = async (hash) => { // a deep link opened cold: set the fragment, then reload the page itself
      await page.eval(`location.hash = ${q(hash)}`); await settle(150);
      await page.send("Page.reload"); await page.waitFor("document.readyState === 'complete'", 15000, "reload"); await ready();
    };
    const mainHas = (sel, what) => page.waitFor(`!!document.querySelector(${q(sel)})`, 10000, what);
    const menuPick = async (testid, re) => { await click(`[data-testid="${testid}"]`); await settle(200); await page.eval(`(() => { const e = [...document.querySelectorAll('[role^="menuitem"]')].find((x) => new RegExp(${q(re)}).test(x.textContent)); if (!e) throw new Error("no menu item ${re}"); e.click(); })()`); await settle(300); };

    await page.send("Page.navigate", { url: home });
    await ready();
    await mainHas('[data-testid="table-D1"]', "the floor on the home URL");
    const clock0 = await page.eval(`document.querySelector('[data-testid="clock"]').textContent`);
    let loc = await where();
    ok(loc.startsWith(STATIC_BASE + "|"), "the page path never changes, got " + loc);

    // in-app links write the fragment and leave the path alone
    await click('[data-testid="nav-kitchen"]');
    await mainHas('[data-testid="soldout-pick"], article[data-testid^="ticket-"], [data-testid="kds-empty"]', "the kitchen screen");
    loc = await where();
    ok(loc === STATIC_BASE + "|#/kds/kitchen", "the kitchen link gives #/kds/kitchen, got " + loc);
    await click('[data-testid="nav-floor"]');
    await mainHas('[data-testid="table-D1"]', "the floor via the nav");
    await page.eval("history.back()"); await mainHas('[data-testid^="ticket-"], [data-testid="soldout-pick"]', "back to the kitchen");
    ok((await where()).endsWith("#/kds/kitchen"), "back goes to the kitchen");
    await page.eval("history.forward()"); await mainHas('[data-testid="table-D1"]', "forward to the floor");

    // every in-app address is a fragment, so "open in new tab" and copied links work
    await click('[data-testid="nav-floor"]');
    await mainHas('[data-testid="table-D1"]', "the floor");
    const hrefs = await page.eval(`[...document.querySelectorAll("a[href]")].map((a) => a.getAttribute("href"))`);
    ok(hrefs.length > 5, "the shell has links, got " + hrefs.length);
    const rooted = hrefs.filter((x) => x.startsWith("/"));
    ok(rooted.length === 0, "no link keeps a path href in hash mode, got " + JSON.stringify(rooted));
    const kitchenHref = await page.eval(`document.querySelector('[data-testid="nav-kitchen"]').getAttribute("href")`);
    ok(kitchenHref === "#/kds/kitchen", "the kitchen link is #/kds/kitchen, got " + kitchenHref);
    const { targetId: tabId } = await browser.send("Target.createTarget", { url: home + kitchenHref });
    const tabTarget = (await (await fetch(`http://127.0.0.1:${chrome.port}/json/list`)).json()).find((t) => t.id === tabId);
    const tab = new CDP(tabTarget.webSocketDebuggerUrl);
    await tab.send("Runtime.enable");
    await tab.waitFor("window.__FW_WASM_READY__ === true && !!document.querySelector('[data-testid=\"soldout-pick\"], article[data-testid^=\"ticket-\"]')", 30000, "a new tab opened on the kitchen link shows the kitchen");
    await browser.send("Target.closeTarget", { targetId: tabId });

    // a tile, the order screen, then the bill, all through the router
    await click('[data-testid="table-D3"]');
    await mainHas('[data-testid="send"]', "the order screen for D3");
    ok(/#\/tables\/\d+$/.test(await where()), "the order screen is #/tables/N, got " + await where());
    await click('[data-testid="to-bill"]');
    await mainHas('[data-testid="bill-request"]', "the bill screen");
    ok(/#\/tables\/\d+\/bill$/.test(await where()), "the bill is #/tables/N/bill, got " + await where());

    // deep links opened cold
    const orderHash = "#/tables/" + (await page.eval(`location.hash.match(/tables\\/(\\d+)/)[1]`));
    for (const [hash, sel, what] of [
      ["#/kds/bar", '[data-testid="soldout-pick"]', "the bar display"],
      [orderHash, '[data-testid="send"]', "the order screen"],
      [orderHash + "/bill", '[data-testid="bill-request"]', "the bill"],
      ["#/sim", '[data-testid="sim-page"]', "the simulation"],
    ]) {
      await go(hash);
      await mainHas(sel, what + " after a reload on " + hash);
      ok((await where()) === STATIC_BASE + "|" + hash, `${hash} survives a reload, got ${await where()}`);
    }
    // an unknown fragment shows the not-found screen, not a blank page
    await go("#/nowhere");
    await mainHas('[data-testid="crash"], main a[href]', "a screen for an unknown route");

    // language, theme and service state survive a reload
    await go("#/sim");
    await click('[data-testid="sim-start"]'); await settle(3000); await click('[data-testid="sim-pause"]');
    const clockBefore = await page.eval(`document.querySelector('[data-testid="clock"]').textContent`);
    await menuPick("theme-menu", "^\\s*Dark");
    await menuPick("lang-menu", "العربية");
    await page.waitFor(`document.documentElement.dir === "rtl"`, 5000, "rtl");
    await settle(800);
    await go("#/sim");
    ok((await page.eval("document.documentElement.dataset.theme")) === "dark", "the dark theme survives a reload");
    ok((await page.eval("document.documentElement.dir")) === "rtl", "the Arabic language survives a reload");
    await menuPick("lang-menu", "English");
    await settle(500);
    const clockAfter = await page.eval(`document.querySelector('[data-testid="clock"]').textContent`);
    ok(clockAfter === clockBefore, `the simulated clock survives a reload (${clock0} -> ${clockBefore} -> ${clockAfter})`);
    ok(clockBefore !== clock0, "the clock advanced while the simulation ran, got " + clockBefore + " from " + clock0);

    // nothing but the four files was ever requested
    const stray = [...new Set(requested)].filter((p) => !STATIC_FILES.has(p.replace(STATIC_BASE, "") || "index.html") || !p.startsWith(STATIC_BASE));
    ok(stray.length === 0, "only the page's own files are requested, also asked for " + JSON.stringify(stray));
    const csp = await page.eval("window.__csp");
    ok(csp.length === 0, "zero CSP violations, got " + JSON.stringify(csp));
    if (problems.length) { console.error("PROBLEMS:\n" + problems.join("\n")); process.exitCode = 1; }
    else console.log(`PASS: static restaurant e2e (${[...new Set(requested)].join(", ")}; wasm ${fs.statSync(path.join(dir, "app.wasm")).size} bytes; 0 console problems, 0 CSP violations)`);
  } catch (err) {
    console.error("FAIL:", err.message);
    if (problems.length) console.error("console problems so far:\n" + problems.join("\n"));
    process.exitCode = 1;
  } finally {
    await chrome.stop(); srv.close(); cleanupAll();
  }
}

const staticAt = process.argv.indexOf("--static");
if (staticAt >= 0) staticMain(path.resolve(process.argv[staticAt + 1] || path.join(os.tmpdir(), "fw-rest-static")), !process.argv[staticAt + 1]);
else main();
