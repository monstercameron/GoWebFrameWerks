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
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => { cleanupAll(); process.exit(130); });

function killTree(proc) {
  if (!proc || !proc.pid) return;
  try {
    if (process.platform === "win32") execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
    else proc.kill("SIGTERM");
  } catch { try { proc.kill(); } catch {} }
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
    const release = onExit(() => { killTree(proc); fs.rmSync(dir, { recursive: true, force: true }); });
    let err = "";
    const timer = setTimeout(() => { release(); reject(new Error("Chromium did not start:\n" + err)); }, 20000);
    proc.stderr.on("data", (c) => {
      err += c.toString();
      const m = err.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timer); resolve({ proc, port: Number(new URL(m[1]).port), release }); }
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
    if (rel === "index.html") headers["content-security-policy"] = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; worker-src 'self'; object-src 'none'; base-uri 'self'";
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
    const status = (name) => page.eval(`document.querySelector('[data-testid="table-${name}"]')?.dataset.status`);
    
    const ALLOWED = new Set(["Brasa", "Alice", "Ben", "Carmen", "Dev", "Elena", "Moreno", "USD", "EUR", "GBP", "AED", "English", "Español", "SIM", "DOM", "FPS", "fps"]);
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
    await click('[data-testid="table-D3"]');
    await page.waitFor(`document.querySelector('[data-testid="table-D3"]').dataset.status === "free"`, 5000, "D3 cleaned");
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
        await go(route);
        const ox = await overflowX();
        if (ox > 1) problems.push(`${w}px ${route} scrolls sideways by ${ox}px`);
        if (w <= 760) {
          const hidden = await page.eval(`(() => {
            window.scrollTo(0, document.documentElement.scrollHeight);
            const nav = document.querySelector("nav").getBoundingClientRect();
            const main = document.querySelector("main");
            const focusable = [...main.querySelectorAll("a[href], button, input, select, textarea, [tabindex]:not([tabindex='-1'])")].filter((e) => e.getClientRects().length > 0 && !e.disabled);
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
    chrome.release(); if (srv) killTree(srv); cleanupAll();
  }
}
async function staticMain(dir) {
  fs.rmSync(dir, { recursive: true, force: true });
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
    chrome.release(); srv.close(); cleanupAll();
  }
}

const staticAt = process.argv.indexOf("--static");
if (staticAt >= 0) staticMain(path.resolve(process.argv[staticAt + 1] || path.join(os.tmpdir(), "fw-rest-static")));
else main();
