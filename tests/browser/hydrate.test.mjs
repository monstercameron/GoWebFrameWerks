// Hydration of reactive blocks in real Chromium. A block without an element of
// its own (h.Key, h.If, h.For, Suspense and so on) comes before or inside other
// blocks and elements. After a full page load every block must keep updating,
// and the page must match a copy that the client mounted without server HTML.
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { connectPage, findChromium, launchChromium, releaseEntry, trackProcess, trackTemp } from "./chrome_cdp.mjs";

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");

// PRELUDE runs before any page script. It marks the server's elements just
// before the client starts, to see that hydration keeps them. A page opened
// with ?nobridge hides the loader's DOM bridge, so the client uses its fallback.
const PRELUDE = `(function () {
  if (location.search === "?nobridge") {
    Object.defineProperty(window, "__FW_DOM__", { get: function () { return undefined; }, set: function () {} });
  }
  ["instantiate", "instantiateStreaming"].forEach(function (name) {
    var original = WebAssembly[name];
    WebAssembly[name] = function () {
      if (!window.__serverElements) window.__serverElements = Array.from(document.querySelectorAll("#app *"));
      return original.apply(WebAssembly, arguments);
    };
  });
})();`;

// buildFixture builds the client with fw, so the page boots with the loader
// that applications ship, and the server that renders the pages. A second asset
// directory holds the same client as a dev build, which hydrates more nodes.
function buildFixture() {
  const dir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-hydrate-")));
  const env = { ...process.env, GOTOOLCHAIN: "local" };
  delete env.GOOS;
  delete env.GOARCH;
  const run = (cmd, args, cwd, extra) => execFileSync(cmd, args, { cwd, env: { ...env, ...extra }, stdio: ["ignore", "ignore", "inherit"], timeout: 170000 });
  const suffix = process.platform === "win32" ? ".exe" : "";
  const fw = path.join(dir, "fw" + suffix);
  const exe = path.join(dir, "server" + suffix);
  const dist = path.join(dir, "dist");
  const devDist = path.join(dir, "dev");
  run("go", ["build", "-o", fw, "."], path.join(REPO_ROOT, "cmd", "fw"));
  run(fw, ["build", "--out", dist], path.join(REPO_ROOT, "tests", "browser", "hydrate-app"));
  run("go", ["build", "-o", exe, "./tests/browser/hydrate-app/server"], REPO_ROOT);
  fs.cpSync(dist, devDist, { recursive: true });
  const manifest = path.join(devDist, "fw-manifest.json");
  const mf = JSON.parse(fs.readFileSync(manifest, "utf8"));
  run("go", ["build", "-tags", "fwdev", "-o", path.join(devDist, mf.assets.wasm), "./tests/browser/hydrate-app/client"], REPO_ROOT, { GOOS: "js", GOARCH: "wasm" });
  // The digests belong to the release client.
  fs.writeFileSync(manifest, JSON.stringify(mf, (key, value) => (/sri|integrity/i.test(key) ? undefined : value)));
  return { exe, dist, devDist };
}

// FRAMES resolves after two animation frames, when queued DOM work is done.
const FRAMES = `new Promise(function (r) { requestAnimationFrame(function () { requestAnimationFrame(r); }); })`;

function startServer(exe, dist) {
  return new Promise((resolve, reject) => {
    const proc = spawn(exe, [dist], { stdio: ["ignore", "pipe", "inherit"], detached: process.platform !== "win32" });
    const entry = trackProcess(proc);
    let out = "";
    proc.stdout.on("data", (chunk) => {
      out += chunk;
      const m = out.match(/LISTENING (http:\/\/\S+)/);
      if (m) resolve({ entry, base: m[1] });
    });
    proc.on("error", reject);
    proc.on("exit", (code) => reject(new Error(`server exited early with code ${code}`)));
  });
}

// RUN applies the updates of each group in order and returns the visible DOM of
// every case at the start and after each update: no marker comments, no
// hydration attributes, and neighbouring text nodes joined.
const RUN = (groups) => `(async function () {
  function clean(el) {
    var c = el.cloneNode(true), w = document.createTreeWalker(c, NodeFilter.SHOW_COMMENT), gone = [];
    while (w.nextNode()) gone.push(w.currentNode);
    gone.forEach(function (n) { n.remove(); });
    c.querySelectorAll("*").forEach(function (e) {
      Array.from(e.attributes).forEach(function (a) { if (a.name.indexOf("data-fw") === 0) e.removeAttribute(a.name); });
    });
    c.normalize();
    return c.innerHTML;
  }
  async function shot(label) {
    await ${FRAMES};
    var dom = {};
    document.querySelectorAll("[data-case]").forEach(function (el) { dom[el.getAttribute("data-case")] = clean(el); });
    // An empty shell has no portal slot, so there a portal mounts into the body.
    dom["(portal)"] = Array.from(document.querySelectorAll("#portal-slot > p, body > p")).map(clean).sort().join("|");
    return { label: label, dom: dom };
  }
  var shots = [await shot("mount")];
  for (var group of ${JSON.stringify(groups)}) {
    for (var i = 0; i < window.__stepCount; i++) {
      window.__step(group, i);
      shots.push(await shot(group + " step " + i));
    }
  }
  return shots;
})()`;

