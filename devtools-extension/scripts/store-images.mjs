// Makes the Chrome Web Store images from the real extension in Chrome's real DevTools:
//   store/images/1-components.png ... 5-probes.png   screenshots, 1280x800
//   store/images/tile-440x280.png                    small promo tile
//   icons/icon128.png                                store icon, from the project's logo
// In a screenshot the left part is the inspected page and the right part is DevTools.
// DevTools is in its own window, so the script captures both and puts them side by side. Run it with Go and Chrome installed: npm run store-images
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import { findChrome, launchChrome, until } from "../test/e2e/cdp.mjs";
import { attach, devtoolsProfile, openPanel, resize } from "../test/e2e/devtools-window.mjs";
import { repo, tempDir } from "../test/e2e/fixture-server.mjs";
import { readRuntime, root } from "./shared.mjs";

const WIDTH = 1280;
const HEIGHT = 800;
const DEVTOOLS_WIDTH = 880;
const PAGE_WIDTH = WIDTH - DEVTOOLS_WIDTH;

const PAGE = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Corner shop</title><link rel="icon" href="data:,"><style>
body { margin: 0; font: 16px/1.5 system-ui, sans-serif; background: #f6f7f9; color: #17212e; }
main { padding: 28px 24px; } h1 { font-size: 26px; margin: 0 0 16px; } h2 { font-size: 18px; margin: 0 0 4px; }
ul { list-style: none; margin: 0 0 20px; padding: 0; }
li, section { background: #fff; border: 1px solid #dfe3e8; border-radius: 10px; padding: 12px 14px; margin-bottom: 10px; }
li { display: grid; grid-template-columns: 1fr auto auto; gap: 14px; align-items: center; } p { margin: 0; }
button { font: inherit; border: 0; border-radius: 8px; padding: 6px 14px; background: #1d6fe0; color: #fff; }
</style></head><body><div id="app"></div><script src="/wasm_exec.js"></script><script>
const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));
</script></body></html>`;

const chromeBin = findChrome();
if (!chromeBin) throw new Error("no Chrome found: set FW_CHROME");
const tmp = tempDir("fw-store-images-");
const images = path.join(root, "store", "images");
let server, chrome;
try {
  const wasm = path.join(tmp, "main.wasm");
  execFileSync("go", ["build", "-tags", "fwdev", "-o", wasm, "./devtools-extension/store/demo"], {
    cwd: repo, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit"
  });
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
  const files = {
    "/": ["text/html; charset=utf-8", PAGE],
    "/main.wasm": ["application/wasm", fs.readFileSync(wasm)],
    "/wasm_exec.js": ["text/javascript", fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js"))]
  };
  server = http.createServer((req, res) => {
    const file = files[req.url];
    if (!file) return res.writeHead(404).end();
    res.writeHead(200, { "Content-Type": file[0] }).end(file[1]);
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));

  const ext = path.join(tmp, "extension");
  for (const f of readRuntime()) {
    fs.mkdirSync(path.dirname(path.join(ext, f.rel)), { recursive: true });
    fs.writeFileSync(path.join(ext, f.rel), f.data);
  }
  chrome = await launchChrome(chromeBin, { profileDir: devtoolsProfile(path.join(tmp, "profile")) });
  const cdp = chrome.cdp;
  const { id } = await cdp.send("Extensions.loadUnpacked", { path: ext });
  const { targetId } = await cdp.send("Target.createTarget", { url: `http://127.0.0.1:${server.address().port}/` });
  const page = await attach(cdp, targetId);
  await until(() => page.evaluate("document.querySelectorAll('li button').length === 3"), "the demo page");
  const { frontend, panel } = await openPanel(cdp, targetId, id);
  // The panel's tab is open now, so it stays visible at the width of the screenshot.
  await resize(cdp, frontend.sessionId, DEVTOOLS_WIDTH, HEIGHT);
  await resize(cdp, page.sessionId, PAGE_WIDTH, HEIGHT);

  const canvas = await attach(cdp, (await cdp.send("Target.createTarget", { url: "about:blank" })).targetId);
  const capture = async (session) => (await cdp.send("Page.captureScreenshot", { format: "png" }, session.sessionId)).data;
  // render lays out html in an empty page and saves it as a PNG of exactly width x height.
  const render = async (html, width, height, file, transparent) => {
    await resize(cdp, canvas.sessionId, width, height);
    if (transparent) await cdp.send("Emulation.setDefaultBackgroundColorOverride", { color: { r: 0, g: 0, b: 0, a: 0 } }, canvas.sessionId);
    const { frameTree } = await cdp.send("Page.getFrameTree", {}, canvas.sessionId);
    await cdp.send("Page.setDocumentContent", { frameId: frameTree.frame.id, html: `<!doctype html><style>body { margin: 0; }</style>` + html }, canvas.sessionId);
    await canvas.evaluate("Promise.all(Array.from(document.images, (i) => i.decode())).then(() => true)");
    fs.writeFileSync(file, Buffer.from(await capture(canvas), "base64"));
    console.log("store-images: wrote " + path.relative(root, file));
  };
  const img = (data, style) => `<img src="data:image/png;base64,${data}" style="${style}">`;
  const shoot = async (name) => {
    const left = await capture(page);
    const right = await capture(frontend);
    await render(`<div style="display: flex">${img(left, "display: block")}${img(right, "display: block")}</div>`, WIDTH, HEIGHT, path.join(images, name));
    return right;
  };
  const shown = (text) => until(() => panel.evaluate(`document.querySelector("main").innerText.includes(${JSON.stringify(text)})`), JSON.stringify(text) + " in the panel");
  const tab = (name) => panel.evaluate(`document.querySelector('[data-tab="${name}"]').click()`);
  const add = (n) => page.evaluate(`document.querySelectorAll("li button")[${n}].click()`);

  // DevTools shows the new page size in a corner for a second. Leave it out of the image.
  await new Promise((resolve) => setTimeout(resolve, 2500));

  await page.evaluate('window.__FW_DEVTOOLS__.configureBreak({ label: "cart.add", mode: "record" }), true');
  await add(0);
  await add(2);
  await shown("CartSummary");
  await panel.evaluate(`Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.startsWith("CartSummary")).click()`);
  await shown("signal.set cart.total");
  const right = await shoot("1-components.png");

  await tab("signals");
  await shown("cart.coupon");
  await panel.evaluate(`(function () {
    var row = Array.from(document.querySelectorAll("#signal-rows tr")).find((r) => r.querySelector("code").textContent === "cart.count");
    row.querySelector("input").value = "12"; row.querySelector("button").click();
  })()`);
  await until(() => page.evaluate('document.body.innerText.includes("12 items")'), "the edit to reach the page");
  await until(() => panel.evaluate(`Array.from(document.querySelectorAll("#signal-rows tr")).some((r) => r.children[2].textContent === "12")`), "the edit in the table");
  await shoot("2-signals.png");

  await tab("causality");
  await shown("signal.set cart.count");
  await shoot("3-causality.png");

  await tab("breaks");
  await shown("cart.add");
  await add(1);
  await add(0);
  await shown("total=7115");
  await shoot("4-breaks.png");

  await tab("probes");
  await panel.evaluate(`document.getElementById("probe-pattern").value = "cart.*"; document.getElementById("probe-enable").click()`);
  await shown("Enabled: cart.*");
  for (const n of [0, 1, 2]) await add(n);
  await panel.evaluate(`document.getElementById("probe-pattern").value = "cart.add"; document.getElementById("probe-read").click()`);
  await shown("item=Glass kettle");
  await shoot("5-probes.png");

  const logo = fs.readFileSync(path.join(repo, "site", "static", "assets", "icon-512.png")).toString("base64");
  await render(`<div style="position: relative; width: 440px; height: 280px; overflow: hidden; background: #0a1a30; color: #fff; font: 600 25px/1.25 system-ui, sans-serif">
    <div style="display: flex; align-items: center; gap: 14px; padding: 22px 24px 16px">${img(logo, "width: 56px; border-radius: 10px")}<div>GoWebFrameWerks<br>DevTools</div></div>
    ${img(right, "position: absolute; left: 24px; top: 104px; width: 500px; border-radius: 8px")}</div>`, 440, 280, path.join(images, "tile-440x280.png"));
  // Google asks for 96x96 artwork with 16 transparent pixels on each side.
  await render(img(logo, "display: block; width: 96px; margin: 16px; border-radius: 14px"), 128, 128, path.join(root, "icons", "icon128.png"), true);
} finally {
  if (chrome) await chrome.close();
  if (server) await new Promise((resolve) => server.close(resolve));
  fs.rmSync(tmp, { recursive: true, force: true });
}
