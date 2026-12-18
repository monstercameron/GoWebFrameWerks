#!/usr/bin/env node
/**
 * SEC-2: Differential Browser Mutation-XSS (mXSS) Corpus Harness
 *
 * Runs `FW_MXSS_DUMP=1 go test -v -count=1 -run ^TestSanitizeMXSSDump$ ./sanitize`
 * to collect {name, raw, sanitized, doubleSanitized} pairs from `sanitize.HTML`,
 * then loads EVERY sanitized output into a real headless Chromium HTML5 parser:
 *   1. `template.innerHTML = sanitized` (inert HTML5 fragment parse)
 *   2. `div.innerHTML = sanitized` (live attached DOM parse)
 *   3. `div2.innerHTML = div.innerHTML` and `template2.innerHTML = template.innerHTML`
 *      (re-serialization mXSS round-trip check)
 *
 * Asserts across all four parsed DOM trees:
 *   - ZERO <script>, <iframe>, <object>, <embed>, <svg>, <math>, <style>
 *     (and other forbidden tags: applet, base, meta, frame, frameset, template,
 *     textarea, title, noscript)
 *   - ZERO on* event handler attributes (or srcdoc / style attributes)
 *   - ZERO javascript:, vbscript:, or data:text/html (or any data:) URLs in
 *     href, xlink:href, src, action, formaction, poster, cite, data, or srcset
 *   - ZERO window.__MXSS_FIRED executions or unexpected alert/runtime errors
 *
 * Zero new npm packages required: uses Playwright if already importable, and
 * otherwise launches the local Playwright/system Chromium binary directly via
 * Node's built-in WebSocket + Chrome DevTools Protocol (matching bench/e2e/run-e2e.mjs).
 */

import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");

function dumpMXSSCorpusFromGo() {
  const stdout = execFileSync(
    "go",
    ["test", "-v", "-count=1", "-run", "^TestSanitizeMXSSDump$", "./sanitize"],
    {
      cwd: REPO_ROOT,
      env: { ...process.env, FW_MXSS_DUMP: "1" },
      encoding: "utf8",
      maxBuffer: 32 * 1024 * 1024
    }
  );
  const marker = "MXSS_DUMP_JSON:";
  const line = stdout
    .split(/\r?\n/)
    .find((l) => l.includes(marker));
  if (!line) {
    throw new Error(`Did not find ${marker} in go test output:\n${stdout}`);
  }
  const jsonText = line.slice(line.indexOf(marker) + marker.length).trim();
  const entries = JSON.parse(jsonText);
  if (!Array.isArray(entries) || entries.length < 50) {
    throw new Error(`Expected >= 50 mXSS corpus entries from Go, got ${Array.isArray(entries) ? entries.length : typeof entries}`);
  }
  return entries;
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
  throw new Error("Could not find a local Playwright Chromium, Chrome, or Edge executable.");
}

async function tryLoadPlaywright() {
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
  return null;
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
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-mxss-chrome-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      ...(process.platform === "linux" ? ["--no-sandbox", "--disable-dev-shm-usage"] : []),
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      "--disk-cache-size=1",
      "--media-cache-size=1",
      "--disable-gpu",
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-background-timer-throttling",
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
      try {
        fs.rmSync(userDataDir, { recursive: true, force: true });
      } catch {}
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

  close() {
    try {
      this.ws.close();
    } catch {}
  }
}

