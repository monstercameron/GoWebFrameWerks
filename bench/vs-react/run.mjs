#!/usr/bin/env node
import http from "node:http";
import fs from "node:fs";
import crypto from "node:crypto";
import path from "node:path";
import os from "node:os";
import { spawn, execSync, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT_DIR = __dirname;

const MIME_TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "application/javascript; charset=utf-8",
  ".mjs": "application/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".wasm": "application/wasm",
  ".svg": "image/svg+xml",
  ".png": "image/png"
};

const MOUNT_FIRST_PAINT_SCENARIOS = [
  "krause-create-1k",
  "krause-replace-1k",
  "core-list-render",
  "deep-render",
  "content-render",
  "core-append",
  "primitive-append"
];

function parseArgs(argv) {
  const opts = {
    target: "react",
    warmups: 5,
    iterations: 15,
    scenario: null,
    vanillaPath: "/vanilla/index.html",
    reactPath: "/react/index.html",
    fwPath: "/fw/index.html"
  };
  for (const arg of argv) {
    if (arg.startsWith("--target=")) opts.target = arg.slice("--target=".length);
    else if (arg.startsWith("--warmups=")) opts.warmups = Number(arg.slice("--warmups=".length));
    else if (arg.startsWith("--iterations=")) opts.iterations = Number(arg.slice("--iterations=".length));
    else if (arg.startsWith("--scenario=")) opts.scenario = arg.slice("--scenario=".length);
    else if (arg.startsWith("--vanilla-url=")) opts.vanillaPath = arg.slice("--vanilla-url=".length);
    else if (arg.startsWith("--react-url=")) opts.reactPath = arg.slice("--react-url=".length);
    else if (arg.startsWith("--fw-url=")) opts.fwPath = arg.slice("--fw-url=".length);
  }
  if (!["vanilla", "react", "fw", "both", "all"].includes(opts.target)) {
    throw new Error(`Invalid --target=${opts.target}. Expected vanilla, react, fw, both, or all.`);
  }
  return opts;
}

function findChromiumBinary() {
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const candidates = [
    path.join(localAppData, "ms-playwright", "chromium-1234", "chrome-win64", "chrome.exe"),
    path.join(localAppData, "ms-playwright", "chromium-1228", "chrome-win64", "chrome.exe"),
    path.join(localAppData, "ms-playwright", "chromium_headless_shell-1234", "chrome-headless-shell-win64", "chrome-headless-shell.exe"),
    path.join(localAppData, "ms-playwright", "chromium_headless_shell-1228", "chrome-headless-shell-win64", "chrome-headless-shell.exe"),
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
  ];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable.");
}

function startStaticServer(rootDir) {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const urlPath = decodeURIComponent((req.url || "/").split("?")[0]);
      const relPath = urlPath === "/" ? "react/index.html" : urlPath.replace(/^\/+/, "");
      const filePath = path.resolve(rootDir, relPath);
      if (!filePath.startsWith(path.resolve(rootDir))) {
        res.writeHead(403);
        res.end("Forbidden");
        return;
      }
      fs.readFile(filePath, (err, data) => {
        if (err) {
          res.writeHead(404);
          res.end(`Not Found: ${relPath}`);
          return;
        }
        const ext = path.extname(filePath).toLowerCase();
        res.writeHead(200, {
          "Content-Type": MIME_TYPES[ext] || "application/octet-stream",
          "Cache-Control": "no-store"
        });
        res.end(data);
      });
    });
    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, port: addr.port });
    });
  });
}

const CHROMIUM_STARTUP_TIMEOUT_MS = 30000;
const CHROMIUM_STARTUP_MAX_ATTEMPTS = 2;

function killProcessTree(proc, force = false) {
  if (!proc || proc.killed || !proc.pid) return;
  try {
    if (process.platform === "win32") {
      execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
    } else {
      proc.kill(force ? "SIGKILL" : "SIGTERM");
    }
  } catch {
    try {
      proc.kill(force ? "SIGKILL" : undefined);
    } catch {}
  }
}

