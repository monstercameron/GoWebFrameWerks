#!/usr/bin/env node
// Zero-dependency headless Chromium smoke test for examples 01-13.
// Launches each example via `go run ./examples/<dir>/server`, verifies:
//   1. Strict CSP header is emitted and 0 securitypolicyviolation events occur.
//   2. The Wasm client loads (HTTP 200, application/wasm) and hydrates.
//   3. Zero uncaught exceptions and zero console.error messages occur.
//   4. One real user interaction (click/type/submit) mutates the DOM.
//
// Usage:
//   node examples/smoke.mjs          # run all 13 examples
//   node examples/smoke.mjs 01 13    # run selected examples by prefix

import { spawn, execFileSync } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..");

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

async function setInputValue(ctx, selector, value) {
  return ctx.evalAsync(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) throw new Error("missing input: " + ${JSON.stringify(selector)});
    const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
    if (setter) setter.call(el, ${JSON.stringify(value)});
    else el.value = ${JSON.stringify(value)};
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return true;
  })()`);
}

async function clickEl(ctx, selector) {
  return ctx.evalAsync(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) throw new Error("missing element: " + ${JSON.stringify(selector)});
    el.click();
    return true;
  })()`);
}

async function submitForm(ctx, selector) {
  return ctx.evalAsync(`(() => {
    const form = document.querySelector(${JSON.stringify(selector)});
    if (!form) throw new Error("missing form: " + ${JSON.stringify(selector)});
    if (typeof form.requestSubmit === "function") form.requestSubmit();
    else form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    return true;
  })()`);
}

