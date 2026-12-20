#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import crypto from "node:crypto";
import zlib from "node:zlib";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const RESULTS_PATH = path.join(__dirname, "results-hydration.json");
const MEASURED_RUNS = 5;
const KEYSTROKE_TEXT = "platform runtime security v1.0"; // 30 keystrokes

function shortSHA256(buf) {
  return crypto.createHash("sha256").update(buf).digest("hex").slice(0, 12);
}

function sriSHA384(buf) {
  return "sha384-" + crypto.createHash("sha384").update(buf).digest("base64");
}

function writeAndGzip(filePath, data) {
  fs.writeFileSync(filePath, data);
  const gz = zlib.gzipSync(data, { level: zlib.constants.Z_BEST_COMPRESSION });
  fs.writeFileSync(filePath + ".gz", gz);
  return gz.length;
}

function readWasmExec() {
  const goRoot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
  for (const rel of [path.join("lib", "wasm", "wasm_exec.js"), path.join("misc", "wasm", "wasm_exec.js")]) {
    const p = path.join(goRoot, rel);
    if (fs.existsSync(p)) return fs.readFileSync(p);
  }
  throw new Error(`wasm_exec.js not found under GOROOT ${goRoot}`);
}

function loaderJS() {
  return `(() => {
  "use strict";
  const meta = (n) => (document.querySelector('meta[name="' + n + '"]') || {}).content || "";
  const preload = document.querySelector('link[rel="preload"][as="fetch"][href*="/_fw/assets/"]');
  const wasmURL = meta("fw-wasm") || (preload ? preload.getAttribute("href") : "");
  const wasmSRI = meta("fw-wasm-sri");

  const sriAlgs = { sha256: "SHA-256", sha384: "SHA-384", sha512: "SHA-512" };
  async function verifySRI(buf, sri) {
    const toks = [];
    String(sri).split(/\\s+/).forEach((t) => {
      const m = /^(sha256|sha384|sha512)-([^?\\s]+)/.exec(t);
      if (m) toks.push({ alg: m[1], b64: m[2].replace(/-/g, "+").replace(/_/g, "/").replace(/=+$/, "") });
    });
    if (!toks.length) return true;
    let best = toks[0].alg;
    toks.forEach((t) => { if (t.alg > best) best = t.alg; });
    const d = new Uint8Array(await crypto.subtle.digest(sriAlgs[best], buf));
    let s = "";
    for (let i = 0; i < d.length; i++) s += String.fromCharCode(d[i]);
    const got = btoa(s).replace(/=+$/, "");
    return toks.some((t) => t.alg === best && t.b64 === got);
  }

  async function boot() {
    if (!wasmURL) return;
    window.__FW_WASM_BOOT_START_MS__ = performance.now();
    window.__FW_SSR_SNAPSHOT__ = {
      table: document.getElementById("data-table"),
      firstRow: document.querySelector("#data-table tbody tr"),
      lastRow: document.querySelector("#data-table tbody tr:last-child"),
      input: document.getElementById("filter-input"),
      rowCount: document.querySelectorAll("#data-table tbody tr").length,
      hasSSRRoot: !!document.querySelector('[data-fw-root="app"]')
    };

    const go = new Go();
    // Mirrors the framework loader: fetch without integrity so Firefox reuses
    // the preload, then verify the digest here.
    const canVerify = wasmSRI && typeof crypto !== "undefined" && crypto.subtle && typeof crypto.subtle.digest === "function";
    const fetchOpts = wasmSRI && !canVerify ? { integrity: wasmSRI, credentials: "same-origin" } : { credentials: "same-origin" };
    let mod;
    if (WebAssembly.compileStreaming && !wasmSRI) {
      mod = await WebAssembly.compileStreaming(fetch(wasmURL, fetchOpts));
    } else {
      const resp = await fetch(wasmURL, fetchOpts);
      const buf = await resp.arrayBuffer();
      if (canVerify && !(await verifySRI(buf, wasmSRI))) {
        throw new TypeError("Failed to find a valid digest in the 'integrity' attribute for resource '" + wasmURL + "' with computed SHA digest");
      }
      mod = await WebAssembly.compile(buf);
    }
    const inst = await WebAssembly.instantiate(mod, go.importObject);
    window.__FW_WASM_RUN_START_MS__ = performance.now();
    await go.run(inst);
  }

  boot();
})();
`;
}

