// device.Print in a real browser: what the DOM holds when window.print runs,
// and that the page is put back whatever the browser does afterwards. Headless
// Chrome opens no print window: it sends beforeprint and never afterprint. So
// window.print is wrapped to record the page and to act like other browsers.
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { connectPage, findChromium, launchChromium, releaseEntry, trackTemp } from "./chrome_cdp.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");

const INDEX = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Shell</title></head>
<body><div id="app"></div><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`;
const BOOT = `(async () => {
  const go = new Go();
  const res = await fetch("/app.wasm");
  const { instance } = await WebAssembly.instantiate(await res.arrayBuffer(), go.importObject);
  go.run(instance);
})();`;
// Records the page at the moment of the call, then behaves as window.__print says.
const STUB = `window.__calls = [];
window.__native = window.print.bind(window);
window.print = () => {
  const paper = document.querySelector('[data-testid="paper"]');
  window.__calls.push({
    title: document.title,
    rows: paper ? paper.children.length : 0,
    last: paper ? paper.lastElementChild.textContent : "",
    screen: !!document.querySelector('[data-testid="screen"]')
  });
  window.__print();
};`;

const q = (id) => `document.querySelector('[data-testid="${id}"]')`;

describe("device.Print in Chromium (#221)", () => {
  let server = null;
  let chrome = null;
  let cdp = null;
  let base = "";
  const pageErrors = [];

  beforeAll(async () => {
    const dir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-print-")));
    const wasm = path.join(dir, "app.wasm");
    execFileSync("go", ["build", "-o", wasm, "./tests/browser/conformance-app"], {
      cwd: REPO_ROOT, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
    });
    const goRoot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
    const files = {
      "/": ["text/html; charset=utf-8", INDEX],
      "/boot.js": ["text/javascript", BOOT],
      "/wasm_exec.js": ["text/javascript", fs.readFileSync(path.join(goRoot, "lib", "wasm", "wasm_exec.js"))],
      "/app.wasm": ["application/wasm", fs.readFileSync(wasm)]
    };
    server = http.createServer((req, res) => {
      const file = files[req.url.split("?")[0]];
      res.writeHead(file ? 200 : 404, { "Content-Type": file ? file[0] : "text/plain" });
      res.end(file ? file[1] : "");
    });
    await new Promise((r) => server.listen(0, "127.0.0.1", r));
    base = `http://127.0.0.1:${server.address().port}`;
    chrome = await launchChromium(findChromium());
    cdp = await connectPage(chrome.port);
    cdp.on("Runtime.exceptionThrown", (p) => pageErrors.push(p.exceptionDetails.exception?.description || p.exceptionDetails.text));
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: STUB });
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    if (chrome) releaseEntry(chrome.entry);
    if (server) server.close();
  });

  async function waitFor(expr) {
    const deadline = Date.now() + 30000;
    while (Date.now() < deadline) {
      if (await cdp.evaluate(expr)) return;
      await new Promise((r) => setTimeout(r, 20));
    }
    throw new Error(`timed out waiting for ${expr}`);
  }

  // clickPrint loads the report and clicks its button with print acting as given.
  async function clickPrint(print) {
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url: `${base}/?scenario=print` });
    await loaded;
    await waitFor(`!!${q("print")} && document.title === "Reports"`);
    await cdp.evaluate(`window.__print = () => { ${print} }; ${q("print")}.click()`);
    await waitFor(`window.__calls.length === 1`);
  }
  const fire = (name) => `window.dispatchEvent(new Event("${name}"));`;
  const printed = { title: "Report 7", rows: 300, last: "Row 300", screen: false };

  async function expectPutBack(status) {
    await waitFor(`${q("status")}.textContent !== "printing"`);
    expect(await cdp.evaluate(`${q("status")}.textContent`)).toBe(status);
    expect(await cdp.evaluate(`document.title`)).toBe("Reports");
    expect(await cdp.evaluate(`!!${q("screen")} && !${q("paper")}`)).toBe(true);
    expect(await cdp.evaluate(`window.__calls`)).toEqual([printed]);
    expect(pageErrors).toEqual([]);
  }

  test("a browser that blocks: the paper version is in the DOM, and the page is put back", async () => {
    await clickPrint(fire("beforeprint") + fire("afterprint"));
    await expectPutBack("closed");
  });

  test("a browser that returns at once: the call waits for afterprint", async () => {
    await clickPrint(fire("beforeprint"));
    expect(await cdp.evaluate(`new Promise((r) => setTimeout(() => r([document.title, ${q("status")}.textContent, !!${q("paper")}]), 50))`))
      .toEqual(["Report 7", "printing", true]);
    await cdp.evaluate(fire("afterprint"));
    await expectPutBack("closed");
  });

  test("afterprint never comes: input on the page ends the wait", async () => {
    await clickPrint(fire("beforeprint"));
    await cdp.send("Input.dispatchMouseEvent", { type: "mousePressed", x: 5, y: 5, button: "left", clickCount: 1 });
    await expectPutBack("closed");
  });

  test("Chrome's own window.print: the page is put back", async () => {
    await clickPrint("window.__native();");
    await cdp.send("Input.dispatchMouseEvent", { type: "mousePressed", x: 5, y: 5, button: "left", clickCount: 1 });
    await expectPutBack("closed");
  });

  test("print does nothing: the call ends with ErrUnavailable", async () => {
    await clickPrint("");
    await expectPutBack("error: device: browser API is unavailable");
  });

  test("print throws: the title is restored", async () => {
    await clickPrint(`throw new Error("no printer");`);
    await waitFor(`${q("status")}.textContent.startsWith("error: ")`);
    expect(await cdp.evaluate(`[document.title, window.__calls.length]`)).toEqual(["Reports", 1]);
  });
});