describe("hydration of reactive blocks in real Chromium (#223)", () => {
  const servers = {};
  let browser;
  let cdp;
  const exceptions = [];

  beforeAll(async () => {
    const fixture = buildFixture();
    servers.release = await startServer(fixture.exe, fixture.dist);
    servers.dev = await startServer(fixture.exe, fixture.devDist);
    browser = await launchChromium(findChromium());
    cdp = await connectPage(browser.port);
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: PRELUDE });
    cdp.on("Runtime.exceptionThrown", (p) => exceptions.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || ""));
  });

  afterAll(() => {
    if (cdp) cdp.close();
    if (browser) releaseEntry(browser.entry);
    for (const srv of Object.values(servers)) releaseEntry(srv.entry);
  });

  async function open(client, p) {
    exceptions.length = 0;
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url: servers[client].base + p });
    await loaded;
    const deadline = Date.now() + 60000;
    while (!(await cdp.evaluate(`window.__mounted === true && !document.querySelector("[data-fw-suspense]")`))) {
      if (Date.now() > deadline) throw new Error(`${p} did not mount; exceptions: ${exceptions.join(" | ")}`);
      await new Promise((r) => setTimeout(r, 50));
    }
  }

  // expectReused checks that hydration took over the server's elements.
  async function expectReused() {
    const lost = await cdp.evaluate(`window.__serverElements.filter(function (e) { return !e.isConnected; }).length`);
    expect(await cdp.evaluate(`window.__serverElements.length`)).toBeGreaterThan(0);
    expect(lost).toBe(0);
  }

  for (const [client, bridge] of [["release", ""], ["dev", "?nobridge"]]) {
    for (const before of ["div", "key", "if", "wrapped"]) {
      test(`the page of the issue redraws its h.Key after a full load, with "${before}" before it: ${client} client`, async () => {
        await open(client, `/issue/ssr/${before}${bridge}`);
        expect(await cdp.evaluate(`!!window.__FW_DOM__`)).toBe(bridge === "");
        await expectReused();
        const keyed = `document.getElementById("keyed").textContent`;
        expect(await cdp.evaluate(keyed)).toBe("old");
        await cdp.evaluate(`document.querySelector("button").click()`);
        await cdp.evaluate(FRAMES);
        expect(await cdp.evaluate(keyed)).toBe("NEW");
        expect(await cdp.evaluate(`document.querySelector("main").textContent.includes("old")`)).toBe(false);
        expect(await cdp.evaluate(`window.__errors`)).toEqual([]);
        expect(exceptions).toEqual([]);
      });
    }
  }

  // run opens a page, applies every update and returns what the page showed.
  async function run(client, mode, layout, groups, query) {
    await open(client, `/all/${mode}/${layout}${query}`);
    if (mode === "ssr") await expectReused();
    const early = await cdp.evaluate(`window.__errors`);
    if (early.length) throw new Error(`${early.length} errors at mount: ${early.slice(0, 5).join(" | ")}`);
    const shots = await cdp.evaluate(RUN(groups));
    if (exceptions.length) throw new Error(`exceptions: ${exceptions.slice(0, 3).join(" | ")}`);
    return { shots, errors: await cdp.evaluate(`window.__errors.length`) };
  }

  // compare lists the first difference of every case.
  function compare(got, want) {
    const seen = new Map();
    want.shots.forEach(({ label, dom }, i) => {
      for (const [name, html] of Object.entries(dom)) {
        const other = got.shots[i].dom[name];
        if (seen.has(name) || other === html) continue;
        seen.set(name, `${name} after ${label}:\n    got  ${other}\n    want ${html}`);
      }
    });
    if (got.errors !== want.errors) seen.set("errors", `${got.errors} reported errors, want ${want.errors}`);
    return [...seen.values()];
  }

  // The error boundary blocks fail on purpose in one step, so errors are
  // compared with the client-mounted copy too. The two passes update the groups
  // in opposite orders, and the second one has no DOM bridge.
  for (const { client, groups, query, modes } of [
    { client: "release", groups: ["target", "before"], query: "", modes: ["ssr", "stream"] },
    { client: "dev", groups: ["before", "target"], query: "?nobridge", modes: ["ssr"] }
  ]) {
    test(`every pair of blocks in every layout matches the client-mounted copy after each update: ${client} client`, async () => {
      const layouts = await (await fetch(`${servers[client].base}/layouts`)).json();
      expect(layouts.length).toBeGreaterThan(0);
      const failures = [];
      for (const layout of layouts) {
        const want = await run(client, "csr", layout, groups, query);
        expect(Object.keys(want.shots[0].dom).length).toBeGreaterThan(1);
        for (const mode of modes) {
          let diffs;
          try {
            diffs = compare(await run(client, mode, layout, groups, query), want);
          } catch (err) {
            diffs = [err.message];
          }
          if (diffs.length) failures.push(`${mode}/${layout}: ${diffs.length} differences\n  ${diffs.slice(0, 8).join("\n  ")}`);
        }
        console.log(`  compared ${layout}`);
      }
      if (failures.length) throw new Error(failures.join("\n"));
    });
  }
});
