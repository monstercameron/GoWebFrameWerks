// Boot state, download progress and load modes in real Chromium, against a
// release build of a small SSR app (tests/browser/boot-app/testdata). It covers
// #170 (the minified loader boots under SRI), #164 (data-fw-boot, fw:boot-progress,
// fw:boot-error and the indicator) and #168 (WithClientLoad start points, and
// one Wasm request in every mode). Network faults are injected with the Fetch
// domain, so a failed download and a tampered module are real browser events.
import http from "node:http";
import fs from "node:fs";
import net from "node:net";
import path from "node:path";
import os from "node:os";
import { execFileSync, spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { connectPage, findChromium, launchChromium, releaseEntry, trackProcess, trackTemp } from "./chrome_cdp.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const FIXTURE = path.join(__dirname, "boot-app", "testdata");
const MODES = ["eager", "after-paint", "idle"];

// The recorder runs before any page script, in every navigation.
const RECORDER = `(function(){
  var st = window.__BOOT__ = { states: [], progress: [], errors: [], loadAt: null, frames: [], doneAt: null };
  window.addEventListener("load", function () { st.loadAt = performance.now(); });
  window.addEventListener("fw:boot-progress", function (e) { st.progress.push(e.detail); });
  window.addEventListener("fw:boot-error", function (e) { st.errors.push(e.detail); });
  new MutationObserver(function (list) {
    for (var i = 0; i < list.length; i++) {
      st.states.push([performance.now(), document.documentElement.getAttribute("data-fw-boot")]);
    }
  }).observe(document, { attributes: true, subtree: true, attributeFilter: ["data-fw-boot"] });
  // Samples the indicator's opacity each frame until boot settles, so a flash
  // before the 300ms delay would show up as a non-zero opacity.
  function sample() {
    var s = document.documentElement.getAttribute("data-fw-boot");
    var el = document.querySelector(".fw-boot");
    if (el && st.doneAt === null) {
      st.frames.push([performance.now(), getComputedStyle(el).opacity, getComputedStyle(el).display, s]);
    }
    if (s === "ready" || s === "error") { if (st.doneAt === null) st.doneAt = performance.now(); }
    if (st.doneAt === null || performance.now() - st.doneAt < 50) requestAnimationFrame(sample);
  }
  requestAnimationFrame(sample);
})();`;

// buildProbe builds the release app once: the fw CLI, a fresh scaffold with the
// probe fixture copied in, and `fw release`. It returns the dist directory and
// the built server binary, which serves the dist through its embedded assets.
function buildProbe() {
  const work = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-boot-")));
  const env = { ...process.env, GOTOOLCHAIN: "local" };
  const fw = path.join(work, "fw");
  execFileSync("go", ["build", "-o", fw, "."], { cwd: path.join(REPO_ROOT, "cmd", "fw"), env, stdio: "inherit", timeout: 170000 });
  execFileSync(fw, ["new", "app"], { cwd: work, env, stdio: "inherit", timeout: 170000 });
  const app = path.join(work, "app");
  const copy = (from, to) => {
    fs.mkdirSync(path.dirname(path.join(app, to)), { recursive: true });
    fs.copyFileSync(path.join(FIXTURE, from), path.join(app, to));
  };
  copy("ui/app.go", "ui/app.go");
  copy("server/main.go", "cmd/server/main.go");
  execFileSync("go", ["mod", "edit", `-replace=github.com/monstercameron/GoWebFrameWerks=${REPO_ROOT}`], { cwd: app, env, timeout: 170000 });
  execFileSync("go", ["mod", "tidy"], { cwd: app, env, stdio: "inherit", timeout: 170000 });
  execFileSync(fw, ["release"], { cwd: app, env, stdio: "inherit", timeout: 470000 });
  const dist = path.join(app, "dist");
  const wasmName = fs.readdirSync(dist).find((f) => /^app\..*\.wasm$/.test(f));
  return { app, dist, wasmName, server: path.join(app, "bin", "server") };
}

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.once("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

// startServer runs the probe server in one load mode and waits until it answers.
async function startServer(bin, mode) {
  const port = await freePort();
  const proc = spawn(bin, [], { env: { ...process.env, ADDR: `127.0.0.1:${port}`, BOOT_LOAD: mode }, stdio: "ignore", detached: true });
  const entry = trackProcess(proc);
  const base = `http://127.0.0.1:${port}`;
  for (let i = 0; i < 100; i++) {
    try {
      const res = await fetch(`${base}/`);
      await res.arrayBuffer();
      return { base, port, proc, entry, mode };
    } catch {
      await new Promise((r) => setTimeout(r, 100));
    }
  }
  throw new Error(`server for ${mode} did not start`);
}

describe("boot state, progress and load modes in real Chromium", () => {
  let build;
  let servers = {};
  let browser;
  let cdp;
  let policy;
  let held;
  let wasmRequests;
  let exceptions;
  let cspLog;
  let fetchErrors;
  let wasmBytes;

  beforeAll(async () => {
    build = buildProbe();
    wasmBytes = fs.readFileSync(path.join(build.dist, build.wasmName));
    for (const m of MODES) servers[m] = await startServer(build.server, m);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    policy = {};
    held = [];
    wasmRequests = [];
    exceptions = [];
    cspLog = [];
    fetchErrors = [];
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
    cdp.on("Log.entryAdded", (p) => {
      const t = p.entry?.text || "";
      if (p.entry?.level === "error" && (t.includes("Content Security Policy") || t.includes("Refused") || t.includes("integrity"))) cspLog.push(t);
    });
    cdp.on("Network.requestWillBeSent", (p) => {
      if (/\/_fw\/assets\/app\..*\.wasm/.test(p.request.url)) wasmRequests.push({ url: p.request.url, at: p.timestamp });
    });
    cdp.on("Fetch.requestPaused", (p) => {
      handlePaused(p).catch((err) => fetchErrors.push(String(err)));
    });
    await cdp.send("Fetch.enable", {
      patterns: [{ urlPattern: "*/slow.png" }, { urlPattern: "*/_fw/assets/app.*.wasm" }]
    });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: RECORDER });
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    for (const m of MODES) if (servers[m]) releaseEntry(servers[m].entry);
    if (browser) releaseEntry(browser.entry);
  });

  // handlePaused applies the current policy: hold the slow image, fail or
  // tamper with the Wasm module, otherwise let the request through.
  async function handlePaused(p) {
    const url = p.request.url;
    if (url.endsWith("/slow.png") && policy.holdSlow) {
      held.push(p.requestId);
      return;
    }
    if (/\/_fw\/assets\/app\..*\.wasm/.test(url)) {
      if (policy.failWasm) {
        await cdp.send("Fetch.failRequest", { requestId: p.requestId, errorReason: "Failed" });
        return;
      }
      if (policy.status) {
        await cdp.send("Fetch.fulfillRequest", {
          requestId: p.requestId,
          responseCode: policy.status,
          responseHeaders: [{ name: "Content-Type", value: "text/plain" }],
          body: Buffer.from("gone").toString("base64")
        });
        return;
      }
      if (policy.tamperWasm) {
        const body = Buffer.from(wasmBytes);
        body[Math.floor(body.length / 2)] ^= 0xff;
        await cdp.send("Fetch.fulfillRequest", {
          requestId: p.requestId,
          responseCode: 200,
          responseHeaders: [{ name: "Content-Type", value: "application/wasm" }],
          body: body.toString("base64")
        });
        return;
      }
    }
    await cdp.send("Fetch.continueRequest", { requestId: p.requestId });
  }

  function releaseHeld() {
    const ids = held.splice(0);
    return Promise.all(ids.map((requestId) => cdp.send("Fetch.continueRequest", { requestId }).catch(() => {})));
  }

  beforeEach(async () => {
    policy = {};
    exceptions.length = 0;
    cspLog.length = 0;
    fetchErrors.length = 0;
    wasmRequests.length = 0;
    await cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-motion", value: "no-preference" }] });
    await navigateAndSettle(`${servers.eager.base}/_fw/assets/fw-manifest.json`);
  });

  async function navigateAndSettle(url) {
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url });
    await loaded;
  }

  async function waitFor(expr, timeoutMs = 20000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      if (await cdp.evaluate(expr)) return;
      await new Promise((r) => setTimeout(r, 30));
    }
    throw new Error(`timed out waiting for ${expr}`);
  }

  // openPage navigates to the probe in mode and waits for hydration to mount.
  async function openPage(mode, { wait = true } = {}) {
    wasmRequests.length = 0;
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url: `${servers[mode].base}/` });
    if (wait) {
      await loaded;
      await waitFor(`window.__FW_WASM_READY__ === true || document.documentElement.getAttribute("data-fw-boot") === "error"`);
    }
  }

  function record() {
    return cdp.evaluate(`JSON.stringify({
      boot: window.__BOOT__,
      attr: document.documentElement.getAttribute("data-fw-boot"),
      mounted: window.__FW_WASM_READY__ === true,
      mountErr: window.__FW_MOUNT_ERR__ || null,
      wasmEntries: performance.getEntriesByType("resource").filter((e) => /\\.wasm$/.test(e.name)).map((e) => ({ start: e.startTime, transfer: e.transferSize })),
      loadEnd: (performance.getEntriesByType("navigation")[0] || {}).loadEventEnd || 0,
      loaderIntegrity: (document.querySelector('script[src*="/_fw/assets/loader."]') || {}).integrity || "",
      loaderRan: !!window.__FW_LOADER__
    })`).then((s) => JSON.parse(s));
  }

  test("#170 the minified loader runs under SRI, and the release loader is minified", async () => {
    await openPage("eager");
    const loaderSrc = await cdp.evaluate(`document.querySelector('script[src*="/_fw/assets/loader."]')?.getAttribute("src") || ""`);
    const r = await record();
    expect(r.loaderRan).toBe(true);
    expect(r.loaderIntegrity.startsWith("sha384-")).toBe(true);
    expect(r.mountErr).toBe(null);
    expect(exceptions).toEqual([]);
    expect(cspLog).toEqual([]);
    expect(fetchErrors).toEqual([]);
    expect(loaderSrc.length > 0).toBe(true);
    expect(loaderSrc.startsWith("/_fw/assets/loader.")).toBe(true);
    const text = await (await fetch(`${servers.eager.base}${loaderSrc}`)).text();
    // A minified script has no indented lines and no comments.
    expect(/^\s{2,}\S/m.test(text)).toBe(false);
    expect(/\/\/ |\/\*/.test(text)).toBe(false);
  });

  test("eager: one Wasm request, data-fw-boot goes loading then ready and survives hydration, progress reaches total", async () => {
    await openPage("eager");
    const r = await record();
    expect(r.mountErr).toBe(null);
    expect(r.attr).toBe("ready");
    expect(r.boot.states.map((s) => s[1])).toEqual(["loading", "ready"]);
    expect(r.boot.errors).toEqual([]);
    expect(wasmRequests.length).toBe(1);
    const last = r.boot.progress[r.boot.progress.length - 1];
    expect(last.total > 0).toBe(true);
    expect(last.loaded).toBe(last.total);
    expect(r.boot.progress.every((p, i, a) => i === 0 || p.loaded >= a[i - 1].loaded)).toBe(true);
    expect(await cdp.evaluate(`document.querySelector('[data-testid="count"]').textContent`)).toBe("Count: 0");
    await cdp.evaluate(`document.querySelector('[data-testid="bump"]').click()`);
    await waitFor(`document.querySelector('[data-testid="count"]').textContent === "Count: 1"`);
    expect(await cdp.evaluate(`document.documentElement.getAttribute("data-fw-boot")`)).toBe("ready");
    expect(exceptions).toEqual([]);
    expect(cspLog).toEqual([]);
  });

  test("after-paint: the download starts after the load event, with one Wasm request", async () => {
    await openPage("after-paint");
    const r = await record();
    expect(r.attr).toBe("ready");
    expect(wasmRequests.length).toBe(1);
    const entry = r.wasmEntries[r.wasmEntries.length - 1];
    expect(entry.start > r.loadEnd).toBe(true);
    expect(r.boot.states.map((s) => s[1])).toEqual(["loading", "ready"]);
    expect(r.boot.progress[r.boot.progress.length - 1].loaded).toBe(r.boot.progress[r.boot.progress.length - 1].total);
  });

  test("idle: the download starts after the load event, with one Wasm request", async () => {
    await openPage("idle");
    const r = await record();
    expect(r.attr).toBe("ready");
    expect(wasmRequests.length).toBe(1);
    const entry = r.wasmEntries[r.wasmEntries.length - 1];
    expect(entry.start > r.loadEnd).toBe(true);
  });

  test("after-paint: a key press before the load event starts the download at once", async () => {
    policy.holdSlow = true;
    await openPage("after-paint", { wait: false });
    await waitFor(`document.documentElement?.getAttribute("data-fw-boot") === "loading"`);
    expect(wasmRequests.length).toBe(0);
    expect(await cdp.evaluate(`!!window.__BOOT__.loadAt`)).toBe(false);
    await cdp.send("Input.dispatchKeyEvent", { type: "keyDown", key: "a", code: "KeyA", windowsVirtualKeyCode: 65 });
    await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", key: "a", code: "KeyA", windowsVirtualKeyCode: 65 });
    await waitFor(`window.__BOOT__.states.length > 0`);
    const deadline = Date.now() + 15000;
    while (wasmRequests.length === 0 && Date.now() < deadline) await new Promise((r) => setTimeout(r, 30));
    expect(wasmRequests.length).toBe(1);
    expect(await cdp.evaluate(`!!window.__BOOT__.loadAt`)).toBe(false);
    policy.holdSlow = false;
    await releaseHeld();
    await waitFor(`window.__FW_WASM_READY__ === true || document.documentElement.getAttribute("data-fw-boot") === "error"`);
    expect(await cdp.evaluate(`document.documentElement.getAttribute("data-fw-boot")`)).toBe("ready");
  });

  test("a failed download sets data-fw-boot=error and dispatches fw:boot-error", async () => {
    policy.failWasm = true;
    await openPage("eager", { wait: false });
    await waitFor(`document.documentElement?.getAttribute("data-fw-boot") === "error"`);
    const r = await record();
    expect(r.boot.states.map((s) => s[1])).toEqual(["loading", "error"]);
    expect(r.boot.errors.length).toBe(1);
    expect(r.boot.errors[0].code).toBe("FW-RUNTIME-EXIT");
    expect(r.boot.errors[0].error.length > 0).toBe(true);
    expect(r.mounted).toBe(false);
  });

  test("a module that fails the SRI digest is rejected with data-fw-boot=error", async () => {
    policy.tamperWasm = true;
    await openPage("eager", { wait: false });
    await waitFor(`document.documentElement?.getAttribute("data-fw-boot") === "error"`);
    const r = await record();
    expect(r.boot.errors.length).toBe(1);
    expect(r.boot.errors[0].error.includes("integrity")).toBe(true);
    expect(r.mounted).toBe(false);
  });

  test("a Wasm response with an HTTP error reports the status, not an SRI failure", async () => {
    policy.status = 404;
    await openPage("eager", { wait: false });
    await waitFor(`document.documentElement?.getAttribute("data-fw-boot") === "error"`);
    const r = await record();
    expect(r.boot.errors.length).toBe(1);
    expect(r.boot.errors[0].error.includes("404")).toBe(true);
    expect(r.boot.errors[0].error.includes("integrity")).toBe(false);
  });

  test("a cached load shows no indicator flash: opacity stays 0 for the first 300ms", async () => {
    await openPage("eager");
    await openPage("eager");
    const r = await record();
    expect(r.attr).toBe("ready");
    const loadingAt = r.boot.states.find((s) => s[1] === "loading")[0];
    const readyAt = r.boot.states.find((s) => s[1] === "ready")[0];
    const early = r.boot.frames.filter((f) => f[0] - loadingAt < 300);
    // The sampler must have seen the indicator, or the check below is empty.
    expect(r.boot.frames.length > 0).toBe(true);
    expect(early.every((f) => f[1] === "0")).toBe(true);
    if (readyAt - loadingAt < 300) {
      expect(r.boot.frames.every((f) => f[1] === "0")).toBe(true);
    }
    expect(r.boot.progress[r.boot.progress.length - 1].loaded).toBe(r.boot.progress[r.boot.progress.length - 1].total);
  });
});
