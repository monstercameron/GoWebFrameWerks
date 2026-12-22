// Compact hydration markers and h.SVGSymbol in real Chromium. A server-rendered
// list page with conditionals, a suspense boundary and two icons in each of 200
// rows hydrates without a fallback and keeps the server's nodes, every bound
// value updates, icons drawn with <use> paint in the current color and keep
// their accessible names, client-rendered rows draw them too, and the strict
// CSP reports nothing. The page is checked with the icons from a sprite and with
// inline copies, buffered and streamed. It prints the page weight, node counts
// and hydration time of both.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import zlib from "node:zlib";
import crypto from "node:crypto";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { connectPage, findChromium, launchChromium, releaseEntry, trackTemp } from "./chrome_cdp.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_HASH = "deadbeef1850";
const WASM_URL = `/_fw/assets/app.${BUILD_HASH}.wasm`;
const ROWS = 200;

// SPY records CSP violations and, before the client runs, holds on to server
// nodes so the test can tell adoption from replacement.
const SPY = `window.__CSP__ = []; document.addEventListener("securitypolicyviolation", function (e) { window.__CSP__.push(e.violatedDirective); });
document.addEventListener("DOMContentLoaded", function () {
  var li = document.querySelector("#list li");
  var textOf = function (el) { return Array.from(el.childNodes).find(function (n) { return n.nodeType === 3; }); };
  window.__SSR__ = li && { li: li, name: textOf(li.querySelector("span")), total: textOf(document.getElementById("total")) };
});`;