function buildTempDist() {
  const distDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-hydrate-dist-"));
  const rawWasmPath = path.join(distDir, "app.raw.wasm");
  execFileSync(
    "go",
    ["build", "-tags", "production", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", rawWasmPath, "./bench/hydration/client"],
    {
      cwd: REPO_ROOT,
      stdio: "inherit",
      env: { ...process.env, GOOS: "js", GOARCH: "wasm" }
    }
  );
  const wasmBytes = fs.readFileSync(rawWasmPath);
  fs.rmSync(rawWasmPath, { force: true });

  const wasmName = `app.${shortSHA256(wasmBytes)}.wasm`;
  const wasmGzipBytes = writeAndGzip(path.join(distDir, wasmName), wasmBytes);

  const wasmExecBytes = readWasmExec();
  const wasmExecName = `wasm_exec.${shortSHA256(wasmExecBytes)}.js`;
  writeAndGzip(path.join(distDir, wasmExecName), wasmExecBytes);

  const loaderBytes = Buffer.from(loaderJS(), "utf8");
  const loaderName = `loader.${shortSHA256(loaderBytes)}.js`;
  writeAndGzip(path.join(distDir, loaderName), loaderBytes);

  const manifest = {
    schemaVersion: 1,
    buildHash: "hydrate-bench-v1",
    assets: {
      wasm: wasmName,
      wasmExec: wasmExecName,
      loader: loaderName
    },
    sri: {
      [wasmName]: sriSHA384(wasmBytes),
      [wasmExecName]: sriSHA384(wasmExecBytes),
      [loaderName]: sriSHA384(loaderBytes)
    }
  };
  fs.writeFileSync(path.join(distDir, "fw-manifest.json"), JSON.stringify(manifest, null, 2) + "\n");

  return {
    distDir,
    wasmName,
    wasmRawBytes: wasmBytes.length,
    wasmGzipBytes
  };
}

function findPlaywrightChromium(cacheDir) {
  if (!cacheDir || !fs.existsSync(cacheDir)) return null;
  const entries = fs
    .readdirSync(cacheDir)
    .filter((d) => d.startsWith("chromium-") || d.startsWith("chromium_headless_shell-"))
    .sort()
    .reverse();
  for (const dir of entries) {
    const base = path.join(cacheDir, dir);
    const subpaths =
      process.platform === "win32"
        ? [
            path.join("chrome-win64", "chrome.exe"),
            path.join("chrome-win", "chrome.exe"),
            path.join("chrome-headless-shell-win64", "chrome-headless-shell.exe")
          ]
        : process.platform === "darwin"
          ? [
              path.join("chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
              path.join("chrome-mac-x64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing")
            ]
          : [
              path.join("chrome-linux64", "chrome"),
              path.join("chrome-linux", "chrome"),
              path.join("chrome-headless-shell-linux64", "chrome-headless-shell")
            ];
    for (const sub of subpaths) {
      const full = path.join(base, sub);
      if (fs.existsSync(full)) return full;
    }
  }
  return null;
}

function findChromiumBinary() {
  if (process.env.FW_CHROME_BIN && fs.existsSync(process.env.FW_CHROME_BIN)) {
    return process.env.FW_CHROME_BIN;
  }
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const pwFound =
    findPlaywrightChromium(path.join(localAppData, "ms-playwright")) ||
    findPlaywrightChromium(path.join(os.homedir(), ".cache", "ms-playwright")) ||
    findPlaywrightChromium(path.join(os.homedir(), "Library", "Caches", "ms-playwright"));
  if (pwFound) return pwFound;

  const candidates =
    process.platform === "win32"
      ? [
          "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
        ]
      : process.platform === "darwin"
        ? [
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Chromium.app/Contents/MacOS/Chromium"
          ]
        : ["/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable.");
}

function startHydrationServer(distDir) {
  return new Promise((resolve, reject) => {
    const proc = spawn("go", ["run", "./bench/hydration/server", "-dist", distDir, "-addr", "127.0.0.1:0"], {
      cwd: REPO_ROOT,
      stdio: ["ignore", "pipe", "pipe"]
    });
    let stdout = "";
    let stderr = "";
    let settled = false;
    const fail = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      killProcessTree(proc);
      reject(err);
    };
    const timer = setTimeout(() => {
      fail(new Error(`Timed out waiting for hydration server. stderr:\n${stderr}`));
    }, 30000);

    proc.stdout.on("data", (chunk) => {
      stdout += chunk.toString();
      const m = stdout.match(/HYDRATION_SERVER_LISTENING=(http:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        resolve({ proc, baseUrl: m[1] });
      }
    });
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
    });
    proc.on("error", (err) => {
      fail(new Error(`Hydration server spawn error: ${err.message}. stderr:\n${stderr}`));
    });
    proc.on("exit", (code) => {
      fail(new Error(`Hydration server exited early (${code}). stderr:\n${stderr}`));
    });
  });
}

