#!/usr/bin/env node
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import os from "node:os";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const E2E_DIST_DIR = path.join(REPO_ROOT, "bench", "e2e", "dist");
const DEFAULT_OUT_PATH = path.join(__dirname, "results-worker-bench.json");
const WORKER_COUNTS = [1, 2, 4];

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

function parseArgs(argv) {
  const opts = {
    runs: 3,
    engine: "auto",
    outPath: DEFAULT_OUT_PATH
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg.startsWith("--runs=")) {
      opts.runs = Math.max(1, Number.parseInt(arg.slice("--runs=".length), 10) || 3);
    } else if (arg.startsWith("--engine=")) {
      opts.engine = arg.slice("--engine=".length).trim().toLowerCase();
    } else if (arg.startsWith("--out=")) {
      opts.outPath = path.resolve(REPO_ROOT, arg.slice("--out=".length));
    } else if (arg === "-h" || arg === "--help") {
      console.log(
        "Usage: node bench/worker-bench/run-worker-bench.mjs [--runs=3] [--engine=auto|cdp|playwright] [--out=path]"
      );
      process.exit(0);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }
  return opts;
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

function ensureE2EDist() {
  const manifestPath = path.join(E2E_DIST_DIR, "fw-manifest.json");
  if (!fs.existsSync(manifestPath)) {
    console.log("bench/e2e/dist missing; building via ./bench/e2e/build...");
    execFileSync("go", ["run", "./bench/e2e/build"], { cwd: REPO_ROOT, stdio: "inherit" });
  }
  const mf = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
  const wasmPath = path.join(E2E_DIST_DIR, mf.assets.wasm);
  const wasmGzPath = wasmPath + ".gz";
  return {
    distDir: E2E_DIST_DIR,
    wasmName: mf.assets.wasm,
    wasmRawBytes: fs.existsSync(wasmPath) ? fs.statSync(wasmPath).size : 0,
    wasmGzipBytes: fs.existsSync(wasmGzPath) ? fs.statSync(wasmGzPath).size : 0
  };
}

function buildE2EServerBinary() {
  const binName = process.platform === "win32" ? "worker-bench-server.exe" : "worker-bench-server";
  const binPath = path.join(os.tmpdir(), `fw-worker-bench-${Date.now()}-${binName}`);
  execFileSync("go", ["build", "-o", binPath, "./bench/e2e/server"], {
    cwd: REPO_ROOT,
    stdio: "inherit"
  });
  return binPath;
}

function startE2EServer(binPath, distDir) {
  return new Promise((resolve, reject) => {
    const proc = spawn(binPath, ["-dist", distDir, "-addr", "127.0.0.1:0"], {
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
      fail(new Error(`Timed out waiting for E2E server. stderr:\n${stderr}`));
    }, 20000);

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
    proc.on("error", (err) => fail(new Error(`E2E server spawn error: ${err.message}. stderr:\n${stderr}`)));
    proc.on("exit", (code) => fail(new Error(`E2E server exited early (${code}). stderr:\n${stderr}`)));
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
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-worker-bench-chrome-"));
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
          for (const fn of listeners) fn(msg.params, msg.sessionId);
        }
      }
    });
  }

  async send(method, params = {}, sessionId = undefined) {
    await this.ready;
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      const payload = sessionId ? { id, method, params, sessionId } : { id, method, params };
      this.ws.send(JSON.stringify(payload));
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

  async waitFor(fnExpr, timeoutMs = 20000) {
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

async function attachCDPPageSession(debugPort, targetId) {
  let target = null;
  for (let i = 0; i < 20; i++) {
    const res = await fetch(`http://127.0.0.1:${debugPort}/json/list`);
    const targets = await res.json();
    target = targetId
      ? targets.find((t) => t.id === targetId && t.webSocketDebuggerUrl)
      : targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (target) break;
    await new Promise((r) => setTimeout(r, 100));
  }
  if (!target || !target.webSocketDebuggerUrl) {
    throw new Error(`No CDP page target found (targetId=${targetId || "default"})`);
  }

  const cdp = new CDPClient(target.webSocketDebuggerUrl);
  const pageErrors = [];
  const wasmRequests = [];
  const workerSessions = new Map(); // sessionId -> targetInfo

  cdp.on("Runtime.exceptionThrown", (params) => {
    const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown";
    pageErrors.push(desc);
  });
  cdp.on("Runtime.consoleAPICalled", (params) => {
    const text = params.args.map((a) => a.value ?? a.description).join(" ");
    if (params.type === "error") pageErrors.push(text);
  });
  cdp.on("Network.requestWillBeSent", (params) => {
    if (params.request?.url?.endsWith(".wasm")) {
      wasmRequests.push(params.request.url);
    }
  });
  cdp.on("Target.attachedToTarget", (params) => {
    if (params?.targetInfo?.type === "worker" && params.sessionId) {
      workerSessions.set(params.sessionId, params.targetInfo);
    }
  });
  cdp.on("Target.detachedFromTarget", (params) => {
    if (params?.sessionId) {
      workerSessions.delete(params.sessionId);
    }
  });

  await cdp.send("Page.enable");
  await cdp.send("Runtime.enable");
  await cdp.send("Network.enable");
  await cdp.send("Performance.enable");
  try {
    await cdp.send("HeapProfiler.enable");
  } catch {}
  await cdp.send("Target.setAutoAttach", {
    autoAttach: true,
    waitForDebuggerOnStart: false,
    flatten: true
  });
  await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: CSP_LISTENER_SCRIPT });

  return {
    cdp,
    pageErrors,
    wasmRequests,
    workerSessions,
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
    waitFor(expr, timeoutMs = 20000) {
      return cdp.waitFor(expr, timeoutMs);
    },
    async collectAllHeaps(measureUAMemory) {
      await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      try {
        await cdp.send("HeapProfiler.collectGarbage");
      } catch {}
      const mainHeap = await cdp.send("Runtime.getHeapUsage");
      const { metrics } = await cdp.send("Performance.getMetrics");
      const perfMap = Object.create(null);
      for (const m of metrics) perfMap[m.name] = m.value;

      const perWorkerHeaps = [];
      for (const [sid] of workerSessions.entries()) {
        try {
          await cdp.send("HeapProfiler.collectGarbage", {}, sid).catch(() => {});
          const wh = await cdp.send("Runtime.getHeapUsage", {}, sid);
          perWorkerHeaps.push({
            usedBytes: Math.round(wh.usedSize || 0),
            totalBytes: Math.round(wh.totalSize || 0)
          });
        } catch {}
      }

      let uaMemory = null;
      if (measureUAMemory) {
        uaMemory = await cdp.evalAsync(`(async () => {
          if (typeof performance.measureUserAgentSpecificMemory !== "function" || !window.crossOriginIsolated) {
            return null;
          }
          try {
            const p = performance.measureUserAgentSpecificMemory();
            const timeout = new Promise((resolve) => setTimeout(() => resolve({ timedOut: true }), 8000));
            const res = await Promise.race([p, timeout]);
            if (!res || res.timedOut) return null;
            return {
              bytes: res.bytes,
              breakdownCount: Array.isArray(res.breakdown) ? res.breakdown.length : 0
            };
          } catch {
            return null;
          }
        })()`);
      }

      const workerHeapUsedBytes = perWorkerHeaps.reduce((acc, w) => acc + w.usedBytes, 0);
      const workerHeapTotalBytes = perWorkerHeaps.reduce((acc, w) => acc + w.totalBytes, 0);
      return {
        mainHeapUsedBytes: Math.round(mainHeap.usedSize || 0),
        mainHeapTotalBytes: Math.round(mainHeap.totalSize || 0),
        perfJSHeapUsedBytes: Math.round(perfMap.JSHeapUsedSize || 0),
        attachedWorkerCount: perWorkerHeaps.length,
        workerHeapUsedBytes,
        workerHeapTotalBytes,
        combinedHeapUsedBytes: Math.round((mainHeap.usedSize || 0) + workerHeapUsedBytes),
        perWorkerHeaps,
        uaMemoryBytes: uaMemory ? uaMemory.bytes : null
      };
    },
    close() {
      try { cdp.close(); } catch {}
    }
  };
}