const EXAMPLES = [
  {
    id: "01",
    dir: "01-counter",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector("#inc") && !!document.querySelector("#count")`);
      const before = await ctx.evalAsync(`document.querySelector("#count").textContent.trim()`);
      await clickEl(ctx, "#inc");
      await ctx.waitFor(`document.querySelector("#count").textContent.trim() !== ${JSON.stringify(before)}`);
      const after = await ctx.evalAsync(`document.querySelector("#count").textContent.trim()`);
      const doubled = await ctx.evalAsync(`document.querySelector("#doubled").textContent.trim()`);
      if (after !== "1" || doubled !== "2") {
        throw new Error(`unexpected counter after click: count=${after}, doubled=${doubled} (before=${before})`);
      }
      return `count ${before}->${after}, doubled=${doubled}`;
    }
  },
  {
    id: "02",
    dir: "02-todo-typed-css",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="todo-form"] input')`);
      const before = await ctx.evalAsync(`document.querySelector('[data-testid="total-count"]').textContent.trim()`);
      await setInputValue(ctx, '[data-testid="todo-form"] input', "Smoke todo");
      await submitForm(ctx, '[data-testid="todo-form"]');
      await ctx.waitFor(`document.querySelector('[data-testid="todo-list"]').textContent.includes("Smoke todo")`);
      const after = await ctx.evalAsync(`document.querySelector('[data-testid="total-count"]').textContent.trim()`);
      return `added "Smoke todo" (total: ${before} -> ${after})`;
    }
  },
  {
    id: "03",
    dir: "03-forms-validation",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="submit-btn"]')`);
      await clickEl(ctx, '[data-testid="submit-btn"]');
      await ctx.waitFor(`(() => {
        const s = document.querySelector('[data-testid="form-status"]');
        const e = document.querySelector('[data-testid="error-name"]');
        return (s && s.textContent.trim().length > 0) || (e && e.textContent.trim().length > 0);
      })()`);
      const status = await ctx.evalAsync(`(document.querySelector('[data-testid="form-status"]') || {}).textContent?.trim() || ""`);
      const errName = await ctx.evalAsync(`(document.querySelector('[data-testid="error-name"]') || {}).textContent?.trim() || ""`);
      return `validation fired (${errName || status})`;
    }
  },
  {
    id: "04",
    dir: "04-i18n-rtl-dashboard",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="locale-ar"]')`);
      const before = await ctx.evalAsync(`document.querySelector('[data-testid="dashboard-root"]').getAttribute("dir")`);
      await clickEl(ctx, '[data-testid="locale-ar"]');
      await ctx.waitFor(`document.querySelector('[data-testid="dashboard-root"]').getAttribute("dir") === "rtl"`);
      const after = await ctx.evalAsync(`document.querySelector('[data-testid="dir-value"]').textContent.trim()`);
      return `dir ${before}->${after}`;
    }
  },
  {
    id: "05",
    dir: "05-router-layouts-guards",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('a[href="/items/42?sort=asc"]')`);
      const before = await ctx.evalAsync(`location.pathname`);
      await clickEl(ctx, 'a[href="/items/42?sort=asc"]');
      await ctx.waitFor(`location.pathname === "/items/42"`);
      await ctx.waitFor(`document.querySelector("main").textContent.includes("42")`);
      const after = await ctx.evalAsync(`location.pathname + location.search`);
      return `route ${before}->${after}`;
    }
  },
  {
    id: "06",
    dir: "06-fullstack-rpc-ssr",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('input[placeholder="Write a post..."]')`);
      await setInputValue(ctx, 'input[placeholder="Author"]', "smoke");
      await setInputValue(ctx, 'input[placeholder="Write a post..."]', "Hello from smoke");
      await submitForm(ctx, "form");
      await ctx.waitFor(`document.body.textContent.includes("Created post p-3")`);
      return `RPC CreatePost -> "Created post p-3"`;
    }
  },
  {
    id: "07",
    dir: "07-animations-flip-virtual",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="toggle-drawer-btn"]')`);
      const existedBefore = await ctx.evalAsync(`!!document.querySelector('[data-testid="presence-drawer"]')`);
      await clickEl(ctx, '[data-testid="toggle-drawer-btn"]');
      await ctx.waitFor(`Boolean(document.querySelector('[data-testid="presence-drawer"]')) !== ${existedBefore}`);
      const existedAfter = await ctx.evalAsync(`!!document.querySelector('[data-testid="presence-drawer"]')`);
      return `presence-drawer ${existedBefore}->${existedAfter}`;
    }
  },
  {
    id: "08",
    dir: "08-offline-pwa-idb",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="save-note"]')`);
      await setInputValue(ctx, '[data-testid="note-title"]', "Smoke note");
      await setInputValue(ctx, '[data-testid="note-body"]', "Saved via smoke test");
      await clickEl(ctx, '[data-testid="save-note"]');
      await ctx.waitFor(`Boolean(document.querySelector('[data-testid="notes-list"]')?.textContent?.includes("Smoke note"))`);
      return `note "Smoke note" saved to list`;
    }
  },
  {
    id: "09",
    dir: "09-enterprise-1k-grid",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="btn-tick"]')`);
      const before = await ctx.evalAsync(`document.querySelector('[data-testid="tick-count"]').textContent.trim()`);
      await clickEl(ctx, '[data-testid="btn-tick"]');
      await ctx.waitFor(`document.querySelector('[data-testid="tick-count"]').textContent.trim() !== ${JSON.stringify(before)}`);
      const after = await ctx.evalAsync(`document.querySelector('[data-testid="tick-count"]').textContent.trim()`);
      return `tick-count ${before}->${after}`;
    }
  },
  {
    id: "10",
    dir: "10-parallel-workers",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="btn-prime-map"]')`);
      const before = await ctx.evalAsync(`document.querySelector('[data-testid="prime-map-result"]').textContent.trim()`);
      await clickEl(ctx, '[data-testid="btn-prime-map"]');
      await ctx.waitFor(`(() => {
        const txt = document.querySelector('[data-testid="prime-map-result"]').textContent.trim();
        return txt !== ${JSON.stringify(before)} && txt.length > 0 && !txt.toLowerCase().includes("running");
      })()`, 25000);
      const after = await ctx.evalAsync(`document.querySelector('[data-testid="prime-map-result"]').textContent.trim()`);
      return `prime-map: ${after}`;
    }
  },
  {
    id: "11",
    dir: "11-fullstack-crud-app",
    extraEnv(tmpDir) {
      return { DATA_FILE: path.join(tmpDir, "tasks.json") };
    },
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="login-form"]')`);
      await setInputValue(ctx, 'input[name="username"]', "admin");
      await setInputValue(ctx, 'input[name="password"]', "admin123");
      await submitForm(ctx, '[data-testid="login-form"]');
      await ctx.waitFor(`location.pathname === "/" && !document.querySelector('[data-testid="login-form"]')`, 20000);
      const heading = await ctx.evalAsync(`(document.querySelector("h1") || {}).textContent?.trim() || ""`);
      return `logged in -> / (${heading || "dashboard"})`;
    }
  },
  {
    id: "12",
    dir: "12-notepad-journal",
    async check(ctx) {
      await ctx.waitFor(`!!document.querySelector('[data-testid="sidebar-new-btn"]')`);
      const before = await ctx.evalAsync(`document.querySelector('[data-testid="entry-count"]').textContent.trim()`);
      await clickEl(ctx, '[data-testid="sidebar-new-btn"]');
      await ctx.waitFor(`document.querySelector('[data-testid="entry-count"]').textContent.trim() !== ${JSON.stringify(before)}`);
      const after = await ctx.evalAsync(`document.querySelector('[data-testid="entry-count"]').textContent.trim()`);
      return `entry-count ${before}->${after}`;
    }
  },
  {
    id: "13",
    dir: "13-js-widget-wrappers",
    async check(ctx) {
      await ctx.waitFor(`
        !!document.querySelector('[data-fw-widget-summary="chart"]') &&
        !!document.querySelector('textarea[aria-label="Code editor input"]') &&
        !!document.querySelector('[data-fw-widget-summary="map"]') &&
        !!document.querySelector('[data-fw-widget-summary="data-grid"]')
      `, 15000);
      const before = await ctx.evalAsync(`document.querySelector('[data-testid="snapshot-label"]').textContent.trim()`);
      await clickEl(ctx, '[data-testid="update-widgets"]');
      await ctx.waitFor(`
        document.querySelector('[data-testid="snapshot-label"]').textContent.trim() === "Snapshot: Q2" &&
        document.querySelector('[data-fw-widget-summary="map"]').textContent.includes("New York")
      `);
      const chart = await ctx.evalAsync(`document.querySelector('[data-fw-widget-summary="chart"]').textContent.trim()`);
      return `${before}->Snapshot: Q2, chart="${chart}"`;
    }
  }
];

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
        : [
            "/usr/bin/google-chrome",
            "/usr/bin/chromium",
            "/usr/bin/chromium-browser"
          ];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable (set FW_CHROME_BIN).");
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

function reservePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      srv.close(() => resolve(addr.port));
    });
    srv.on("error", reject);
  });
}

async function waitForHTTP(url, timeoutMs = 90000) {
  const deadline = Date.now() + timeoutMs;
  let lastErr = null;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url, { redirect: "manual" });
      if (res.status >= 200 && res.status < 400) {
        return res;
      }
      lastErr = new Error(`HTTP ${res.status}`);
    } catch (err) {
      lastErr = err;
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${url}: ${lastErr?.message || "unknown"}`);
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-smoke-chrome-"));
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

async function runExample(chrome, browserCDP, example) {
  const started = Date.now();
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), `fw-smoke-${example.dir}-`));
  const port = await reservePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    ADDR: `127.0.0.1:${port}`,
    ...(example.extraEnv ? example.extraEnv(tmpDir) : {})
  };

  let logs = "";
  const srv = spawn("go", ["run", `./examples/${example.dir}/server`], {
    cwd: REPO_ROOT,
    env,
    stdio: ["ignore", "pipe", "pipe"]
  });
  srv.stdout.on("data", (chunk) => { logs += chunk.toString(); });
  srv.stderr.on("data", (chunk) => { logs += chunk.toString(); });

  let targetId = null;
  let pageCDP = null;
  try {
    await waitForHTTP(`${baseUrl}/`, 90000);
    // Verify Strict CSP header is emitted on the entry HTML document.
    const docResp = await fetch(`${baseUrl}/`, { redirect: "follow" });
    const cspHeader = docResp.headers.get("content-security-policy") || "";
    if (!cspHeader) {
      throw new Error("missing Content-Security-Policy header on HTML response");
    }

    const created = await browserCDP.send("Target.createTarget", { url: "about:blank" });
    targetId = created.targetId;
    const targetsRes = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
    const targets = await targetsRes.json();
    const target = targets.find((t) => t.id === targetId && t.webSocketDebuggerUrl);
    if (!target) {
      throw new Error("missing CDP page target");
    }

    pageCDP = new CDPClient(target.webSocketDebuggerUrl);
    const consoleErrors = [];
    const wasmResponses = [];

    pageCDP.on("Runtime.exceptionThrown", (params) => {
      const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "uncaught exception";
      consoleErrors.push(desc);
    });
    pageCDP.on("Runtime.consoleAPICalled", (params) => {
      if (params.type === "error") {
        const text = params.args.map((a) => a.value ?? a.description).join(" ");
        consoleErrors.push(text);
      }
    });
    pageCDP.on("Network.responseReceived", (params) => {
      if (params.response?.url?.endsWith(".wasm")) {
        wasmResponses.push({
          url: params.response.url,
          status: params.response.status,
          mimeType: params.response.mimeType
        });
      }
    });

    await pageCDP.send("Page.enable");
    await pageCDP.send("Runtime.enable");
    await pageCDP.send("Network.enable");
    await pageCDP.send("Page.addScriptToEvaluateOnNewDocument", { source: CSP_LISTENER_SCRIPT });

    const loadPromise = new Promise((resolve) => {
      const handler = () => {
        pageCDP.off("Page.loadEventFired", handler);
        resolve();
      };
      pageCDP.on("Page.loadEventFired", handler);
    });
    await pageCDP.send("Page.navigate", { url: `${baseUrl}/` });
    await loadPromise;

    // Wait for Wasm compilation + runtime mount hook. app/hotswap_wasm.go exposes
    // __FW_HOTSWAP__ before hydration finishes attaching delegated handlers, so
    // give the initial mount turn a brief settle window before submitting forms.
    await pageCDP.waitFor(`Boolean(window.__FW_LOADER__ && window.__FW_LOADER__.module && window.__FW_HOTSWAP__)`, 20000);
    await new Promise((r) => setTimeout(r, 350));
    await pageCDP.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);

    if (wasmResponses.length === 0) {
      throw new Error("no .wasm response observed");
    }
    const okWasm = wasmResponses.find((w) => w.status === 200 && w.mimeType === "application/wasm");
    if (!okWasm) {
      throw new Error(`invalid .wasm response: ${JSON.stringify(wasmResponses)}`);
    }

    const interaction = await example.check(pageCDP);
    await pageCDP.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);

    const cspViolations = await pageCDP.evalAsync(`window.__fwCSPViolations || []`);
    if (cspViolations.length > 0) {
      throw new Error(`CSP violations (${cspViolations.length}): ${JSON.stringify(cspViolations)}`);
    }
    if (consoleErrors.length > 0) {
      throw new Error(`console/page errors (${consoleErrors.length}): ${consoleErrors.join(" | ")}`);
    }

    return {
      ok: true,
      dir: example.dir,
      ms: Date.now() - started,
      wasm: path.basename(new URL(okWasm.url).pathname),
      detail: interaction
    };
  } catch (err) {
    return {
      ok: false,
      dir: example.dir,
      ms: Date.now() - started,
      error: err.message,
      logs: logs.trim().split("\n").slice(-10).join("\n")
    };
  } finally {
    try { pageCDP?.close(); } catch {}
    if (targetId) {
      try { await browserCDP.send("Target.closeTarget", { targetId }); } catch {}
    }
    killProcessTree(srv);
    try { fs.rmSync(tmpDir, { recursive: true, force: true }); } catch {}
  }
}

async function main() {
  const filters = process.argv.slice(2).filter(Boolean);
  const selected =
    filters.length === 0
      ? EXAMPLES
      : EXAMPLES.filter((ex) => filters.some((f) => ex.id === f || ex.dir.startsWith(f)));

  if (selected.length === 0) {
    console.error(`No examples matched filters: ${filters.join(", ")}`);
    process.exit(1);
  }

  const binaryPath = findChromiumBinary();
  console.log(`Using Chromium: ${binaryPath}`);
  const chrome = await launchChromium(binaryPath);
  let browserCDP = null;
  let failed = 0;

  try {
    const res = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
    const targets = await res.json();
    const first = targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (!first) throw new Error("no initial CDP page target found");
    browserCDP = new CDPClient(first.webSocketDebuggerUrl);
    await browserCDP.ready;

    for (const ex of selected) {
      const result = await runExample(chrome, browserCDP, ex);
      if (result.ok) {
        console.log(`PASS  ${result.dir.padEnd(28)} ${String(result.ms).padStart(5)}ms  ${result.wasm}  ${result.detail}`);
      } else {
        failed++;
        console.log(`FAIL  ${result.dir.padEnd(28)} ${String(result.ms).padStart(5)}ms  ${result.error}`);
        if (result.logs) {
          console.log(result.logs.split("\n").map((l) => `      | ${l}`).join("\n"));
        }
      }
    }
  } finally {
    try { browserCDP?.close(); } catch {}
    killProcessTree(chrome.proc);
    try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
  }

  console.log(`\nSummary: ${selected.length - failed}/${selected.length} passed`);
  if (failed > 0) {
    process.exit(1);
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
