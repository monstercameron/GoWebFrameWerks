// virtual.List with Options.Measure in real Chromium: 1,200 messages from one
// line to several screens tall, whose heights the list only learns by drawing
// them.
//
// The page records where every row is after each painted frame, and the tests
// compare one frame with the next. Every step waits for a frame, never for a
// time, so the result does not depend on how fast the machine is.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import crypto from "node:crypto";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { connectPage, findChromium, launchChromium, releaseEntry, trackTemp } from "./chrome_cdp.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_HASH = "deadbeef0213";
const WASM_URL = `/_fw/assets/app.${BUILD_HASH}.wasm`;
const PATHS = ["/", "/fixed", "/chat", "/empty"];

// PROBE runs before the page's own scripts.
const PROBE = `(() => {
  window.__CSP__ = [];
  document.addEventListener("securitypolicyviolation", (e) => window.__CSP__.push(e.violatedDirective));

  // Counts the ResizeObservers in use, and the nodes added or removed inside their callbacks.
  window.probe = { observers: 0, inCallback: false, changedInCallback: 0 };
  const Native = window.ResizeObserver;
  window.ResizeObserver = class extends Native {
    constructor(fn) {
      super((entries, self) => {
        probe.inCallback = true;
        try { fn(entries, self); } finally { probe.inCallback = false; }
      });
      probe.observers++;
    }
    disconnect() { probe.observers--; super.disconnect(); }
  };
  for (const name of ["appendChild", "insertBefore", "removeChild"]) {
    const native = Node.prototype[name];
    Node.prototype[name] = function (...args) {
      if (probe.inCallback) probe.changedInCallback++;
      return native.apply(this, args);
    };
  }

  // corrected sums what the page itself added to a scroll offset. The tests
  // scroll with setScroll, which is not counted.
  probe.corrected = 0;
  const scrollTop = Object.getOwnPropertyDescriptor(Element.prototype, "scrollTop");
  Object.defineProperty(Element.prototype, "scrollTop", {
    ...scrollTop,
    set(v) {
      const from = scrollTop.get.call(this);
      scrollTop.set.call(this, v);
      probe.corrected += scrollTop.get.call(this) - from;
    }
  });
  window.setScroll = (px) => scrollTop.set.call(document.getElementById("list"), px);

  // frame resolves in a task after the next paint: a message sent from an
  // animation frame arrives when that whole frame is done.
  window.frame = () => new Promise((resolve) => requestAnimationFrame(() => {
    const ch = new MessageChannel();
    ch.port1.onmessage = () => resolve();
    ch.port2.postMessage(0);
  }));

  // sample returns the visible rows and their distance from the list's top edge.
  window.sample = () => {
    const list = document.getElementById("list");
    const top = list.getBoundingClientRect().top;
    const rows = [];
    for (const el of list.querySelectorAll("[data-row]")) {
      const r = el.getBoundingClientRect();
      if (r.bottom - top > 0 && r.top - top < list.clientHeight) rows.push({ id: +el.dataset.row, y: r.top - top, bottom: r.bottom - top });
    }
    return { scroll: list.scrollTop, max: list.scrollHeight - list.clientHeight, rows };
  };

  // compare returns how far the rows that are visible in both samples moved,
  // beyond the by pixels that the reader scrolled.
  window.compare = (a, b, by) => {
    const before = new Map(a.rows.map((r) => [r.id, r.y]));
    const common = b.rows.filter((r) => before.has(r.id));
    return {
      common: common.length,
      jump: common.reduce((m, r) => Math.max(m, Math.abs(r.y - (before.get(r.id) - by))), 0)
    };
  };

  // settle waits until nothing moved for three frames.
  window.settle = async () => {
    let last = sample();
    for (let still = 0; still < 3;) {
      await frame();
      const next = sample();
      still = JSON.stringify(next) === JSON.stringify(last) ? still + 1 : 0;
      last = next;
    }
    return last;
  };

  // scrollBy scrolls once per frame and records every painted frame.
  window.scrollSteps = async (steps) => {
    const list = document.getElementById("list");
    const out = { frames: 0, compared: 0, worst: 0, overlaps: 0, blank: 0, corrections: 0, jumps: [] };
    let prev = sample();
    for (const step of steps) {
      const from = list.scrollTop;
      setScroll(from + step);
      const by = list.scrollTop - from, corrected = probe.corrected;
      await frame();
      if (Math.abs(probe.corrected - corrected) > 1) out.corrections++;
      const next = sample();
      const { common, jump } = compare(prev, next, by);
      out.frames++;
      if (common) out.compared++;
      if (!next.rows.length) out.blank++;
      if (jump > 1) out.jumps.push({ frame: out.frames, step, jump });
      out.worst = Math.max(out.worst, jump);
      for (let i = 1; i < next.rows.length; i++) if (next.rows[i].y < next.rows[i - 1].bottom - 0.5) out.overlaps++;
      prev = next;
    }
    return out;
  };

  // change runs fn and returns how far the visible rows moved in the frames after it.
  window.change = async (fn, frames = 4) => {
    const before = sample();
    fn();
    const out = { common: 0, jump: 0 };
    for (let i = 0; i < frames; i++) {
      await frame();
      const c = compare(before, sample(), 0);
      out.common = i ? Math.min(out.common, c.common) : c.common;
      out.jump = Math.max(out.jump, c.jump);
    }
    return { ...out, before, after: sample() };
  };
})();`;

