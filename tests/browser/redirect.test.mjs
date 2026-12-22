// A guard redirect on the first page load, in real Chromium. The address bar
// shows the target, the old address leaves the session history, and Back and
// Forward step over it, for client-rendered and hydrated pages.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import crypto from "node:crypto";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { trackTemp, releaseEntry, findChromium, launchChromium, connectPage } from "./chrome_cdp.mjs";

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");
const BUILD_HASH = "deadbeef5678";
const WASM_URL = `/_fw/assets/app.${BUILD_HASH}.wasm`;
const SSR_COOKIE = "fw_ssr=1";

// SPY runs before any page script and records the history length of the load.
const SPY = `window.__LEN__ = history.length;`;

function buildFixture() {
  const workDir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-redirect-")));
  const env = { ...process.env, GOTOOLCHAIN: "local" };
  const wasmOut = path.join(workDir, "app.wasm");
  execFileSync("go", ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./tests/browser/redirect-app/client"], {
    cwd: REPO_ROOT, env: { ...env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
  });
  const nonce = crypto.randomBytes(16).toString("base64url");
  const pages = JSON.parse(execFileSync("go", ["run", "./tests/browser/redirect-app/ssrgen", nonce, BUILD_HASH, "/plain", "/old", "/new", "/other", "/app/old"], {
    cwd: REPO_ROOT, encoding: "utf8", env, timeout: 170000
  }));
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", env }).trim();
  return {
    ...pages,
    wasm: fs.readFileSync(wasmOut),
    wasmExec: fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js")),
  };
}

