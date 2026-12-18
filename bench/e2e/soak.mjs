#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const DIST_DIR = path.join(__dirname, "dist");

const CSP_LISTENER_SCRIPT = `
  window.__fwCSPViolations = [];
  document.addEventListener("securitypolicyviolation", (e) => {
    window.__fwCSPViolations.push({
      violatedDirective: e.violatedDirective,
      effectiveDirective: e.effectiveDirective,
      blockedURI: e.blockedURI
    });
  });
`;

/**
 * Deterministic 32-bit PRNG (Mulberry32) for reproducible soak action sequences.
 */
function createSeededRng(seed) {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function parseArgs(argv) {
  const opts = {
    durationSec: 30,
    sampleIntervalSec: 5,
    seed: 1337,
    maxDomGrowth: 10,
    maxListenerGrowth: 8,
    maxHeapSlopeKbPerSec: 4,
    minHeapNetGrowthKb: 2048,
    reportPath: null,
    url: null
  };

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "-h" || arg === "--help") {
      console.log(
        "Usage: node bench/e2e/soak.mjs [--duration-sec=30] [--sample-interval-sec=5] " +
          "[--seed=1337] [--max-dom-growth=10] [--max-listener-growth=8] " +
          "[--max-heap-slope-kb-per-sec=4] [--min-heap-net-growth-kb=2048] " +
          "[--report=FILE] [--url=URL]"
      );
      process.exit(0);
    } else if (arg.startsWith("--duration-sec=")) {
      opts.durationSec = Number(arg.slice("--duration-sec=".length));
    } else if (arg === "--duration-sec" && i + 1 < argv.length) {
      opts.durationSec = Number(argv[++i]);
    } else if (arg.startsWith("--sample-interval-sec=")) {
      opts.sampleIntervalSec = Number(arg.slice("--sample-interval-sec=".length));
    } else if (arg === "--sample-interval-sec" && i + 1 < argv.length) {
      opts.sampleIntervalSec = Number(argv[++i]);
    } else if (arg.startsWith("--seed=")) {
      opts.seed = Number.parseInt(arg.slice("--seed=".length), 10);
    } else if (arg === "--seed" && i + 1 < argv.length) {
      opts.seed = Number.parseInt(argv[++i], 10);
    } else if (arg.startsWith("--max-dom-growth=")) {
      opts.maxDomGrowth = Number(arg.slice("--max-dom-growth=".length));
    } else if (arg === "--max-dom-growth" && i + 1 < argv.length) {
      opts.maxDomGrowth = Number(argv[++i]);
    } else if (arg.startsWith("--max-listener-growth=")) {
      opts.maxListenerGrowth = Number(arg.slice("--max-listener-growth=".length));
    } else if (arg === "--max-listener-growth" && i + 1 < argv.length) {
      opts.maxListenerGrowth = Number(argv[++i]);
    } else if (arg.startsWith("--max-heap-slope-kb-per-sec=")) {
      opts.maxHeapSlopeKbPerSec = Number(arg.slice("--max-heap-slope-kb-per-sec=".length));
    } else if (arg === "--max-heap-slope-kb-per-sec" && i + 1 < argv.length) {
      opts.maxHeapSlopeKbPerSec = Number(argv[++i]);
    } else if (arg.startsWith("--min-heap-net-growth-kb=")) {
      opts.minHeapNetGrowthKb = Number(arg.slice("--min-heap-net-growth-kb=".length));
    } else if (arg === "--min-heap-net-growth-kb" && i + 1 < argv.length) {
      opts.minHeapNetGrowthKb = Number(argv[++i]);
    } else if (arg.startsWith("--report=")) {
      opts.reportPath = path.resolve(arg.slice("--report=".length));
    } else if (arg === "--report" && i + 1 < argv.length) {
      opts.reportPath = path.resolve(argv[++i]);
    } else if (arg.startsWith("--url=")) {
      opts.url = arg.slice("--url=".length).trim().replace(/\/+$/, "");
    } else if (arg === "--url" && i + 1 < argv.length) {
      opts.url = argv[++i].trim().replace(/\/+$/, "");
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  if (!Number.isFinite(opts.durationSec) || opts.durationSec <= 0) {
    throw new Error(`Invalid --duration-sec=${opts.durationSec}: must be > 0`);
  }
  if (!Number.isFinite(opts.sampleIntervalSec) || opts.sampleIntervalSec <= 0) {
    throw new Error(`Invalid --sample-interval-sec=${opts.sampleIntervalSec}: must be > 0`);
  }
  if (!Number.isFinite(opts.seed)) {
    throw new Error("Invalid --seed");
  }
  return opts;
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

async function loadPlaywright() {
  const pkgNames = ["playwright", "playwright-core"];
  for (const name of pkgNames) {
    try {
      const mod = await import(name);
      return mod.default || mod;
    } catch {}
  }
  const extraDirs = (process.env.NODE_PATH || "")
    .split(path.delimiter)
    .map((s) => s.trim())
    .filter(Boolean);
  for (const dir of extraDirs) {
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
  throw new Error("Playwright not found");
}

function buildServerBinary() {
  const binName = process.platform === "win32" ? "e2e-server.exe" : "e2e-server";
  const binPath = path.join(os.tmpdir(), `fw-soak-${Date.now()}-${binName}`);
  execFileSync("go", ["build", "-o", binPath, "./bench/e2e/server"], {
    cwd: REPO_ROOT,
    stdio: "inherit"
  });
  return binPath;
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

function startGoServer(binPath) {
  return new Promise((resolve, reject) => {
    const proc = spawn(binPath, ["-dist", DIST_DIR, "-addr", "127.0.0.1:0"], {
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
      fail(new Error(`Timed out waiting for Go E2E server. stderr:\n${stderr}`));
    }, 15000);

    proc.stdout.on("data", (chunk) => {
      stdout += chunk.toString();
      const m = stdout.match(/E2E_SERVER_LISTENING=(http:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        resolve({ proc, baseUrl: m[1] });
      }
    });
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
    });
    proc.on("error", (err) => fail(new Error(`Go E2E server error: ${err.message}`)));
    proc.on("exit", (code) => fail(new Error(`Go E2E server exited early (${code}). stderr:\n${stderr}`)));
  });
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-soak-chrome-"));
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
    proc.on("error", (err) => fail(new Error(`Chromium spawn error: ${err.message}`)));
    proc.on("exit", (code) => fail(new Error(`Chromium exited early (${code}). stderr:\n${stderr}`)));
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
          if (msg.error) entry.reject(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
          else entry.resolve(msg.result);
        }
      } else if (msg.method) {
        const list = this.events.get(msg.method);
        if (list) for (const fn of list) fn(msg.params);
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
      throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text || "Eval failed");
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
    throw new Error(`Timed out waiting for: ${fnExpr}`);
  }

  close() {
    this.ws.close();
  }
}

async function createCDPDriver() {
  const binaryPath = findChromiumBinary();
  const chrome = await launchChromium(binaryPath);
  let target = null;
  for (let i = 0; i < 20; i++) {
    const res = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
    const targets = await res.json();
    target = targets.find((x) => x.type === "page" && x.webSocketDebuggerUrl);
    if (target) break;
    await new Promise((r) => setTimeout(r, 100));
  }
  if (!target) {
    killProcessTree(chrome.proc);
    throw new Error(`No CDP page target on port ${chrome.port}`);
  }

  const cdp = new CDPClient(target.webSocketDebuggerUrl);
  await cdp.send("Page.enable");
  await cdp.send("Runtime.enable");
  await cdp.send("Performance.enable");
  try {
    await cdp.send("HeapProfiler.enable");
  } catch {}
  await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: CSP_LISTENER_SCRIPT });

  const pageErrors = [];
  const consoleErrors = [];
  cdp.on("Runtime.exceptionThrown", (params) => {
    pageErrors.push(params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "exception");
  });
  cdp.on("Runtime.consoleAPICalled", (params) => {
    if (params.type === "error") {
      consoleErrors.push(params.args.map((a) => a.value ?? a.description).join(" "));
    }
  });

  return {
    engine: "cdp",
    pageErrors,
    consoleErrors,
    async navigate(url) {
      const loaded = new Promise((resolve) => {
        const handler = () => {
          cdp.off("Page.loadEventFired", handler);
          resolve();
        };
        cdp.on("Page.loadEventFired", handler);
      });
      await cdp.send("Page.navigate", { url });
      await loaded;
    },
    evalAsync: (expr) => cdp.evalAsync(expr),
    waitFor: (expr, timeoutMs) => cdp.waitFor(expr, timeoutMs),
    async sampleMetrics() {
      await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      try {
        await cdp.send("HeapProfiler.collectGarbage");
      } catch {}
      await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      try {
        await cdp.send("HeapProfiler.collectGarbage");
      } catch {}

      const [heapUsage, perfResult, pageData] = await Promise.all([
        cdp.send("Runtime.getHeapUsage").catch(() => null),
        cdp.send("Performance.getMetrics").catch(() => ({ metrics: [] })),
        cdp.evalAsync(`(() => {
          let wasmMem = null;
          if (typeof window.__FW_SOAK_MEM__ === "function") {
            try {
              const raw = window.__FW_SOAK_MEM__();
              if (raw && typeof raw === "object") {
                wasmMem = {
                  heapAllocBytes: Number(raw.heapAllocBytes) || 0,
                  heapSysBytes: Number(raw.heapSysBytes) || 0,
                  numGC: Number(raw.numGC) || 0,
                  lastPauseMs: Number(raw.lastPauseMs) || 0,
                  maxPauseMs: Number(raw.maxPauseMs) || 0,
                  p95PauseMs: Number(raw.p95PauseMs) || 0,
                  totalPauseMs: Number(raw.totalPauseMs) || 0
                };
              }
            } catch {}
          }
          return {
            domNodes: document.querySelectorAll("*").length,
            perfMemoryUsed: performance.memory ? performance.memory.usedJSHeapSize : null,
            perfMemoryTotal: performance.memory ? performance.memory.totalJSHeapSize : null,
            cspViolations: (window.__fwCSPViolations || []).slice(),
            wasmMem
          };
        })()`)
      ]);

      const perfMap = Object.create(null);
      for (const m of perfResult.metrics || []) {
        perfMap[m.name] = m.value;
      }

      const heapUsedBytes = heapUsage?.usedSize ?? perfMap.JSHeapUsedSize ?? pageData.perfMemoryUsed ?? 0;
      const heapTotalBytes = heapUsage?.totalSize ?? pageData.perfMemoryTotal ?? 0;
      return {
        hasCDP: true,
        domNodes: pageData.domNodes,
        cdpNodes: perfMap.Nodes ?? null,
        jsEventListeners: perfMap.JSEventListeners ?? null,
        heapUsedBytes,
        heapTotalBytes,
        perfMemoryUsedBytes: pageData.perfMemoryUsed,
        cspViolations: pageData.cspViolations,
        wasmMem: pageData.wasmMem ?? null
      };
    },
    async close() {
      try { cdp.close(); } catch {}
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
  };
}