function buildFixture() {
  const workDir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-compact-")));
  const env = { ...process.env, GOTOOLCHAIN: "local" };
  const wasmOut = path.join(workDir, "app.wasm");
  execFileSync("go", ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./tests/browser/compact-app/client"], {
    cwd: REPO_ROOT, env: { ...env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
  });
  const nonce = crypto.randomBytes(16).toString("base64url");
  const render = (mode, p) => {
    const out = execFileSync("go", ["run", "./tests/browser/compact-app/ssrgen", nonce, BUILD_HASH, mode, p], {
      cwd: REPO_ROOT, encoding: "utf8", timeout: 170000, env, maxBuffer: 16 << 20
    });
    const sep = out.indexOf("\n---HTML---\n");
    if (sep < 0) throw new Error("ssrgen output has no HTML separator");
    return { csp: out.slice(0, sep).trim(), html: out.slice(sep + "\n---HTML---\n".length) };
  };
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", env }).trim();
  return {
    wasm: fs.readFileSync(wasmOut),
    wasmExec: fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js")),
    // The stream pages use the same paths, so the client routes them alike.
    pages: { buffered: { "/": render("buffered", "/"), "/inline": render("buffered", "/inline") }, stream: { "/": render("stream", "/") } },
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
  const state = { mode: "buffered" };
  const server = http.createServer((req, res) => {
    const p = (req.url || "/").split("?")[0];
    const send = (type, body, csp) => {
      const headers = { "Content-Type": type };
      if (csp) headers["Content-Security-Policy"] = csp;
      res.writeHead(200, headers);
      res.end(body);
    };
    const page = fx.pages[state.mode][p];
    if (page) return send("text/html; charset=utf-8", page.html, page.csp);
    if (p === "/_fw/assets/wasm_exec.js") return send("application/javascript", fx.wasmExec);
    if (p === "/_fw/assets/loader.js") return send("application/javascript", loader);
    if (p === WASM_URL) return send("application/wasm", fx.wasm);
    res.writeHead(404);
    res.end("not found");
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, state, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

// redPixels decodes a PNG screenshot and counts the pixels close to red.
function redPixels(png) {
  let off = 8;
  let width = 0, height = 0, channels = 4;
  const data = [];
  while (off < png.length) {
    const len = png.readUInt32BE(off);
    const type = png.toString("ascii", off + 4, off + 8);
    const body = png.subarray(off + 8, off + 8 + len);
    if (type === "IHDR") {
      width = body.readUInt32BE(0);
      height = body.readUInt32BE(4);
      channels = body[9] === 6 ? 4 : 3;
    }
    if (type === "IDAT") data.push(body);
    off += 12 + len;
  }
  const raw = zlib.inflateSync(Buffer.concat(data));
  const stride = width * channels;
  let prev = Buffer.alloc(stride);
  let red = 0;
  for (let y = 0; y < height; y++) {
    const filter = raw[y * (stride + 1)];
    const line = Buffer.from(raw.subarray(y * (stride + 1) + 1, (y + 1) * (stride + 1)));
    for (let x = 0; x < stride; x++) {
      const a = x >= channels ? line[x - channels] : 0;
      const b = prev[x];
      const c = x >= channels ? prev[x - channels] : 0;
      let add = 0;
      if (filter === 1) add = a;
      else if (filter === 2) add = b;
      else if (filter === 3) add = (a + b) >> 1;
      else if (filter === 4) {
        const p = a + b - c, pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
        add = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
      }
      line[x] = (line[x] + add) & 255;
    }
    for (let x = 0; x < stride; x += channels) {
      if (line[x] > 200 && line[x + 1] < 60 && line[x + 2] < 60) red++;
    }
    prev = line;
  }
  return red;
}

// weigh counts the bytes and the parsed nodes of a server page, with scripts off
// so the numbers are the server's.
async function weigh(cdp, html) {
  const counts = await cdp.evaluate(`(function () {
    var doc = new DOMParser().parseFromString(${JSON.stringify(html)}, "text/html");
    var n = { elements: 0, texts: 0, comments: 0 };
    var walk = doc.createTreeWalker(doc, NodeFilter.SHOW_ALL);
    for (var node = walk.nextNode(); node; node = walk.nextNode()) {
      if (node.nodeType === 1) n.elements++;
      else if (node.nodeType === 3) n.texts++;
      else if (node.nodeType === 8) n.comments++;
    }
    return n;
  })()`);
  const raw = Buffer.from(html);
  return { raw: raw.length, gzip: zlib.gzipSync(raw, { level: 9 }).length, ...counts };
}

describe("compact markers and SVG symbols in real Chromium", () => {
  let fx;
  let srv;
  let browser;
  let cdp;
  let exceptions;

  beforeAll(async () => {
    fx = buildFixture();
    srv = await startServer(fx);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    exceptions = [];
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
    cdp.on("Runtime.consoleAPICalled", (p) => {
      const t = p.args.map((a) => a.value ?? "").join(" ");
      if (t.includes("FW-")) exceptions.push(t);
    });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: SPY });
    await cdp.send("Accessibility.enable");
  }, 240000);

  afterAll(async () => {
    if (cdp) cdp.close();
    if (srv?.server) srv.server.close();
    if (browser) releaseEntry(browser.entry);
  });

  async function waitFor(expr, timeoutMs = 30000) {
    const end = Date.now() + timeoutMs;
    for (;;) {
      if (await cdp.evaluate(`!!(${expr})`)) return;
      if (Date.now() > end) throw new Error(`timed out waiting for ${expr}; exceptions: ${exceptions.join(" | ")}`);
      await new Promise((r) => setTimeout(r, 25));
    }
  }

  async function open(mode, p) {
    srv.state.mode = mode;
    exceptions.length = 0;
    await cdp.send("Page.navigate", { url: "about:blank" });
    await waitFor(`location.href === "about:blank"`);
    await cdp.send("Page.navigate", { url: `${srv.base}${p}` });
    await waitFor(`window.__FW_MOUNTED__ === true`);
  }

  const text = (sel) => cdp.evaluate(`document.querySelector(${JSON.stringify(sel)}).textContent`);
  const click = (sel) => cdp.evaluate(`document.querySelector(${JSON.stringify(sel)}).click()`);
  const rowText = (i) => cdp.evaluate(`(function (li) { return li.querySelector("span").textContent + "|" + li.querySelector("strong").textContent + "|" + li.querySelector("em").textContent })(document.querySelectorAll("#list li")[${i}])`);

  // unresolved counts the <use> elements that draw nothing.
  const unresolved = () => cdp.evaluate(`Array.from(document.querySelectorAll("#app use")).filter(function (u) { var b = u.getBBox(); return !(b.width > 0 && b.height > 0) || u.namespaceURI !== "http://www.w3.org/2000/svg"; }).length`);

  for (const [mode, p] of [["buffered", "/"], ["buffered", "/inline"], ["stream", "/"]]) {
    test(`${mode} ${p}: hydrates the server's nodes, updates them, and renders new rows`, async () => {
      await open(mode, p);
      await waitFor(`document.getElementById("late") && document.querySelector("#late span").textContent === "loaded 1"`);
      expect(await cdp.evaluate(`window.__FW_FALLBACKS__ + " " + window.__FW_MOUNT_ERR__ + " "`)).toBe("0 undefined ");
      expect(await cdp.evaluate(`document.querySelector("#list li") === window.__SSR__.li && window.__SSR__.name.isConnected && window.__SSR__.total.isConnected`)).toBe(true);
      expect(await rowText(0)).toBe("item-0|1|#1");

      await click("#bump");
      expect(await text("#total")).toBe("2");
      expect(await text("#empty")).toBe("bumped");
      expect(await text("#shown")).toBe("2");
      expect(await text("#late span")).toBe("loaded 2");
      expect(await rowText(0)).toBe("item-0|2|#2");
      expect(await rowText(ROWS - 1)).toBe(`item-${ROWS - 1}|2|#2`);
      expect(await cdp.evaluate(`window.__SSR__.total.nodeValue`)).toBe("2");

      await click("#toggle");
      expect(await text("#hidden")).toBe("hidden");
      await click("#toggle");
      expect(await text("#shown")).toBe("2");
      await click("#swap");
      expect(await rowText(0)).toBe("item-1|2|#2");
      expect(await rowText(1)).toBe("item-0|2|#2");
      await click("#add");
      expect(await rowText(ROWS)).toBe("added-1|2|#2");
      await click("#bump");
      expect(await rowText(ROWS)).toBe("added-1|3|#3");
      await click("#list li button");
      expect(await rowText(0)).toBe("item-0|3|#3");

      if (p === "/") {
        expect(await cdp.evaluate(`document.querySelectorAll("#app use").length`)).toBe(2 * ROWS + 2);
        expect(await cdp.evaluate(`document.querySelectorAll("#app symbol").length`)).toBe(2);
        expect(await unresolved()).toBe(0);
      }
      expect(await cdp.evaluate(`window.__FW_FALLBACKS__`)).toBe(0);
      expect(await cdp.evaluate(`window.__CSP__`)).toEqual([]);
      expect(exceptions).toEqual([]);
    });
  }

  test("a used symbol paints in the current color and keeps its accessible name", async () => {
    await open("buffered", "/");
    const box = await cdp.evaluate(`(function () { var r = document.querySelector("#red svg").getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height }; })()`);
    expect(box.width > 0 && box.height > 0).toBe(true);
    const shot = await cdp.send("Page.captureScreenshot", { format: "png", clip: { ...box, scale: 4 } });
    expect(redPixels(Buffer.from(shot.data, "base64")) > 20).toBe(true);
    const { nodes } = await cdp.send("Accessibility.getFullAXTree");
    const named = nodes.filter((n) => !n.ignored && n.name?.value === "Remove" && /image|img/.test(n.role?.value ?? ""));
    expect(named.length).toBe(ROWS);
    // The sprite takes no space.
    expect(await cdp.evaluate(`document.querySelector("#app symbol").parentNode.getBoundingClientRect().height`)).toBe(0);
  });

  test("page weight, nodes and hydration time", async () => {
    await open("buffered", "/");
    const report = {};
    for (const p of ["/inline", "/"]) {
      report[p] = await weigh(cdp, fx.pages.buffered[p].html);
      const times = [];
      for (let i = 0; i < 9; i++) {
        await open("buffered", p);
        times.push(await cdp.evaluate(`window.__FW_HYDRATE_MS__`));
      }
      times.sort((a, b) => a - b);
      report[p].hydrateMsMedian = Math.round(times[4] * 10) / 10;
    }
    console.log("compact-app " + JSON.stringify(report));
    expect(report["/"].raw < report["/inline"].raw).toBe(true);
  });
});
