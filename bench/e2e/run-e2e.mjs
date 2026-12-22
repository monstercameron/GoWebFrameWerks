#!/usr/bin/env node
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const DIST_DIR = path.join(__dirname, "dist");
const AXE_WCAG_TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

let cachedAxeSource = null;

function readPinnedAxeVersion() {
  try {
    const pkgPath = path.join(__dirname, "package.json");
    const pkg = JSON.parse(fs.readFileSync(pkgPath, "utf8"));
    const raw = pkg?.devDependencies?.["axe-core"] || pkg?.dependencies?.["axe-core"] || "4.14.1";
    return String(raw).replace(/^[^0-9]*/, "") || "4.14.1";
  } catch {
    return "4.14.1";
  }
}

function resolveAxeMinPath() {
  const candidates = [
    path.join(__dirname, "node_modules", "axe-core", "axe.min.js")
  ];
  const extraDirs = (process.env.NODE_PATH || "")
    .split(path.delimiter)
    .map((s) => s.trim())
    .filter(Boolean);
  for (const dir of extraDirs) {
    candidates.push(path.join(dir, "axe-core", "axe.min.js"));
  }
  const tmpPrefix = path.join(os.tmpdir(), "fw-e2e-axe");
  const tmpAxePath = path.join(tmpPrefix, "node_modules", "axe-core", "axe.min.js");
  candidates.push(tmpAxePath);

  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }

  // Bootstrap pinned axe-core into an isolated temp prefix when running in CI
  // environments that execute `node bench/e2e/run-e2e.mjs` without a prior `npm ci`.
  const ver = readPinnedAxeVersion();
  fs.mkdirSync(tmpPrefix, { recursive: true });
  const npmCmd = process.platform === "win32" ? "npm.cmd" : "npm";
  execFileSync(
    npmCmd,
    ["install", "--no-save", "--no-audit", "--no-fund", "--prefix", tmpPrefix, `axe-core@${ver}`],
    { cwd: REPO_ROOT, stdio: "inherit", shell: process.platform === "win32" }
  );
  if (fs.existsSync(tmpAxePath)) {
    return tmpAxePath;
  }
  throw new Error(
    `axe-core is required for WCAG 2.1 A/AA E2E auditing, but axe.min.js could not be resolved.\n` +
      `Run: cd bench/e2e && npm install`
  );
}

function getAxeSource() {
  if (cachedAxeSource === null) {
    const axePath = resolveAxeMinPath();
    cachedAxeSource = fs.readFileSync(axePath, "utf8");
  }
  return cachedAxeSource;
}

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
  let browser = "chromium";
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg.startsWith("--browser=")) {
      browser = arg.slice("--browser=".length).trim().toLowerCase();
    } else if (arg === "--browser" && i + 1 < argv.length) {
      browser = argv[++i].trim().toLowerCase();
    } else if (arg === "-h" || arg === "--help") {
      console.log("Usage: node bench/e2e/run-e2e.mjs [--browser=chromium|firefox|webkit|all]");
      process.exit(0);
    } else {
      throw new Error(`Unknown argument: ${arg}. Use --browser=chromium|firefox|webkit|all`);
    }
  }
  const valid = new Set(["chromium", "firefox", "webkit", "all"]);
  if (!valid.has(browser)) {
    throw new Error(`Invalid --browser value "${browser}". Expected one of: chromium, firefox, webkit, all`);
  }
  return {
    browsers: browser === "all" ? ["chromium", "firefox", "webkit"] : [browser]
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
          path.join(localAppData, "ms-playwright", "chromium-1234", "chrome-win64", "chrome.exe"),
          path.join(localAppData, "ms-playwright", "chromium-1228", "chrome-win64", "chrome.exe"),
          path.join(localAppData, "ms-playwright", "chromium_headless_shell-1234", "chrome-headless-shell-win64", "chrome-headless-shell.exe"),
          "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
        ]
      : process.platform === "darwin"
        ? [
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Chromium.app/Contents/MacOS/Chromium"
          ]
        : [
            path.join(os.homedir(), "AppData", "Local", "ms-playwright", "chromium-1234", "chrome-win64", "chrome.exe"),
            "/usr/bin/google-chrome",
            "/usr/bin/chromium",
            "/usr/bin/chromium-browser"
          ];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable.");
}

async function loadPlaywright(browserName) {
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
  throw new Error(
    `Playwright is required to run E2E tests in ${browserName}, but neither "playwright" nor "playwright-core" could be imported.\n` +
      `Install Playwright and browser binaries (without modifying repo root) via:\n` +
      `  npm install --prefix /tmp/pw playwright && /tmp/pw/node_modules/.bin/playwright install --with-deps ${browserName}\n` +
      `  NODE_PATH=/tmp/pw/node_modules node bench/e2e/run-e2e.mjs --browser=${browserName}`
  );
}

function buildServerBinary() {
  const binName = process.platform === "win32" ? "e2e-server.exe" : "e2e-server";
  const binPath = path.join(os.tmpdir(), `fw-e2e-${Date.now()}-${binName}`);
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
    proc.on("error", (err) => {
      fail(new Error(`Go E2E server spawn error: ${err.message}. stderr:\n${stderr}`));
    });
    proc.on("exit", (code) => {
      fail(new Error(`Go E2E server exited early (${code}). stderr:\n${stderr}`));
    });
  });
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-e2e-chrome-"));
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
      await new Promise((r) => setTimeout(r, 40));
    }
    throw new Error(`Timed out after ${timeoutMs}ms waiting for: ${fnExpr}`);
  }

  close() {
    this.ws.close();
  }
}

