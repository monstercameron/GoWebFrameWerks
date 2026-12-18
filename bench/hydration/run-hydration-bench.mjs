#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import crypto from "node:crypto";
import zlib from "node:zlib";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const DEFAULT_OUT_PATH = path.join(__dirname, "results-hydration-bench.json");

// Chrome DevTools "Slow 4G" network throttling preset (1.6 Mbps down, 750 kbps up, 150 ms RTT)
// paired with 4x CPU slowdown for mid-range mobile startup benchmarking (PERF-5).
const MOBILE_THROTTLE_PROFILE = {
  name: "mid-range-mobile-slow-4g",
  cpuSlowdownRate: 4,
  network: {
    offline: false,
    latency: 150,
    downloadThroughput: Math.floor((1.6 * 1024 * 1024) / 8),
    uploadThroughput: Math.floor((750 * 1024) / 8),
    connectionType: "cellular4g"
  }
};

const DESKTOP_PROFILE = {
  name: "desktop-unthrottled",
  cpuSlowdownRate: 1,
  network: {
    offline: false,
    latency: 0,
    downloadThroughput: -1,
    uploadThroughput: -1,
    connectionType: "ethernet"
  }
};

const INIT_OBSERVERS_SCRIPT = `
  window.__fwCSPViolations = [];
  document.addEventListener("securitypolicyviolation", (e) => {
    window.__fwCSPViolations.push({
      violatedDirective: e.violatedDirective,
      effectiveDirective: e.effectiveDirective,
      blockedURI: e.blockedURI
    });
  });

  window.__FW_CLS__ = 0;
  window.__FW_CLS_ENTRIES__ = [];
  try {
    if (typeof PerformanceObserver !== "undefined") {
      const po = new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          if (!entry.hadRecentInput) {
            window.__FW_CLS__ += entry.value;
            window.__FW_CLS_ENTRIES__.push({
              value: entry.value,
              startTime: entry.startTime
            });
          }
        }
      });
      po.observe({ type: "layout-shift", buffered: true });
      window.__FW_CLS_OBSERVER__ = po;
    }
  } catch {}
`;

function parseArgs(argv) {
  const opts = {
    runs: 3,
    mobileRuns: 2,
    rows: 100,
    cycles: 100,
    engine: "auto",
    outPath: DEFAULT_OUT_PATH
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg.startsWith("--runs=")) {
      opts.runs = Math.max(1, Number.parseInt(arg.slice("--runs=".length), 10) || 3);
    } else if (arg.startsWith("--mobile-runs=")) {
      opts.mobileRuns = Math.max(1, Number.parseInt(arg.slice("--mobile-runs=".length), 10) || 2);
    } else if (arg.startsWith("--rows=")) {
      opts.rows = Math.max(10, Number.parseInt(arg.slice("--rows=".length), 10) || 100);
    } else if (arg.startsWith("--cycles=")) {
      opts.cycles = Math.max(1, Number.parseInt(arg.slice("--cycles=".length), 10) || 100);
    } else if (arg.startsWith("--engine=")) {
      opts.engine = arg.slice("--engine=".length).trim().toLowerCase();
    } else if (arg.startsWith("--out=")) {
      opts.outPath = path.resolve(REPO_ROOT, arg.slice("--out=".length));
    } else if (arg === "-h" || arg === "--help") {
      console.log(
        "Usage: node bench/hydration/run-hydration-bench.mjs [--runs=3] [--mobile-runs=2] [--rows=100] [--cycles=100] [--engine=auto|playwright|cdp] [--out=path]"
      );
      process.exit(0);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }
  return opts;
}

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