function buildFixture() {
  const workDir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-measure-")));
  const env = { ...process.env, GOTOOLCHAIN: "local" };
  const wasmOut = path.join(workDir, "app.wasm");
  execFileSync("go", ["build", "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", wasmOut, "./tests/browser/measure-app/client"], {
    cwd: REPO_ROOT, env: { ...env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
  });
  const nonce = crypto.randomBytes(16).toString("base64url");
  const pages = {};
  for (const p of PATHS) {
    const out = execFileSync("go", ["run", "./tests/browser/measure-app/ssrgen", nonce, BUILD_HASH, p], {
      cwd: REPO_ROOT, encoding: "utf8", timeout: 170000, env, maxBuffer: 16 << 20
    });
    const sep = out.indexOf("\n---HTML---\n");
    if (sep < 0) throw new Error("ssrgen output has no HTML separator");
    pages[p] = { csp: out.slice(0, sep).trim(), html: out.slice(sep + "\n---HTML---\n".length) };
  }
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", env }).trim();
  return { wasm: fs.readFileSync(wasmOut), wasmExec: fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js")), pages };
}

// domBridge returns the DOM command bridge of the loader that fw build ships.
// The client queues DOM changes in it, so it decides when a change is applied.
function domBridge() {
  const src = fs.readFileSync(path.join(REPO_ROOT, "cmd", "fw", "internal", "builder", "builder.go"), "utf8");
  const start = src.indexOf("  const __fwBatches = new Map();");
  const end = src.indexOf("  if (selectedWasmURL) {", start);
  if (start < 0 || end < 0) throw new Error("the DOM bridge is not where it was in builder.go");
  return src.slice(start, end);
}

// The loader waits for window.startClient with ?wait, so a test can use the
// server's page before the client runs. With ?plain it leaves the bridge out,
// and the client changes the DOM directly.
const LOADER = `if (location.search !== "?plain") {
${domBridge()}
}
(async () => {
  if (location.search === "?wait") await new Promise((resolve) => { window.startClient = resolve; });
  const go = new Go();
  const mod = await WebAssembly.compile(await (await fetch(${JSON.stringify(WASM_URL)})).arrayBuffer());
  go.run(await WebAssembly.instantiate(mod, go.importObject));
})();`;

function startServer(fx) {
  const server = http.createServer((req, res) => {
    const p = (req.url || "/").split("?")[0];
    const send = (type, body, headers = {}) => { res.writeHead(200, { "Content-Type": type, ...headers }); res.end(body); };
    const page = fx.pages[p];
    if (page) return send("text/html; charset=utf-8", page.html, { "Content-Security-Policy": page.csp });
    if (p === "/_fw/assets/wasm_exec.js") return send("application/javascript", fx.wasmExec);
    if (p === "/_fw/assets/loader.js") return send("application/javascript", LOADER);
    if (p === WASM_URL) return send("application/wasm", fx.wasm);
    res.writeHead(404);
    res.end("not found");
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

// mixedSteps returns 350 scroll steps of mixed size. The test starts in the
// middle of the list, so most of them go up into rows that were never drawn,
// where every wrong guess has to be corrected.
function mixedSteps() {
  const out = [];
  for (let i = 0; i < 160; i++) out.push(-[90, 250, 410, 30][i % 4]);
  for (let i = 0; i < 40; i++) out.push(7 + (i % 5));
  for (let i = 0; i < 40; i++) out.push([500, -380, 60][i % 3]);
  for (let i = 0; i < 70; i++) out.push(-[333, 450, 120][i % 3]);
  for (let i = 0; i < 40; i++) out.push([333, 450][i % 2]);
  return out;
}

describe("virtual.List with Measure (real Chromium)", () => {
  let fx, srv, browser, cdp, exceptions;

  beforeAll(async () => {
    fx = buildFixture();
    srv = await startServer(fx);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    exceptions = [];
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
    cdp.on("Runtime.consoleAPICalled", (p) => { if (p.type === "error") exceptions.push(p.args.map((a) => a.value ?? "").join(" ")); });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: PROBE });
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    if (srv?.server) srv.server.close();
    if (browser) releaseEntry(browser.entry);
  });

  const run = (body) => cdp.evaluate(`(async () => { const list = document.getElementById("list"); ${body} })()`);

  async function waitFor(expr) {
    const end = Date.now() + 60000;
    while (!(await cdp.evaluate(`!!(${expr})`))) {
      if (Date.now() > end) throw new Error(`timed out waiting for ${expr}; exceptions: ${exceptions.join(" | ")}`);
      await new Promise((r) => setTimeout(r, 25));
    }
  }

  async function open(p) {
    exceptions.length = 0;
    await cdp.send("Page.navigate", { url: "about:blank" });
    await waitFor(`location.href === "about:blank"`);
    await cdp.send("Page.navigate", { url: srv.base + p });
    if (p.endsWith("?wait")) return waitFor("window.startClient");
    await waitFor("window.__FW_MOUNTED__");
    await run("await settle()");
  }

  // healthy checks what must hold at the end of every test.
  async function healthy() {
    expect(await cdp.evaluate("window.__FW_FALLBACKS__")).toBe(0);
    expect(await cdp.evaluate("window.__CSP__")).toEqual([]);
    expect(await cdp.evaluate("probe.changedInCallback")).toBe(0);
    expect(exceptions).toEqual([]);
  }

  function still(result) {
    if (result.common < 1 || result.jump > 1) {
      const { before, after, ...rest } = result;
      throw new Error(`the visible rows moved: ${JSON.stringify(rest)}\nbefore ${JSON.stringify(before)}\nafter ${JSON.stringify(after)}`);
    }
  }

  test("no visible row jumps in 350 painted frames, wide, narrow and by the wheel", async () => {
    for (const [url, width] of [["/", 700], ["/", 320], ["/?plain", 500]]) {
      await open(url);
      await run(`page.setWidth(${width}); page.toIndex(700); await settle()`);
      const out = await run(`return scrollSteps(${JSON.stringify(mixedSteps())})`);
      expect(out.jumps).toEqual([]);
      expect(out.frames).toBe(350);
      expect(out.compared).toBeGreaterThan(300);
      expect(out.overlaps).toBe(0);
      expect(out.blank).toBe(0);
      expect(out.corrections).toBeGreaterThan(50);
      expect(await cdp.evaluate(`document.querySelectorAll("[data-row]").length < 100`)).toBe(true);
      await healthy();
    }

    // The wheel scrolls outside the page's control. The list's own corrections
    // are recorded, and the rest of the movement is the reader's.
    await open("/");
    await run(`
      page.toIndex(700); await settle();
      const start = probe.corrected;
      window.wheel = { frames: 0, worst: 0, travelled: 0, stop: false };
      wheel.done = (async () => {
        let prev = sample(), fixed = probe.corrected;
        while (!wheel.stop) {
          await frame();
          const next = sample(), by = next.scroll - prev.scroll - (probe.corrected - fixed);
          wheel.worst = Math.max(wheel.worst, compare(prev, next, by).jump);
          wheel.travelled += Math.abs(by);
          wheel.frames++;
          prev = next; fixed = probe.corrected;
        }
        wheel.corrected = probe.corrected - start;
      })();`);
    for (let i = 0; i < 40; i++) {
      await cdp.send("Input.dispatchMouseEvent", { type: "mouseWheel", x: 200, y: 200, deltaX: 0, deltaY: i < 28 ? -400 : 300 });
    }
    const wheel = await run(`await settle(); wheel.stop = true; await wheel.done; return { ...wheel, done: 0 };`);
    expect(wheel.travelled).toBeGreaterThan(5000);
    expect(Math.abs(wheel.corrected)).toBeGreaterThan(100);
    expect(wheel.worst <= 1).toBe(true);
    await healthy();
  });

  test("the same recording finds jumps in a list that trusts its guess", async () => {
    await open("/fixed");
    await run(`page.toIndex(700); await settle()`);
    const out = await run(`return scrollSteps(${JSON.stringify(mixedSteps())})`);
    expect(out.jumps.length).toBeGreaterThan(10);
  });

  test("one ResizeObserver, no browser anchoring, rows in normal flow", async () => {
    await open("/");
    expect(await cdp.evaluate("probe.observers")).toBe(1);
    expect(await run(`return getComputedStyle(list).overflowAnchor`)).toBe("none");
    expect(await run(`return Array.from(list.querySelectorAll("[data-row]")).every((el) => {
      const s = getComputedStyle(el.parentElement); return s.position === "static" && s.transform === "none"; })`)).toBe(true);
    await healthy();
  });

  test("prepended history, removed and moved rows leave the reader's place alone", async () => {
    await open("/");
    // At the very top, where a chat loads older messages.
    still(await run(`return change(() => page.prepend(-50, 50))`));
    await run(`await scrollSteps(Array(20).fill(300)); await settle()`);
    still(await run(`return change(() => page.prepend(-90, 40))`));
    still(await run(`return change(() => page.remove(-90, 60))`));
    // Remove the row at the top edge: the ones below it stay.
    still(await run(`return change(() => page.remove(sample().rows[0].id, 1))`));
    // Move a visible row to the start, as a list sorted by activity does.
    still(await run(`
      await scrollSteps([200, 200]);
      while (sample().rows.length < 3) await scrollSteps([150]);
      return change(() => page.move(sample().rows[0].id, 0))`));
    await healthy();
  });

  test("a row that grows above the reader or at the top edge moves nothing above it", async () => {
    await open("/");
    await run(`await scrollSteps(Array(12).fill(300)); await settle()`);
    still(await run(`
      const first = sample().rows[0].id;
      const above = Array.from(list.querySelectorAll("[data-row]")).map((el) => +el.dataset.row).filter((id) => id < first);
      return change(() => above.forEach((id) => page.setWords(id, 300)))`));
    const top = await run(`
      const first = sample().rows[0];
      page.setWords(first.id, 900); await settle();
      return Math.abs(sample().rows[0].y - first.y) + (sample().rows[0].id === first.id ? 0 : 1000)`);
    expect(top <= 1).toBe(true);
    await healthy();
  });

  test("a new width measures every row again and keeps the top row", async () => {
    await open("/");
    await run(`await scrollSteps(Array(25).fill(350)); await settle()`);
    for (const width of [300, 900, 500]) {
      const moved = await run(`
        const a = sample().rows[0]; page.setWidth(${width});
        let worst = 0;
        for (let i = 0; i < 4; i++) {
          await frame();
          const el = list.querySelector('[data-row="' + a.id + '"]');
          const y = el.getBoundingClientRect().top - list.getBoundingClientRect().top;
          worst = Math.max(worst, Math.abs(y - a.y));
        }
        return { worst, id: a.id }`);
      if (moved.worst > 1) throw new Error(`width ${width}: ${JSON.stringify(moved)}`);
      // Rows drawn before at the old width come back at the new one.
      const back = await run(`await settle(); return scrollSteps(Array(20).fill(-350).concat(Array(20).fill(350)))`);
      expect(back.jumps).toEqual([]);
    }
    await healthy();
  });

  test("ScrollToIndex reaches a row that was never measured and stays on it", async () => {
    await open("/");
    for (const index of [900, 37, 600, 0]) {
      const got = await run(`page.toIndex(${index}); await frame(); const first = sample(); const last = await settle(); return { first, last };`);
      for (const s of [got.first, got.last]) {
        // The row's own top margin is 8px.
        const target = s.rows.find((r) => r.id === index);
        if (!target || Math.abs(target.y - 8) > 1) throw new Error(`row ${index}: ${JSON.stringify(s)}`);
      }
    }
    const end = await run(`page.toIndex(1199); return settle()`);
    expect(end.rows.at(-1).id).toBe(1199);
    expect(Math.abs(end.scroll - end.max) <= 2 || Math.abs(end.rows.at(-1).y - 8) <= 1).toBe(true);
    // ScrollToEnd without StickToEnd goes there once and does not hold on.
    await run(`page.toEnd(); await settle()`);
    still(await run(`return change(() => page.append(5000, 20))`));
    await healthy();
  });

  test("StickToEnd follows the end until the reader scrolls up", async () => {
    await open("/chat");
    const atEnd = `(() => { const s = sample(); return Math.abs(s.scroll - s.max) <= 2 && s.rows.at(-1).id; })()`;
    expect(await cdp.evaluate(atEnd)).toBe(1199);
    // Every painted frame shows the end while messages arrive and one grows.
    const worst = await run(`
      let off = 0;
      for (let i = 0; i < 40; i++) {
        if (i % 4 === 0) page.append(2000 + i, 1);
        page.setWords(2000 + i - (i % 4), 5 + 30 * (i % 4));
        await frame();
        const s = sample();
        if (s.rows.at(-1).id !== 2000 + i - (i % 4)) off = 1e6;
        off = Math.max(off, Math.abs(s.scroll - s.max));
      }
      return off;`);
    expect(worst <= 2).toBe(true);

    await run(`await scrollSteps([-200])`);
    still(await run(`return change(() => { page.append(3000, 5); page.setWords(2036, 400); })`));
    await run(`setScroll(1e9); await settle(); page.append(3100, 3); await settle()`);
    expect(await cdp.evaluate(atEnd)).toBe(3102);
    await healthy();

    // An empty list is at its end, and one that fits stays there as it fills.
    await open("/empty");
    await run(`for (let i = 0; i < 30; i++) { page.append(i, 1); await frame(); } await settle()`);
    expect(await cdp.evaluate(atEnd)).toBe(29);
    await healthy();
  });

  test("the focused row and rows with selected text stay drawn", async () => {
    await open("/");
    await run(`await scrollSteps(Array(10).fill(300)); await settle()`);
    const id = await run(`const id = sample().rows.at(-1).id; list.querySelector('[data-input="' + id + '"]').focus({ preventScroll: true }); return id;`);
    const away = await run(`return scrollSteps(Array(60).fill(400))`);
    expect(away.jumps).toEqual([]);
    expect(await cdp.evaluate("document.activeElement.dataset.input")).toBe(String(id));
    await cdp.send("Input.insertText", { text: "typed" });
    expect(await cdp.evaluate("document.activeElement.value")).toBe("typed");
    const back = await run(`return scrollSteps(Array(75).fill(-400))`);
    expect(back.jumps).toEqual([]);
    expect(await cdp.evaluate("document.activeElement.dataset.input")).toBe(String(id));
    // Without the focus the row goes with the others.
    await run(`document.activeElement.blur(); await scrollSteps(Array(80).fill(400))`);
    expect(await cdp.evaluate(`document.querySelector('[data-row="${id}"]')`)).toBe(null);

    const text = await run(`
      const rows = sample().rows.map((r) => r.id);
      const el = (id) => list.querySelector('[data-row="' + id + '"]');
      getSelection().setBaseAndExtent(el(rows[0]), 0, el(rows.at(-1)), 1);
      const text = getSelection().toString();
      const out = await scrollSteps(Array(40).fill(400));
      return { same: getSelection().toString() === text, length: text.length, drawn: rows.every(el), jumps: out.jumps };`);
    expect(text.length).toBeGreaterThan(0);
    expect(text.same).toBe(true);
    expect(text.drawn).toBe(true);
    expect(text.jumps).toEqual([]);
    await run(`getSelection().removeAllRanges(); await scrollSteps([400, 400])`);
    expect(await cdp.evaluate(`document.querySelectorAll("[data-row]").length < 60`)).toBe(true);
    await healthy();
  });

  test("hydration keeps the server's rows and a place scrolled to before the client ran", async () => {
    await open("/?wait");
    const got = await run(`
      window.server = list.querySelector("[data-row]");
      setScroll(500);
      await frame();
      const before = sample();
      startClient();
      let worst = 0;
      while (!window.__FW_MOUNTED__) await frame();
      for (let i = 0; i < 5; i++) { worst = Math.max(worst, compare(before, sample(), 0).jump); await frame(); }
      return { worst, common: compare(before, sample(), 0).common, kept: window.server.isConnected, rows: (await settle()).rows.length };`);
    expect(got.common).toBeGreaterThan(0);
    expect(got.worst <= 1).toBe(true);
    expect(got.kept).toBe(true);
    const out = await run(`return scrollSteps(Array(30).fill(300).concat(Array(35).fill(-300)))`);
    expect(out.jumps).toEqual([]);
    await healthy();
  });

  test("removing the list stops its observer and pending frame", async () => {
    await open("/");
    // toIndex leaves work for the next frame.
    await run(`page.toIndex(700); page.show(0); await frame(); await frame()`);
    expect(await cdp.evaluate("probe.observers")).toBe(0);
    await run(`page.toIndex(3); page.toEnd(); page.append(9000, 5); await frame()`);
    await run(`page.show(1); await settle()`);
    expect(await cdp.evaluate("probe.observers")).toBe(1);
    const out = await run(`return scrollSteps(Array(20).fill(300))`);
    expect(out.jumps).toEqual([]);
    await healthy();
  });
});