async function installCSPViolationListener(client) {
  await client.send("Page.addScriptToEvaluateOnNewDocument", {
    source: CSP_LISTENER_SCRIPT
  });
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
  await client.send("Network.enable");
  await client.send("Performance.enable");
  try {
    await client.send("HeapProfiler.enable");
  } catch {}
  await installCSPViolationListener(client);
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

async function createCDPDriver() {
  const binaryPath = findChromiumBinary();
  console.log(`Using Chromium (zero-dep CDP): ${binaryPath}`);
  const chrome = await launchChromium(binaryPath);
  let cdp;
  try {
    cdp = await connectPageCDP(chrome.port);
  } catch (err) {
    killProcessTree(chrome.proc);
    try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    throw err;
  }

  const pageErrors = [];
  const wasmResponses = [];
  const wasmRequests = [];

  cdp.on("Runtime.exceptionThrown", (params) => {
    const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown";
    pageErrors.push(desc);
  });
  cdp.on("Runtime.consoleAPICalled", (params) => {
    const text = params.args.map((a) => a.value ?? a.description).join(" ");
    if (params.type === "error") {
      pageErrors.push(text);
    }
    if (params.type === "warn" || params.type === "error" || text.includes("FW_ON_ERROR")) {
      console.log(`[Page ${params.type}]`, text);
    }
  });
  cdp.on("Network.requestWillBeSent", (params) => {
    if (params.request?.url?.endsWith(".wasm")) {
      wasmRequests.push(params.request.url);
    }
  });
  cdp.on("Network.responseReceived", (params) => {
    if (params.response?.url?.endsWith(".wasm")) {
      wasmResponses.push({
        url: params.response.url,
        status: params.response.status,
        mimeType: params.response.mimeType,
        headers: params.response.headers
      });
    }
  });

  return {
    browserName: "chromium",
    engineName: "cdp",
    pageErrors,
    wasmResponses,
    wasmRequests,
    async navigate(url) {
      await navigateAndWaitLoad(cdp, url);
    },
    evalAsync(expr) {
      return cdp.evalAsync(expr);
    },
    waitFor(expr, timeoutMs = 15000) {
      return cdp.waitFor(expr, timeoutMs);
    },
    async pauseWasmAndNavigate(url, onPaused) {
      await cdp.send("Fetch.enable", { patterns: [{ urlPattern: "*.wasm", requestStage: "Request" }] });
      let pausedWasmReqId = null;
      let pauseHandler = null;
      const pausedPromise = new Promise((resolve) => {
        pauseHandler = (params) => {
          if (params.request.url.endsWith(".wasm")) {
            pausedWasmReqId = params.requestId;
            cdp.off("Fetch.requestPaused", pauseHandler);
            resolve();
          }
        };
        cdp.on("Fetch.requestPaused", pauseHandler);
      });

      const navPromise = navigateAndWaitLoad(cdp, url);
      let timerId = null;
      try {
        const timeoutPromise = new Promise((_, reject) => {
          timerId = setTimeout(
            () => reject(new Error(`Timed out waiting for .wasm request during navigation to ${url}`)),
            15000
          );
        });
        const navEarlyPromise = navPromise.then(
          () => {
            if (!pausedWasmReqId) {
              throw new Error(`Navigation to ${url} finished before any .wasm request was paused`);
            }
          },
          (err) => {
            throw err;
          }
        );
        await Promise.race([pausedPromise, navEarlyPromise, timeoutPromise]);
        await onPaused();
      } catch (err) {
        navPromise.catch(() => {});
        throw err;
      } finally {
        if (timerId) clearTimeout(timerId);
        if (pauseHandler) cdp.off("Fetch.requestPaused", pauseHandler);
        if (pausedWasmReqId) {
          await cdp.send("Fetch.continueRequest", { requestId: pausedWasmReqId }).catch(() => {});
        }
        await cdp.send("Fetch.disable").catch(() => {});
      }
      await navPromise;
    },
    async openIsolatedPage(url, fn) {
      const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
      const listRes = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
      const targets = await listRes.json();
      const coiTarget = targets.find((t) => t.id === targetId && t.webSocketDebuggerUrl);
      assert(!!coiTarget, "missing CDP target for /coi");
      const coiCdp = new CDPClient(coiTarget.webSocketDebuggerUrl);
      coiCdp.on("Runtime.exceptionThrown", (params) => {
        const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown";
        pageErrors.push(`[coi] ${desc}`);
      });
      coiCdp.on("Runtime.consoleAPICalled", (params) => {
        const text = params.args.map((a) => a.value ?? a.description).join(" ");
        if (params.type === "error") {
          pageErrors.push(`[coi] ${text}`);
        }
        if (params.type === "warn" || params.type === "error" || text.includes("FW_ON_ERROR")) {
          console.log(`[COI Page ${params.type}]`, text);
        }
      });
      try {
        await coiCdp.send("Page.enable");
        await coiCdp.send("Runtime.enable");
        await installCSPViolationListener(coiCdp);
        await coiCdp.send("Page.navigate", { url });
        return await fn({
          evalAsync: (expr) => coiCdp.evalAsync(expr),
          waitFor: (expr, timeoutMs = 15000) => coiCdp.waitFor(expr, timeoutMs)
        });
      } finally {
        coiCdp.close();
        cdp.send("Target.closeTarget", { targetId }).catch(() => {});
      }
    },
    async settleAndGC() {
      await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      try {
        await cdp.send("HeapProfiler.collectGarbage");
      } catch {}
      await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
    },
    async getStressMetrics() {
      const { metrics } = await cdp.send("Performance.getMetrics");
      const map = Object.create(null);
      for (const m of metrics) map[m.name] = m.value;
      return {
        hasCDPPerf: true,
        Nodes: map.Nodes ?? 0,
        JSEventListeners: map.JSEventListeners ?? 0,
        JSHeapUsedSize: map.JSHeapUsedSize ?? 0
      };
    },
    async close() {
      try { cdp.close(); } catch {}
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
  };
}

async function createPlaywrightDriver(browserName) {
  const pw = await loadPlaywright(browserName);
  const browserType = pw[browserName];
  if (!browserType) {
    throw new Error(`Playwright does not expose browser type "${browserName}"`);
  }
  const launchOpts = { headless: true };
  if (browserName === "chromium" && process.platform === "linux") {
    launchOpts.args = ["--no-sandbox", "--disable-dev-shm-usage"];
  }
  const browser = await browserType.launch(launchOpts);
  console.log(`Using Playwright ${browserName} (${browser.version()})`);
  const context = await browser.newContext();
  await context.addInitScript(CSP_LISTENER_SCRIPT);
  const page = await context.newPage();

  const pageErrors = [];
  const wasmResponses = [];
  const wasmRequests = [];

  page.on("pageerror", (err) => {
    pageErrors.push(err?.message || String(err));
  });
  page.on("console", (msg) => {
    const type = msg.type();
    const text = msg.text();
    if (type === "error") {
      // Firefox logs NS_BINDING_ABORTED when navigating away while loader.js
      // still has an in-flight fetch (e.g. leaving /stream after chunk swap).
      if (browserName === "firefox" && text.includes("NS_BINDING_ABORTED") && text.includes("loader.")) {
        return;
      }
      pageErrors.push(text);
    }
    if (type === "warning" || type === "error" || text.includes("FW_ON_ERROR")) {
      console.log(`[Page ${type}]`, text);
    }
  });
  context.on("request", (req) => {
    if (req.url().endsWith(".wasm")) {
      wasmRequests.push(req.url());
    }
  });
  context.on("response", (res) => {
    if (res.url().endsWith(".wasm")) {
      wasmResponses.push({
        url: res.url(),
        status: res.status(),
        headers: res.headers()
      });
    }
  });

  const evalOnPage = async (targetPage, expression) => {
    return await targetPage.evaluate(expression);
  };

  const waitForOnPage = async (targetPage, fnExpr, timeoutMs = 15000) => {
    const deadline = Date.now() + timeoutMs;
    let lastNavErr = null;
    while (Date.now() < deadline) {
      try {
        const val = await evalOnPage(targetPage, fnExpr);
        if (val) return val;
      } catch (err) {
        const msg = String(err?.message || err || "");
        const transientNav =
          msg.includes("Execution context was destroyed") ||
          msg.includes("Cannot find context") ||
          msg.includes("Target closed");
        const closed = typeof targetPage.isClosed === "function" && targetPage.isClosed();
        if (!transientNav || closed) {
          throw err;
        }
        lastNavErr = err;
      }
      await new Promise((r) => setTimeout(r, 40));
    }
    const suffix = lastNavErr ? ` (last navigation error: ${lastNavErr.message})` : "";
    throw new Error(`Timed out after ${timeoutMs}ms waiting for: ${fnExpr}${suffix}`);
  };

  return {
    browserName,
    engineName: "playwright",
    pageErrors,
    wasmResponses,
    wasmRequests,
    async navigate(url) {
      await page.goto(url, { waitUntil: "load" });
    },
    evalAsync(expr) {
      return evalOnPage(page, expr);
    },
    waitFor(expr, timeoutMs = 15000) {
      return waitForOnPage(page, expr, timeoutMs);
    },
    async pauseWasmAndNavigate(url, onPaused) {
      let onWasmPaused;
      const wasmPausedPromise = new Promise((r) => { onWasmPaused = r; });
      let releaseWasm;
      const wasmReleasePromise = new Promise((r) => { releaseWasm = r; });
      let routeDone;
      const routeDonePromise = new Promise((r) => { routeDone = r; });
      let intercepted = false;

      const handler = async (route) => {
        if (!intercepted && route.request().url().endsWith(".wasm")) {
          intercepted = true;
          onWasmPaused();
          await wasmReleasePromise;
          await route.continue();
          routeDone();
          return;
        }
        await route.continue();
      };

      await page.route("**/*.wasm", handler);
      const navPromise = page.goto(url, { waitUntil: "load" });
      let timerId = null;
      try {
        const timeoutPromise = new Promise((_, reject) => {
          timerId = setTimeout(
            () => reject(new Error(`Timed out waiting for .wasm request during navigation to ${url}`)),
            15000
          );
        });
        const navEarlyPromise = navPromise.then(
          () => {
            if (!intercepted) {
              throw new Error(`Navigation to ${url} finished before any .wasm request was intercepted`);
            }
          },
          (err) => {
            throw err;
          }
        );
        await Promise.race([wasmPausedPromise, navEarlyPromise, timeoutPromise]);
        await page.waitForLoadState("domcontentloaded", { timeout: 3000 }).catch(() => {});
        await onPaused();
      } catch (err) {
        navPromise.catch(() => {});
        throw err;
      } finally {
        if (timerId) clearTimeout(timerId);
        releaseWasm();
        if (intercepted) {
          await routeDonePromise.catch(() => {});
        }
        await page.unroute("**/*.wasm", handler).catch(() => {});
      }
      await navPromise;
    },
    async openIsolatedPage(url, fn) {
      const isoContext = await browser.newContext();
      await isoContext.addInitScript(CSP_LISTENER_SCRIPT);
      const isoPage = await isoContext.newPage();
      isoPage.on("pageerror", (err) => {
        pageErrors.push(`[coi] ${err?.message || String(err)}`);
      });
      isoPage.on("console", (msg) => {
        const type = msg.type();
        const text = msg.text();
        if (type === "error") {
          pageErrors.push(`[coi] ${text}`);
        }
        if (type === "warning" || type === "error" || text.includes("FW_ON_ERROR")) {
          console.log(`[COI Page ${type}]`, text);
        }
      });
      try {
        await isoPage.goto(url, { waitUntil: "load" });
        return await fn({
          evalAsync: (expr) => evalOnPage(isoPage, expr),
          waitFor: (expr, timeoutMs = 15000) => waitForOnPage(isoPage, expr, timeoutMs)
        });
      } finally {
        await isoContext.close().catch(() => {});
      }
    },
    async settleAndGC() {
      await evalOnPage(page, `new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
      await evalOnPage(page, `new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
    },
    async getStressMetrics() {
      const domNodes = await evalOnPage(
        page,
        `(() => {
          let count = 0;
          const tw = document.createTreeWalker(document, NodeFilter.SHOW_ALL);
          while (tw.nextNode()) count++;
          return count;
        })()`
      );
      return {
        hasCDPPerf: false,
        Nodes: domNodes,
        JSEventListeners: 0,
        JSHeapUsedSize: 0
      };
    },
    async close() {
      try { await context.close(); } catch {}
      try { await browser.close(); } catch {}
    }
  };
}

async function createDriver(browserName) {
  if (browserName === "chromium") {
    try {
      return await createCDPDriver();
    } catch (cdpErr) {
      // Fallback to Playwright Chromium if no local binary was discovered on disk.
      try {
        return await createPlaywrightDriver("chromium");
      } catch {
        throw cdpErr;
      }
    }
  }
  return await createPlaywrightDriver(browserName);
}

function assert(cond, msg) {
  if (!cond) throw new Error(`Assertion failed: ${msg}`);
}

function assertStrictCSP(csp, route) {
  assert(typeof csp === "string" && csp.length > 0, `${route}: missing Content-Security-Policy header`);
  const directives = Object.create(null);
  for (const part of csp.split(";")) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const spaceIdx = trimmed.search(/\s/);
    if (spaceIdx === -1) {
      directives[trimmed.toLowerCase()] = "";
    } else {
      directives[trimmed.slice(0, spaceIdx).toLowerCase()] = trimmed.slice(spaceIdx + 1).trim();
    }
  }
  assert(directives["default-src"]?.includes("'self'"), `${route}: missing CSP default-src 'self': ${csp}`);
  const scriptSrc = directives["script-src"] || "";
  assert(scriptSrc.includes("'wasm-unsafe-eval'"), `${route}: missing script-src 'wasm-unsafe-eval': ${csp}`);
  assert(/'nonce-[^']+'/.test(scriptSrc), `${route}: missing nonce- in script-src: ${csp}`);
  assert(!scriptSrc.includes("'unsafe-inline'"), `${route}: script-src must not contain 'unsafe-inline': ${csp}`);
  assert(!scriptSrc.includes("'unsafe-eval'"), `${route}: script-src must not contain 'unsafe-eval': ${csp}`);
  assert(!csp.includes("'unsafe-eval'"), `${route}: CSP must not contain 'unsafe-eval': ${csp}`);
  assert(directives["object-src"] === "'none'", `${route}: missing object-src 'none': ${csp}`);
  assert(directives["base-uri"] === "'none'", `${route}: missing base-uri 'none': ${csp}`);
  assert(directives["frame-ancestors"] === "'none'", `${route}: missing frame-ancestors 'none': ${csp}`);
}

const A11Y_AUDIT_EXPR = `(() => {
  const violations = [];
  const describeEl = (el) => {
    const tag = (el.tagName || "unknown").toLowerCase();
    const id = el.id ? "#" + el.id : "";
    return "<" + tag + id + ">";
  };
  const isVisible = (el) => {
    if (!el || el.nodeType !== 1) return false;
    if (el.hidden) return false;
    if (typeof el.closest === "function" && el.closest("[hidden], [aria-hidden='true'], template")) {
      return false;
    }
    const style = window.getComputedStyle(el);
    if (!style || style.display === "none" || style.visibility === "hidden") {
      return false;
    }
    return true;
  };
  // Text that assistive technology hears: hidden text is left out, unless node
  // is itself hidden and read because aria-labelledby names it (accname 2A).
  const exposedText = (node) => {
    const readHidden = !isVisible(node);
    const walk = (n) => {
      if (n.nodeType === 3) return n.nodeValue || "";
      if (n.nodeType !== 1 || (!readHidden && !isVisible(n))) return "";
      const label = (n.getAttribute("aria-label") || "").trim();
      return label ? " " + label + " " : Array.from(n.childNodes, walk).join("");
    };
    return walk(node).trim();
  };
  const getAccessibleName = (el) => {
    const ariaLabel = (el.getAttribute("aria-label") || "").trim();
    if (ariaLabel) return ariaLabel;

    const labelledBy = (el.getAttribute("aria-labelledby") || "").trim();
    if (labelledBy) {
      const parts = labelledBy
        .split(/\\s+/)
        .map((id) => {
          const target = id ? document.getElementById(id) : null;
          return target ? exposedText(target) : "";
        })
        .filter(Boolean);
      if (parts.length > 0) return parts.join(" ");
    }

    const inner = exposedText(el);
    if (inner) return inner;

    const title = (el.getAttribute("title") || "").trim();
    if (title) return title;

    const imgs = el.querySelectorAll("img[alt]");
    for (const img of imgs) {
      if (!isVisible(img)) continue;
      const alt = (img.getAttribute("alt") || "").trim();
      if (alt) return alt;
    }
    return "";
  };
  const getLabelText = (lbl) => {
    let text = "";
    const walk = (node) => {
      if (!node) return;
      if (node.nodeType === 3) {
        text += " " + (node.nodeValue || "");
        return;
      }
      if (node.nodeType !== 1 || !isVisible(node)) return;
      const t = (node.tagName || "").toLowerCase();
      if (t === "input" || t === "select" || t === "textarea") return;
      for (const child of node.childNodes) walk(child);
    };
    walk(lbl);
    return text.trim();
  };
  const getFormControlAccessibleName = (el) => {
    const ariaLabel = (el.getAttribute("aria-label") || "").trim();
    if (ariaLabel) return ariaLabel;

    const labelledBy = (el.getAttribute("aria-labelledby") || "").trim();
    if (labelledBy) {
      const parts = labelledBy
        .split(/\\s+/)
        .map((id) => {
          const target = id ? document.getElementById(id) : null;
          return target ? exposedText(target) : "";
        })
        .filter(Boolean);
      if (parts.length > 0) return parts.join(" ");
    }

    if (el.labels && el.labels.length > 0) {
      for (const lbl of el.labels) {
        const txt = getLabelText(lbl);
        if (txt) return txt;
      }
    }

    if (el.id) {
      for (const lbl of document.querySelectorAll("label[for]")) {
        if (lbl.getAttribute("for") === el.id) {
          const txt = getLabelText(lbl);
          if (txt) return txt;
        }
      }
    }

    const ancestorLabel = typeof el.closest === "function" ? el.closest("label") : null;
    if (ancestorLabel) {
      const txt = getLabelText(ancestorLabel);
      if (txt) return txt;
    }

    const titleAttr = (el.getAttribute("title") || "").trim();
    if (titleAttr) return titleAttr;

    return "";
  };

  // 1. <html lang> is non-empty.
  const lang = (document.documentElement?.getAttribute("lang") || "").trim();
  if (!lang) {
    violations.push("missing non-empty <html lang> attribute");
  }

  // 2. Document has a non-empty <title> (WCAG 2.4.2).
  const title = (document.title || "").trim();
  if (!title) {
    violations.push("missing non-empty document <title>");
  }

  // 3. Every visible <img> has an alt attribute.
  let checkedImages = 0;
  for (const img of document.querySelectorAll("img")) {
    if (!isVisible(img)) continue;
    checkedImages++;
    if (!img.hasAttribute("alt")) {
      violations.push("visible <img> missing alt attribute: " + describeEl(img));
    }
  }

  // 4. Every visible <button> and <a href> has a non-empty accessible name.
  let checkedControls = 0;
  for (const el of document.querySelectorAll("button, a[href]")) {
    if (!isVisible(el)) continue;
    checkedControls++;
    if (!getAccessibleName(el)) {
      violations.push("visible control missing accessible name: " + describeEl(el));
    }
  }

  // 5. Form controls (input except type=hidden/submit/button/reset/image, select, textarea)
  //    must have an accessible name (<label for=id>, ancestor <label>, aria-label, aria-labelledby, or title).
  let checkedFormControls = 0;
  const ignoredInputTypes = new Set(["hidden", "submit", "button", "reset", "image"]);
  for (const el of document.querySelectorAll("input, select, textarea")) {
    const tag = (el.tagName || "").toLowerCase();
    if (tag === "input") {
      const inputType = (el.getAttribute("type") || "text").trim().toLowerCase();
      if (ignoredInputTypes.has(inputType)) continue;
    }
    if (!isVisible(el)) continue;
    checkedFormControls++;
    if (!getFormControlAccessibleName(el)) {
      violations.push("visible form control missing accessible name: " + describeEl(el));
    }
  }

  // 6. Interactive ARIA roles (button, tab, menuitem) have a non-empty accessible name.
  let checkedInteractiveRoles = 0;
  const interactiveRoles = new Set(["button", "tab", "menuitem"]);
  for (const el of document.querySelectorAll("[role]")) {
    const role = (el.getAttribute("role") || "").trim().toLowerCase();
    if (!interactiveRoles.has(role)) continue;
    if (!isVisible(el)) continue;
    checkedInteractiveRoles++;
    if (!getAccessibleName(el)) {
      violations.push('visible role="' + role + '" missing accessible name: ' + describeEl(el));
    }
  }

  // 7. No nested interactive elements (<button> inside <a> or <a> inside <button>).
  let checkedNestedInteractive = 0;
  for (const el of document.querySelectorAll("a button, button a")) {
    if (!isVisible(el)) continue;
    checkedNestedInteractive++;
    const tag = (el.tagName || "").toLowerCase();
    const ancestor = tag === "button" ? el.closest("a") : el.closest("button");
    violations.push("nested interactive element " + describeEl(el) + " inside " + describeEl(ancestor || el.parentElement));
  }

  // 8. No duplicate non-empty id attributes in the document.
  const idCounts = new Map();
  for (const el of document.querySelectorAll("[id]")) {
    const id = el.getAttribute("id");
    if (!id) continue;
    idCounts.set(id, (idCounts.get(id) || 0) + 1);
  }
  for (const [id, count] of idCounts.entries()) {
    if (count > 1) {
      violations.push('duplicate id="' + id + '" (' + count + " occurrences)");
    }
  }

  // 9. No element uses positive tabindex > 0.
  for (const el of document.querySelectorAll("[tabindex]")) {
    const raw = (el.getAttribute("tabindex") || "").trim();
    const val = Number.parseInt(raw, 10);
    if (Number.isFinite(val) && val > 0) {
      violations.push('positive tabindex="' + raw + '" on ' + describeEl(el));
    }
  }

  // 10. Visible aria-labelledby, aria-describedby, and aria-activedescendant IDREFs resolve cleanly.
  let checkedAriaRefs = 0;
  for (const el of document.querySelectorAll("[aria-labelledby], [aria-describedby], [aria-activedescendant]")) {
    if (!isVisible(el)) continue;
    for (const attr of ["aria-labelledby", "aria-describedby"]) {
      const raw = (el.getAttribute(attr) || "").trim();
      if (!raw) continue;
      for (const refId of raw.split(/\\s+/)) {
        if (!refId) continue;
        checkedAriaRefs++;
        if (!document.getElementById(refId)) {
          violations.push(attr + '="' + refId + '" unresolved on ' + describeEl(el));
        }
      }
    }
    const activeId = (el.getAttribute("aria-activedescendant") || "").trim();
    if (activeId) {
      checkedAriaRefs++;
      if (!document.getElementById(activeId)) {
        violations.push('aria-activedescendant="' + activeId + '" unresolved on ' + describeEl(el));
      }
    }
  }

  return {
    lang,
    title,
    checkedImages,
    checkedControls,
    checkedFormControls,
    checkedInteractiveRoles,
    checkedNestedInteractive,
    checkedIds: idCounts.size,
    checkedAriaRefs,
    violations
  };
})()`;

async function runAxeAudit(page, label) {
  const evalExpr = (expr) =>
    typeof page.evalAsync === "function" ? page.evalAsync(expr) : page.evaluate(expr);

  const hasAxe = await evalExpr(`Boolean(window.axe && typeof window.axe.run === "function")`);
  if (!hasAxe) {
    // Evaluate axe-core in the automation protocol context (CDP Runtime.evaluate /
    // Playwright evaluate) so Strict CSP on the page is never weakened and no
    // extra <script> elements are injected into the DOM.
    const axeSource = getAxeSource();
    const loaded = await evalExpr(`${axeSource}\n;Boolean(window.axe && typeof window.axe.run === "function");`);
    assert(loaded === true, `${label}: axe-core failed to initialize on window.axe`);
  }

  const tagsJSON = JSON.stringify(AXE_WCAG_TAGS);
  const axeReport = await evalExpr(`(async () => {
    const res = await window.axe.run(document, {
      runOnly: {
        type: "tag",
        values: ${tagsJSON}
      }
    });
    return {
      axeVersion: window.axe.version || "unknown",
      passes: res.passes.length,
      incomplete: res.incomplete.length,
      inapplicable: res.inapplicable.length,
      violations: res.violations.map((v) => ({
        id: v.id,
        impact: v.impact || "unknown",
        help: v.help,
        nodes: v.nodes.map((n) => (Array.isArray(n.target) ? n.target.join(" ") : String(n.target)))
      }))
    };
  })()`);

  assert(axeReport && typeof axeReport === "object", `${label}: axe-core returned empty report`);
  assert(
    Array.isArray(axeReport.violations) && axeReport.violations.length === 0,
    `${label}: axe-core WCAG 2.1 A/AA violations (${axeReport.violations?.length || 0}): ` +
      (axeReport.violations || [])
        .map((v) => `[${v.impact}] ${v.id} (${v.help}) -> ${v.nodes.join(", ")}`)
        .join("; ")
  );

  // Verify axe-core execution caused zero Strict-CSP violations.
  const cspAfterAxe = await evalExpr(`Array.isArray(window.__fwCSPViolations) ? window.__fwCSPViolations : []`);
  assert(
    cspAfterAxe.length === 0,
    `${label}: CSP violations after axe-core audit: ${JSON.stringify(cspAfterAxe)}`
  );

  return axeReport;
}

async function runA11yAudit(page, label) {
  const report =
    typeof page.evalAsync === "function"
      ? await page.evalAsync(A11Y_AUDIT_EXPR)
      : await page.evaluate(A11Y_AUDIT_EXPR);
  assert(report && typeof report === "object", `${label}: a11y audit returned empty report`);
  assert(
    Array.isArray(report.violations) && report.violations.length === 0,
    `${label}: a11y audit violations (${report.violations?.length || 0}): ${(report.violations || []).join("; ")}`
  );
  const axe = await runAxeAudit(page, label);
  return { ...report, axe };
}

function expectedHashBytes(len) {
  // Matches shared.HashBytesTask: FNV-1a 64-bit over 4 passes of (uint64(pass) LE + payload).
  let h = 14695981039346656037n;
  const prime = 1099511628211n;
  const mask = (1n << 64n) - 1n;
  const payload = new Uint8Array(len);
  for (let i = 0; i < len; i++) payload[i] = (i * 31) & 0xff;
  for (let pass = 0; pass < 4; pass++) {
    for (let b = 0; b < 8; b++) {
      const byteVal = b === 0 ? BigInt(pass) : 0n;
      h ^= byteVal;
      h = (h * prime) & mask;
    }
    for (let i = 0; i < len; i++) {
      h ^= BigInt(payload[i]);
      h = (h * prime) & mask;
    }
  }
  return `len=${len} sum=${h.toString()}`;
}

function probeRawHeaders(url) {
  return new Promise((resolve, reject) => {
    const req = http.get(url, { headers: { "Accept-Encoding": "br, gzip" } }, (res) => {
      res.resume();
      res.on("end", () => resolve({ status: res.statusCode, headers: res.headers }));
    });
    req.on("error", reject);
  });
}

async function testStreamingProtocol(baseUrl) {
  return new Promise((resolve, reject) => {
    const req = http.get(`${baseUrl}/stream`, (res) => {
      const chunks = [];
      let acc = "";
      let sawFallbackBeforeChunk = false;
      res.on("data", (buf) => {
        const s = buf.toString("utf8");
        chunks.push({ ts: Date.now(), len: buf.length, text: s });
        acc += s;
        if (acc.includes("stream-fallback") && !acc.includes('<template data-fw-chunk="1">')) {
          sawFallbackBeforeChunk = true;
        }
      });
      res.on("end", () => {
        if (!sawFallbackBeforeChunk) {
          console.error("[Stream Chunks]", chunks.map((c) => ({ len: c.len, fb: c.text.includes("stream-fallback"), ch: c.text.includes('<template data-fw-chunk="1">') })));
        }
        resolve({
          status: res.statusCode,
          csp: res.headers["content-security-policy"] || "",
          chunkCount: chunks.length,
          sawFallbackFirst: sawFallbackBeforeChunk,
          hasTemplateChunk: acc.includes('data-fw-chunk="1"'),
          hasResolvedPayload: acc.includes("Streamed Async Payload")
        });
      });
    });
    req.on("error", reject);
  });
}

// The stress performance gate: what /stress's live list (5,000 rows loaded,
// 5,000 single-row updates, 20 swaps) may cost. Each budget is several times a
// loaded developer machine's figure, so going over it means a regression of
// that order, such as an update whose cost grew with the list, and not noise.
const TRACKER_BUDGETS = { loadMs: 800, updateMs: 500, swapMs: 400, heapMB: 48 };

async function runTrackerStress(driver, browserName) {
  await driver.evalAsync(`document.getElementById("run-tracker-btn").click()`);
  await driver.waitFor(`document.getElementById("tracker-status")?.textContent === "done"`, 180000);
  const report = await driver.evalAsync(`document.getElementById("tracker-report").textContent`);
  const [loadMs, updateMs, swapMs, heapMB] = report.split(" ").map(Number);
  const got = { loadMs, updateMs, swapMs, heapMB };
  const line = `live list ${Object.entries(got).map(([k, v]) => `${k}=${v}/${TRACKER_BUDGETS[k]}`).join(" ")}`;
  console.log(`[${browserName}] ${line}`);
  for (const [name, budget] of Object.entries(TRACKER_BUDGETS)) {
    // The times are calibrated on Chromium; other engines only report them.
    if (name !== "heapMB" && browserName !== "chromium") continue;
    assert(got[name] <= budget, `stress budget exceeded: ${name}=${got[name]}, budget ${budget} (${line})`);
  }
  // Fast is no use if the writes were lost: every row was updated once.
  const updated = await driver.evalAsync(`Array.from(document.querySelectorAll("#tracker-rows li")).filter((li) => li.textContent.endsWith(": 1")).length`);
  assert(updated === 5000, `live list shows ${updated} updated rows, want 5000`);
  const first = await driver.evalAsync(`document.querySelector("#tracker-rows li").textContent`);
  assert(first === "4999: 1", `live list starts with "${first}" after the swaps, want "4999: 1"`);
  await driver.evalAsync(`document.getElementById("clear-tracker-btn").click()`);
  await driver.waitFor(`document.querySelectorAll("#tracker-rows li").length === 0`);
  return line;
}

async function runBrowserSuite(browserName, baseUrl) {
  const results = [];
  let stressSummaryLine = null;
  let driver = null;

  async function runCheck(name, fn) {
    try {
      const detail = await fn();
      results.push({ name, status: "PASS", detail: detail || "" });
      console.log(`[${browserName}] PASS: ${name}${detail ? ` (${detail})` : ""}`);
    } catch (err) {
      results.push({ name, status: "FAIL", detail: err.message });
      console.error(`[${browserName}] FAIL: ${name} -> ${err.message}`);
    }
  }

  try {
    driver = await createDriver(browserName);

    // 1. SSR HTML & Boot JSON XSS Escaping
    await runCheck("SSR HTML & __fw_boot XSS Escaping", async () => {
      const res = await fetch(`${baseUrl}/`);
      assert(res.status === 200, `status ${res.status}`);
      const csp = res.headers.get("content-security-policy") || "";
      assertStrictCSP(csp, "/");
      const html = await res.text();
      assert(html.includes("E2E Integration Suite"), "missing SSR title");
      assert(html.includes('href="about:blank"'), "javascript: href not sanitized in SSR");
      assert(html.includes("\\u003c/script\\u003e"), "boot JSON did not escape </script>");
      assert(!html.includes("</script><img"), "unescaped </script><img found in HTML");
      return "strict CSP headers + escaped __fw_boot verified";
    });

    // 2. Hydration + Pre-boot Dirty Input Adoption + Counter + i18n RTL + Strict CSP
    await runCheck("SSR -> Hydration + Pre-boot Input + Counter + i18n RTL", async () => {
      await driver.pauseWasmAndNavigate(`${baseUrl}/`, async () => {
        await driver.waitFor(`!!document.getElementById("dirty-input")`, 5000);
        const preBootSet = await driver.evalAsync(`(() => {
          const inp = document.getElementById("dirty-input");
          if (!inp) return false;
          window.__dirtyEl = inp;
          inp.value = "typed-before-wasm";
          return inp.defaultValue === "initial" && inp.value === "typed-before-wasm";
        })()`);
        assert(preBootSet === true, "failed to set pre-boot dirty input value");
      });

      // Wait for Wasm hydration to make #inc-btn reactive
      await driver.waitFor(`(() => {
        const btn = document.getElementById("inc-btn");
        if (!btn) return false;
        btn.click();
        return document.getElementById("count-val")?.textContent === "1";
      })()`, 20000);

      // Verify pre-boot dirty input was adopted!
      const adoptedVal = await driver.evalAsync(`({
        sameNode: window.__dirtyEl === document.getElementById("dirty-input"),
        inputVal: document.getElementById("dirty-input")?.value,
        mirror: document.getElementById("input-mirror")?.textContent
      })`);
      assert(adoptedVal.sameNode === true, "hydration fell back to CSR (DOM node replaced)!");
      assert(adoptedVal.inputVal === "typed-before-wasm", `dirty input lost: ${adoptedVal.inputVal}`);
      assert(adoptedVal.mirror === "typed-before-wasm", `input mirror mismatch: ${adoptedVal.mirror}`);

      // Verify live typing after hydration
      await driver.evalAsync(`(() => {
        const inp = document.getElementById("dirty-input");
        inp.value = "live-typed";
        inp.dispatchEvent(new Event("input", { bubbles: true }));
      })()`);
      const liveMirror = await driver.waitFor(`document.getElementById("input-mirror")?.textContent === "live-typed"`);
      assert(liveMirror === true, "live input did not update mirror");

      // Verify counter increments to 3
      await driver.evalAsync(`(() => {
        document.getElementById("inc-btn").click();
        document.getElementById("inc-btn").click();
      })()`);
      await driver.waitFor(`document.getElementById("count-val")?.textContent === "3"`);

      // Verify javascript: link sanitized to about:blank in live DOM
      const xssHref = await driver.evalAsync(`document.getElementById("xss-link")?.getAttribute("href")`);
      assert(xssHref === "about:blank", `xss-link href was ${xssHref}`);

      // Verify i18n locale switch en (ltr) -> ar (rtl)
      const beforeI18n = await driver.evalAsync(`({
        dir: document.getElementById("i18n-box")?.getAttribute("dir"),
        greeting: document.getElementById("i18n-greeting")?.textContent
      })`);
      assert(beforeI18n.dir === "ltr", `initial dir=${beforeI18n.dir}`);
      assert(beforeI18n.greeting === "Hello, World!", `initial greeting=${beforeI18n.greeting}`);

      await driver.evalAsync(`document.getElementById("lang-btn").click()`);
      await driver.waitFor(`document.getElementById("i18n-box")?.getAttribute("dir") === "rtl"`);
      const afterI18n = await driver.evalAsync(`({
        dir: document.getElementById("i18n-box")?.getAttribute("dir"),
        greeting: document.getElementById("i18n-greeting")?.textContent
      })`);
      assert(afterI18n.greeting === "مرحبا، World!", `ar greeting=${afterI18n.greeting}`);

      const cspViolations = await driver.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations: ${JSON.stringify(cspViolations)}`);

      return "hydrated, pre-boot input adopted, counter=3, dir=rtl, 0 CSP violations";
    });

    // 2b. Automated Accessibility Audit (custom DOM checks + axe-core WCAG 2.1 A/AA) on hydrated home page (/)
    await runCheck("Automated A11y Audit (/)", async () => {
      const r = await runA11yAudit(driver, "/");
      return `lang=${r.lang}, controls=${r.checkedControls}, imgs=${r.checkedImages}, ids=${r.checkedIds}, ariaRefs=${r.checkedAriaRefs}, axe-core@${r.axe.axeVersion} (${r.axe.passes} rules passed, 0 violations)`;
    });

    // 3. Precompressed Wasm Asset Headers
    await runCheck("Precompressed Wasm Asset Headers", async () => {
      assert(driver.wasmResponses.length > 0, "no .wasm response observed");
      const w = driver.wasmResponses[0];
      let enc = w.headers["content-encoding"] || w.headers["Content-Encoding"] || "";
      let ct = w.headers["content-type"] || w.headers["Content-Type"] || "";
      if (driver.engineName === "playwright" && (!enc || !ct)) {
        const raw = await probeRawHeaders(w.url);
        enc = enc || raw.headers["content-encoding"] || "";
        ct = ct || raw.headers["content-type"] || "";
      }
      assert(ct.includes("application/wasm"), `Content-Type was ${ct}`);
      assert(enc === "br" || enc === "gzip", `Content-Encoding was ${enc}`);
      return `Content-Type=${ct}, Content-Encoding=${enc}`;
    });

    // 4. Security E2E: RPC CSRF 403 + Oversized Body 413 + Valid RPC 200
    await runCheck("Security E2E (RPC CSRF 403, Body 413, Valid 200)", async () => {
      const evilRes = await fetch(`${baseUrl}/_fw/rpc/e2e.echo`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Origin": "https://evil.example"
        },
        body: JSON.stringify({ message: "hi" })
      });
      assert(evilRes.status === 403, `cross-origin RPC status=${evilRes.status}, want 403`);

      const bigBody = JSON.stringify({ message: "x".repeat(1024 * 1024 + 4096) });
      const bigRes = await fetch(`${baseUrl}/_fw/rpc/e2e.echo`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Origin": baseUrl
        },
        body: bigBody
      });
      assert(bigRes.status === 413, `oversized RPC status=${bigRes.status}, want 413`);

      const okRes = await fetch(`${baseUrl}/_fw/rpc/e2e.echo`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Origin": baseUrl
        },
        body: JSON.stringify({ message: "hello" })
      });
      assert(okRes.status === 200, `valid RPC status=${okRes.status}, want 200`);
      const okJson = await okRes.json();
      assert(okJson.reply === "echo:hello", `unexpected RPC reply: ${JSON.stringify(okJson)}`);

      return "CSRF=403, >1MiB=413, same-origin=200";
    });

    // 5. Streaming SSR (/stream)
    await runCheck("Streaming SSR (Fallback -> Chunk Swap)", async () => {
      const streamInfo = await testStreamingProtocol(baseUrl);
      assert(streamInfo.status === 200, `stream status=${streamInfo.status}`);
      assertStrictCSP(streamInfo.csp, "/stream");
      assert(streamInfo.sawFallbackFirst, "first streamed chunk did not contain fallback without resolved chunk");
      assert(streamInfo.hasTemplateChunk, "missing <template data-fw-chunk='1'>");
      assert(streamInfo.hasResolvedPayload, "missing Streamed Async Payload");

      await driver.navigate(`${baseUrl}/stream`);
      await driver.waitFor(`document.getElementById("stream-resolved")?.textContent === "Streamed Async Payload"`);
      const fallbackStillThere = await driver.evalAsync(`!!document.getElementById("stream-fallback")`);
      assert(!fallbackStillThere, "stream fallback was not replaced");
      await driver.waitFor(`!!window.__FW_LOADER__`);
      const cspViolations = await driver.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations on /stream: ${JSON.stringify(cspViolations)}`);
      await runA11yAudit(driver, "/stream");
      return `chunks=${streamInfo.chunkCount}, fallback->resolved swapped, 0 CSP violations, a11y OK`;
    });

    // 6. PWA (/manifest.webmanifest & /sw.js)
    await runCheck("PWA Manifest & Service Worker", async () => {
      const mRes = await fetch(`${baseUrl}/manifest.webmanifest`);
      assert(mRes.status === 200, `manifest status=${mRes.status}`);
      assert(mRes.headers.get("cache-control") === "no-cache", `manifest Cache-Control=${mRes.headers.get("cache-control")}`);
      const mJson = await mRes.json();
      assert(mJson.name === "GoWebFrameWerks E2E", `manifest name=${mJson.name}`);

      const swRes = await fetch(`${baseUrl}/sw.js`);
      assert(swRes.status === 200, `sw.js status=${swRes.status}`);
      assert(swRes.headers.get("cache-control") === "no-cache", `sw.js Cache-Control=${swRes.headers.get("cache-control")}`);
      const swText = await swRes.text();
      assert(!swText.includes("eval(") && !swText.includes("new Function"), "sw.js contains eval/Function");
      return "manifest=200, sw.js=200, Cache-Control=no-cache, 0 eval";
    });

    // 7. Same-Binary parallel Web Worker Pool (/parallel)
    await runCheck("Same-Binary parallel Web Worker (0 extra .wasm fetches)", async () => {
      const parRes = await fetch(`${baseUrl}/parallel`);
      assert(parRes.status === 200, `/parallel status=${parRes.status}`);
      assertStrictCSP(parRes.headers.get("content-security-policy"), "/parallel");

      driver.wasmRequests.length = 0;
      await driver.navigate(`${baseUrl}/parallel`);
      await driver.waitFor(`!!window.__FW_LOADER__`);

      const wasmCountBefore = driver.wasmRequests.length;
      assert(wasmCountBefore >= 1, `expected at least 1 .wasm fetch on /parallel load, got ${wasmCountBefore}`);
      if (browserName === "webkit") {
        assert(wasmCountBefore <= 2, `expected at most 2 .wasm fetches on /parallel load in webkit, got ${wasmCountBefore}`);
      } else {
        assert(wasmCountBefore === 1, `expected 1 .wasm fetch on /parallel load, got ${wasmCountBefore}`);
      }

      await driver.evalAsync(`document.getElementById("run-worker-btn").click()`);
      try {
        await driver.waitFor(`document.getElementById("worker-status")?.textContent === "done"`, 12000);
      } catch (e) {
        const dbg = await driver.evalAsync(`({ status: document.getElementById("worker-status")?.textContent, result: document.getElementById("worker-result")?.textContent, loader: !!window.__FW_LOADER__ })`);
        throw new Error(`${e.message} | dbg=${JSON.stringify(dbg)}`);
      }

      const workerOut = await driver.evalAsync(`document.getElementById("worker-result")?.textContent`);
      const expected = expectedHashBytes(4096);
      assert(workerOut === expected, `worker output mismatch: got ${workerOut}, want ${expected}`);

      const wasmCountAfter = driver.wasmRequests.length;
      assert(
        wasmCountAfter === wasmCountBefore,
        `worker spawned extra .wasm fetch! before=${wasmCountBefore}, after=${wasmCountAfter}`
      );

      const cspViolations = await driver.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations on /parallel: ${JSON.stringify(cspViolations)}`);
      await runA11yAudit(driver, "/parallel");
      return `${workerOut}, .wasm fetches=${wasmCountAfter}, a11y OK`;
    });

    // 8. Cross-Origin Isolation + SharedRing (/coi)
    await runCheck("COOP/COEP Credentialless + SharedRing (/coi)", async () => {
      const coiRes = await fetch(`${baseUrl}/coi`);
      assert(coiRes.status === 200, `/coi status=${coiRes.status}`);
      assertStrictCSP(coiRes.headers.get("content-security-policy"), "/coi");
      assert(coiRes.headers.get("cross-origin-opener-policy") === "same-origin", "missing COOP same-origin");
      assert(coiRes.headers.get("cross-origin-embedder-policy") === "credentialless", "missing COEP credentialless");

      return await driver.openIsolatedPage(`${baseUrl}/coi`, async (coiPage) => {
        await coiPage.waitFor(`!!window.__FW_LOADER__`, 15000);
        const isolated = await coiPage.evalAsync(`window.crossOriginIsolated === true`);
        if (!isolated && browserName === "webkit") {
          const cspViolations = await coiPage.evalAsync(`window.__fwCSPViolations`);
          assert(cspViolations.length === 0, `CSP violations on /coi: ${JSON.stringify(cspViolations)}`);
          await runA11yAudit(coiPage, "/coi");
          return "COOP/COEP headers verified, 0 CSP violations, a11y+axe OK (WebKit lacks COEP:credentialless crossOriginIsolated)";
        }
        assert(isolated === true, "window.crossOriginIsolated is not true on /coi");

        await coiPage.evalAsync(`document.getElementById("test-sab-btn").click()`);
        await coiPage.waitFor(`document.getElementById("coi-status")?.textContent === "sab:coi-ok"`, 10000);

        const cspViolations = await coiPage.evalAsync(`window.__fwCSPViolations`);
        assert(cspViolations.length === 0, `CSP violations on /coi: ${JSON.stringify(cspViolations)}`);
        await runA11yAudit(coiPage, "/coi");
        return "crossOriginIsolated=true, SharedRing read/write ok, 0 CSP violations, a11y OK";
      });
    });

    // 9. 1,000x Mount/Unmount Stress (/stress)
    await runCheck("1,000x Mount/Unmount Stress (/stress)", async () => {
      const stressRes = await fetch(`${baseUrl}/stress`);
      assert(stressRes.status === 200, `/stress status=${stressRes.status}`);
      assertStrictCSP(stressRes.headers.get("content-security-policy"), "/stress");

      await driver.navigate(`${baseUrl}/stress`);
      await driver.waitFor(`!!window.__FW_LOADER__`);
      await driver.settleAndGC();

      const preMetrics = await driver.getStressMetrics();

      await driver.evalAsync(`document.getElementById("run-stress-btn").click()`);
      await driver.waitFor(`document.getElementById("stress-status")?.textContent === "done"`, 20000);
      await driver.settleAndGC();

      const postMetrics = await driver.getStressMetrics();

      const cycles = await driver.evalAsync(`document.getElementById("stress-cycles")?.textContent`);
      const mounts = await driver.evalAsync(`document.getElementById("stress-mounts")?.textContent`);
      const cleanups = await driver.evalAsync(`document.getElementById("stress-cleanups")?.textContent`);
      const subtreeExists = await driver.evalAsync(`!!document.getElementById("stress-subtree")`);
      assert(cycles === "1000", `stress cycles=${cycles}`);
      assert(mounts === "1000", `stress mounts=${mounts}, want 1000`);
      assert(cleanups === "1000", `stress cleanups=${cleanups}, want 1000`);
      assert(!subtreeExists, "stress subtree leaked in DOM");

      const nodesDelta = postMetrics.Nodes - preMetrics.Nodes;
      assert(nodesDelta <= 10, `DOM Nodes leaked: before=${preMetrics.Nodes}, after=${postMetrics.Nodes}, delta=${nodesDelta}`);

      if (preMetrics.hasCDPPerf) {
        const listenersDelta = postMetrics.JSEventListeners - preMetrics.JSEventListeners;
        assert(listenersDelta <= 4, `JSEventListeners leaked: before=${preMetrics.JSEventListeners}, after=${postMetrics.JSEventListeners}, delta=${listenersDelta}`);
      }

      const trackerLine = await runTrackerStress(driver, browserName);

      const cspViolations = await driver.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations on /stress: ${JSON.stringify(cspViolations)}`);
      await runA11yAudit(driver, "/stress");

      if (preMetrics.hasCDPPerf) {
        const listenersDelta = postMetrics.JSEventListeners - preMetrics.JSEventListeners;
        stressSummaryLine = `[${browserName}] Stress Metrics (1000 cycles): mounts=${mounts}, cleanups=${cleanups}, Nodes ${preMetrics.Nodes}->${postMetrics.Nodes} (delta=${nodesDelta}), JSEventListeners ${preMetrics.JSEventListeners}->${postMetrics.JSEventListeners} (delta=${listenersDelta}), JSHeapUsed ${Math.round(preMetrics.JSHeapUsedSize / 1024)}KB->${Math.round(postMetrics.JSHeapUsedSize / 1024)}KB`;
        stressSummaryLine += `, ${trackerLine}`;
        return `${trackerLine}, mounts=${mounts}, cleanups=${cleanups}, Nodes ${preMetrics.Nodes}->${postMetrics.Nodes} (delta=${nodesDelta}), JSEventListeners ${preMetrics.JSEventListeners}->${postMetrics.JSEventListeners} (delta=${listenersDelta}), 0 CSP violations`;
      }

      stressSummaryLine = `[${browserName}] Stress Metrics (1000 cycles): mounts=${mounts}, cleanups=${cleanups}, DOMNodes ${preMetrics.Nodes}->${postMetrics.Nodes} (delta=${nodesDelta}), ${trackerLine}`;
      return `${trackerLine}, mounts=${mounts}, cleanups=${cleanups}, DOMNodes ${preMetrics.Nodes}->${postMetrics.Nodes} (delta=${nodesDelta}), 0 CSP violations`;
    });

    // 10. Zero Runtime Page Exceptions / Console Errors
    await runCheck("Zero Page Exceptions & Console Errors", async () => {
      assert(driver.pageErrors.length === 0, `page errors: ${driver.pageErrors.join(" | ")}`);
      return "0 exceptions, 0 console errors";
    });

    // 11. Strict-CSP Negative Enforcement Proof (un-nonced inline script must be blocked)
    await runCheck("Strict-CSP Negative Enforcement Proof", async () => {
      const priorViolations = await driver.evalAsync(`window.__fwCSPViolations.length`);
      assert(priorViolations === 0, `expected 0 prior CSP violations, got ${priorViolations}`);

      await driver.evalAsync(`(() => {
        const s = document.createElement("script");
        s.textContent = "window.__cspBypass = true;";
        document.head.appendChild(s);
      })()`);

      await driver.waitFor(`window.__fwCSPViolations.length >= 1`, 5000);
      const probe = await driver.evalAsync(`({
        bypass: window.__cspBypass === true,
        violations: window.__fwCSPViolations
      })`);
      assert(probe.bypass !== true, "un-nonced inline script executed (CSP bypass)!");
      assert(probe.violations.length >= 1, "CSP violation listener did not record blocked inline script");
      return `inline script blocked (bypass=${probe.bypass}, violations=${probe.violations.length})`;
    });
  } finally {
    if (driver) {
      await driver.close();
    }
  }

  const failed = results.filter((r) => r.status === "FAIL").length;
  console.log(`\n=== E2E Summary (${browserName}): ${results.length - failed}/${results.length} PASSED ===`);
  if (stressSummaryLine) {
    console.log(stressSummaryLine);
  }
  return { browserName, passed: results.length - failed, total: results.length, failed };
}