function instrumentedLoaderJS() {
  return `(() => {
  "use strict";
  const meta = (n) => (document.querySelector('meta[name="' + n + '"]') || {}).content || "";
  const preload = document.querySelector('link[rel="preload"][as="fetch"][href*="/_fw/assets/"]');
  const wasmURL = meta("fw-wasm") || (preload ? preload.getAttribute("href") : "");

  async function boot() {
    if (!wasmURL) return;
    const timing = {
      wasmURL,
      usedCompileStreaming: false,
      bootStartMs: performance.now(),
      fetchStartMs: 0,
      compileStartMs: 0,
      compileEndMs: 0,
      instantiateStartMs: 0,
      instantiateEndMs: 0,
      goRunStartMs: 0
    };
    window.__FW_STARTUP_TIMING__ = timing;
    window.__FW_WASM_BOOT_START_MS__ = timing.bootStartMs;
    window.__FW_SSR_SNAPSHOT__ = {
      table: document.getElementById("data-table"),
      firstRow: document.querySelector("#data-table tbody tr"),
      lastRow: document.querySelector("#data-table tbody tr:last-child"),
      input: document.getElementById("filter-input"),
      rowCount: document.querySelectorAll("#data-table tbody tr").length,
      hasSSRRoot: !!document.querySelector('[data-fw-root="app"]')
    };

    const go = new Go();
    const fetchOpts = { credentials: "same-origin" };
    timing.fetchStartMs = performance.now();
    timing.compileStartMs = timing.fetchStartMs;
    let mod;
    if (typeof WebAssembly.compileStreaming === "function") {
      timing.usedCompileStreaming = true;
      mod = await WebAssembly.compileStreaming(fetch(wasmURL, fetchOpts));
    } else {
      const resp = await fetch(wasmURL, fetchOpts);
      mod = await WebAssembly.compile(await resp.arrayBuffer());
    }
    timing.compileEndMs = performance.now();

    timing.instantiateStartMs = performance.now();
    const inst = await WebAssembly.instantiate(mod, go.importObject);
    timing.instantiateEndMs = performance.now();

    timing.goRunStartMs = performance.now();
    window.__FW_WASM_RUN_START_MS__ = timing.goRunStartMs;
    await go.run(inst);
  }

  boot();
})();
`;
}

function buildTempDist() {
  const distDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-hydrate-bench-dist-"));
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

  const loaderBytes = Buffer.from(instrumentedLoaderJS(), "utf8");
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
    proc.on("error", (err) => fail(new Error(`Hydration server spawn error: ${err.message}. stderr:\n${stderr}`)));
    proc.on("exit", (code) => fail(new Error(`Hydration server exited early (${code}). stderr:\n${stderr}`)));
  });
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