function launchChromiumOnce(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "bench-chrome-"));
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
      "--disable-component-update",
      "--password-store=basic",
      "--use-mock-keychain",
      "--mute-audio",
      "about:blank"
    ];

    const proc = spawn(binaryPath, args, { stdio: ["ignore", "ignore", "pipe"] });
    let stderr = "";
    let settled = false;
    const fail = (err, forceKill = false) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      killProcessTree(proc, forceKill);
      try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
      reject(err);
    };

    const timer = setTimeout(() => {
      const err = new Error(`Timed out waiting for Chromium DevTools port after ${CHROMIUM_STARTUP_TIMEOUT_MS}ms. stderr:\n${stderr}`);
      err.isDevToolsStartupTimeout = true;
      fail(err, true);
    }, CHROMIUM_STARTUP_TIMEOUT_MS);

    proc.stderr.on("data", (chunk) => {
      const text = chunk.toString();
      stderr += text;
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

async function launchChromium(binaryPath) {
  let lastErr = null;
  for (let attempt = 1; attempt <= CHROMIUM_STARTUP_MAX_ATTEMPTS; attempt++) {
    try {
      return await launchChromiumOnce(binaryPath);
    } catch (err) {
      lastErr = err;
      if (!err?.isDevToolsStartupTimeout || attempt >= CHROMIUM_STARTUP_MAX_ATTEMPTS) {
        throw err;
      }
      console.warn(
        `Chromium DevTools port startup timed out (attempt ${attempt}/${CHROMIUM_STARTUP_MAX_ATTEMPTS}); retrying with a fresh browser process...`
      );
    }
  }
  throw lastErr;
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
    if (res.ok) {
      pageTarget = await res.json();
    }
  }
  if (!pageTarget || !pageTarget.webSocketDebuggerUrl) {
    throw new Error(`No page target found on CDP port ${debugPort}`);
  }
  const client = new CDPClient(pageTarget.webSocketDebuggerUrl);
  await client.send("Page.enable");
  await client.send("Runtime.enable");
  client.on("Runtime.exceptionThrown", (params) => {
    const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown";
    console.error("[Page Exception]", desc);
  });
  client.on("Runtime.consoleAPICalled", (params) => {
    if (params.type === "error") {
      console.error("[Page Console Error]", params.args.map((a) => a.value ?? a.description).join(" "));
    }
  });
  return client;
}

function round3(n) {
  return Math.round(n * 1000) / 1000;
}

function computeStats(samples) {
  const sorted = samples.slice().sort((a, b) => a - b);
  const n = sorted.length;
  const mid = Math.floor(n / 2);
  const median = n % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
  const p95Idx = Math.min(n - 1, Math.ceil(n * 0.95) - 1);
  const p95 = sorted[p95Idx];
  const mean = samples.reduce((acc, v) => acc + v, 0) / n;
  return {
    median: round3(median),
    p95: round3(p95),
    mean: round3(mean),
    min: round3(sorted[0]),
    max: round3(sorted[n - 1]),
    samples: sorted.map(round3)
  };
}

async function runTarget(cdp, baseUrl, targetName, targetPath, opts) {
  const url = `${baseUrl}${targetPath}`;
  let loadHandler = null;
  let navTimer = null;
  const loadPromise = new Promise((resolve, reject) => {
    loadHandler = () => {
      cdp.off("Page.loadEventFired", loadHandler);
      if (navTimer) clearTimeout(navTimer);
      resolve();
    };
    cdp.on("Page.loadEventFired", loadHandler);
    navTimer = setTimeout(() => {
      cdp.off("Page.loadEventFired", loadHandler);
      reject(new Error(`Timed out waiting for Page.loadEventFired on ${url}`));
    }, 30000);
  });
  try {
    await cdp.send("Page.navigate", { url });
    await loadPromise;
  } finally {
    if (navTimer) clearTimeout(navTimer);
    if (loadHandler) cdp.off("Page.loadEventFired", loadHandler);
  }

  // Wait for window.__BENCH__ to be initialized (handles async WASM init too)
  const deadline = Date.now() + 30000;
  let info = null;
  while (Date.now() < deadline) {
    info = await cdp.evalAsync(`
      (() => {
        if (!window.__BENCH__) return null;
        return {
          framework: window.__BENCH__.framework,
          version: window.__BENCH__.version || "",
          scenarios: window.__BENCH__.scenarios
        };
      })()
    `);
    if (info) break;
    await new Promise((r) => setTimeout(r, 50));
  }
  if (!info) throw new Error(`Timed out waiting for window.__BENCH__ on ${url}`);

  const scenarios = opts.scenario
    ? info.scenarios.filter((s) => s === opts.scenario)
    : info.scenarios;
  if (scenarios.length === 0) {
    throw new Error(`No matching scenarios found for filter "${opts.scenario}"`);
  }

  console.log(`\nRunning ${targetName} (${info.framework} ${info.version}) - ${scenarios.length} scenarios (${opts.warmups} warmups + ${opts.iterations} measured)`);

  const results = {};
  for (const name of scenarios) {
    for (let w = 0; w < opts.warmups; w++) {
      await cdp.evalAsync(`window.__BENCH__.runScenario(${JSON.stringify(name)})`);
    }
    const samples = [];
    let domNodes = 0;
    let checksum = "";
    for (let i = 0; i < opts.iterations; i++) {
      const out = await cdp.evalAsync(`window.__BENCH__.runScenario(${JSON.stringify(name)})`);
      if (i === 0) {
        domNodes = out.domNodes;
        checksum = out.checksum;
      } else if (out.checksum !== checksum || out.domNodes !== domNodes) {
        throw new Error(
          `Non-deterministic DOM in ${targetName} scenario "${name}" iter ${i}: expected (${domNodes}, ${checksum}), got (${out.domNodes}, ${out.checksum})`
        );
      }
      samples.push(out.ms);
    }
    const stats = computeStats(samples);
    results[name] = {
      ...stats,
      domNodes,
      checksum
    };
  }

  return {
    framework: info.framework,
    version: info.version,
    url,
    warmups: opts.warmups,
    iterations: opts.iterations,
    timestamp: new Date().toISOString(),
    scenarios: results
  };
}

function printSingleTable(report) {
  console.log(`\n=== ${report.framework} ${report.version} (${report.iterations} iters, ${report.warmups} warmups) ===`);
  const header =
    "Scenario".padEnd(28) +
    "Median(ms)".padStart(12) +
    "P95(ms)".padStart(10) +
    "Mean(ms)".padStart(10) +
    "Min(ms)".padStart(10) +
    "Nodes".padStart(8) +
    "Checksum".padStart(12);
  console.log(header);
  console.log("-".repeat(header.length));
  for (const [name, s] of Object.entries(report.scenarios)) {
    console.log(
      name.padEnd(28) +
      s.median.toFixed(3).padStart(12) +
      s.p95.toFixed(3).padStart(10) +
      s.mean.toFixed(3).padStart(10) +
      s.min.toFixed(3).padStart(10) +
      String(s.domNodes).padStart(8) +
      s.checksum.padStart(12)
    );
  }
}

function geoMean(values) {
  const valid = values.filter((v) => Number.isFinite(v) && v > 0);
  if (valid.length === 0) return null;
  const sumLog = valid.reduce((acc, v) => acc + Math.log(v), 0);
  return round3(Math.exp(sumLog / valid.length));
}

function buildComparisonTableHeader(hasVanilla) {
  return (
    "Scenario".padEnd(28) +
    (hasVanilla ? "Vanilla(ms)".padStart(12) : "") +
    "React(ms)".padStart(11) +
    "FW(ms)".padStart(11) +
    "vsReact".padStart(10) +
    (hasVanilla ? "FW/Van".padStart(9) : "") +
    "Parity".padStart(9) +
    "Gate(>=2x)".padStart(11) +
    (hasVanilla ? "  Sanity" : "")
  );
}

function formatComparisonRow(name, entry, hasVanilla) {
  if (entry.error) {
    return `${name.padEnd(28)} ${entry.error.toUpperCase()}`;
  }
  const vanillaCol = hasVanilla
    ? (entry.vanillaMedianMs !== undefined ? entry.vanillaMedianMs.toFixed(3) : "MISSING").padStart(12)
    : "";
  const fwVanCol = hasVanilla
    ? (entry.fwVsVanillaRatio != null ? `${entry.fwVsVanillaRatio.toFixed(2)}x` : "N/A").padStart(9)
    : "";
  const sanityCol = hasVanilla ? `  ${entry.sanityFlag}` : "";
  const speedupCol = (entry.speedupRatio != null && Number.isFinite(entry.speedupRatio)
    ? `${entry.speedupRatio.toFixed(2)}x`
    : "INVALID").padStart(10);
  return (
    name.padEnd(28) +
    vanillaCol +
    entry.reactMedianMs.toFixed(3).padStart(11) +
    entry.fwMedianMs.toFixed(3).padStart(11) +
    speedupCol +
    fwVanCol +
    (entry.domParity ? "OK" : "DIFF").padStart(9) +
    (entry.passed ? "PASS" : "FAIL").padStart(11) +
    sanityCol
  );
}

function compareReports(reactReport, fwReport, vanillaReport = null) {
  const hasVanilla = Boolean(vanillaReport);
  const comparison = {};
  let allPassed = true;
  const sanityWarnings = [];
  const allEntries = [];

  for (const [name, r] of Object.entries(reactReport.scenarios)) {
    const f = fwReport.scenarios[name];
    const v = vanillaReport ? vanillaReport.scenarios[name] : null;
    if (!f) {
      allPassed = false;
      comparison[name] = { error: "missing in fw" };
      allEntries.push([name, comparison[name]]);
      continue;
    }
    if (hasVanilla && !v) {
      allPassed = false;
      comparison[name] = { error: "missing in vanilla" };
      allEntries.push([name, comparison[name]]);
      continue;
    }

    const validFwTiming = Number.isFinite(f.median) && f.median > 0 && Number.isFinite(r.median) && r.median >= 0;
    const ratio = validFwTiming ? round3(r.median / f.median) : null;
    const reactParity = r.checksum === f.checksum && r.domNodes === f.domNodes;
    const vanillaParity = !v || (v.checksum === r.checksum && v.domNodes === f.domNodes && v.checksum === f.checksum && v.domNodes === f.domNodes);
    const parity = reactParity && vanillaParity;
    const passed = validFwTiming && parity && ratio >= 2.0;
    if (!passed) allPassed = false;

    const entry = {
      reactMedianMs: r.median,
      reactP95Ms: r.p95,
      fwMedianMs: f.median,
      fwP95Ms: f.p95,
      speedupRatio: ratio,
      domParity: parity,
      passed
    };

    if (hasVanilla) {
      const fwVsVanillaRatio = v.median > 0 ? round3(f.median / v.median) : null;
      const sanityWarn = v.median > 0 && f.median < v.median * 0.85;
      const sanityFlag = sanityWarn ? "SANITY_WARN (beats vanilla ceiling!)" : "OK";
      if (sanityWarn) sanityWarnings.push(name);
      entry.vanillaMedianMs = v.median;
      entry.vanillaP95Ms = v.p95;
      entry.fwVsVanillaRatio = fwVsVanillaRatio;
      entry.sanityWarn = sanityWarn;
      entry.sanityFlag = sanityFlag;
    }

    comparison[name] = entry;
    allEntries.push([name, entry]);
  }

  const validEntries = allEntries.map(([, e]) => e).filter((e) => !e.error);
  const overallPassCount = validEntries.filter((e) => e.passed).length;
  const overallParityCount = validEntries.filter((e) => e.domParity).length;
  const overallGeoReact = geoMean(validEntries.map((e) => e.speedupRatio));
  const overallGeoVanilla = hasVanilla ? geoMean(validEntries.map((e) => e.fwVsVanillaRatio)) : null;

  const mountEntries = MOUNT_FIRST_PAINT_SCENARIOS
    .filter((name) => comparison[name])
    .map((name) => [name, comparison[name]]);
  const mountValid = mountEntries.map(([, e]) => e).filter((e) => !e.error);
  const mountPassCount = mountValid.filter((e) => e.passed).length;
  const mountGeoReact = geoMean(mountValid.map((e) => e.speedupRatio));
  const mountGeoVanilla = hasVanilla ? geoMean(mountValid.map((e) => e.fwVsVanillaRatio)) : null;

  const mountSubset = {
    scenarios: MOUNT_FIRST_PAINT_SCENARIOS.slice(),
    passedCount: mountPassCount,
    totalCount: mountEntries.length,
    geoMeanSpeedupVsReact: mountGeoReact,
    ...(hasVanilla ? { geoMeanFwVsVanilla: mountGeoVanilla } : {})
  };

  const header = buildComparisonTableHeader(hasVanilla);
  const sep = "-".repeat(header.length);

  console.log("\n=== Benchmark Summary & Mount / First-Paint Subset ===");
  console.log(
    `Overall (${allEntries.length} scenarios): ` +
    `${overallPassCount}/${allEntries.length} Gate (>=2x vs React) PASSED | ` +
    `${overallParityCount}/${allEntries.length} DOM Parity OK | ` +
    `GeoMean vs React: ${overallGeoReact != null ? overallGeoReact.toFixed(2) + "x" : "N/A"}` +
    (hasVanilla ? ` | GeoMean FW/Vanilla: ${overallGeoVanilla != null ? overallGeoVanilla.toFixed(2) + "x" : "N/A"}` : "")
  );
  if (hasVanilla) {
    if (sanityWarnings.length > 0) {
      console.log(`Vanilla Ceiling Sanity Check: SANITY_WARN (${sanityWarnings.length} scenario(s) < 0.85x Vanilla: ${sanityWarnings.join(", ")})`);
    } else {
      console.log("Vanilla Ceiling Sanity Check: OK (all scenarios >= 0.85x Vanilla JS ceiling)");
    }
  }

  console.log(
    `\nMount / First-Paint Subset (${mountEntries.length} scenarios): ` +
    `${mountPassCount}/${mountEntries.length} Gate PASSED | ` +
    `GeoMean vs React: ${mountGeoReact != null ? mountGeoReact.toFixed(2) + "x" : "N/A"}` +
    (hasVanilla ? ` | GeoMean FW/Vanilla: ${mountGeoVanilla != null ? mountGeoVanilla.toFixed(2) + "x" : "N/A"}` : "")
  );
  console.log(header);
  console.log(sep);
  for (const [name, entry] of mountEntries) {
    console.log(formatComparisonRow(name, entry, hasVanilla));
  }

  console.log(hasVanilla ? "\n=== Full Suite: Vanilla JS vs React 19.2.4 vs GoWebFrameWerks ===" : "\n=== Full Suite: GoWebFrameWerks vs React 19.2.4 ===");
  console.log(header);
  console.log(sep);
  for (const [name, entry] of allEntries) {
    console.log(formatComparisonRow(name, entry, hasVanilla));
  }

  return { allPassed, sanityWarnings, mountSubset, comparison };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const binaryPath = findChromiumBinary();
  console.log(`Using Chromium: ${binaryPath}`);

  const { server, port } = await startStaticServer(ROOT_DIR);
  const baseUrl = `http://127.0.0.1:${port}`;
  let chrome = null;
  let cdp = null;

  try {
    chrome = await launchChromium(binaryPath);
    cdp = await connectPageCDP(chrome.port);

    let vanillaReport = null;
    let reactReport = null;
    let fwReport = null;

    if (opts.target === "vanilla" || opts.target === "all") {
      vanillaReport = await runTarget(cdp, baseUrl, "vanilla", opts.vanillaPath, opts);
      printSingleTable(vanillaReport);
      const outPath = path.join(ROOT_DIR, "results-vanilla.json");
      fs.writeFileSync(outPath, JSON.stringify(vanillaReport, null, 2) + "\n");
      console.log(`\nSaved ${outPath}`);
    }

    if (opts.target === "react" || opts.target === "both" || opts.target === "all") {
      reactReport = await runTarget(cdp, baseUrl, "react", opts.reactPath, opts);
      printSingleTable(reactReport);
      const outPath = path.join(ROOT_DIR, "results-react.json");
      fs.writeFileSync(outPath, JSON.stringify(reactReport, null, 2) + "\n");
      console.log(`\nSaved ${outPath}`);
    }

    if (opts.target === "fw" || opts.target === "both" || opts.target === "all") {
      const wasmPath = path.join(ROOT_DIR, "fw", "app.wasm");
      let fwWasmSha256 = null;
      let fwWasmBytes = null;
      if (fs.existsSync(wasmPath)) {
        const raw = fs.readFileSync(wasmPath);
        fwWasmBytes = raw.length;
        fwWasmSha256 = crypto.createHash("sha256").update(raw).digest("hex");
      }
      let gitCommit = null;
      try {
        gitCommit = execSync("git rev-parse HEAD", { cwd: ROOT_DIR, encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).trim();
      } catch {}
      fwReport = await runTarget(cdp, baseUrl, "fw", opts.fwPath, opts);
      fwReport.fwWasmSha256 = fwWasmSha256;
      fwReport.fwWasmBytes = fwWasmBytes;
      fwReport.gitCommit = gitCommit;
      printSingleTable(fwReport);
      const outPath = path.join(ROOT_DIR, "results-fw.json");
      fs.writeFileSync(outPath, JSON.stringify(fwReport, null, 2) + "\n");
      console.log(`\nSaved ${outPath}`);
    }

    if (opts.target === "both" || opts.target === "all") {
      const { allPassed, sanityWarnings, mountSubset, comparison } = compareReports(reactReport, fwReport, vanillaReport);
      const compareOut = {
        timestamp: new Date().toISOString(),
        target: opts.target,
        fwWasmSha256: fwReport?.fwWasmSha256 ?? null,
        fwWasmBytes: fwReport?.fwWasmBytes ?? null,
        gitCommit: fwReport?.gitCommit ?? null,
        allPassed,
        ...(vanillaReport ? { sanityWarnings } : {}),
        mountSubset,
        ...(vanillaReport ? { vanilla: vanillaReport } : {}),
        react: reactReport,
        fw: fwReport,
        comparison
      };
      const outPath = path.join(ROOT_DIR, "results-compare.json");
      fs.writeFileSync(outPath, JSON.stringify(compareOut, null, 2) + "\n");
      console.log(`\nSaved ${outPath}`);
      if (!allPassed) {
        process.exitCode = 1;
      }
    }
  } finally {
    if (cdp) {
      try { cdp.close(); } catch {}
    }
    if (chrome) {
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
    server.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
