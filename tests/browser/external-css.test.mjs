// External global stylesheet (WithExternalCSS) in real Chromium. The page links
// the hashed sheet with a render-blocking <link>, the inline <style> carries
// only component CSS, no rule arrives twice after hydration, a client-side
// toggle or a client-side navigation, the page raises no Content-Security-Policy
// violation, and the computed styles match the default inline page.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import crypto from "node:crypto";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_HASH = "deadbeef5678";
const WASM_URL = `/_fw/assets/app.${BUILD_HASH}.wasm`;

const live = new Set();
function killTree(proc) {
  if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return;
  try {
    process.kill(-proc.pid, "SIGKILL");
  } catch {
    try { proc.kill("SIGKILL"); } catch {}
  }
}
process.on("exit", () => {
  for (const e of live) {
    killTree(e.proc);
    if (e.dir) fs.rmSync(e.dir, { recursive: true, force: true });
  }
  live.clear();
});
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => process.exit(130));

function findChromium() {
  const candidates = [
    process.env.FW_CHROME,
    process.env.CHROME_BIN,
    "/usr/bin/google-chrome-stable",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome"
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("no Chrome found: set FW_CHROME or CHROME_BIN");
}

// launchChromium starts headless Chrome and resolves with its DevTools port.
function launchChromium(binary) {
  return new Promise((resolve, reject) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-prepaint-browser-"));
    const args = [
      "--headless=new",
      "--remote-debugging-port=0",
      `--user-data-dir=${dir}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "about:blank"
    ];
    const proc = spawn(binary, args, { stdio: ["ignore", "pipe", "pipe"], detached: true });
    const entry = { proc, dir };
    live.add(entry);
    let stderr = "";
    let settled = false;
    const finish = (err, port) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (err) {
        killTree(proc);
        fs.rmSync(dir, { recursive: true, force: true });
        live.delete(entry);
        reject(err);
      } else {
        resolve({ proc, port, dir, entry });
      }
    };
    const timer = setTimeout(() => finish(new Error(`Chrome did not open DevTools: ${stderr}`)), 15000);
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on ws:\/\/[^:\s]+:(\d+)/);
      if (m) finish(null, Number(m[1]));
    });
    proc.on("error", (err) => finish(err));
    proc.on("close", (code) => finish(new Error(`Chrome exited early (code ${code}): ${stderr}`)));
  });
}

// CDP is a minimal DevTools client over one page target.
class CDP {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.listeners = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const p = this.pending.get(msg.id);
        if (!p) return;
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
        else p.resolve(msg.result);
      } else if (msg.method) {
        for (const fn of this.listeners.get(msg.method) || []) fn(msg.params);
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
    if (!this.listeners.has(method)) this.listeners.set(method, []);
    this.listeners.get(method).push(fn);
  }

  // nextEvent resolves with the params of the next method event, once.
  nextEvent(method) {
    return new Promise((resolve) => {
      const fn = (params) => {
        const list = this.listeners.get(method);
        list.splice(list.indexOf(fn), 1);
        resolve(params);
      };
      this.on(method, fn);
    });
  }

  async evaluate(expression) {
    const res = await this.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text);
    }
    return res.result?.value;
  }

  close() {
    this.ws.close();
  }
}

// connectPage attaches to the browser's first page target.
async function connectPage(port) {
  for (let i = 0; i < 50; i++) {
    const res = await fetch(`http://127.0.0.1:${port}/json/list`);
    const page = (await res.json()).find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (page) {
      const cdp = new CDP(page.webSocketDebuggerUrl);
      await cdp.send("Page.enable");
      await cdp.send("Runtime.enable");
      await cdp.send("Log.enable");
      return cdp;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("no page target");
}

// spy runs before any page script. It records when data-theme is first set
// (the mutation callback, which runs right after the pre-paint script), and the
// first-contentful-paint time and the attribute value at that paint. It also
const SPY = `window.__CSP__ = []; document.addEventListener("securitypolicyviolation", function (e) { window.__CSP__.push(e.violatedDirective); });`;

// ruleCount counts the CSS rules in every stylesheet, including rules nested in
// @layer blocks, whose cssText contains needle.
const ruleCount = (needle) => `(function () {
  var n = 0;
  function walk(list) {
    for (var i = 0; i < list.length; i++) {
      var r = list[i];
      if (r.type === 1 && r.cssText.indexOf(${JSON.stringify(needle)}) >= 0) n++;
      if (r.cssRules) walk(r.cssRules);
    }
  }
  for (var s = 0; s < document.styleSheets.length; s++) walk(document.styleSheets[s].cssRules);
  return n;
})()`;

// firstDifference names the first element and property whose computed style
// differs between the two dumps, or returns "" when they match.
function firstDifference(a, b) {
  if (a.length !== b.length) return `element count  vs `;
  for (let i = 0; i < a.length; i++) {
    if (a[i] === b[i]) continue;
    const pa = a[i].split(";");
    const pb = b[i].split(";");
    const other = new Set(pb);
    const miss = pa.filter((p) => !other.has(p)).slice(0, 3);
    return `element  : `;
  }
  return "";
}

// computedDump records the computed style of every element, for comparing the
// inline and external pages.
const computedDump = `(function () {
  var out = [];
  var els = document.querySelectorAll("#app *");
  for (var i = 0; i < els.length; i++) {
    var cs = getComputedStyle(els[i]);
    var rec = [els[i].tagName];
    for (var j = 0; j < cs.length; j++) rec.push(cs[j] + ":" + cs.getPropertyValue(cs[j]));
    out.push(rec.join(";"));
  }
  return JSON.stringify(out);
})()`;

const probeStyle = `(function () {
  var el = document.querySelector('[data-testid="probe"]');
  if (!el) return null;
  var cs = getComputedStyle(el);
  return { color: cs.color, padding: cs.paddingTop };
})()`;

function buildFixture() {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-external-css-"));
  live.add({ proc: null, dir: workDir });
  const env = { ...process.env, GOOS: "js", GOARCH: "wasm", GOTOOLCHAIN: "local" };
  const wasmOut = path.join(workDir, `app.${BUILD_HASH}.wasm`);
  execFileSync("go", ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./tests/browser/external-css-app/client"], {
    cwd: REPO_ROOT, env, stdio: "inherit", timeout: 170000
  });
  const nonce = crypto.randomBytes(16).toString("base64url");
  const render = (mode, p) => {
    const out = execFileSync("go", ["run", "./tests/browser/external-css-app/ssrgen", nonce, BUILD_HASH, mode, p], {
      cwd: REPO_ROOT, encoding: "utf8", timeout: 170000, env: { ...process.env, GOTOOLCHAIN: "local" }
    });
    const sep = out.indexOf("\n---HTML---\n");
    const cssSep = out.indexOf("\n---CSS---\n");
    if (sep < 0 || cssSep < 0) throw new Error("ssrgen output has no HTML or CSS separator");
    const sheetHref = out.match(/href="(\/_fw\/assets\/app\.[0-9a-f]{16}\.css)"/);
    return {
      csp: out.slice(0, sep).trim(),
      html: out.slice(sep + "\n---HTML---\n".length, cssSep),
      sheet: sheetHref ? { name: sheetHref[1], css: out.slice(cssSep + "\n---CSS---\n".length) } : null,
    };
  };
  return {
    workDir,
    wasm: fs.readFileSync(wasmOut),
    wasmExec: fs.readFileSync(path.join(execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", env: { ...process.env, GOTOOLCHAIN: "local" } }).trim(), "lib", "wasm", "wasm_exec.js")),
    pages: {
      "/": render("external", "/"),
      "/inline": render("inline", "/inline"),
      "/csr": render("csr", "/csr"),
      "/other": render("external", "/other"),
    },
  };
}

function startServer(fx) {
  const loader = `(async function () {
    var go = new Go();
    var res = await fetch(${JSON.stringify(WASM_URL)});
    var mod = await WebAssembly.compile(await res.arrayBuffer());
    var inst = await WebAssembly.instantiate(mod, go.importObject);
    go.run(inst);
  })();`;
  const server = http.createServer((req, res) => {
    const p = (req.url || "/").split("?")[0];
    const send = (status, type, body, csp) => {
      const headers = { "Content-Type": type };
      if (csp) headers["Content-Security-Policy"] = csp;
      res.writeHead(status, headers);
      res.end(body);
    };
    for (const pg of Object.values(fx.pages)) {
      if (pg.sheet && pg.sheet.name === p) return send(200, "text/css; charset=utf-8", pg.sheet.css);
    }
    if (fx.pages[p]) return send(200, "text/html; charset=utf-8", fx.pages[p].html, fx.pages[p].csp);
    if (p === "/_fw/assets/wasm_exec.js") return send(200, "application/javascript; charset=utf-8", fx.wasmExec);
    if (p === "/_fw/assets/loader.js") return send(200, "application/javascript; charset=utf-8", loader);
    if (p === WASM_URL) return send(200, "application/wasm", fx.wasm);
    send(404, "text/plain", "not found");
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

describe("WithExternalCSS in real Chromium", () => {
  let fx;
  let srv;
  let browser;
  let cdp;
  let exceptions;
  let cspSeen;

  beforeAll(async () => {
    fx = buildFixture();
    srv = await startServer(fx);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    exceptions = [];
    cspSeen = [];
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
    cdp.on("Log.entryAdded", (p) => {
      const t = p.entry?.text || "";
      if (p.entry?.level === "error" && (t.includes("Content Security Policy") || t.includes("Refused"))) cspSeen.push(t);
    });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: SPY });
  }, 240000);

  afterAll(async () => {
    if (cdp) cdp.close();
    if (srv?.server) srv.server.close();
    if (browser) {
      killTree(browser.proc);
      live.delete(browser.entry);
      fs.rmSync(browser.dir, { recursive: true, force: true });
    }
    if (fx?.workDir) fs.rmSync(fx.workDir, { recursive: true, force: true });
  });

  // open loads a page, waits for the wasm client to mount, and returns the
  // page's CSP violations.
  async function open(p) {
    exceptions.length = 0;
    cspSeen.length = 0;
    await cdp.send("Page.navigate", { url: `${srv.base}${p}` });
    await waitFor(`window.__FW_MOUNTED__ === true`);
    return cdp.evaluate(`window.__CSP__`);
  }

  async function waitFor(expr, timeoutMs = 20000) {
    const end = Date.now() + timeoutMs;
    for (;;) {
      if (await cdp.evaluate(`!!(${expr})`)) return;
      if (Date.now() > end) throw new Error(`timed out waiting for ${expr}; exceptions: ${exceptions.join(" | ")}`);
      await new Promise((r) => setTimeout(r, 50));
    }
  }

  test("external page links a hashed sheet before the inline style, and the inline style has no globals", async () => {
    const csp = await open("/");
    const info = await cdp.evaluate(`(function () {
      var link = document.querySelector("link[data-fw-css-ext]");
      var style = document.querySelector("style[data-fw-css]");
      var head = document.head;
      return {
        href: link && link.getAttribute("href"),
        inHead: !!link && link.parentNode === head,
        linkBeforeStyle: !!link && !!style && (link.compareDocumentPosition(style) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
        sheetLoaded: !!link && !!link.sheet && link.sheet.cssRules.length > 0,
        inlineHasGlobals: !!style && style.textContent.indexOf("--accent") >= 0,
      };
    })()`);
    expect(/^\/_fw\/assets\/app\.[0-9a-f]{16}\.css$/.test(info.href ?? "")).toBe(true);
    expect(info.inHead).toBe(true);
    expect(info.linkBeforeStyle).toBe(true);
    expect(info.sheetLoaded).toBe(true);
    expect(info.inlineHasGlobals).toBe(false);
    expect(exceptions).toEqual([]);
    expect(csp).toEqual([]);
  });

  test("default page inlines the globals and has no external link", async () => {
    await open("/inline");
    expect(await cdp.evaluate(`!!document.querySelector("link[data-fw-css-ext]")`)).toBe(false);
    expect(await cdp.evaluate(`document.querySelector("style[data-fw-css]").textContent.indexOf("--accent") >= 0`)).toBe(true);
  });

  test("computed styles match the inline page for every element", async () => {
    await open("/inline");
    const inline = JSON.parse(await cdp.evaluate(computedDump));
    await open("/");
    const external = JSON.parse(await cdp.evaluate(computedDump));
    expect(external.length).toBeGreaterThan(0);
    expect(firstDifference(inline, external)).toBe("");
    expect(await cdp.evaluate(probeStyle)).toEqual({ color: "rgb(1, 2, 3)", padding: "5px" });
  });

  test("each global rule arrives once after hydration and a client-side toggle", async () => {
    await open("/");
    expect(await cdp.evaluate(ruleCount("--accent"))).toBe(1);
    expect(await cdp.evaluate(ruleCount("button.fw-probe"))).toBe(2);
    await cdp.evaluate(`document.querySelector('[data-testid="toggle"]').click()`);
    await waitFor(`document.querySelector('[data-testid="revealed"]')`);
    expect(await cdp.evaluate(ruleCount("rgb(7, 7, 7)"))).toBe(1);
    expect(await cdp.evaluate(ruleCount("--accent"))).toBe(1);
    expect(await cdp.evaluate(ruleCount("button.fw-probe"))).toBe(2);
    expect(await cdp.evaluate(`document.querySelectorAll("link[data-fw-css-ext]").length`)).toBe(1);
    expect(await cdp.evaluate(`getComputedStyle(document.querySelector('[data-testid="revealed"]')).color`)).toBe("rgb(7, 7, 7)");
  });

  test("a client-side navigation keeps the globals and adds no second copy", async () => {
    await open("/");
    await cdp.evaluate(`document.querySelector('[data-testid="nav"]').click()`);
    await waitFor(`document.querySelector('[data-testid="page-other"]')`);
    expect(await cdp.evaluate(probeStyle)).toEqual({ color: "rgb(1, 2, 3)", padding: "5px" });
    expect(await cdp.evaluate(ruleCount("--accent"))).toBe(1);
    expect(await cdp.evaluate(ruleCount("button.fw-probe"))).toBe(2);
    expect(await cdp.evaluate(`document.querySelectorAll("link[data-fw-css-ext]").length`)).toBe(1);
    expect(exceptions).toEqual([]);
    expect(cspSeen).toEqual([]);
  });

  test("a client-rendered shell gets the globals once, from the linked sheet", async () => {
    await open("/csr");
    expect(await cdp.evaluate(`!!document.querySelector("link[data-fw-css-ext]")`)).toBe(true);
    expect(await cdp.evaluate(`document.querySelector("style[data-fw-css]").textContent.indexOf("--accent") >= 0`)).toBe(false);
    expect(await cdp.evaluate(ruleCount("--accent"))).toBe(1);
    expect(await cdp.evaluate(ruleCount("button.fw-probe"))).toBe(2);
    expect(await cdp.evaluate(probeStyle)).toEqual({ color: "rgb(1, 2, 3)", padding: "5px" });
    expect(exceptions).toEqual([]);
  });
});