// startServer serves the shell for every page path. With the fw_ssr cookie it
// serves the server-rendered document instead. /repo/ is the shell with a base
// element, as "fw export --base /repo/" writes it.
function startServer(fx) {
  const loader = `(async function () {
    var go = new Go();
    var res = await fetch(${JSON.stringify(WASM_URL)});
    var mod = await WebAssembly.compile(await res.arrayBuffer());
    go.run(await WebAssembly.instantiate(mod, go.importObject));
  })();`;
  const server = http.createServer((req, res) => {
    const p = (req.url || "/").split("?")[0];
    const send = (type, body) => {
      res.writeHead(200, { "Content-Type": type });
      res.end(body);
    };
    if (p === "/_fw/assets/wasm_exec.js") return send("application/javascript", fx.wasmExec);
    if (p === "/_fw/assets/loader.js") return send("application/javascript", loader);
    if (p === WASM_URL) return send("application/wasm", fx.wasm);
    if (p === "/favicon.ico") return send("image/x-icon", "");
    if (p === "/repo/") return send("text/html; charset=utf-8", fx.shell.replace(/<head[^>]*>/, (m) => `${m}<base href="/repo/">`));
    const ssr = (req.headers.cookie || "").includes(SSR_COOKIE);
    send("text/html; charset=utf-8", (ssr && fx.ssr[p]) || fx.shell);
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

describe("guard redirect on the first page load in real Chromium", () => {
  let srv;
  let browser;
  let cdp;
  const exceptions = [];

  beforeAll(async () => {
    srv = await startServer(buildFixture());
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: SPY });
  }, 240000);

  afterAll(async () => {
    if (cdp) cdp.close();
    if (srv?.server) srv.server.close();
    if (browser) releaseEntry(browser.entry);
  });

  async function waitFor(expr, timeoutMs = 20000) {
    const end = Date.now() + timeoutMs;
    for (;;) {
      let ok = false;
      // A document swap can destroy the context while this runs.
      try { ok = await cdp.evaluate(`!!(${expr})`); } catch {}
      if (ok) return;
      if (Date.now() > end) throw new Error(`timed out waiting for ${expr}; exceptions: ${exceptions.join(" | ")}`);
      await new Promise((r) => setTimeout(r, 50));
    }
  }

  const address = () => cdp.evaluate(`location.pathname + location.search + location.hash`);
  const shown = (name) => waitFor(`window.__FW_MOUNTED__ === true && document.querySelector('[data-testid="page"][data-name="${name}"]')`);
  const click = (id) => cdp.evaluate(`document.querySelector('[data-testid="${id}"]').click()`);

  async function load(p, name) {
    await cdp.send("Page.navigate", { url: srv.base + p });
    await shown(name);
  }

  // open loads /plain, then p, so that the entry before the redirect is known.
  async function open(p, name, ssr = false) {
    exceptions.length = 0;
    await cdp.send("Network.clearBrowserCookies");
    if (ssr) await cdp.send("Network.setCookie", { name: "fw_ssr", value: "1", url: srv.base });
    await load("/plain", "plain");
    await cdp.send("Page.resetNavigationHistory");
    await load(p, name);
  }

  for (const ssr of [false, true]) {
    const kind = ssr ? "hydrated" : "client-rendered";

    test(`${kind}: the target replaces the old address, and Back steps over it`, async () => {
      await open("/old", "new", ssr);
      expect(await cdp.evaluate(`document.querySelector("#app").hasAttribute("data-fw-root")`)).toBe(ssr);
      expect(await address()).toBe("/new?view=data#section");
      // One entry for /plain and one for the redirected load.
      expect(await cdp.evaluate(`[window.__LEN__, history.length]`)).toEqual([2, 2]);

      await click("nav");
      await shown("other");
      expect(await address()).toBe("/other");
      expect(await cdp.evaluate(`history.length`)).toBe(3);

      await cdp.evaluate(`history.back()`);
      await shown("new");
      expect(await address()).toBe("/new?view=data#section");
      await cdp.evaluate(`history.forward()`);
      await shown("other");
      await cdp.evaluate(`history.back()`);
      await shown("new");

      await cdp.evaluate(`history.back()`);
      await shown("plain");
      expect(await address()).toBe("/plain");
      expect(exceptions).toEqual([]);
    });

    test(`${kind}: a reload opens the target itself`, async () => {
      await open("/old", "new", ssr);
      await cdp.evaluate(`window.__FW_MOUNTED__ = false`);
      await cdp.send("Page.reload");
      await shown("new");
      expect(await address()).toBe("/new?view=data#section");
      expect(await cdp.evaluate(`history.length`)).toBe(2);
    });

    test(`${kind}: a redirect under a path prefix keeps the prefix`, async () => {
      await open("/app/old", "app-new", ssr);
      expect(await address()).toBe("/app/new?view=data");
    });
  }

  test("a chain of redirects shows the last target", async () => {
    await open("/older", "new");
    expect(await address()).toBe("/new?view=data#section");
    expect(await cdp.evaluate(`history.length`)).toBe(2);
  });

  test("the first load matches a redirect during navigation", async () => {
    await open("/other", "other");
    await click("nav-old");
    await shown("new");
    const navigated = await address();
    await open("/old", "new");
    expect(await address()).toBe(navigated);
  });

  test("hash mode under a base path changes only the hash route", async () => {
    await open("/repo/#/old", "new");
    expect(await address()).toBe("/repo/#/new?view=data");
    expect(await cdp.evaluate(`history.length`)).toBe(2);
    await click("nav");
    await shown("other");
    await cdp.evaluate(`history.back()`);
    await shown("new");
    expect(await address()).toBe("/repo/#/new?view=data");
  });

  test("a load without a redirect keeps its address", async () => {
    await open("/new?a=1&b=%20x#section", "new");
    expect(await address()).toBe("/new?a=1&b=%20x#section");
    expect(await cdp.evaluate(`history.length`)).toBe(2);
  });

  test("Arrival tells a first load, a link, Back, Forward and a reload apart", async () => {
    const arrival = () => cdp.evaluate(`document.querySelector('[data-testid="page"]').dataset.arrival`);
    await open("/new", "new");
    expect(await arrival()).toBe("first");
    await click("nav");
    await shown("other");
    expect(await arrival()).toBe("link");
    await cdp.evaluate(`history.back()`);
    await shown("new");
    expect(await arrival()).toBe("history");
    await cdp.evaluate(`history.forward()`);
    await shown("other");
    expect(await arrival()).toBe("history");
    await cdp.evaluate(`window.__FW_MOUNTED__ = false`);
    await cdp.send("Page.reload");
    await shown("other");
    expect(await arrival()).toBe("reload");
    await click("nav-old");
    await shown("new");
    expect(await arrival()).toBe("link");
    expect(exceptions).toEqual([]);
  });
});