async function tryLoadPlaywright() {
  const pkgNames = ["playwright", "playwright-core"];
  for (const name of pkgNames) {
    try {
      const mod = await import(name);
      return mod.default || mod;
    } catch {}
  }

  const candidateNodeModules = [
    path.join(REPO_ROOT, "bench", "e2e", "node_modules"),
    ...(process.env.NODE_PATH || "")
      .split(path.delimiter)
      .map((s) => s.trim())
      .filter(Boolean)
  ];
  for (const dir of candidateNodeModules) {
    for (const name of pkgNames) {
      for (const entry of ["index.mjs", "index.js"]) {
        const file = path.join(dir, name, entry);
        if (fs.existsSync(file)) {
          const mod = await import(pathToFileURL(file).href);
          return mod.default || mod;
        }
      }
    }
  }
  return null;
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-hydrate-bench-chrome-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      ...(process.platform === "linux" ? ["--no-sandbox", "--disable-dev-shm-usage"] : []),
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      "--enable-precise-memory-info",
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
    proc.on("error", (err) => fail(new Error(`Chromium spawn error: ${err.message}. stderr:\n${stderr}`)));
    proc.on("exit", (code) => fail(new Error(`Chromium exited early with code ${code}. stderr:\n${stderr}`)));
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

  async waitFor(fnExpr, timeoutMs = 60000) {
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

async function createPlaywrightDriver() {
  const pw = await tryLoadPlaywright();
  if (!pw || !pw.chromium) {
    throw new Error("Playwright chromium not available");
  }
  const args = ["--enable-precise-memory-info"];
  if (process.platform === "linux") {
    args.push("--no-sandbox", "--disable-dev-shm-usage");
  }
  const browser = await pw.chromium.launch({ headless: true, args });
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
  await context.addInitScript(INIT_OBSERVERS_SCRIPT);
  const page = await context.newPage();
  const cdpSession = await context.newCDPSession(page);
  await cdpSession.send("Network.enable");
  await cdpSession.send("Performance.enable");
  try {
    await cdpSession.send("HeapProfiler.enable");
  } catch {}

  const pageErrors = [];
  const consoleWarnings = [];
  page.on("pageerror", (err) => pageErrors.push(err?.message || String(err)));
  page.on("console", (msg) => {
    if (msg.type() === "error") pageErrors.push(msg.text());
    if (msg.type() === "warning" || msg.type() === "warn") consoleWarnings.push(msg.text());
  });

  return {
    engineName: "playwright",
    browserLabel: `playwright-chromium (${browser.version()})`,
    pageErrors,
    consoleWarnings,
    async cdpSend(method, params = {}) {
      return await cdpSession.send(method, params);
    },
    async navigate(url) {
      await page.goto(url, { waitUntil: "load", timeout: 60000 });
    },
    async evalAsync(expr) {
      return await page.evaluate(expr);
    },
    async waitFor(expr, timeoutMs = 60000) {
      const deadline = Date.now() + timeoutMs;
      while (Date.now() < deadline) {
        try {
          const val = await page.evaluate(expr);
          if (val) return val;
        } catch {}
        await new Promise((r) => setTimeout(r, 25));
      }
      throw new Error(`Timed out after ${timeoutMs}ms waiting for: ${expr}`);
    },
    async close() {
      try { await context.close(); } catch {}
      try { await browser.close(); } catch {}
    }
  };
}

async function createCDPDriver() {
  const binaryPath = findChromiumBinary();
  const chrome = await launchChromium(binaryPath);
  let cdp;
  try {
    let pageTarget = null;
    for (let i = 0; i < 20; i++) {
      const res = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
      const targets = await res.json();
      pageTarget = targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
      if (pageTarget) break;
      await new Promise((r) => setTimeout(r, 100));
    }
    if (!pageTarget) {
      const res = await fetch(`http://127.0.0.1:${chrome.port}/json/new?about:blank`, { method: "PUT" });
      if (res.ok) pageTarget = await res.json();
    }
    if (!pageTarget || !pageTarget.webSocketDebuggerUrl) {
      throw new Error(`No page target found on CDP port ${chrome.port}`);
    }
    cdp = new CDPClient(pageTarget.webSocketDebuggerUrl);
    await cdp.send("Page.enable");
    await cdp.send("Runtime.enable");
    await cdp.send("Network.enable");
    await cdp.send("Performance.enable");
    try {
      await cdp.send("HeapProfiler.enable");
    } catch {}
    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: 1280,
      height: 800,
      deviceScaleFactor: 1,
      mobile: false
    });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: INIT_OBSERVERS_SCRIPT });
  } catch (err) {
    killProcessTree(chrome.proc);
    try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    throw err;
  }

  const pageErrors = [];
  const consoleWarnings = [];
  cdp.on("Runtime.exceptionThrown", (params) => {
    const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown";
    pageErrors.push(desc);
  });
  cdp.on("Runtime.consoleAPICalled", (params) => {
    const text = params.args.map((a) => a.value ?? a.description).join(" ");
    if (params.type === "error") pageErrors.push(text);
    if (params.type === "warning" || params.type === "warn") consoleWarnings.push(text);
  });

  return {
    engineName: "cdp",
    browserLabel: path.basename(binaryPath),
    pageErrors,
    consoleWarnings,
    async cdpSend(method, params = {}) {
      return await cdp.send(method, params);
    },
    async navigate(url) {
      const loadPromise = new Promise((resolve) => {
        const handler = () => {
          cdp.off("Page.loadEventFired", handler);
          resolve();
        };
        cdp.on("Page.loadEventFired", handler);
      });
      await cdp.send("Page.navigate", { url });
      await loadPromise;
    },
    evalAsync(expr) {
      return cdp.evalAsync(expr);
    },
    waitFor(expr, timeoutMs = 60000) {
      return cdp.waitFor(expr, timeoutMs);
    },
    async close() {
      try { cdp.close(); } catch {}
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
  };
}

async function createDriver(engine) {
  if (engine === "playwright") {
    return await createPlaywrightDriver();
  }
  if (engine === "cdp") {
    return await createCDPDriver();
  }
  try {
    return await createPlaywrightDriver();
  } catch {
    return await createCDPDriver();
  }
}

function assert(cond, msg) {
  if (!cond) throw new Error(`Assertion failed: ${msg}`);
}

function round3(n) {
  return Math.round(n * 1000) / 1000;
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
    min: round3(sorted[0]),
    p50: round3(median),
    mean: round3(sum / sorted.length),
    p95: round3(percentile(sorted, 95)),
    max: round3(sorted[sorted.length - 1]),
    samples: values.map(round3)
  };
}

async function applyThrottleProfile(driver, profile, disableCache) {
  await driver.cdpSend("Emulation.setCPUThrottlingRate", { rate: profile.cpuSlowdownRate });
  await driver.cdpSend("Network.emulateNetworkConditions", profile.network);
  await driver.cdpSend("Network.setCacheDisabled", { cacheDisabled: Boolean(disableCache) });
}

