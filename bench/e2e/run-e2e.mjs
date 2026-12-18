#!/usr/bin/env node
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const DIST_DIR = path.join(__dirname, "dist");

function findChromiumBinary() {
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const candidates = [
    path.join(localAppData, "ms-playwright", "chromium-1234", "chrome-win64", "chrome.exe"),
    path.join(localAppData, "ms-playwright", "chromium-1228", "chrome-win64", "chrome.exe"),
    path.join(localAppData, "ms-playwright", "chromium_headless_shell-1234", "chrome-headless-shell-win64", "chrome-headless-shell.exe"),
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
  ];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable.");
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

function startGoServer(binPath) {
  return new Promise((resolve, reject) => {
    const proc = spawn(binPath, ["-dist", DIST_DIR, "-addr", "127.0.0.1:0"], {
      cwd: REPO_ROOT,
      stdio: ["ignore", "pipe", "pipe"]
    });
    let stdout = "";
    let stderr = "";
    let settled = false;
    const timer = setTimeout(() => {
      if (!settled) {
        settled = true;
        reject(new Error(`Timed out waiting for Go E2E server. stderr:\n${stderr}`));
      }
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
    proc.on("exit", (code) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        reject(new Error(`Go E2E server exited early (${code}). stderr:\n${stderr}`));
      }
    });
  });
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-e2e-chrome-"));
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
      "--mute-audio",
      "about:blank"
    ];

    const proc = spawn(binaryPath, args, { stdio: ["ignore", "pipe", "pipe"] });
    let stderr = "";
    let settled = false;
    const timer = setTimeout(() => {
      if (!settled) {
        settled = true;
        reject(new Error(`Timed out waiting for Chromium DevTools port. stderr:\n${stderr}`));
      }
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
    proc.on("exit", (code) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        reject(new Error(`Chromium exited early with code ${code}. stderr:\n${stderr}`));
      }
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

async function getPerfMetrics(cdp) {
  const { metrics } = await cdp.send("Performance.getMetrics");
  const map = Object.create(null);
  for (const m of metrics) map[m.name] = m.value;
  return {
    Nodes: map.Nodes ?? 0,
    JSEventListeners: map.JSEventListeners ?? 0,
    JSHeapUsedSize: map.JSHeapUsedSize ?? 0
  };
}

async function settleAndGC(cdp) {
  await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
  try {
    await cdp.send("HeapProfiler.collectGarbage");
  } catch {}
  await cdp.evalAsync(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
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

async function runSuite() {
  const results = [];
  const pageErrors = [];
  let stressSummaryLine = null;
  const serverBin = buildServerBinary();
  let serverProc = null;
  let chrome = null;
  let cdp = null;

  async function runCheck(name, fn) {
    try {
      const detail = await fn();
      results.push({ name, status: "PASS", detail: detail || "" });
      console.log(`PASS: ${name}${detail ? ` (${detail})` : ""}`);
    } catch (err) {
      results.push({ name, status: "FAIL", detail: err.message });
      console.error(`FAIL: ${name} -> ${err.message}`);
    }
  }

  try {
    const srv = await startGoServer(serverBin);
    serverProc = srv.proc;
    const baseUrl = srv.baseUrl;
    console.log(`Go E2E server listening at ${baseUrl}`);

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
      if (params.type === "error") {
        pageErrors.push(text);
      }
      if (params.type === "warn" || params.type === "error" || text.includes("FW_ON_ERROR")) {
        console.log(`[Page ${params.type}]`, text);
      }
    });

    const wasmResponses = [];
    const wasmRequests = [];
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
      // Intercept .wasm briefly via Fetch domain so we can dirty #dirty-input BEFORE Wasm boots!
      await cdp.send("Fetch.enable", { patterns: [{ urlPattern: "*.wasm", requestStage: "Request" }] });
      let pausedWasmReqId = null;
      const pausedPromise = new Promise((resolve) => {
        const h = (params) => {
          if (params.request.url.endsWith(".wasm")) {
            pausedWasmReqId = params.requestId;
            cdp.off("Fetch.requestPaused", h);
            resolve();
          }
        };
        cdp.on("Fetch.requestPaused", h);
      });

      const navPromise = navigateAndWaitLoad(cdp, `${baseUrl}/`);
      await pausedPromise;

      // Wait for SSR DOM #dirty-input to be parsed, then mutate it BEFORE Wasm boots
      await cdp.waitFor(`!!document.getElementById("dirty-input")`, 5000);
      const preBootSet = await cdp.evalAsync(`(() => {
        const inp = document.getElementById("dirty-input");
        if (!inp) return false;
        window.__dirtyEl = inp;
        inp.value = "typed-before-wasm";
        return inp.defaultValue === "initial" && inp.value === "typed-before-wasm";
      })()`);
      assert(preBootSet === true, "failed to set pre-boot dirty input value");

      // Resume Wasm download and disable Fetch interception
      await cdp.send("Fetch.continueRequest", { requestId: pausedWasmReqId });
      await cdp.send("Fetch.disable");
      await navPromise;

      // Wait for Wasm hydration to make #inc-btn reactive
      await cdp.waitFor(`(() => {
        const btn = document.getElementById("inc-btn");
        if (!btn) return false;
        btn.click();
        return document.getElementById("count-val")?.textContent === "1";
      })()`, 20000);

      // Verify pre-boot dirty input was adopted!
      const adoptedVal = await cdp.evalAsync(`({
        sameNode: window.__dirtyEl === document.getElementById("dirty-input"),
        inputVal: document.getElementById("dirty-input")?.value,
        mirror: document.getElementById("input-mirror")?.textContent
      })`);
      assert(adoptedVal.sameNode === true, "hydration fell back to CSR (DOM node replaced)!");
      assert(adoptedVal.inputVal === "typed-before-wasm", `dirty input lost: ${adoptedVal.inputVal}`);
      assert(adoptedVal.mirror === "typed-before-wasm", `input mirror mismatch: ${adoptedVal.mirror}`);

      // Verify live typing after hydration
      await cdp.evalAsync(`(() => {
        const inp = document.getElementById("dirty-input");
        inp.value = "live-typed";
        inp.dispatchEvent(new Event("input", { bubbles: true }));
      })()`);
      const liveMirror = await cdp.waitFor(`document.getElementById("input-mirror")?.textContent === "live-typed"`);
      assert(liveMirror === true, "live input did not update mirror");

      // Verify counter increments to 3
      await cdp.evalAsync(`(() => {
        document.getElementById("inc-btn").click();
        document.getElementById("inc-btn").click();
      })()`);
      await cdp.waitFor(`document.getElementById("count-val")?.textContent === "3"`);

      // Verify javascript: link sanitized to about:blank in live DOM
      const xssHref = await cdp.evalAsync(`document.getElementById("xss-link")?.getAttribute("href")`);
      assert(xssHref === "about:blank", `xss-link href was ${xssHref}`);

      // Verify i18n locale switch en (ltr) -> ar (rtl)
      const beforeI18n = await cdp.evalAsync(`({
        dir: document.getElementById("i18n-box")?.getAttribute("dir"),
        greeting: document.getElementById("i18n-greeting")?.textContent
      })`);
      assert(beforeI18n.dir === "ltr", `initial dir=${beforeI18n.dir}`);
      assert(beforeI18n.greeting === "Hello, World!", `initial greeting=${beforeI18n.greeting}`);

      await cdp.evalAsync(`document.getElementById("lang-btn").click()`);
      await cdp.waitFor(`document.getElementById("i18n-box")?.getAttribute("dir") === "rtl"`);
      const afterI18n = await cdp.evalAsync(`({
        dir: document.getElementById("i18n-box")?.getAttribute("dir"),
        greeting: document.getElementById("i18n-greeting")?.textContent
      })`);
      assert(afterI18n.greeting === "مرحبا، World!", `ar greeting=${afterI18n.greeting}`);

      const cspViolations = await cdp.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations: ${JSON.stringify(cspViolations)}`);

      return "hydrated, pre-boot input adopted, counter=3, dir=rtl, 0 CSP violations";
    });

    // 3. Precompressed Wasm Asset Headers
    await runCheck("Precompressed Wasm Asset Headers", async () => {
      assert(wasmResponses.length > 0, "no .wasm response observed");
      const w = wasmResponses[0];
      const enc = w.headers["content-encoding"] || w.headers["Content-Encoding"] || "";
      const ct = w.headers["content-type"] || w.headers["Content-Type"] || "";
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

      await navigateAndWaitLoad(cdp, `${baseUrl}/stream`);
      await cdp.waitFor(`document.getElementById("stream-resolved")?.textContent === "Streamed Async Payload"`);
      const fallbackStillThere = await cdp.evalAsync(`!!document.getElementById("stream-fallback")`);
      assert(!fallbackStillThere, "stream fallback was not replaced");
      const cspViolations = await cdp.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations on /stream: ${JSON.stringify(cspViolations)}`);
      return `chunks=${streamInfo.chunkCount}, fallback->resolved swapped, 0 CSP violations`;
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

      wasmRequests.length = 0;
      await navigateAndWaitLoad(cdp, `${baseUrl}/parallel`);
      await cdp.waitFor(`!!window.__FW_LOADER__`);

      const wasmCountBefore = wasmRequests.length;
      assert(wasmCountBefore === 1, `expected 1 .wasm fetch on /parallel load, got ${wasmCountBefore}`);

      await cdp.evalAsync(`document.getElementById("run-worker-btn").click()`);
      try {
        await cdp.waitFor(`document.getElementById("worker-status")?.textContent === "done"`, 8000);
      } catch (e) {
        const dbg = await cdp.evalAsync(`({ status: document.getElementById("worker-status")?.textContent, result: document.getElementById("worker-result")?.textContent, loader: !!window.__FW_LOADER__ })`);
        throw new Error(`${e.message} | dbg=${JSON.stringify(dbg)}`);
      }

      const workerOut = await cdp.evalAsync(`document.getElementById("worker-result")?.textContent`);
      const expected = expectedHashBytes(4096);
      assert(workerOut === expected, `worker output mismatch: got ${workerOut}, want ${expected}`);

      const wasmCountAfter = wasmRequests.length;
      assert(wasmCountAfter === 1, `worker spawned extra .wasm fetch! total=${wasmCountAfter}`);

      const cspViolations = await cdp.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations on /parallel: ${JSON.stringify(cspViolations)}`);
      return `${workerOut}, .wasm fetches=${wasmCountAfter}`;
    });

    // 8. Cross-Origin Isolation + SharedRing (/coi)
    await runCheck("COOP/COEP Credentialless + SharedRing (/coi)", async () => {
      const coiRes = await fetch(`${baseUrl}/coi`);
      assert(coiRes.status === 200, `/coi status=${coiRes.status}`);
      assertStrictCSP(coiRes.headers.get("content-security-policy"), "/coi");
      assert(coiRes.headers.get("cross-origin-opener-policy") === "same-origin", "missing COOP same-origin");
      assert(coiRes.headers.get("cross-origin-embedder-policy") === "credentialless", "missing COEP credentialless");

      // COOP: same-origin triggers a browsing-context-group swap in Chromium; open in a fresh tab target.
      const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
      const listRes = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
      const targets = await listRes.json();
      const coiTarget = targets.find((t) => t.id === targetId && t.webSocketDebuggerUrl);
      assert(!!coiTarget, "missing CDP target for /coi");
      const coiCdp = new CDPClient(coiTarget.webSocketDebuggerUrl);
      try {
        await coiCdp.send("Page.enable");
        await coiCdp.send("Runtime.enable");
        await installCSPViolationListener(coiCdp);
        await coiCdp.send("Page.navigate", { url: `${baseUrl}/coi` });
        await coiCdp.waitFor(`!!window.__FW_LOADER__`, 15000);
        const isolated = await coiCdp.evalAsync(`window.crossOriginIsolated === true`);
        assert(isolated === true, "window.crossOriginIsolated is not true on /coi");

        await coiCdp.evalAsync(`document.getElementById("test-sab-btn").click()`);
        await coiCdp.waitFor(`document.getElementById("coi-status")?.textContent === "sab:coi-ok"`, 10000);

        const cspViolations = await coiCdp.evalAsync(`window.__fwCSPViolations`);
        assert(cspViolations.length === 0, `CSP violations on /coi: ${JSON.stringify(cspViolations)}`);
        return "crossOriginIsolated=true, SharedRing read/write ok, 0 CSP violations";
      } finally {
        coiCdp.close();
        cdp.send("Target.closeTarget", { targetId }).catch(() => {});
      }
    });

    // 9. 1,000x Mount/Unmount Stress (/stress)
    await runCheck("1,000x Mount/Unmount Stress (/stress)", async () => {
      const stressRes = await fetch(`${baseUrl}/stress`);
      assert(stressRes.status === 200, `/stress status=${stressRes.status}`);
      assertStrictCSP(stressRes.headers.get("content-security-policy"), "/stress");

      await navigateAndWaitLoad(cdp, `${baseUrl}/stress`);
      await cdp.waitFor(`!!window.__FW_LOADER__`);
      await settleAndGC(cdp);

      const preMetrics = await getPerfMetrics(cdp);

      await cdp.evalAsync(`document.getElementById("run-stress-btn").click()`);
      await cdp.waitFor(`document.getElementById("stress-status")?.textContent === "done"`, 20000);
      await settleAndGC(cdp);

      const postMetrics = await getPerfMetrics(cdp);

      const cycles = await cdp.evalAsync(`document.getElementById("stress-cycles")?.textContent`);
      const mounts = await cdp.evalAsync(`document.getElementById("stress-mounts")?.textContent`);
      const cleanups = await cdp.evalAsync(`document.getElementById("stress-cleanups")?.textContent`);
      const subtreeExists = await cdp.evalAsync(`!!document.getElementById("stress-subtree")`);
      assert(cycles === "1000", `stress cycles=${cycles}`);
      assert(mounts === "1000", `stress mounts=${mounts}, want 1000`);
      assert(cleanups === "1000", `stress cleanups=${cleanups}, want 1000`);
      assert(!subtreeExists, "stress subtree leaked in DOM");

      const nodesDelta = postMetrics.Nodes - preMetrics.Nodes;
      const listenersDelta = postMetrics.JSEventListeners - preMetrics.JSEventListeners;
      assert(nodesDelta <= 10, `DOM Nodes leaked: before=${preMetrics.Nodes}, after=${postMetrics.Nodes}, delta=${nodesDelta}`);
      assert(listenersDelta <= 4, `JSEventListeners leaked: before=${preMetrics.JSEventListeners}, after=${postMetrics.JSEventListeners}, delta=${listenersDelta}`);

      const cspViolations = await cdp.evalAsync(`window.__fwCSPViolations`);
      assert(cspViolations.length === 0, `CSP violations on /stress: ${JSON.stringify(cspViolations)}`);

      stressSummaryLine = `Stress Metrics (1000 cycles): mounts=${mounts}, cleanups=${cleanups}, Nodes ${preMetrics.Nodes}->${postMetrics.Nodes} (delta=${nodesDelta}), JSEventListeners ${preMetrics.JSEventListeners}->${postMetrics.JSEventListeners} (delta=${listenersDelta}), JSHeapUsed ${Math.round(preMetrics.JSHeapUsedSize / 1024)}KB->${Math.round(postMetrics.JSHeapUsedSize / 1024)}KB`;
      return `mounts=${mounts}, cleanups=${cleanups}, Nodes ${preMetrics.Nodes}->${postMetrics.Nodes} (delta=${nodesDelta}), JSEventListeners ${preMetrics.JSEventListeners}->${postMetrics.JSEventListeners} (delta=${listenersDelta}), 0 CSP violations`;
    });

    // 10. Zero Runtime Page Exceptions / Console Errors
    await runCheck("Zero Page Exceptions & Console Errors", async () => {
      assert(pageErrors.length === 0, `page errors: ${pageErrors.join(" | ")}`);
      return "0 exceptions, 0 console errors";
    });

    // 11. Strict-CSP Negative Enforcement Proof (un-nonced inline script must be blocked)
    await runCheck("Strict-CSP Negative Enforcement Proof", async () => {
      const priorViolations = await cdp.evalAsync(`window.__fwCSPViolations.length`);
      assert(priorViolations === 0, `expected 0 prior CSP violations, got ${priorViolations}`);

      await cdp.evalAsync(`(() => {
        const s = document.createElement("script");
        s.textContent = "window.__cspBypass = true;";
        document.head.appendChild(s);
      })()`);

      await cdp.waitFor(`window.__fwCSPViolations.length >= 1`, 5000);
      const probe = await cdp.evalAsync(`({
        bypass: window.__cspBypass === true,
        violations: window.__fwCSPViolations
      })`);
      assert(probe.bypass !== true, "un-nonced inline script executed (CSP bypass)!");
      assert(probe.violations.length >= 1, "CSP violation listener did not record blocked inline script");
      return `inline script blocked (bypass=${probe.bypass}, violations=${probe.violations.length})`;
    });
  } finally {
    if (cdp) {
      try { cdp.close(); } catch {}
    }
    if (chrome) {
      try { chrome.proc.kill(); } catch {}
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
    if (serverProc) {
      try { serverProc.kill(); } catch {}
    }
    try { fs.rmSync(serverBin, { force: true }); } catch {}
  }

  const failed = results.filter((r) => r.status === "FAIL").length;
  console.log(`\n=== E2E Summary: ${results.length - failed}/${results.length} PASSED ===`);
  if (stressSummaryLine) {
    console.log(stressSummaryLine);
  }
  if (failed > 0) {
    process.exitCode = 1;
  }
}

runSuite().catch((err) => {
  console.error(err);
  process.exit(1);
});