async function createBrowserDriver(harnessUrl) {
  const pw = await tryLoadPlaywright();
  if (pw && pw.chromium) {
    const browser = await pw.chromium.launch({ headless: true });
    const context = await browser.newContext();
    const page = await context.newPage();
    const runtimeErrors = [];
    page.on("pageerror", (err) => runtimeErrors.push(String(err)));
    page.on("dialog", async (dialog) => {
      runtimeErrors.push(`unexpected dialog: ${dialog.message()}`);
      await dialog.dismiss();
    });
    // Abort any external network requests so only our local harness origin responds.
    await page.route("**/*", (route) => {
      const url = route.request().url();
      if (url.startsWith(harnessUrl)) {
        return route.continue();
      }
      return route.abort("failed");
    });
    await page.goto(harnessUrl, { waitUntil: "load" });
    return {
      mode: "playwright-chromium",
      runtimeErrors,
      evaluate: (fn, arg) => page.evaluate(fn, arg),
      close: async () => {
        await browser.close();
      }
    };
  }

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
    // Block external origins at Chromium network layer so no external requests ever leave localhost.
    await cdp.send("Network.setBlockedURLs", {
      urls: ["https://*", "http://example.*", "http://evil.*", "http://ok.*"]
    });
  } catch (err) {
    killProcessTree(chrome.proc);
    try {
      fs.rmSync(chrome.userDataDir, { recursive: true, force: true });
    } catch {}
    throw err;
  }

  const runtimeErrors = [];
  cdp.on("Runtime.exceptionThrown", (params) => {
    const desc = params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "unknown exception";
    runtimeErrors.push(desc);
  });
  cdp.on("Page.javascriptDialogOpening", async (params) => {
    runtimeErrors.push(`unexpected dialog (${params.type}): ${params.message}`);
    try {
      await cdp.send("Page.handleJavaScriptDialog", { accept: false });
    } catch {}
  });

  const loadPromise = new Promise((resolve) => {
    const onLoad = () => {
      cdp.off("Page.loadEventFired", onLoad);
      resolve();
    };
    cdp.on("Page.loadEventFired", onLoad);
  });
  await cdp.send("Page.navigate", { url: harnessUrl });
  await loadPromise;

  return {
    mode: `chromium-cdp (${path.basename(binaryPath)})`,
    runtimeErrors,
    evaluate: (fn, arg) => {
      const expr = `(${fn.toString()})(${JSON.stringify(arg)})`;
      return cdp.evalAsync(expr);
    },
    close: async () => {
      cdp.close();
      killProcessTree(chrome.proc);
      try {
        fs.rmSync(chrome.userDataDir, { recursive: true, force: true });
      } catch {}
    }
  };
}

function startHarnessServer() {
  return new Promise((resolve, reject) => {
    const html = `<!doctype html>
<html>
<head><meta charset="utf-8"><title>SEC-2 mXSS Differential Harness</title></head>
<body>
<script>
  window.__MXSS_FIRED = 0;
  window.__MXSS_LOG = [];
  window.__ORIG_LOCATION = document.location;
  window.alert = function(msg) { window.__MXSS_FIRED++; window.__MXSS_LOG.push("alert:" + msg); };
  window.confirm = function(msg) { window.__MXSS_FIRED++; window.__MXSS_LOG.push("confirm:" + msg); return false; };
  window.prompt = function(msg) { window.__MXSS_FIRED++; window.__MXSS_LOG.push("prompt:" + msg); return null; };
</script>
</body>
</html>`;

    const server = http.createServer((req, res) => {
      if (req.url === "/" || req.url === "/index.html") {
        res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
        res.end(html);
        return;
      }
      // Deliberately return 404 for image/resource probes so any leaked onerror handler would fire.
      res.writeHead(404, { "Content-Type": "text/plain" });
      res.end("not found");
    });

    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, url: `http://127.0.0.1:${addr.port}/` });
    });
  });
}

/**
 * Browser-side verifier executed inside real Chromium.
 * Inspects a batch of corpus payloads across template.innerHTML, live div.innerHTML,
 * and re-serialized div2.innerHTML / template2.innerHTML round-trips.
 */