async function measureStartupAndHydrationOnce(driver, baseUrl, rows) {
  driver.pageErrors.length = 0;
  driver.consoleWarnings.length = 0;

  await driver.navigate("about:blank");
  await driver.navigate(`${baseUrl}/hydrate?rows=${rows}`);
  await driver.waitFor(`document.body?.dataset?.hydrated === "true"`, 60000);

  // Flush 2 animation frames so LayoutShift entries post-hydration settle.
  await driver.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);

  const info = await driver.evalAsync(`(() => {
    const snap = window.__FW_SSR_SNAPSHOT__ || {};
    const timing = window.__FW_STARTUP_TIMING__ || {};
    const table = document.getElementById("data-table");
    const firstRow = document.querySelector("#data-table tbody tr");
    const lastRow = document.querySelector("#data-table tbody tr:last-child");
    const input = document.getElementById("filter-input");
    const liveRowCount = document.querySelectorAll("#data-table tbody tr").length;

    let totalDomNodes = 0;
    const tw = document.createTreeWalker(document.body, NodeFilter.SHOW_ALL);
    while (tw.nextNode()) totalDomNodes++;
    const elementCount = document.body.querySelectorAll("*").length;

    const wasmEntry = performance
      .getEntriesByType("resource")
      .find((e) => typeof e.name === "string" && e.name.includes(".wasm"));

    const navEntry = performance.getEntriesByType("navigation")[0] || null;

    return {
      hydrated: document.body.dataset.hydrated === "true",
      hasSSRRoot: snap.hasSSRRoot === true,
      ssrRowCount: snap.rowCount || 0,
      liveRowCount,
      totalDomNodes,
      elementCount,
      sameTable: snap.table === table && !!table,
      sameFirstRow: snap.firstRow === firstRow && !!firstRow,
      sameLastRow: snap.lastRow === lastRow && !!lastRow,
      sameInput: snap.input === input && !!input,
      cls: Number(window.__FW_CLS__ || 0),
      clsEntries: (window.__FW_CLS_ENTRIES__ || []).length,
      usedCompileStreaming: Boolean(timing.usedCompileStreaming),
      bootStartMs: timing.bootStartMs,
      fetchStartMs: timing.fetchStartMs,
      compileStartMs: timing.compileStartMs,
      compileEndMs: timing.compileEndMs,
      instantiateStartMs: timing.instantiateStartMs,
      instantiateEndMs: timing.instantiateEndMs,
      goRunStartMs: timing.goRunStartMs,
      mountStartMs: window.__FW_MOUNT_START_MS__,
      hydrateDoneMs: window.__FW_HYDRATE_DONE_MS__,
      wasmResource: wasmEntry
        ? {
            fetchStart: wasmEntry.fetchStart,
            responseStart: wasmEntry.responseStart,
            responseEnd: wasmEntry.responseEnd,
            duration: wasmEntry.duration,
            transferSize: wasmEntry.transferSize,
            encodedBodySize: wasmEntry.encodedBodySize,
            decodedBodySize: wasmEntry.decodedBodySize
          }
        : null,
      domContentLoadedMs: navEntry ? navEntry.domContentLoadedEventEnd : null,
      hydrateErrors: window.__FW_HYDRATE_ERRORS__ || [],
      cspViolations: window.__fwCSPViolations || []
    };
  })()`);

  assert(info.hydrated, `rows=${rows}: body.dataset.hydrated was not true`);
  assert(info.hasSSRRoot, `rows=${rows}: missing data-fw-root="app" on SSR HTML`);
  assert(info.ssrRowCount === rows, `rows=${rows}: SSR row count=${info.ssrRowCount}`);
  assert(info.liveRowCount === rows, `rows=${rows}: live row count=${info.liveRowCount}`);
  assert(
    info.sameTable && info.sameFirstRow && info.sameLastRow && info.sameInput,
    `rows=${rows}: DOM identity lost during hydration (CSR fallback detected)`
  );
  assert(info.hydrateErrors.length === 0, `rows=${rows}: hydration errors: ${JSON.stringify(info.hydrateErrors)}`);
  assert(info.cspViolations.length === 0, `rows=${rows}: CSP violations: ${JSON.stringify(info.cspViolations)}`);
  assert(driver.pageErrors.length === 0, `rows=${rows}: page errors: ${driver.pageErrors.join(" | ")}`);
  assert(driver.consoleWarnings.length === 0, `rows=${rows}: console warnings: ${driver.consoleWarnings.join(" | ")}`);

  const wasmFetchMs = info.wasmResource
    ? Math.max(0, info.wasmResource.responseEnd - info.wasmResource.fetchStart)
    : Math.max(0, info.compileEndMs - info.fetchStartMs);
  const wasmTTFBMs = info.wasmResource
    ? Math.max(0, info.wasmResource.responseStart - info.wasmResource.fetchStart)
    : 0;
  const compileStreamingWallMs = Math.max(0, info.compileEndMs - info.compileStartMs);
  const compileTailAfterFetchMs = info.wasmResource
    ? Math.max(0, info.compileEndMs - info.wasmResource.responseEnd)
    : 0;
  const instantiateMs = Math.max(0, info.instantiateEndMs - info.instantiateStartMs);
  const goInitMs = Math.max(0, info.mountStartMs - info.goRunStartMs);
  const hydrateMs = Math.max(0, info.hydrateDoneMs - info.mountStartMs);
  const bootToInteractiveMs = Math.max(0, info.hydrateDoneMs - info.bootStartMs);
  const timeToInteractiveMs = Math.max(0, info.hydrateDoneMs);

  return {
    totalDomNodes: info.totalDomNodes,
    elementCount: info.elementCount,
    cls: round3(info.cls),
    clsEntries: info.clsEntries,
    usedCompileStreaming: info.usedCompileStreaming,
    wasmTransferBytes: info.wasmResource?.transferSize ?? 0,
    wasmEncodedBytes: info.wasmResource?.encodedBodySize ?? 0,
    wasmDecodedBytes: info.wasmResource?.decodedBodySize ?? 0,
    phasesMs: {
      wasmFetchMs: round3(wasmFetchMs),
      wasmTTFBMs: round3(wasmTTFBMs),
      compileStreamingWallMs: round3(compileStreamingWallMs),
      compileTailAfterFetchMs: round3(compileTailAfterFetchMs),
      instantiateMs: round3(instantiateMs),
      goInitMs: round3(goInitMs),
      hydrateMs: round3(hydrateMs),
      bootToInteractiveMs: round3(bootToInteractiveMs),
      timeToInteractiveMs: round3(timeToInteractiveMs)
    }
  };
}