async function createCDPDriver() {
  const binaryPath = findChromiumBinary();
  const chrome = await launchChromium(binaryPath);
  let mainSession;
  try {
    mainSession = await attachCDPPageSession(chrome.port, null);
  } catch (err) {
    killProcessTree(chrome.proc);
    try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    throw err;
  }

  return {
    engineName: "cdp",
    browserLabel: path.basename(binaryPath),
    mainSession,
    async withIsolatedSession(url, fn) {
      const { targetId } = await mainSession.cdp.send("Target.createTarget", { url: "about:blank" });
      const sess = await attachCDPPageSession(chrome.port, targetId);
      try {
        await sess.navigate(url);
        return await fn(sess);
      } finally {
        sess.close();
        mainSession.cdp.send("Target.closeTarget", { targetId }).catch(() => {});
      }
    },
    async close() {
      mainSession.close();
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
  };
}

async function createPlaywrightPageSession(context) {
  const page = await context.newPage();
  const cdp = await context.newCDPSession(page);
  await cdp.send("Network.enable");
  await cdp.send("Performance.enable");
  try {
    await cdp.send("HeapProfiler.enable");
  } catch {}

  const pageErrors = [];
  const wasmRequests = [];
  page.on("pageerror", (err) => pageErrors.push(err?.message || String(err)));
  page.on("console", (msg) => {
    if (msg.type() === "error") pageErrors.push(msg.text());
  });
  context.on("request", (req) => {
    if (req.url().endsWith(".wasm")) wasmRequests.push(req.url());
  });

  return {
    page,
    cdp,
    pageErrors,
    wasmRequests,
    async navigate(url) {
      await page.goto(url, { waitUntil: "load", timeout: 30000 });
    },
    evalAsync(expr) {
      return page.evaluate(expr);
    },
    async waitFor(expr, timeoutMs = 20000) {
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
    async collectAllHeaps(measureUAMemory) {
      await page.evaluate(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      try {
        await cdp.send("HeapProfiler.collectGarbage");
      } catch {}
      const mainHeap = await cdp.send("Runtime.getHeapUsage");
      const { metrics } = await cdp.send("Performance.getMetrics");
      const perfMap = Object.create(null);
      for (const m of metrics) perfMap[m.name] = m.value;

      let uaMemory = null;
      if (measureUAMemory) {
        uaMemory = await page.evaluate(`(async () => {
          if (typeof performance.measureUserAgentSpecificMemory !== "function" || !window.crossOriginIsolated) {
            return null;
          }
          try {
            const p = performance.measureUserAgentSpecificMemory();
            const timeout = new Promise((resolve) => setTimeout(() => resolve({ timedOut: true }), 8000));
            const res = await Promise.race([p, timeout]);
            if (!res || res.timedOut) return null;
            return { bytes: res.bytes };
          } catch {
            return null;
          }
        })()`);
      }

      return {
        mainHeapUsedBytes: Math.round(mainHeap.usedSize || 0),
        mainHeapTotalBytes: Math.round(mainHeap.totalSize || 0),
        perfJSHeapUsedBytes: Math.round(perfMap.JSHeapUsedSize || 0),
        attachedWorkerCount: page.workers().length,
        workerHeapUsedBytes: 0,
        workerHeapTotalBytes: 0,
        combinedHeapUsedBytes: Math.round(mainHeap.usedSize || 0),
        perWorkerHeaps: [],
        uaMemoryBytes: uaMemory ? uaMemory.bytes : null
      };
    },
    async close() {
      try { await page.close(); } catch {}
    }
  };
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
  const mainContext = await browser.newContext();
  await mainContext.addInitScript(CSP_LISTENER_SCRIPT);
  const mainSession = await createPlaywrightPageSession(mainContext);

  return {
    engineName: "playwright",
    browserLabel: `playwright-chromium (${browser.version()})`,
    mainSession,
    async withIsolatedSession(url, fn) {
      const isoContext = await browser.newContext();
      await isoContext.addInitScript(CSP_LISTENER_SCRIPT);
      const sess = await createPlaywrightPageSession(isoContext);
      try {
        await sess.navigate(url);
        return await fn(sess);
      } finally {
        await sess.close();
        await isoContext.close().catch(() => {});
      }
    },
    async close() {
      await mainSession.close();
      await mainContext.close().catch(() => {});
      await browser.close().catch(() => {});
    }
  };
}

async function createDriver(engine) {
  // Prefer raw CDP in auto mode because flattened CDP Target.setAutoAttach
  // captures per-worker V8 isolate Runtime.getHeapUsage cleanly alongside
  // cross-origin-isolated measureUserAgentSpecificMemory().
  if (engine === "playwright") {
    return await createPlaywrightDriver();
  }
  if (engine === "cdp") {
    return await createCDPDriver();
  }
  try {
    return await createCDPDriver();
  } catch {
    return await createPlaywrightDriver();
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

async function spawnWorkersOnPage(session, count, runWarmTask) {
  return await session.evalAsync(`(async () => {
    const loader = window.__FW_LOADER__;
    if (!loader || !loader.loaderURL || !loader.module || !loader.wasmExecURL) {
      throw new Error("window.__FW_LOADER__ not initialized");
    }
    window.__FW_BENCH_WORKERS__ = window.__FW_BENCH_WORKERS__ || [];

    const batchStart = performance.now();
    const spawnOne = (idx) => new Promise((resolve, reject) => {
      const t0 = performance.now();
      const w = new Worker(loader.loaderURL);
      let readyMs = 0;
      const timer = setTimeout(() => {
        try { w.terminate(); } catch {}
        reject(new Error("Timed out waiting for worker " + idx + " ready message"));
      }, 20000);

      w.onerror = (err) => {
        clearTimeout(timer);
        reject(new Error("Worker " + idx + " error: " + (err && err.message ? err.message : String(err))));
      };

      w.onmessage = (ev) => {
        const msg = ev && ev.data;
        if (!msg) return;
        if (msg.ready === true) {
          readyMs = performance.now() - t0;
          if (!${Boolean(runWarmTask)}) {
            clearTimeout(timer);
            window.__FW_BENCH_WORKERS__.push(w);
            resolve({ spawnToReadyMs: readyMs, taskRoundTripMs: null });
            return;
          }
          const taskStart = performance.now();
          // Wire format for parallel.Bytes: byte 0 = wireTagBytes (1), followed by payload bytes.
          const payload = new Uint8Array(1 + 4096);
          payload[0] = 1;
          for (let i = 0; i < 4096; i++) payload[i + 1] = (i * 31) & 0xff;
          w.onmessage = (tev) => {
            const tmsg = tev && tev.data;
            if (tmsg && tmsg.type === "fw-res") {
              clearTimeout(timer);
              const taskMs = performance.now() - taskStart;
              if (!tmsg.ok) {
                reject(new Error("Worker task failed: " + (tmsg.err || "unknown")));
                return;
              }
              window.__FW_BENCH_WORKERS__.push(w);
              resolve({ spawnToReadyMs: readyMs, taskRoundTripMs: taskMs });
            }
          };
          w.postMessage({
            type: "fw-run",
            id: idx + 1,
            task: "e2e.hashBytes",
            payload,
            stream: false
          }, [payload.buffer]);
        } else if (msg.ready === false) {
          clearTimeout(timer);
          reject(new Error("Worker " + idx + " reported ready=false: " + (msg.code || "unknown")));
        }
      };

      w.postMessage({
        type: "fw-init",
        module: loader.module,
        wasmExecURL: loader.wasmExecURL
      });
    });

    const workers = await Promise.all(Array.from({ length: ${count} }, (_, i) => spawnOne(i)));
    const batchWallMs = performance.now() - batchStart;
    return { batchWallMs, workers };
  })()`);
}

async function terminateBenchWorkers(session) {
  await session.evalAsync(`(() => {
    const list = window.__FW_BENCH_WORKERS__ || [];
    for (const w of list) {
      try { w.terminate(); } catch {}
    }
    window.__FW_BENCH_WORKERS__ = [];
  })()`);
  // Allow worker targets to detach cleanly before next measurement.
  await new Promise((r) => setTimeout(r, 120));
}

async function benchmarkRoute(session, routeLabel, runs, measureUAMemory) {
  await session.waitFor(`!!window.__FW_LOADER__`, 20000);
  const crossOriginIsolated = await session.evalAsync(`window.crossOriginIsolated === true`);
  const wasmFetchesBefore = session.wasmRequests.length;

  // 1. Cold-start latency trials (1 warmup + `runs` single-worker spawn + first task RTT)
  await spawnWorkersOnPage(session, 1, true);
  await terminateBenchWorkers(session);

  const singleSpawnSamples = [];
  const firstTaskSamples = [];
  for (let i = 0; i < runs; i++) {
    const res = await spawnWorkersOnPage(session, 1, true);
    singleSpawnSamples.push(res.workers[0].spawnToReadyMs);
    firstTaskSamples.push(res.workers[0].taskRoundTripMs);
    await terminateBenchWorkers(session);
  }

  // 2. Heap delta & parallel spawn scaling across 1, 2, 4 live workers
  const baselineHeap = await session.collectAllHeaps(measureUAMemory);
  const tiers = {};

  for (const count of WORKER_COUNTS) {
    const res = await spawnWorkersOnPage(session, count, false);
    // Allow worker runtime init and CDP auto-attach to settle.
    await new Promise((r) => setTimeout(r, 150));
    const liveHeap = await session.collectAllHeaps(measureUAMemory);

    const workerSpawnMs = res.workers.map((w) => round3(w.spawnToReadyMs));
    const combinedDelta = liveHeap.combinedHeapUsedBytes - baselineHeap.combinedHeapUsedBytes;
    const workerHeapDelta = liveHeap.workerHeapUsedBytes - baselineHeap.workerHeapUsedBytes;
    const uaDelta =
      liveHeap.uaMemoryBytes !== null && baselineHeap.uaMemoryBytes !== null
        ? liveHeap.uaMemoryBytes - baselineHeap.uaMemoryBytes
        : null;

    tiers[String(count)] = {
      workerCount: count,
      batchWallMs: round3(res.batchWallMs),
      perWorkerSpawnMs: workerSpawnMs,
      maxWorkerSpawnMs: round3(Math.max(...workerSpawnMs)),
      attachedWorkerTargets: liveHeap.attachedWorkerCount,
      heap: {
        mainHeapUsedBytes: liveHeap.mainHeapUsedBytes,
        workerHeapUsedBytes: liveHeap.workerHeapUsedBytes,
        workerHeapTotalBytes: liveHeap.workerHeapTotalBytes,
        combinedHeapUsedBytes: liveHeap.combinedHeapUsedBytes,
        combinedHeapDeltaBytes: combinedDelta,
        workerHeapDeltaBytes: workerHeapDelta,
        perWorkerHeapDeltaBytes: Math.round(combinedDelta / count),
        avgWorkerHeapUsedBytes:
          liveHeap.attachedWorkerCount > 0 ? Math.round(liveHeap.workerHeapUsedBytes / liveHeap.attachedWorkerCount) : null,
        uaMemoryBytes: liveHeap.uaMemoryBytes,
        uaMemoryDeltaBytes: uaDelta,
        uaMemoryPerWorkerBytes: uaDelta !== null ? Math.round(uaDelta / count) : null
      }
    };

    await terminateBenchWorkers(session);
  }

  const wasmFetchesAfter = session.wasmRequests.length;
  const cspViolations = await session.evalAsync(`window.__fwCSPViolations || []`);
  assert(
    wasmFetchesAfter === wasmFetchesBefore,
    `${routeLabel}: spawning workers triggered extra .wasm fetches (${wasmFetchesBefore} -> ${wasmFetchesAfter})`
  );
  assert(cspViolations.length === 0, `${routeLabel}: CSP violations: ${JSON.stringify(cspViolations)}`);
  assert(session.pageErrors.length === 0, `${routeLabel}: page errors: ${session.pageErrors.join(" | ")}`);

  return {
    route: routeLabel,
    crossOriginIsolated,
    extraWasmFetches: wasmFetchesAfter - wasmFetchesBefore,
    coldStartSingleWorkerMs: summarize(singleSpawnSamples),
    firstTaskRoundTripMs: summarize(firstTaskSamples),
    baselineHeap,
    workerScaling: tiers
  };
}

function fmtMiB(bytes) {
  if (bytes === null || bytes === undefined) return "n/a";
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

function startCOIProxy(targetBaseUrl) {
  return new Promise((resolve, reject) => {
    const target = new URL(targetBaseUrl);
    const server = http.createServer((req, res) => {
      const proxyReq = http.request(
        {
          hostname: target.hostname,
          port: target.port,
          path: req.url,
          method: req.method,
          headers: req.headers
        },
        (proxyRes) => {
          const headers = { ...proxyRes.headers };
          // Under COEP: credentialless, Chromium requires dedicated worker scripts
          // (/_fw/assets/loader.*.js and wasm_exec.*.js) to carry COEP + CORP headers.
          if (req.url && req.url.startsWith("/_fw/assets/")) {
            headers["cross-origin-embedder-policy"] = "credentialless";
            headers["cross-origin-resource-policy"] = "same-origin";
          }
          res.writeHead(proxyRes.statusCode || 502, headers);
          proxyRes.pipe(res);
        }
      );
      proxyReq.on("error", (err) => {
        if (!res.headersSent) res.writeHead(502);
        res.end(String(err));
      });
      req.pipe(proxyReq);
    });
    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, baseUrl: `http://127.0.0.1:${addr.port}` });
    });
  });
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const goVersion = execFileSync("go", ["version"], { encoding: "utf8" }).trim();
  const dist = ensureE2EDist();
  console.log(
    `Using ${dist.wasmName} (${fmtMiB(dist.wasmRawBytes)} raw, ${fmtMiB(dist.wasmGzipBytes)} gzip)`
  );

  const serverBin = buildE2EServerBinary();
  let serverProc = null;
  let coiProxy = null;
  let driver = null;

  try {
    const srv = await startE2EServer(serverBin, dist.distDir);
    serverProc = srv.proc;
    const baseUrl = srv.baseUrl;
    coiProxy = await startCOIProxy(baseUrl);
    console.log(`E2E server listening at ${baseUrl}`);

    driver = await createDriver(opts.engine);
    console.log(`Browser driver: ${driver.engineName} (${driver.browserLabel})`);

    // Benchmark 1: /parallel (standard same-origin page)
    await driver.mainSession.navigate(`${baseUrl}/parallel`);
    const parallelReport = await benchmarkRoute(driver.mainSession, "/parallel", opts.runs, false);

    // Benchmark 2: /coi (COOP: same-origin + COEP: credentialless -> crossOriginIsolated + UA memory API)
    const coiReport = await driver.withIsolatedSession(`${coiProxy.baseUrl}/coi`, async (coiSession) => {
      await coiSession.waitFor(`!!window.__FW_LOADER__`, 20000);
      await coiSession.evalAsync(`document.getElementById("test-sab-btn")?.click()`);
      await coiSession.waitFor(`document.getElementById("coi-status")?.textContent === "sab:coi-ok"`, 10000);
      return await benchmarkRoute(coiSession, "/coi", opts.runs, true);
    });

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
      runsPerRoute: opts.runs,
      workerCounts: WORKER_COUNTS,
      routes: {
        parallel: parallelReport,
        coi: coiReport
      }
    };

    fs.mkdirSync(path.dirname(opts.outPath), { recursive: true });
    fs.writeFileSync(opts.outPath, JSON.stringify(report, null, 2) + "\n");

    console.log("\n=== PERF-14 / PAR-3: Web Worker Cold-Start & Memory Benchmark ===");
    for (const r of [parallelReport, coiReport]) {
      console.log(
        `\nRoute ${r.route} (crossOriginIsolated=${r.crossOriginIsolated}, extra .wasm fetches=${r.extraWasmFetches}):`
      );
      console.log(
        `  Single worker cold-start (new Worker -> ready): p50=${r.coldStartSingleWorkerMs.p50.toFixed(2)} ms ` +
          `(min=${r.coldStartSingleWorkerMs.min.toFixed(2)} ms, max=${r.coldStartSingleWorkerMs.max.toFixed(2)} ms)`
      );
      console.log(
        `  First task RTT (4 KiB hashBytes):              p50=${r.firstTaskRoundTripMs.p50.toFixed(2)} ms`
      );
      console.log(
        `  ${"Workers".padEnd(10)} ${"Batch Wall".padStart(12)} ${"Max Ready".padStart(12)} ${"Heap Delta".padStart(14)} ${"Delta/Worker".padStart(14)} ${"UA Mem Delta".padStart(14)}`
      );
      console.log("  " + "-".repeat(78));
      for (const c of WORKER_COUNTS) {
        const t = r.workerScaling[String(c)];
        console.log(
          `  ${String(c).padEnd(10)} ${(t.batchWallMs.toFixed(1) + " ms").padStart(12)} ${(t.maxWorkerSpawnMs.toFixed(1) + " ms").padStart(12)} ${fmtMiB(t.heap.combinedHeapDeltaBytes).padStart(14)} ${fmtMiB(t.heap.perWorkerHeapDeltaBytes).padStart(14)} ${fmtMiB(t.heap.uaMemoryDeltaBytes).padStart(14)}`
        );
      }
    }
    console.log(`\nSaved JSON report to ${path.relative(REPO_ROOT, opts.outPath)}`);
  } finally {
    if (driver) await driver.close();
    if (coiProxy) {
      try { coiProxy.server.close(); } catch {}
    }
    if (serverProc) killProcessTree(serverProc);
    try { fs.rmSync(serverBin, { force: true }); } catch {}
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