async function runSuite() {
  const { browsers } = parseArgs(process.argv.slice(2));
  const serverBin = buildServerBinary();
  let serverProc = null;
  const summaries = [];

  try {
    const srv = await startGoServer(serverBin);
    serverProc = srv.proc;
    const baseUrl = srv.baseUrl;
    console.log(`Go E2E server listening at ${baseUrl}`);

    for (const browserName of browsers) {
      if (browsers.length > 1) {
        console.log(`\n--- Running E2E Suite for ${browserName} ---`);
      }
      const summary = await runBrowserSuite(browserName, baseUrl);
      summaries.push(summary);
    }
  } finally {
    if (serverProc) {
      killProcessTree(serverProc);
    }
    try { fs.rmSync(serverBin, { force: true }); } catch {}
  }

  if (summaries.length > 1) {
    const totalPassed = summaries.reduce((acc, s) => acc + s.passed, 0);
    const totalChecks = summaries.reduce((acc, s) => acc + s.total, 0);
    console.log(`\n=== Multi-Browser E2E Summary: ${totalPassed}/${totalChecks} PASSED across [${summaries.map((s) => `${s.browserName}:${s.passed}/${s.total}`).join(", ")}] ===`);
  }

  if (summaries.some((s) => s.failed > 0)) {
    process.exitCode = 1;
  }
}

runSuite().catch((err) => {
  console.error(err);
  process.exit(1);
});