function killProcessTree(proc) {
  if (!proc || proc.killed || !proc.pid) return;
  try {
    if (process.platform === "win32") {
      execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
    } else {
      proc.kill("SIGTERM");
    }
  } catch {
    try {
      proc.kill();
    } catch {}
  }
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-hydrate-chrome-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      ...(process.platform === "linux" ? ["--no-sandbox", "--disable-dev-shm-usage"] : []),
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

    const proc = spawn(binaryPath, args, { stdio: ["ignore", "pipe", "pipe"] });
    let stderr = "";
    let settled = false;
    const fail = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      killProcessTree(proc);
      try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
      reject(err);
    };
    const timer = setTimeout(() => {
      fail(new Error(`Timed out waiting for Chromium DevTools port. stderr:\n${stderr}`));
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
    proc.on("error", (err) => {
      fail(new Error(`Chromium spawn error: ${err.message}. stderr:\n${stderr}`));
    });
    proc.on("exit", (code) => {
      fail(new Error(`Chromium exited early with code ${code}. stderr:\n${stderr}`));
    });
  });
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.events = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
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
      } else if (msg.method) {
        const listeners = this.events.get(msg.method);
        if (listeners) {
          for (const fn of listeners) fn(msg.params);
        }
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
      await new Promise((r) => setTimeout(r, 25));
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
    const res = await fetch(`http://127.0.0.1:${debugPort}/json/list`);
    const targets = await res.json();
    pageTarget = targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (pageTarget) break;
    await new Promise((r) => setTimeout(r, 100));
  }
  if (!pageTarget) {
    const res = await fetch(`http://127.0.0.1:${debugPort}/json/new?about:blank`, { method: "PUT" });
    if (res.ok) pageTarget = await res.json();
  }
  if (!pageTarget || !pageTarget.webSocketDebuggerUrl) {
    throw new Error(`No page target found on CDP port ${debugPort}`);
  }
  const client = new CDPClient(pageTarget.webSocketDebuggerUrl);
  await client.send("Page.enable");
  await client.send("Runtime.enable");
  await client.send("Page.addScriptToEvaluateOnNewDocument", {
    source: `
      window.__fwCSPViolations = [];
      document.addEventListener("securitypolicyviolation", (e) => {
        window.__fwCSPViolations.push({
          violatedDirective: e.violatedDirective,
          effectiveDirective: e.effectiveDirective,
          blockedURI: e.blockedURI
        });
      });
    `
  });
  return client;
}

async function navigateAndWaitLoad(cdp, url) {
  const loadPromise = new Promise((resolve) => {
    const handler = () => {
      cdp.off("Page.loadEventFired", handler);
      resolve();
    };
    cdp.on("Page.loadEventFired", handler);
  });
  await cdp.send("Page.navigate", { url });
  await loadPromise;
}

function assert(cond, msg) {
  if (!cond) throw new Error(`Assertion failed: ${msg}`);
}

function percentile(values, p) {
  const sorted = [...values].sort((a, b) => a - b);
  if (sorted.length === 0) return 0;
  const idx = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[idx];
}

function summarize(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const sum = sorted.reduce((acc, v) => acc + v, 0);
  const mid = Math.floor(sorted.length / 2);
  const median = sorted.length % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
  return {
    count: sorted.length,
    minMs: round3(sorted[0]),
    p50Ms: round3(median),
    meanMs: round3(sum / sorted.length),
    p95Ms: round3(percentile(sorted, 95)),
    maxMs: round3(sorted[sorted.length - 1]),
    samplesMs: values.map(round3)
  };
}

function round3(n) {
  return Math.round(n * 1000) / 1000;
}