function summarizeStartupRuns(samples) {
  const phaseKeys = [
    "wasmFetchMs",
    "wasmTTFBMs",
    "compileStreamingWallMs",
    "compileTailAfterFetchMs",
    "instantiateMs",
    "goInitMs",
    "hydrateMs",
    "bootToInteractiveMs",
    "timeToInteractiveMs"
  ];
  const phases = {};
  for (const key of phaseKeys) {
    phases[key] = summarize(samples.map((s) => s.phasesMs[key]));
  }
  return {
    runs: samples.length,
    totalDomNodes: samples[0]?.totalDomNodes ?? 0,
    elementCount: samples[0]?.elementCount ?? 0,
    usedCompileStreaming: samples.every((s) => s.usedCompileStreaming),
    wasmTransferBytes: samples[0]?.wasmTransferBytes ?? 0,
    cls: summarize(samples.map((s) => s.cls)),
    phasesMs: phases
  };
}

async function settleAndGC(driver) {
  await driver.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
  try {
    await driver.cdpSend("HeapProfiler.collectGarbage");
  } catch {}
  await driver.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
}

async function captureHeapSnapshot(driver) {
  await settleAndGC(driver);
  const heapUsage = await driver.cdpSend("Runtime.getHeapUsage");
  const { metrics } = await driver.cdpSend("Performance.getMetrics");
  const perfMap = Object.create(null);
  for (const m of metrics) perfMap[m.name] = m.value;

  const pageMem = await driver.evalAsync(`(() => {
    const pm = performance.memory
      ? {
          usedJSHeapSize: performance.memory.usedJSHeapSize,
          totalJSHeapSize: performance.memory.totalJSHeapSize,
          jsHeapSizeLimit: performance.memory.jsHeapSizeLimit
        }
      : null;
    const goMem = typeof window.__FW_READ_GO_MEMSTATS__ === "function"
      ? window.__FW_READ_GO_MEMSTATS__(true)
      : null;
    let domNodes = 0;
    const tw = document.createTreeWalker(document.body, NodeFilter.SHOW_ALL);
    while (tw.nextNode()) domNodes++;
    return { performanceMemory: pm, goWasmMem: goMem, domNodes };
  })()`);

  return {
    cdpHeapUsedBytes: Math.round(heapUsage.usedSize || 0),
    cdpHeapTotalBytes: Math.round(heapUsage.totalSize || 0),
    perfJSHeapUsedBytes: Math.round(perfMap.JSHeapUsedSize || 0),
    perfNodes: Math.round(perfMap.Nodes || 0),
    perfJSEventListeners: Math.round(perfMap.JSEventListeners || 0),
    bodyDomNodes: pageMem.domNodes,
    performanceMemory: pageMem.performanceMemory,
    goWasmMem: pageMem.goWasmMem
  };
}