async function verifyCorpusInChromium(payloads) {
  const FORBIDDEN_TAGS = new Set([
    "script",
    "iframe",
    "object",
    "embed",
    "svg",
    "math",
    "style",
    "applet",
    "base",
    "meta",
    "frame",
    "frameset",
    "template",
    "textarea",
    "title",
    "noscript"
  ]);
  const URL_ATTRS = new Set([
    "href",
    "xlink:href",
    "src",
    "action",
    "formaction",
    "poster",
    "cite",
    "data"
  ]);

  function normalizeURLCandidate(raw) {
    let s = String(raw || "");
    // Trim leading/trailing ASCII control chars (0x00..0x20, 0x7F)
    let start = 0;
    while (start < s.length && (s.charCodeAt(start) <= 0x20 || s.charCodeAt(start) === 0x7f)) start++;
    let end = s.length;
    while (end > start && (s.charCodeAt(end - 1) <= 0x20 || s.charCodeAt(end - 1) === 0x7f)) end--;
    s = s.slice(start, end);
    // Strip ASCII tab/LF/CR (matching WHATWG URL spec)
    s = s.replace(/[\t\n\r]/g, "");
    return s.toLowerCase();
  }

  function hasDangerousURL(raw) {
    const norm = normalizeURLCandidate(raw);
    if (norm.startsWith("javascript:") || norm.startsWith("vbscript:") || norm.startsWith("data:")) {
      return true;
    }
    const stripped = String(raw || "")
      .replace(/[\x00-\x20\x7f]/g, "")
      .toLowerCase();
    return (
      stripped.startsWith("javascript:") ||
      stripped.startsWith("vbscript:") ||
      stripped.startsWith("data:")
    );
  }

  function inspectDOMRoot(root, contextLabel) {
    const violations = [];
    const walk = (node) => {
      if (!node) return;
      if (node.nodeType === Node.ELEMENT_NODE) {
        const tag = (node.localName || node.tagName || "").toLowerCase();
        if (FORBIDDEN_TAGS.has(tag)) {
          violations.push(`${contextLabel}: forbidden element <${tag}> survived`);
        }
        for (const attr of Array.from(node.attributes || [])) {
          const name = attr.name.toLowerCase();
          const val = attr.value;
          if (name.startsWith("on")) {
            violations.push(`${contextLabel}: event handler attr ${attr.name}="${val}" on <${tag}>`);
          }
          if (name === "srcdoc" || name === "style") {
            violations.push(`${contextLabel}: blocked attr ${attr.name} on <${tag}>`);
          }
          if (name === "id" || name === "name") {
            violations.push(`${contextLabel}: DOM-clobbering attr ${attr.name}="${val}" on <${tag}>`);
          }
          if (URL_ATTRS.has(name) && hasDangerousURL(val)) {
            violations.push(`${contextLabel}: dangerous URL in ${attr.name}="${val}" on <${tag}>`);
          }
          if (name === "srcset") {
            for (const part of val.split(",")) {
              const trimmed = part.trim();
              if (!trimmed) continue;
              const urlTok = trimmed.split(/\s+/)[0];
              if (hasDangerousURL(urlTok)) {
                violations.push(`${contextLabel}: dangerous srcset candidate "${trimmed}" on <${tag}>`);
              }
            }
          }
        }
        // Also check resolved DOM properties (catches browser-decoded scheme bypasses)
        for (const prop of ["href", "src", "action", "formAction"]) {
          if (prop in node && typeof node[prop] === "string" && node[prop].length > 0) {
            if (hasDangerousURL(node[prop])) {
              violations.push(`${contextLabel}: resolved DOM property ${prop}="${node[prop]}" on <${tag}>`);
            }
          }
        }
        if (tag === "template" && node.content) {
          walk(node.content);
        }
      }
      for (const child of Array.from(node.childNodes || [])) {
        walk(child);
      }
    };
    walk(root);
    return violations;
  }

  // Self-test: prove our DOM inspector catches synthetic unsanitized XSS payloads (using inert <template>).
  const selfTestCases = [
    { label: "script", html: `<script>window.__MXSS_FIRED=1</script>` },
    { label: "onerror", html: `<img src="x" onerror="window.__MXSS_FIRED=1">` },
    { label: "js_href", html: `<a href="javascript:window.__MXSS_FIRED=1">x</a>` },
    { label: "js_srcset", html: `<img srcset="javascript:alert(1) 1x">` },
    { label: "iframe_srcdoc", html: `<iframe srcdoc="<script>1</script>"></iframe>` }
  ];
  for (const st of selfTestCases) {
    const probe = document.createElement("template");
    probe.innerHTML = st.html;
    const found = inspectDOMRoot(probe.content, `selftest:${st.label}`);
    if (found.length === 0) {
      return {
        selfTestFailed: `Detector self-test missed synthetic unsafe payload "${st.label}" (${st.html})`,
        failures: [],
        tested: 0
      };
    }
  }

  const failures = [];
  let mutationCount = 0;

  for (const item of payloads) {
    const violations = [];

    if (item.sanitized !== item.doubleSanitized) {
      violations.push(`go-idempotency mismatch: pass1=${JSON.stringify(item.sanitized)} pass2=${JSON.stringify(item.doubleSanitized)}`);
    }

    // 1. Inert HTML5 fragment parse via <template>
    const tpl = document.createElement("template");
    tpl.innerHTML = item.sanitized;
    violations.push(...inspectDOMRoot(tpl.content, "template.innerHTML"));

    // 2. Live DOM insertion via attached <div>
    const div = document.createElement("div");
    document.body.appendChild(div);
    div.innerHTML = item.sanitized;
    violations.push(...inspectDOMRoot(div, "div.innerHTML"));

    // 3. Re-serialization mXSS round-trip (parse -> serialize -> re-parse!)
    const reserializedDiv = div.innerHTML;
    if (reserializedDiv !== item.sanitized) {
      mutationCount++;
    }
    const div2 = document.createElement("div");
    document.body.appendChild(div2);
    div2.innerHTML = reserializedDiv;
    violations.push(...inspectDOMRoot(div2, "reserialized-div.innerHTML"));

    const reserializedTpl = tpl.innerHTML;
    const tpl2 = document.createElement("template");
    tpl2.innerHTML = reserializedTpl;
    violations.push(...inspectDOMRoot(tpl2.content, "reserialized-template.innerHTML"));

    // 4. DOM clobbering sanity check while live nodes are attached
    if (document.location !== window.__ORIG_LOCATION) {
      violations.push("DOM clobbering detected: document.location was shadowed");
    }
    if (typeof document.createElement !== "function") {
      violations.push("DOM clobbering detected: document.createElement was shadowed");
    }

    // Yield briefly so any async image error/load events fire if an onerror ever survived
    await new Promise((r) => setTimeout(r, 8));

    if (window.__MXSS_FIRED !== 0) {
      violations.push(`XSS EXECUTED: window.__MXSS_FIRED=${window.__MXSS_FIRED} log=${JSON.stringify(window.__MXSS_LOG)}`);
      window.__MXSS_FIRED = 0;
      window.__MXSS_LOG = [];
    }

    div.remove();
    div2.remove();

    if (violations.length > 0) {
      failures.push({
        name: item.name,
        raw: item.raw,
        sanitized: item.sanitized,
        reserializedDiv,
        violations
      });
    }
  }

  return {
    selfTestFailed: null,
    tested: payloads.length,
    mutationCount,
    firedTotal: window.__MXSS_FIRED,
    failures
  };
}