async function createPlaywrightDriver() {
  const pw = await loadPlaywright();
  const launchOpts = {
    headless: true,
    args: [
      "--enable-precise-memory-info",
      ...(process.platform === "linux" ? ["--no-sandbox", "--disable-dev-shm-usage"] : [])
    ]
  };
  const browser = await pw.chromium.launch(launchOpts);
  const context = await browser.newContext();
  await context.addInitScript(CSP_LISTENER_SCRIPT);
  const page = await context.newPage();

  let cdpSession = null;
  try {
    cdpSession = await context.newCDPSession(page);
    await cdpSession.send("Performance.enable");
    await cdpSession.send("HeapProfiler.enable");
  } catch {
    cdpSession = null;
  }

  const pageErrors = [];
  const consoleErrors = [];
  page.on("pageerror", (err) => pageErrors.push(err?.message || String(err)));
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });

  return {
    engine: "playwright",
    pageErrors,
    consoleErrors,
    async navigate(url) {
      await page.goto(url, { waitUntil: "load" });
    },
    evalAsync: (expr) => page.evaluate(expr),
    async waitFor(expr, timeoutMs = 15000) {
      const deadline = Date.now() + timeoutMs;
      while (Date.now() < deadline) {
        try {
          const val = await page.evaluate(expr);
          if (val) return val;
        } catch {}
        await new Promise((r) => setTimeout(r, 25));
      }
      throw new Error(`Timed out waiting for: ${expr}`);
    },
    async sampleMetrics() {
      await page.evaluate(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      if (cdpSession) {
        try { await cdpSession.send("HeapProfiler.collectGarbage"); } catch {}
        await page.evaluate(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
        try { await cdpSession.send("HeapProfiler.collectGarbage"); } catch {}
      }

      const [heapUsage, perfResult, pageData] = await Promise.all([
        cdpSession ? cdpSession.send("Runtime.getHeapUsage").catch(() => null) : Promise.resolve(null),
        cdpSession ? cdpSession.send("Performance.getMetrics").catch(() => ({ metrics: [] })) : Promise.resolve({ metrics: [] }),
        page.evaluate(`(() => {
          let wasmMem = null;
          if (typeof window.__FW_SOAK_MEM__ === "function") {
            try {
              const raw = window.__FW_SOAK_MEM__();
              if (raw && typeof raw === "object") {
                wasmMem = {
                  heapAllocBytes: Number(raw.heapAllocBytes) || 0,
                  heapSysBytes: Number(raw.heapSysBytes) || 0,
                  numGC: Number(raw.numGC) || 0,
                  lastPauseMs: Number(raw.lastPauseMs) || 0,
                  maxPauseMs: Number(raw.maxPauseMs) || 0,
                  p95PauseMs: Number(raw.p95PauseMs) || 0,
                  totalPauseMs: Number(raw.totalPauseMs) || 0
                };
              }
            } catch {}
          }
          return {
            domNodes: document.querySelectorAll("*").length,
            perfMemoryUsed: performance.memory ? performance.memory.usedJSHeapSize : null,
            perfMemoryTotal: performance.memory ? performance.memory.totalJSHeapSize : null,
            cspViolations: (window.__fwCSPViolations || []).slice(),
            wasmMem
          };
        })()`)
      ]);

      const perfMap = Object.create(null);
      for (const m of perfResult.metrics || []) perfMap[m.name] = m.value;
      const heapUsedBytes = heapUsage?.usedSize ?? perfMap.JSHeapUsedSize ?? pageData.perfMemoryUsed ?? 0;
      const heapTotalBytes = heapUsage?.totalSize ?? pageData.perfMemoryTotal ?? 0;
      return {
        hasCDP: Boolean(cdpSession),
        domNodes: pageData.domNodes,
        cdpNodes: perfMap.Nodes ?? null,
        jsEventListeners: perfMap.JSEventListeners ?? null,
        heapUsedBytes,
        heapTotalBytes,
        perfMemoryUsedBytes: pageData.perfMemoryUsed,
        cspViolations: pageData.cspViolations,
        wasmMem: pageData.wasmMem ?? null
      };
    },
    async close() {
      try { await context.close(); } catch {}
      try { await browser.close(); } catch {}
    }
  };
}

async function createDriver() {
  try {
    return await createCDPDriver();
  } catch (cdpErr) {
    try {
      return await createPlaywrightDriver();
    } catch {
      throw cdpErr;
    }
  }
}

/**
 * Computes ordinary least-squares slope (dY/dX) for [x, y] pairs.
 */
function linearRegressionSlope(points) {
  if (points.length < 2) return 0;
  let sumX = 0;
  let sumY = 0;
  let sumXX = 0;
  let sumXY = 0;
  for (const [x, y] of points) {
    sumX += x;
    sumY += y;
    sumXX += x * x;
    sumXY += x * y;
  }
  const n = points.length;
  const denom = n * sumXX - sumX * sumX;
  if (denom === 0) return 0;
  return (n * sumXY - sumX * sumY) / denom;
}

/**
 * Exercises optional generic modal/row/form controls if present on custom --url pages.
 */
async function exerciseGenericControls(driver, rng, stats) {
  const token = `soak-${Math.floor(rng() * 1e6)}`;
  const outcome = await driver.evalAsync(`(() => {
    let clicked = 0;
    let typed = 0;
    let modalToggles = 0;
    let rowOps = 0;

    const modalBtn = document.querySelector('[data-modal-toggle], [aria-haspopup="dialog"]');
    if (modalBtn) {
      modalBtn.click();
      modalToggles++;
      const closeBtn = document.querySelector('[role="dialog"] button[aria-label*="Close" i], [role="dialog"] [data-modal-close]');
      if (closeBtn) {
        closeBtn.click();
        modalToggles++;
      }
    }

    const addRowBtn = document.querySelector('[data-add-row]');
    if (addRowBtn) {
      addRowBtn.click();
      rowOps++;
      const delRowBtn = document.querySelector('[data-delete-row]');
      if (delRowBtn) {
        delRowBtn.click();
        rowOps++;
      }
    }

    const textInp = document.querySelector('input[type="text"], input:not([type])');
    if (textInp) {
      textInp.value = ${JSON.stringify(token)};
      textInp.dispatchEvent(new Event("input", { bubbles: true }));
      typed++;
    }

    const btns = Array.from(document.querySelectorAll("button")).filter((b) => !b.disabled);
    if (btns.length > 0) {
      btns[${Math.floor(rng() * 100)} % btns.length].click();
      clicked++;
    }
    return { clicked, typed, modalToggles, rowOps };
  })()`);
  stats.clicks += outcome.clicked;
  stats.inputs += outcome.typed;
  stats.modalToggles += outcome.modalToggles;
  stats.rowMutations += outcome.rowOps;
}

async function exerciseHomeRoute(driver, baseUrl, rng, stats, navigateFirst = true) {
  if (navigateFirst) {
    await driver.navigate(`${baseUrl}/`);
    await driver.waitFor(`!!window.__FW_LOADER__ && !!document.getElementById("inc-btn")`, 15000);
    stats.navigations++;
  }

  const clicksThisPass = 1 + Math.floor(rng() * 3);
  const textVal = `soak-${Math.floor(rng() * 1e6)}`;
  const toggleLang = rng() < 0.5;

  await driver.evalAsync(`(() => {
    const inc = document.getElementById("inc-btn");
    for (let i = 0; i < ${clicksThisPass}; i++) {
      if (inc) inc.click();
    }
    const inp = document.getElementById("dirty-input");
    if (inp) {
      inp.value = ${JSON.stringify(textVal)};
      inp.dispatchEvent(new Event("input", { bubbles: true }));
    }
    if (${toggleLang}) {
      const langBtn = document.getElementById("lang-btn");
      if (langBtn) langBtn.click();
    }
  })()`);

  await driver.waitFor(`document.getElementById("input-mirror")?.textContent === ${JSON.stringify(textVal)}`, 5000);
  stats.clicks += clicksThisPass + (toggleLang ? 1 : 0);
  stats.inputs += 1;
}

async function exerciseStreamRoute(driver, baseUrl, stats) {
  await driver.navigate(`${baseUrl}/stream`);
  await driver.waitFor(`!!window.__FW_LOADER__ && document.getElementById("stream-resolved")?.textContent === "Streamed Async Payload"`, 15000);
  stats.navigations++;
}

async function exerciseParallelRoute(driver, baseUrl, stats) {
  await driver.navigate(`${baseUrl}/parallel`);
  await driver.waitFor(`!!window.__FW_LOADER__ && !!document.getElementById("run-worker-btn")`, 15000);
  stats.navigations++;
  await driver.evalAsync(`document.getElementById("run-worker-btn").click()`);
  await driver.waitFor(`document.getElementById("worker-status")?.textContent === "done"`, 15000);
  stats.clicks++;
  stats.workerTasks++;
}

async function exerciseStressCycle(driver, stats, failures) {
  await driver.evalAsync(`document.getElementById("run-stress-btn").click()`);
  await driver.waitFor(`document.getElementById("stress-status")?.textContent === "done"`, 20000);
  const res = await driver.evalAsync(`({
    cycles: document.getElementById("stress-cycles")?.textContent,
    mounts: document.getElementById("stress-mounts")?.textContent,
    cleanups: document.getElementById("stress-cleanups")?.textContent,
    subtreeExists: !!document.getElementById("stress-subtree")
  })`);
  stats.clicks++;
  stats.modalToggles += 1000;
  stats.rowMutations += 1000;
  stats.mountUnmountCycles += Number.parseInt(res.cycles || "0", 10) || 0;
  if (res.mounts !== res.cleanups) {
    failures.push(`Owner cleanup mismatch on /stress: mounts=${res.mounts}, cleanups=${res.cleanups}`);
  }
  if (res.subtreeExists) {
    failures.push("DOM subtree #stress-subtree remained mounted after unmount cycle");
  }
}

async function run() {
  const opts = parseArgs(process.argv.slice(2));
  const rng = createSeededRng(opts.seed);

  let serverBin = null;
  let serverProc = null;
  let baseUrl = opts.url;
  let driver = null;

  const stats = {
    navigations: 0,
    clicks: 0,
    inputs: 0,
    modalToggles: 0,
    rowMutations: 0,
    workerTasks: 0,
    mountUnmountCycles: 0
  };
  const failures = [];
  const allCspViolations = [];
  const samples = [];

  try {
    if (!baseUrl) {
      serverBin = buildServerBinary();
      const srv = await startGoServer(serverBin);
      serverProc = srv.proc;
      baseUrl = srv.baseUrl;
    }

    driver = await createDriver();
    const startMs = Date.now();
    const totalEndMs = startMs + opts.durationSec * 1000;
    const isDefaultE2E = !opts.url;

    // Phase 1: Deterministic seeded multi-route warmup & cross-route interactive soak.
    const warmupBudgetMs = Math.min(8000, Math.max(2500, Math.floor(opts.durationSec * 1000 * 0.2)));
    const warmupEndMs = Math.min(totalEndMs, startMs + warmupBudgetMs);

    if (isDefaultE2E) {
      // Ensure every core route is exercised at least once during warmup.
      await exerciseHomeRoute(driver, baseUrl, rng, stats, true);
      await exerciseStreamRoute(driver, baseUrl, stats);
      await exerciseParallelRoute(driver, baseUrl, stats);
      await driver.navigate(`${baseUrl}/stress`);
      await driver.waitFor(`!!window.__FW_LOADER__ && !!document.getElementById("run-stress-btn")`, 15000);
      stats.navigations++;
      await exerciseStressCycle(driver, stats, failures);

      while (Date.now() < warmupEndMs) {
        const roll = rng();
        if (roll < 0.35) {
          await exerciseHomeRoute(driver, baseUrl, rng, stats, true);
        } else if (roll < 0.55) {
          await exerciseStreamRoute(driver, baseUrl, stats);
        } else if (roll < 0.75) {
          await exerciseParallelRoute(driver, baseUrl, stats);
        } else {
          await driver.navigate(`${baseUrl}/stress`);
          await driver.waitFor(`!!window.__FW_LOADER__ && !!document.getElementById("run-stress-btn")`, 15000);
          stats.navigations++;
          await exerciseStressCycle(driver, stats, failures);
        }
      }

      // Phase 2: Continuous in-session steady-state soak on /stress (single Wasm/JS instance)
      // to detect owner, JS callback, DOM node, or heap leaks across many mount/unmount cycles.
      await driver.navigate(`${baseUrl}/stress`);
      await driver.waitFor(`!!window.__FW_LOADER__ && !!document.getElementById("run-stress-btn")`, 15000);
      stats.navigations++;
    } else {
      await driver.navigate(baseUrl);
      await driver.waitFor(`document.readyState === "complete"`, 15000);
      stats.navigations++;
      while (Date.now() < warmupEndMs) {
        await exerciseGenericControls(driver, rng, stats);
      }
    }

    const steadyStartMs = Date.now();
    const remainingSec = Math.max(1, (totalEndMs - steadyStartMs) / 1000);
    const effectiveSampleIntervalMs = Math.min(
      opts.sampleIntervalSec * 1000,
      Math.max(1000, Math.floor((remainingSec * 1000) / 4))
    );

    const recordSample = async (tag) => {
      const m = await driver.sampleMetrics();
      if (m.cspViolations.length > 0) {
        allCspViolations.push(...m.cspViolations);
      }
      samples.push({
        tag,
        elapsedSec: Number(((Date.now() - startMs) / 1000).toFixed(2)),
        steadyElapsedSec: Number(((Date.now() - steadyStartMs) / 1000).toFixed(2)),
        mountUnmountCycles: stats.mountUnmountCycles,
        domNodes: m.domNodes,
        cdpNodes: m.cdpNodes,
        jsEventListeners: m.jsEventListeners,
        heapUsedBytes: m.heapUsedBytes,
        heapTotalBytes: m.heapTotalBytes,
        perfMemoryUsedBytes: m.perfMemoryUsedBytes,
        wasmMem: m.wasmMem
          ? {
              heapAllocBytes: m.wasmMem.heapAllocBytes,
              heapSysBytes: m.wasmMem.heapSysBytes,
              numGC: m.wasmMem.numGC,
              lastPauseMs: Number(m.wasmMem.lastPauseMs.toFixed(3)),
              maxPauseMs: Number(m.wasmMem.maxPauseMs.toFixed(3)),
              p95PauseMs: Number(m.wasmMem.p95PauseMs.toFixed(3)),
              totalPauseMs: Number(m.wasmMem.totalPauseMs.toFixed(3))
            }
          : null,
        pageErrorsCount: driver.pageErrors.length,
        consoleErrorsCount: driver.consoleErrors.length,
        cspViolationsCount: allCspViolations.length
      });
    };

    await recordSample("steady-baseline");
    let nextSampleMs = Date.now() + effectiveSampleIntervalMs;

    while (Date.now() < totalEndMs) {
      if (isDefaultE2E) {
        const bursts = 1 + Math.floor(rng() * 2);
        for (let b = 0; b < bursts && Date.now() < totalEndMs; b++) {
          await exerciseStressCycle(driver, stats, failures);
        }
      } else {
        await exerciseGenericControls(driver, rng, stats);
      }

      if (Date.now() >= nextSampleMs) {
        await recordSample("steady-interval");
        nextSampleMs = Date.now() + effectiveSampleIntervalMs;
      }
    }

    await recordSample("steady-final");

    // Final cross-route integrity sweep (after continuous heap/DOM series was captured).
    if (isDefaultE2E) {
      await exerciseHomeRoute(driver, baseUrl, rng, stats, true);
      await exerciseStreamRoute(driver, baseUrl, stats);
      await exerciseParallelRoute(driver, baseUrl, stats);
    }

    const first = samples[0];
    const last = samples[samples.length - 1];
    const maxDomNodes = Math.max(...samples.map((s) => s.domNodes));
    const domGrowth = maxDomNodes - first.domNodes;
    const netDomDelta = last.domNodes - first.domNodes;

    const listenerValues = samples.map((s) => s.jsEventListeners).filter((v) => typeof v === "number");
    const listenerGrowth =
      listenerValues.length >= 2 ? Math.max(...listenerValues) - listenerValues[0] : 0;

    const heapPoints = samples
      .filter((s) => typeof s.heapUsedBytes === "number" && s.heapUsedBytes > 0)
      .map((s) => [s.steadyElapsedSec, s.heapUsedBytes]);
    const heapSlopeBytesPerSec = linearRegressionSlope(heapPoints);
    const heapNetDeltaBytes =
      heapPoints.length >= 2 ? heapPoints[heapPoints.length - 1][1] - heapPoints[0][1] : 0;

    const gcSamples = samples.filter((s) => s.wasmMem && typeof s.wasmMem.numGC === "number");
    const gcPauses =
      gcSamples.length > 0
        ? (() => {
            const firstGC = gcSamples[0].wasmMem;
            const lastGC = gcSamples[gcSamples.length - 1].wasmMem;
            const maxPauseMs = Math.max(...gcSamples.map((s) => s.wasmMem.maxPauseMs || 0));
            return {
              available: true,
              samplesCaptured: gcSamples.length,
              numGC: lastGC.numGC,
              deltaGC: Math.max(0, lastGC.numGC - firstGC.numGC),
              lastPauseMs: Number((lastGC.lastPauseMs || 0).toFixed(3)),
              maxPauseMs: Number(maxPauseMs.toFixed(3)),
              p95PauseMs: Number((lastGC.p95PauseMs || 0).toFixed(3)),
              totalPauseMs: Number((lastGC.totalPauseMs || 0).toFixed(3)),
              deltaPauseMs: Number(Math.max(0, (lastGC.totalPauseMs || 0) - (firstGC.totalPauseMs || 0)).toFixed(3)),
              heapAllocBytes: lastGC.heapAllocBytes,
              heapSysBytes: lastGC.heapSysBytes
            };
          })()
        : {
            available: false,
            samplesCaptured: 0,
            numGC: null,
            deltaGC: null,
            lastPauseMs: null,
            maxPauseMs: null,
            p95PauseMs: null,
            totalPauseMs: null,
            deltaPauseMs: null,
            heapAllocBytes: null,
            heapSysBytes: null
          };

    if (driver.pageErrors.length > 0) {
      failures.push(`Uncaught page errors (${driver.pageErrors.length}): ${driver.pageErrors.slice(0, 5).join(" | ")}`);
    }
    if (driver.consoleErrors.length > 0) {
      failures.push(`Console errors (${driver.consoleErrors.length}): ${driver.consoleErrors.slice(0, 5).join(" | ")}`);
    }
    if (allCspViolations.length > 0) {
      failures.push(`CSP violations (${allCspViolations.length}): ${JSON.stringify(allCspViolations.slice(0, 5))}`);
    }
    if (domGrowth > opts.maxDomGrowth || netDomDelta > opts.maxDomGrowth) {
      failures.push(
        `DOM node count grew past limit: baseline=${first.domNodes}, max=${maxDomNodes}, final=${last.domNodes}, maxAllowedGrowth=${opts.maxDomGrowth}`
      );
    }
    if (listenerGrowth > opts.maxListenerGrowth) {
      failures.push(
        `JSEventListeners grew past limit: baseline=${listenerValues[0]}, max=${Math.max(...listenerValues)}, maxAllowedGrowth=${opts.maxListenerGrowth}`
      );
    }
    if (
      heapSlopeBytesPerSec > opts.maxHeapSlopeKbPerSec * 1024 &&
      heapNetDeltaBytes > opts.minHeapNetGrowthKb * 1024
    ) {
      failures.push(
        `Post-GC heap slope exceeded threshold: slope=${(heapSlopeBytesPerSec / 1024).toFixed(2)} KB/s ` +
          `(limit=${opts.maxHeapSlopeKbPerSec} KB/s), netDelta=${(heapNetDeltaBytes / 1024).toFixed(1)} KB`
      );
    }

    const report = {
      harness: "soak",
      engine: driver.engine,
      seed: opts.seed,
      durationSec: opts.durationSec,
      actualElapsedSec: Number(((Date.now() - startMs) / 1000).toFixed(2)),
      sampleIntervalSec: Number((effectiveSampleIntervalMs / 1000).toFixed(2)),
      passed: failures.length === 0,
      stats,
      summary: {
        sampleCount: samples.length,
        baselineDomNodes: first.domNodes,
        finalDomNodes: last.domNodes,
        maxDomNodes,
        domGrowth,
        listenerGrowth,
        baselineHeapKB: Number((first.heapUsedBytes / 1024).toFixed(1)),
        finalHeapKB: Number((last.heapUsedBytes / 1024).toFixed(1)),
        heapNetDeltaKB: Number((heapNetDeltaBytes / 1024).toFixed(1)),
        heapSlopeKBPerSec: Number((heapSlopeBytesPerSec / 1024).toFixed(3)),
        pageErrorsCount: driver.pageErrors.length,
        consoleErrorsCount: driver.consoleErrors.length,
        cspViolationsCount: allCspViolations.length
      },
      gcPauses,
      failures,
      samples
    };

    const jsonOut = JSON.stringify(report, null, 2);
    if (opts.reportPath) {
      fs.mkdirSync(path.dirname(opts.reportPath), { recursive: true });
      fs.writeFileSync(opts.reportPath, jsonOut + "\n");
    }
    console.log(jsonOut);

    if (!report.passed) {
      process.exitCode = 1;
    }
  } finally {
    if (driver) await driver.close();
    if (serverProc) killProcessTree(serverProc);
    if (serverBin) {
      try { fs.rmSync(serverBin, { force: true }); } catch {}
    }
  }
}

run().catch((err) => {
  console.error(err?.stack || String(err));
  process.exit(1);
});