function diffHeapSnapshots(after, before) {
  return {
    cdpHeapUsedDeltaBytes: after.cdpHeapUsedBytes - before.cdpHeapUsedBytes,
    cdpHeapTotalDeltaBytes: after.cdpHeapTotalBytes - before.cdpHeapTotalBytes,
    perfJSHeapUsedDeltaBytes: after.perfJSHeapUsedBytes - before.perfJSHeapUsedBytes,
    perfNodesDelta: after.perfNodes - before.perfNodes,
    perfJSEventListenersDelta: after.perfJSEventListeners - before.perfJSEventListeners,
    bodyDomNodesDelta: after.bodyDomNodes - before.bodyDomNodes,
    goWasmHeapAllocDeltaBytes:
      after.goWasmMem && before.goWasmMem ? Math.round(after.goWasmMem.heapAlloc - before.goWasmMem.heapAlloc) : null,
    goWasmHeapInuseDeltaBytes:
      after.goWasmMem && before.goWasmMem ? Math.round(after.goWasmMem.heapInuse - before.goWasmMem.heapInuse) : null
  };
}

async function runMemoryBenchmark(driver, baseUrl, cycles) {
  await applyThrottleProfile(driver, DESKTOP_PROFILE, false);
  driver.pageErrors.length = 0;
  driver.consoleWarnings.length = 0;

  await driver.navigate("about:blank");
  await driver.navigate(`${baseUrl}/memory?cycles=${cycles}`);
  await driver.waitFor(`document.body?.dataset?.hydrated === "true"`, 30000);

  const baseline = await captureHeapSnapshot(driver);

  // 1. Mount subtree
  await driver.evalAsync(`document.getElementById("mem-mount-btn").click()`);
  await driver.waitFor(`document.getElementById("mem-mounted")?.textContent === "true" && !!document.getElementById("mem-subtree")`, 10000);
  const afterMount = await captureHeapSnapshot(driver);

  // 2. Unmount subtree
  await driver.evalAsync(`document.getElementById("mem-unmount-btn").click()`);
  await driver.waitFor(`document.getElementById("mem-mounted")?.textContent === "false" && !document.getElementById("mem-subtree")`, 10000);
  const afterUnmount = await captureHeapSnapshot(driver);

  // 3. Run N mount/unmount cycles
  await driver.evalAsync(`document.getElementById("mem-cycle-btn").click()`);
  await driver.waitFor(`document.getElementById("mem-status")?.textContent === "done"`, 30000);
  const afterCycles = await captureHeapSnapshot(driver);

  const counters = await driver.evalAsync(`({
    cycles: Number(document.getElementById("mem-cycles")?.textContent || "0"),
    mounts: Number(document.getElementById("mem-mounts")?.textContent || "0"),
    cleanups: Number(document.getElementById("mem-cleanups")?.textContent || "0"),
    subtreePresent: !!document.getElementById("mem-subtree"),
    cspViolations: window.__fwCSPViolations || []
  })`);

  assert(counters.cycles === cycles, `memory cycles=${counters.cycles}, want ${cycles}`);
  assert(counters.mounts === cycles + 1, `memory mounts=${counters.mounts}, want ${cycles + 1}`);
  assert(counters.cleanups === cycles + 1, `memory cleanups=${counters.cleanups}, want ${cycles + 1}`);
  assert(!counters.subtreePresent, "memory subtree leaked in DOM after cycles");
  assert(counters.cspViolations.length === 0, `memory CSP violations: ${JSON.stringify(counters.cspViolations)}`);
  assert(driver.pageErrors.length === 0, `memory page errors: ${driver.pageErrors.join(" | ")}`);
  assert(driver.consoleWarnings.length === 0, `memory console warnings: ${driver.consoleWarnings.join(" | ")}`);

  return {
    cycles,
    counters: {
      cycles: counters.cycles,
      mounts: counters.mounts,
      cleanups: counters.cleanups,
      subtreeLeaked: counters.subtreePresent
    },
    snapshots: {
      baseline,
      afterMount,
      afterUnmount,
      afterCycles
    },
    deltas: {
      afterMountVsBaseline: diffHeapSnapshots(afterMount, baseline),
      afterUnmountVsBaseline: diffHeapSnapshots(afterUnmount, baseline),
      afterCyclesVsBaseline: diffHeapSnapshots(afterCycles, baseline)
    }
  };
}