async function measureHydrationOnce(cdp, baseUrl, rows, pageErrors, consoleWarnings) {
  pageErrors.length = 0;
  consoleWarnings.length = 0;
  await navigateAndWaitLoad(cdp, "about:blank");
  await navigateAndWaitLoad(cdp, `${baseUrl}/hydrate?rows=${rows}`);
  await cdp.waitFor(`document.body?.dataset?.hydrated === "true"`, 20000);

  const info = await cdp.evalAsync(`(() => {
    const snap = window.__FW_SSR_SNAPSHOT__ || {};
    const table = document.getElementById("data-table");
    const firstRow = document.querySelector("#data-table tbody tr");
    const lastRow = document.querySelector("#data-table tbody tr:last-child");
    const input = document.getElementById("filter-input");
    const liveRowCount = document.querySelectorAll("#data-table tbody tr").length;
    return {
      hydrated: document.body.dataset.hydrated === "true",
      hasSSRRoot: snap.hasSSRRoot === true,
      ssrRowCount: snap.rowCount || 0,
      liveRowCount,
      sameTable: snap.table === table && !!table,
      sameFirstRow: snap.firstRow === firstRow && !!firstRow,
      sameLastRow: snap.lastRow === lastRow && !!lastRow,
      sameInput: snap.input === input && !!input,
      wasmBootStartMs: window.__FW_WASM_BOOT_START_MS__,
      wasmRunStartMs: window.__FW_WASM_RUN_START_MS__,
      mountStartMs: window.__FW_MOUNT_START_MS__,
      hydrateDoneMs: window.__FW_HYDRATE_DONE_MS__,
      hydrateErrors: window.__FW_HYDRATE_ERRORS__ || [],
      cspViolations: window.__fwCSPViolations || []
    };
  })()`);

  assert(info.hydrated, `rows=${rows}: body.dataset.hydrated was not true`);
  assert(info.hasSSRRoot, `rows=${rows}: missing data-fw-root="app" on SSR HTML`);
  assert(info.ssrRowCount === rows, `rows=${rows}: SSR row count=${info.ssrRowCount}`);
  assert(info.liveRowCount === rows, `rows=${rows}: live row count=${info.liveRowCount}`);
  assert(info.sameTable && info.sameFirstRow && info.sameLastRow && info.sameInput, `rows=${rows}: DOM identity lost during hydration (CSR fallback detected!)`);
  assert(info.hydrateErrors.length === 0, `rows=${rows}: hydration errors: ${JSON.stringify(info.hydrateErrors)}`);
  assert(info.cspViolations.length === 0, `rows=${rows}: CSP violations: ${JSON.stringify(info.cspViolations)}`);
  assert(pageErrors.length === 0, `rows=${rows}: page errors: ${pageErrors.join(" | ")}`);
  assert(consoleWarnings.length === 0, `rows=${rows}: console warnings: ${consoleWarnings.join(" | ")}`);
  assert(
    typeof info.wasmBootStartMs === "number" &&
      typeof info.wasmRunStartMs === "number" &&
      typeof info.mountStartMs === "number" &&
      typeof info.hydrateDoneMs === "number",
    `rows=${rows}: missing wasm/mount/hydrate timestamps`
  );

  return {
    hydrateMs: info.hydrateDoneMs - info.mountStartMs,
    wasmRunToHydrateMs: info.hydrateDoneMs - info.wasmRunStartMs,
    wasmBootToHydrateMs: info.hydrateDoneMs - info.wasmBootStartMs
  };
}

async function measureKeystrokeRound(cdp, text) {
  return await cdp.evalAsync(`(() => {
    const inp = document.getElementById("filter-input");
    const echo = document.getElementById("filter-echo");
    const lenEl = document.getElementById("filter-len");
    const keyEl = document.getElementById("keystroke-count");
    const summary = document.getElementById("filter-summary");
    if (!inp || !echo || !lenEl || !keyEl || !summary) {
      throw new Error("Missing filter input or bound summary elements");
    }

    // Reset input to empty before measuring sequence
    inp.value = "";
    inp.dispatchEvent(new Event("input", { bubbles: true }));
    const startKeys = Number(keyEl.textContent || "0");
    let expectedKeys = startKeys;
    const text = ${JSON.stringify(text)};
    const samples = [];

    for (let i = 0; i < text.length; i++) {
      const nextVal = text.slice(0, i + 1);
      expectedKeys++;
      const t0 = performance.now();
      inp.value = nextVal;
      inp.dispatchEvent(new Event("input", { bubbles: true }));
      void summary.offsetHeight;
      const dt = performance.now() - t0;

      if (echo.textContent !== nextVal) {
        throw new Error("filter-echo mismatch on step " + i + ": got=" + JSON.stringify(echo.textContent) + " want=" + JSON.stringify(nextVal));
      }
      if (lenEl.textContent !== String(nextVal.length)) {
        throw new Error("filter-len mismatch on step " + i + ": got=" + lenEl.textContent + " want=" + nextVal.length);
      }
      if (keyEl.textContent !== String(expectedKeys)) {
        throw new Error("keystroke-count mismatch on step " + i + ": got=" + keyEl.textContent + " want=" + expectedKeys);
      }
      if (!summary.textContent.includes("query=" + nextVal + " ")) {
        throw new Error("filter-summary mismatch on step " + i + ": " + summary.textContent);
      }
      samples.push(dt);
    }
    return { samples, finalSummary: summary.textContent };
  })()`);
}

