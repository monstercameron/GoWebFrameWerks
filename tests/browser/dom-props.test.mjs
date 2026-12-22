// Elements that lack a DOM property or method the framework reads, in real
// Chromium (#216). Go's syscall/js panics on such a read and an unrecovered
// panic ends the whole app, so each test also checks that the app still answers.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { connectPage, findChromium, launchChromium, releaseEntry, trackTemp } from "./chrome_cdp.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");

const INDEX = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>DOM property scenarios</title></head>
<body style="margin:0"><div id="app"></div><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`;
const BOOT = `(async () => {
  const go = new Go();
  const mod = await WebAssembly.compile(await (await fetch("/app.wasm")).arrayBuffer());
  go.run(await WebAssembly.instantiate(mod, go.importObject)).then(() => { window.__APP_EXITED__ = true; });
})();`;

function startServer() {
  const dir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-dom-props-")));
  const wasm = path.join(dir, "app.wasm");
  execFileSync("go", ["build", "-trimpath", "-o", wasm, "./tests/browser/conformance-app"], {
    cwd: REPO_ROOT, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
  });
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
  const files = {
    "/": ["text/html; charset=utf-8", INDEX],
    "/boot.js": ["application/javascript", BOOT],
    "/wasm_exec.js": ["application/javascript", fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js"))],
    "/app.wasm": ["application/wasm", fs.readFileSync(wasm)]
  };
  const server = http.createServer((req, res) => {
    const file = files[(req.url || "/").split("?")[0]];
    res.writeHead(file ? 200 : 404, file ? { "Content-Type": file[0] } : {});
    res.end(file ? file[1] : "");
  });
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server)));
}

describe("elements without a DOM property the framework reads, in Chromium", () => {
  let server = null;
  let chrome = null;
  let cdp = null;
  const errors = [];

  const q = (id) => `document.querySelector('[data-testid="${id}"]')`;
  const click = (id) => cdp.evaluate(`${q(id)}.click()`);
  const focused = () => cdp.evaluate(`document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName`);

  async function waitFor(expr) {
    for (let i = 0; i < 500; i++) {
      if (await cdp.evaluate(expr)) return;
      if (errors.length > 0) break;
      await new Promise((r) => setTimeout(r, 30));
    }
    throw new Error(`never true: ${expr}; page errors: ${errors.join("\n") || "none"}`);
  }

  async function open(scenario, ready) {
    errors.length = 0;
    await cdp.send("Page.navigate", { url: `http://127.0.0.1:${server.address().port}/?scenario=${scenario}` });
    await waitFor(`location.search === "?scenario=${scenario}" && !!${q(ready)}`);
  }

  async function expectAlive() {
    expect(await cdp.evaluate(`window.__APP_EXITED__ === true`)).toBe(false);
    expect(errors).toEqual([]);
  }

  beforeAll(async () => {
    server = await startServer();
    chrome = await launchChromium(findChromium());
    cdp = await connectPage(chrome.port);
    cdp.on("Runtime.exceptionThrown", (p) => errors.push(p.exceptionDetails.exception?.description || p.exceptionDetails.text));
    cdp.on("Runtime.consoleAPICalled", (p) => {
      const text = p.args.map((a) => a.value ?? a.description).join(" ");
      if (p.type === "error" || /panic:/.test(text)) errors.push(text);
    });
    await cdp.send("Emulation.setDeviceMetricsOverride", { width: 1000, height: 700, deviceScaleFactor: 1, mobile: false });
    await cdp.send("Emulation.setFocusEmulationEnabled", { enabled: true });
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    if (chrome) releaseEntry(chrome.entry);
    if (server) server.close();
  });

  for (const [kind, want] of [["div", "target"], ["link", "target"], ["svg", "target"], ["enabled", "target"], ["disabled", "close"]]) {
    test(`Dialog InitialFocus on ${kind} focuses ${want} and the app lives on`, async () => {
      await open(`initial-focus-${kind}`, "open");
      await cdp.evaluate(`${q("open")}.focus()`);
      await click("open");
      await waitFor(`!!${q("target")}`);
      await expectAlive();
      expect(await focused()).toBe(want);
      await click("close");
      await waitFor(`!${q("target")}`);
      expect(await focused()).toBe("open");
      await click("open");
      await waitFor(`!!${q("target")}`);
      await expectAlive();
      expect(await focused()).toBe(want);
    });
  }

  test("a Tab keydown that is a plain Event does not stop a focus trap", async () => {
    await open("initial-focus-enabled", "open");
    await click("open");
    await waitFor(`!!${q("target")}`);
    // Page scripts and extensions send these; a plain Event has no shiftKey.
    await cdp.evaluate(`document.dispatchEvent(Object.assign(new Event("keydown", { cancelable: true }), { key: "Tab" }))`);
    await expectAlive();
    expect(await focused()).toBe("close");
  });

  test("a popup inside a scaled SVG foreignObject is placed on its anchor", async () => {
    await open("foreign-object", "popup");
    // The overlay follows the window from its own listener, where nothing
    // recovers a panic.
    await cdp.evaluate(`window.dispatchEvent(new Event("resize"))`);
    await cdp.evaluate(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))`);
    await expectAlive();
    const m = await cdp.evaluate(`(() => {
      const a = ${q("anchor")}.getBoundingClientRect(), p = ${q("popup")}.getBoundingClientRect();
      return { dx: p.left - a.left, dy: p.top - a.bottom, width: p.width };
    })()`);
    if (Math.abs(m.dx) > 1.5 || Math.abs(m.dy - 8) > 1.5 || Math.abs(m.width - 240) > 1.5) {
      throw new Error(`popup is not 8px below its anchor: ${JSON.stringify(m)}`);
    }
  });

  test("ElRef Select, ShowModal and Close do nothing on an element without them", async () => {
    await open("ref-methods", "run");
    await click("run");
    await waitFor(`${q("done")}.textContent === "done"`);
    expect(await cdp.evaluate(`(() => { const f = ${q("field")}; return f.selectionStart + "-" + f.selectionEnd; })()`)).toBe("0-5");
    await expectAlive();
  });
});