function fmtKiB(bytes) {
  return `${(bytes / 1024).toFixed(1)} KiB`;
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const goVersion = execFileSync("go", ["version"], { encoding: "utf8" }).trim();

  console.log("Building bench/hydration/client Wasm for PERF-4 / PERF-5 / PERF-15...");
  const dist = buildTempDist();
  console.log(
    `Built ${dist.wasmName} (${fmtKiB(dist.wasmRawBytes)} raw, ${fmtKiB(dist.wasmGzipBytes)} gzip)`
  );

  let serverProc = null;
  let driver = null;

  try {
    const srv = await startHydrationServer(dist.distDir);
    serverProc = srv.proc;
    const baseUrl = srv.baseUrl;
    console.log(`Hydration server listening at ${baseUrl}`);

    driver = await createDriver(opts.engine);
    console.log(`Browser driver: ${driver.engineName} (${driver.browserLabel})`);

    // PERF-4 + PERF-5 (Desktop unthrottled, cold cache)
    await applyThrottleProfile(driver, DESKTOP_PROFILE, true);
    await measureStartupAndHydrationOnce(driver, baseUrl, opts.rows); // warmup
    const desktopSamples = [];
    for (let i = 0; i < opts.runs; i++) {
      desktopSamples.push(await measureStartupAndHydrationOnce(driver, baseUrl, opts.rows));
    }
    const desktopSummary = summarizeStartupRuns(desktopSamples);
    assert(
      desktopSummary.totalDomNodes >= 1000,
      `expected >= 1,000 SSR DOM nodes for PERF-4, observed ${desktopSummary.totalDomNodes} (increase --rows)`
    );

    // PERF-5 (CDP-throttled mid-range mobile: 4x CPU + Slow 4G, cold cache)
    await applyThrottleProfile(driver, MOBILE_THROTTLE_PROFILE, true);
    const mobileSamples = [];
    for (let i = 0; i < opts.mobileRuns; i++) {
      mobileSamples.push(await measureStartupAndHydrationOnce(driver, baseUrl, opts.rows));
    }
    const mobileSummary = summarizeStartupRuns(mobileSamples);

    // PERF-15 (JS + Go Wasm heap: baseline, mount, unmount, N mount/unmount cycles)
    const memoryReport = await runMemoryBenchmark(driver, baseUrl, opts.cycles);

    const report = {
      timestamp: new Date().toISOString(),
      platform: process.platform,
      arch: process.arch,
      goVersion,
      nodeVersion: process.version,
      browserEngine: driver.engineName,
      browser: driver.browserLabel,
      wasm: {
        name: dist.wasmName,
        rawBytes: dist.wasmRawBytes,
        gzipBytes: dist.wasmGzipBytes
      },
      config: {
        rows: opts.rows,
        desktopRuns: opts.runs,
        mobileRuns: opts.mobileRuns,
        memoryCycles: opts.cycles,
        mobileProfile: MOBILE_THROTTLE_PROFILE
      },
      perf4Hydration: {
        ssrDomNodes: desktopSummary.totalDomNodes,
        ssrElements: desktopSummary.elementCount,
        domIdentityPreserved: true,
        hydrateMs: desktopSummary.phasesMs.hydrateMs,
        bootToInteractiveMs: desktopSummary.phasesMs.bootToInteractiveMs,
        cls: desktopSummary.cls
      },
      perf5Startup: {
        desktop: desktopSummary,
        throttledMobile: mobileSummary
      },
      perf15Memory: memoryReport
    };

    fs.mkdirSync(path.dirname(opts.outPath), { recursive: true });
    fs.writeFileSync(opts.outPath, JSON.stringify(report, null, 2) + "\n");

    console.log("\n=== PERF-4: 1,000+ Node SSR Hydration & CLS ===");
    console.log(
      `SSR DOM nodes=${desktopSummary.totalDomNodes} (elements=${desktopSummary.elementCount}), ` +
        `hydrate p50=${desktopSummary.phasesMs.hydrateMs.p50.toFixed(2)} ms (p95=${desktopSummary.phasesMs.hydrateMs.p95.toFixed(2)} ms), ` +
        `CLS p50=${desktopSummary.cls.p50.toFixed(4)} (max=${desktopSummary.cls.max.toFixed(4)})`
    );

    console.log("\n=== PERF-5: Startup Breakdown (p50 ms) ===");
    const rowsTable = [
      ["Wasm fetch (resource timing)", desktopSummary.phasesMs.wasmFetchMs.p50, mobileSummary.phasesMs.wasmFetchMs.p50],
      ["compileStreaming (wall)", desktopSummary.phasesMs.compileStreamingWallMs.p50, mobileSummary.phasesMs.compileStreamingWallMs.p50],
      ["compileStreaming tail after fetch", desktopSummary.phasesMs.compileTailAfterFetchMs.p50, mobileSummary.phasesMs.compileTailAfterFetchMs.p50],
      ["WebAssembly.instantiate", desktopSummary.phasesMs.instantiateMs.p50, mobileSummary.phasesMs.instantiateMs.p50],
      ["Go runtime init -> mount()", desktopSummary.phasesMs.goInitMs.p50, mobileSummary.phasesMs.goInitMs.p50],
      ["Hydrate -> first interactive", desktopSummary.phasesMs.hydrateMs.p50, mobileSummary.phasesMs.hydrateMs.p50],
      ["Total Time-to-Interactive", desktopSummary.phasesMs.timeToInteractiveMs.p50, mobileSummary.phasesMs.timeToInteractiveMs.p50]
    ];
    console.log(`${"Phase".padEnd(36)} ${"Desktop".padStart(12)} ${"Mobile 4x/4G".padStart(14)}`);
    console.log("-".repeat(64));
    for (const [label, d, m] of rowsTable) {
      console.log(`${label.padEnd(36)} ${(d.toFixed(2) + " ms").padStart(12)} ${(m.toFixed(2) + " ms").padStart(14)}`);
    }

    console.log(`\n=== PERF-15: JS & Wasm Heap Lifecycle (${opts.cycles} Mount/Unmount Cycles) ===`);
    const s = memoryReport.snapshots;
    const d = memoryReport.deltas;
    console.log(
      `Baseline:       JS=${fmtKiB(s.baseline.cdpHeapUsedBytes)}, GoHeap=${fmtKiB(s.baseline.goWasmMem?.heapAlloc || 0)}, Nodes=${s.baseline.perfNodes}, Listeners=${s.baseline.perfJSEventListeners}`
    );
    console.log(
      `After mount:    JS=${fmtKiB(s.afterMount.cdpHeapUsedBytes)} (${fmtKiB(d.afterMountVsBaseline.cdpHeapUsedDeltaBytes)}), GoHeap=${fmtKiB(s.afterMount.goWasmMem?.heapAlloc || 0)}, Nodes=${s.afterMount.perfNodes} (${d.afterMountVsBaseline.perfNodesDelta >= 0 ? "+" : ""}${d.afterMountVsBaseline.perfNodesDelta})`
    );
    console.log(
      `After unmount:  JS=${fmtKiB(s.afterUnmount.cdpHeapUsedBytes)} (${fmtKiB(d.afterUnmountVsBaseline.cdpHeapUsedDeltaBytes)}), GoHeap=${fmtKiB(s.afterUnmount.goWasmMem?.heapAlloc || 0)}, Nodes=${s.afterUnmount.perfNodes} (${d.afterUnmountVsBaseline.perfNodesDelta >= 0 ? "+" : ""}${d.afterUnmountVsBaseline.perfNodesDelta})`
    );
    console.log(
      `After ${opts.cycles}x cyc: JS=${fmtKiB(s.afterCycles.cdpHeapUsedBytes)} (${fmtKiB(d.afterCyclesVsBaseline.cdpHeapUsedDeltaBytes)}), GoHeap=${fmtKiB(s.afterCycles.goWasmMem?.heapAlloc || 0)}, Nodes=${s.afterCycles.perfNodes} (${d.afterCyclesVsBaseline.perfNodesDelta >= 0 ? "+" : ""}${d.afterCyclesVsBaseline.perfNodesDelta}), Listeners=${s.afterCycles.perfJSEventListeners} (${d.afterCyclesVsBaseline.perfJSEventListenersDelta >= 0 ? "+" : ""}${d.afterCyclesVsBaseline.perfJSEventListenersDelta})`
    );
    console.log(`\nSaved JSON report to ${path.relative(REPO_ROOT, opts.outPath)}`);
  } finally {
    if (driver) await driver.close();
    if (serverProc) killProcessTree(serverProc);
    try { fs.rmSync(dist.distDir, { recursive: true, force: true }); } catch {}
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