function padRight(s, n) {
  return String(s).padEnd(n, " ");
}

function padLeft(s, n) {
  return String(s).padStart(n, " ");
}

async function main() {
  const goVersion = execFileSync("go", ["version"], { encoding: "utf8" }).trim();
  console.log("Building bench/hydration/client to temporary dist directory...");
  const dist = buildTempDist();
  console.log(`Built ${dist.wasmName} (${(dist.wasmRawBytes / 1024).toFixed(1)} KiB raw, ${(dist.wasmGzipBytes / 1024).toFixed(1)} KiB gzip)`);

  let serverProc = null;
  let chrome = null;
  let cdp = null;
  const pageErrors = [];
  const consoleWarnings = [];

  try {
    const srv = await startHydrationServer(dist.distDir);
    serverProc = srv.proc;
    const baseUrl = srv.baseUrl;
    console.log(`Hydration server listening at ${baseUrl}`);

    const binaryPath = findChromiumBinary();
    console.log(`Using Chromium: ${binaryPath}`);
    chrome = await launchChromium(binaryPath);
    cdp = await connectPageCDP(chrome.port);

    cdp.on("Runtime.exceptionThrown", (params) => {
      const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown";
      pageErrors.push(desc);
    });
    cdp.on("Runtime.consoleAPICalled", (params) => {
      const text = params.args.map((a) => a.value ?? a.description).join(" ");
      if (params.type === "error") pageErrors.push(text);
      if (params.type === "warning" || params.type === "warn") consoleWarnings.push(text);
    });

    // 1. Hydrate 100 rows (1 warmup + 5 measured runs)
    await measureHydrationOnce(cdp, baseUrl, 100, pageErrors, consoleWarnings);
    const h100Mount = [];
    const h100Boot = [];
    for (let i = 0; i < MEASURED_RUNS; i++) {
      const r = await measureHydrationOnce(cdp, baseUrl, 100, pageErrors, consoleWarnings);
      h100Mount.push(r.hydrateMs);
      h100Boot.push(r.wasmBootToHydrateMs);
    }

    // 2. Hydrate 1,000 rows (1 warmup + 5 measured runs)
    await measureHydrationOnce(cdp, baseUrl, 1000, pageErrors, consoleWarnings);
    const h1000Mount = [];
    const h1000Boot = [];
    for (let i = 0; i < MEASURED_RUNS; i++) {
      const r = await measureHydrationOnce(cdp, baseUrl, 1000, pageErrors, consoleWarnings);
      h1000Mount.push(r.hydrateMs);
      h1000Boot.push(r.wasmBootToHydrateMs);
    }

    // 3. Keystroke (oninput) latency on hydrated 100-row page (1 warmup + 5 rounds x 30 keystrokes)
    await measureHydrationOnce(cdp, baseUrl, 100, pageErrors, consoleWarnings);
    await measureKeystrokeRound(cdp, KEYSTROKE_TEXT.slice(0, 10));

    const allKeystrokeSamples = [];
    const perRunKeystrokeP50 = [];
    const perRunKeystrokeP95 = [];
    let lastSummary = "";
    for (let r = 0; r < MEASURED_RUNS; r++) {
      const res = await measureKeystrokeRound(cdp, KEYSTROKE_TEXT);
      allKeystrokeSamples.push(...res.samples);
      perRunKeystrokeP50.push(round3(percentile(res.samples, 50)));
      perRunKeystrokeP95.push(round3(percentile(res.samples, 95)));
      lastSummary = res.finalSummary;
    }
    assert(pageErrors.length === 0, `keystroke page errors: ${pageErrors.join(" | ")}`);
    assert(consoleWarnings.length === 0, `keystroke console warnings: ${consoleWarnings.join(" | ")}`);

    const hydrate100Summary = summarize(h100Mount);
    const hydrate100BootSummary = summarize(h100Boot);
    const hydrate1000Summary = summarize(h1000Mount);
    const hydrate1000BootSummary = summarize(h1000Boot);
    const keystrokeSummary = summarize(allKeystrokeSamples);

    const report = {
      timestamp: new Date().toISOString(),
      platform: process.platform,
      arch: process.arch,
      goVersion,
      nodeVersion: process.version,
      chromiumBinary: path.basename(binaryPath),
      wasmRawBytes: dist.wasmRawBytes,
      wasmGzipBytes: dist.wasmGzipBytes,
      measuredRuns: MEASURED_RUNS,
      keystrokesPerRun: KEYSTROKE_TEXT.length,
      parityVerified: {
        domIdentityPreserved: true,
        hydrationFallbackWarnings: 0,
        cspViolations: 0,
        pageErrors: 0,
        lastKeystrokeSummary: lastSummary
      },
      metrics: {
        hydrate100RowsMs: hydrate100Summary,
        hydrate100RowsBootToDoneMs: hydrate100BootSummary,
        hydrate1000RowsMs: hydrate1000Summary,
        hydrate1000RowsBootToDoneMs: hydrate1000BootSummary,
        keystrokeOnInputMs: {
          ...keystrokeSummary,
          perRunP50Ms: perRunKeystrokeP50,
          perRunP95Ms: perRunKeystrokeP95
        }
      }
    };

    fs.writeFileSync(RESULTS_PATH, JSON.stringify(report, null, 2) + "\n");

    const rowsOut = [
      ["Hydration 100 rows (mount->done)", `${hydrate100Summary.p50Ms.toFixed(3)} ms`, `${hydrate100Summary.p95Ms.toFixed(3)} ms`, `${hydrate100Summary.minMs.toFixed(3)} ms`, `${hydrate100Summary.maxMs.toFixed(3)} ms`, `${MEASURED_RUNS} runs`],
      ["Hydration 100 rows (boot->done)", `${hydrate100BootSummary.p50Ms.toFixed(3)} ms`, `${hydrate100BootSummary.p95Ms.toFixed(3)} ms`, `${hydrate100BootSummary.minMs.toFixed(3)} ms`, `${hydrate100BootSummary.maxMs.toFixed(3)} ms`, `${MEASURED_RUNS} runs`],
      ["Hydration 1,000 rows (mount->done)", `${hydrate1000Summary.p50Ms.toFixed(3)} ms`, `${hydrate1000Summary.p95Ms.toFixed(3)} ms`, `${hydrate1000Summary.minMs.toFixed(3)} ms`, `${hydrate1000Summary.maxMs.toFixed(3)} ms`, `${MEASURED_RUNS} runs`],
      ["Hydration 1,000 rows (boot->done)", `${hydrate1000BootSummary.p50Ms.toFixed(3)} ms`, `${hydrate1000BootSummary.p95Ms.toFixed(3)} ms`, `${hydrate1000BootSummary.minMs.toFixed(3)} ms`, `${hydrate1000BootSummary.maxMs.toFixed(3)} ms`, `${MEASURED_RUNS} runs`],
      ["Keystroke oninput (30 keys/run)", `${keystrokeSummary.p50Ms.toFixed(3)} ms`, `${keystrokeSummary.p95Ms.toFixed(3)} ms`, `${keystrokeSummary.minMs.toFixed(3)} ms`, `${keystrokeSummary.maxMs.toFixed(3)} ms`, `${allKeystrokeSamples.length} keys`]
    ];

    console.log("\n=== Chromium Hydration & Keystroke Latency Results ===");
    console.log(
      `${padRight("Benchmark", 36)} ${padLeft("p50", 11)} ${padLeft("p95", 11)} ${padLeft("min", 11)} ${padLeft("max", 11)}  ${padRight("Samples", 10)}`
    );
    console.log("-".repeat(94));
    for (const r of rowsOut) {
      console.log(
        `${padRight(r[0], 36)} ${padLeft(r[1], 11)} ${padLeft(r[2], 11)} ${padLeft(r[3], 11)} ${padLeft(r[4], 11)}  ${padRight(r[5], 10)}`
      );
    }
    console.log("\nDOM parity: PASS (0 fallback warnings, 0 CSP violations, 0 page errors, node identity preserved)");
    console.log(`Saved results to ${path.relative(REPO_ROOT, RESULTS_PATH)}`);
  } finally {
    if (cdp) {
      try { cdp.close(); } catch {}
    }
    if (chrome) {
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
    if (serverProc) {
      killProcessTree(serverProc);
    }
    try { fs.rmSync(dist.distDir, { recursive: true, force: true }); } catch {}
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