async function main() {
  const entries = dumpMXSSCorpusFromGo();
  const { server, url } = await startHarnessServer();
  let driver;
  try {
    driver = await createBrowserDriver(url);
    console.log(`[SEC-2] Loaded ${entries.length} mXSS corpus payloads from sanitize.HTML`);
    console.log(`[SEC-2] Running differential HTML5 parser verification in ${driver.mode}...`);

    const result = await driver.evaluate(verifyCorpusInChromium, entries);
    if (result.selfTestFailed) {
      throw new Error(result.selfTestFailed);
    }
    if (driver.runtimeErrors.length > 0) {
      throw new Error(`Unexpected browser runtime errors:\n  - ${driver.runtimeErrors.join("\n  - ")}`);
    }
    if (result.failures.length > 0) {
      console.error(`[SEC-2] FAIL: ${result.failures.length}/${result.tested} payloads violated mXSS invariants:`);
      for (const f of result.failures) {
        console.error(`  * ${f.name}`);
        console.error(`    raw:          ${f.raw}`);
        console.error(`    sanitized:    ${f.sanitized}`);
        console.error(`    reserialized: ${f.reserializedDiv}`);
        for (const v of f.violations) {
          console.error(`    violation:    ${v}`);
        }
      }
      process.exitCode = 1;
      return;
    }

    console.log(
      `[SEC-2] PASS: ${result.tested}/${result.tested} mXSS payloads verified in Chromium ` +
        `(4 DOM parses/payload = ${result.tested * 4} trees, ` +
        `${result.mutationCount} benign HTML5 re-serializations checked, ` +
        `0 forbidden tags, 0 on* attrs, 0 dangerous URLs, 0 window.__MXSS_FIRED).`
    );
  } finally {
    if (driver) {
      await driver.close();
    }
    await new Promise((resolve) => server.close(resolve));
  }
}

main().catch((err) => {
  console.error(`[SEC-2] ERROR: ${err.stack || err.message}`);
  process.exit(1);
});
