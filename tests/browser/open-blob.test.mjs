// device.OpenBlob and the preview of a memory file (#218) in real Chromium,
// under the strict CSP that apps send. Every file is read back from IndexedDB
// after a real press. Files a browser would run never get a blob URL, whatever
// type they claim.
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { CDP, connectPage, findChromium, launchChromium, releaseEntry, trackTemp } from "./chrome_cdp.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const WAIT_MS = 30000;

// The default policy of app.Handler, and the one app.WithImagePreviews makes.
const NONCE = "MjE4b3BlbmJsb2I";
const STRICT = `default-src 'self'; script-src 'self' 'nonce-${NONCE}' 'wasm-unsafe-eval'; style-src 'self' 'nonce-${NONCE}'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'`;
const POLICIES = { "/": STRICT, "/previews": `${STRICT}; img-src 'self' blob:` };

// One red page, 200 by 200 points.
function makePdf() {
  const draw = "1 0 0 rg 0 0 200 200 re f";
  const objects = [
    "<</Type/Catalog/Pages 2 0 R>>",
    "<</Type/Pages/Kids[3 0 R]/Count 1>>",
    "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R>>",
    `<</Length ${draw.length}>>stream\n${draw}\nendstream`
  ];
  let body = "%PDF-1.4\n";
  let xref = "0000000000 65535 f \n";
  objects.forEach((o, i) => {
    xref += `${String(body.length).padStart(10, "0")} 00000 n \n`;
    body += `${i + 1} 0 obj${o}endobj\n`;
  });
  return `${body}xref\n0 5\n${xref}trailer<</Size 5/Root 1 0 R>>\nstartxref\n${body.length}\n%%EOF`;
}

const SCRIPT = "document.documentElement.dataset.ran = '1'; localStorage.setItem('ran', '1')";
const HTML = `<!doctype html><script>${SCRIPT}</script>`;
const SVG = `<svg xmlns="http://www.w3.org/2000/svg"><script>${SCRIPT}</script></svg>`;
const b64 = (s) => Buffer.from(s, "latin1").toString("base64");

// Red pictures of 8 by 6 pixels, made by ImageMagick and avifenc.
const PICTURES = {
  png: { type: "image/png", b64: "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGAQMAAADEy024AAAAA1BMVEX/AAAZ4gk3AAAAC0lEQVQI12NgQAAAAAwAAeQ06mYAAAAASUVORK5CYII=" },
  jpeg: { type: "image/jpeg", b64: "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAMCAgICAgMCAgIDAwMDBAYEBAQEBAgGBgUGCQgKCgkICQkKDA8MCgsOCwkJDRENDg8QEBEQCgwSExIQEw8QEBD/2wBDAQMDAwQDBAgEBAgQCwkLEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBD/wAARCAAGAAgDAREAAhEBAxEB/8QAFAABAAAAAAAAAAAAAAAAAAAACP/EABQQAQAAAAAAAAAAAAAAAAAAAAD/xAAVAQEBAAAAAAAAAAAAAAAAAAAHCf/EABQRAQAAAAAAAAAAAAAAAAAAAAD/2gAMAwEAAhEDEQA/ADoDFU3/2Q==" },
  gif: { type: "image/gif", b64: "R0lGODlhCAAGAPAAAP8AAAAAACH5BAAAAAAALAAAAAAIAAYAAAIGhI+py30FADs=" },
  webp: { type: "image/webp", b64: "UklGRjwAAABXRUJQVlA4IDAAAADQAQCdASoIAAYAAgA0JaACdLoB+AADsAD+8MQL/yC5YXXI1/8gP+QH/ID/+PIAAAA=" },
  avif: { type: "image/avif", b64: "AAAAIGZ0eXBhdmlmAAAAAGF2aWZtaWYxbWlhZk1BMUEAAADrbWV0YQAAAAAAAAAhaGRscgAAAAAAAAAAcGljdAAAAAAAAAAAAAAAAAAAAAAOcGl0bQAAAAAAAQAAAB5pbG9jAAAAAEQAAAEAAQAAAAEAAAETAAAAKAAAAChpaW5mAAAAAAABAAAAGmluZmUCAAAAAAEAAGF2MDFDb2xvcgAAAABqaXBycAAAAEtpcGNvAAAAFGlzcGUAAAAAAAAACAAAAAYAAAAQcGl4aQAAAAADCAgIAAAADGF2MUOBIAAAAAAAE2NvbHJuY2x4AAEADQAGgAAAABdpcG1hAAAAAAAAAAEAAQQBAoMEAAAAMG1kYXQSAAoIOAi9bQENBpAyGheCYwTAADKAAAAAAEhUNmGsYoAKNr/ysfdA" }
};
const RUNNABLE = {
  "html": { type: "text/html", b64: b64(HTML) },
  "svg": { type: "image/svg+xml", b64: b64(SVG) },
  "html-as-png": { type: "image/png", b64: b64(HTML) },
  "html-as-pdf": { type: "application/pdf", b64: b64(HTML) },
  "png-with-html-parameter": { type: "image/png,text/html", b64: PICTURES.png.b64 }
};
const FILES = { ...PICTURES, pdf: { type: "application/pdf", b64: b64(makePdf()) }, ...RUNNABLE };

// Runs before the app: hands it the files, and records object URLs, policy
// violations and the timer that watches the opened tab.
const INIT = `if (location.protocol === "http:") {
  window.__files = ${JSON.stringify(FILES)};
  window.__urls = { created: [], revoked: [] };
  window.__violations = [];
  window.__checks = [];
  const create = URL.createObjectURL.bind(URL), revoke = URL.revokeObjectURL.bind(URL), every = window.setInterval.bind(window);
  URL.createObjectURL = (b) => { const u = create(b); __urls.created.push(u); return u; };
  URL.revokeObjectURL = (u) => { __urls.revoked.push(u); revoke(u); };
  window.setInterval = (fn, ms, ...args) => { if (ms === 60000) __checks.push(fn); return every(fn, ms, ...args); };
  document.addEventListener("securitypolicyviolation", (e) => __violations.push(e.violatedDirective + " " + e.blockedURI));
}`;

const INDEX = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>open blob</title><style data-fw-css nonce="${NONCE}"></style></head>
<body><div id="app"></div><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`;
const BOOT = `(async () => {
  const go = new Go();
  const mod = await WebAssembly.compile(await (await fetch("/app.wasm")).arrayBuffer());
  go.run(await WebAssembly.instantiate(mod, go.importObject));
})();`;

function startServer() {
  const dir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-open-blob-")));
  const wasm = path.join(dir, "app.wasm");
  execFileSync("go", ["build", "-trimpath", "-o", wasm, "./tests/browser/conformance-app"], {
    cwd: REPO_ROOT, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
  });
  const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8", cwd: REPO_ROOT }).trim();
  const assets = {
    "/app.wasm": ["application/wasm", fs.readFileSync(wasm)],
    "/wasm_exec.js": ["application/javascript", fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js"))],
    "/boot.js": ["application/javascript", BOOT]
  };
  const server = http.createServer((req, res) => {
    const p = req.url.split("?")[0];
    if (POLICIES[p]) {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8", "Content-Security-Policy": POLICIES[p] });
      return res.end(INDEX);
    }
    if (!assets[p]) return res.writeHead(404).end();
    res.writeHead(200, { "Content-Type": assets[p][0] });
    res.end(assets[p][1]);
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => resolve({ server, base: `http://127.0.0.1:${server.address().port}` }));
  });
}

async function until(what, fn) {
  const deadline = Date.now() + WAIT_MS;
  for (;;) {
    const got = await fn();
    if (got) return got;
    if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 50));
  }
}

describe("device.OpenBlob and memory file previews in Chromium", () => {
  let srv, chrome, page;
  const $ = (id) => `document.querySelector('[data-testid="${id}"]')`;
  const status = () => page.evaluate(`${$("status")}?.textContent`);
  const settled = () => until("the app to answer", async () => {
    const s = await status();
    return s && s !== "storing" && s !== "loading" ? s : null;
  });
  const targets = async () => (await (await fetch(`http://127.0.0.1:${chrome.port}/json/list`)).json()).filter((t) => t.type === "page");

  beforeAll(async () => {
    srv = await startServer();
    chrome = await launchChromium(findChromium());
    page = await connectPage(chrome.port);
    await page.send("Page.addScriptToEvaluateOnNewDocument", { source: INIT });
  });
  afterAll(() => {
    page?.close();
    if (chrome) releaseEntry(chrome.entry);
    srv?.server.close();
  });

  async function load(p) {
    await page.send("Page.navigate", { url: `${srv.base}${p}?scenario=open-blob` });
    await page.send("Page.bringToFront");
    await until("the app to store its files", async () => {
      const s = await status();
      if (s?.startsWith("error")) throw new Error(s);
      return s === "ready";
    });
  }
  // press is a real click, which gives the page its user activation.
  async function press(id) {
    const p = await page.evaluate(`(() => { ${$(id)}.scrollIntoView({ block: "center" }); const r = ${$(id)}.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; })()`);
    for (const type of ["mousePressed", "mouseReleased"]) {
      await page.send("Input.dispatchMouseEvent", { type, ...p, button: "left", clickCount: 1 });
    }
  }
  async function openedTab() {
    const target = await until("the new tab", async () => (await targets()).find((t) => t.url.startsWith("blob:")));
    const tab = new CDP(target.webSocketDebuggerUrl);
    await tab.send("Page.enable");
    await until("the file to load", () => tab.evaluate(`document.readyState === "complete" && location.protocol === "blob:"`));
    return { tab, id: target.id };
  }
  const closeTab = async ({ tab, id }) => {
    tab.close();
    await fetch(`http://127.0.0.1:${chrome.port}/json/close/${id}`);
    await until("the tab to close", async () => !(await targets()).some((t) => t.id === id));
  };
  // redPixels counts the red pixels a tab shows; the app's page decodes the picture.
  async function redPixels(tab) {
    const { data } = await tab.send("Page.captureScreenshot", { format: "png" });
    return page.evaluate(`(async () => {
      const bytes = Uint8Array.from(atob(${JSON.stringify(data)}), (c) => c.charCodeAt(0));
      const bmp = await createImageBitmap(new Blob([bytes], { type: "image/png" }));
      const g = new OffscreenCanvas(bmp.width, bmp.height).getContext("2d");
      g.drawImage(bmp, 0, 0);
      const px = g.getImageData(0, 0, bmp.width, bmp.height).data;
      let n = 0;
      for (let i = 0; i < px.length; i += 4) if (px[i] > 200 && px[i + 1] < 60 && px[i + 2] < 60) n++;
      return n;
    })()`);
  }

  for (const key of Object.keys(PICTURES)) {
    test(`a stored ${key} opens in a tab with no opener, a second after the press`, async () => {
      await load("/");
      await press(`open-${key}`);
      expect(await settled()).toBe("opened");
      const opened = await openedTab();
      expect(await opened.tab.evaluate("window.opener === null")).toBe(true);
      expect(await opened.tab.evaluate("document.contentType")).toBe(PICTURES[key].type);
      expect(await opened.tab.evaluate("document.images[0].naturalWidth")).toBe(8);
      await closeTab(opened);
      expect(await page.evaluate("__violations")).toEqual([]);
    });
  }

  test("a stored PDF is drawn, survives a reload, and its URL is revoked once the tab is closed", async () => {
    await load("/");
    // Without a viewer a browser downloads the file instead. Chrome has one.
    expect(await page.evaluate("navigator.pdfViewerEnabled")).toBe(true);
    await press("open-pdf");
    expect(await settled()).toBe("opened");
    const opened = await openedTab();
    expect(await opened.tab.evaluate("window.opener === null")).toBe(true);
    expect(await opened.tab.evaluate("document.contentType")).toBe("application/pdf");
    await until("the page to be drawn", async () => (await redPixels(opened.tab)) > 1000);

    // The check that runs every minute leaves the URL of an open tab alone.
    await page.evaluate("__checks.forEach((f) => f())");
    expect(await page.evaluate("__urls.revoked")).toEqual([]);
    const loaded = opened.tab.nextEvent("Page.loadEventFired");
    await opened.tab.send("Page.reload");
    await loaded;
    await until("the page to be drawn again", async () => (await redPixels(opened.tab)) > 1000);

    await closeTab(opened);
    await until("the opener to see the closed tab", async () => {
      await page.evaluate("__checks.splice(0).forEach((f) => { f(); if (!__urls.revoked.length) __checks.push(f); })");
      return page.evaluate("__urls.revoked.length === 1");
    });
    expect(await page.evaluate("__urls.revoked")).toEqual(await page.evaluate("__urls.created"));
    expect(await page.evaluate("__violations")).toEqual([]);
  });

  test("without a press the tab is blocked, reported, and leaves no URL behind", async () => {
    await load("/");
    await page.evaluate(`${$("open-png")}.click()`);
    expect(await settled()).toBe("device: the browser blocked the new tab");
    expect((await targets()).length).toBe(1);
    expect(await page.evaluate("__urls.revoked.length === 1 && __urls.revoked[0] === __urls.created[0]")).toBe(true);
  });

  test("files a browser would run get no tab, no preview and no URL", async () => {
    for (const key of Object.keys(RUNNABLE)) {
      await load("/previews");
      await press(`open-${key}`);
      expect(await settled()).toBe("device: unsupported file type");
      await press(`show-${key}`);
      expect(await settled()).toBe("shown");
      expect(await page.evaluate(`${$("preview")}.hasAttribute("src")`)).toBe(false);
      expect(await page.evaluate("__urls.created")).toEqual([]);
      expect((await targets()).length).toBe(1);
      expect(await page.evaluate("localStorage.getItem('ran')")).toBe(null);
    }
  });

  test("a memory file of every picture type has a preview, revoked with its view", async () => {
    for (const key of Object.keys(PICTURES)) {
      await load("/previews");
      await press(`show-${key}`);
      expect(await settled()).toBe("shown");
      await until(`the ${key} to load`, () => page.evaluate(`${$("preview")}?.complete && ${$("preview")}.naturalWidth === 8`));
      expect(await page.evaluate("__urls.revoked")).toEqual([]);
      await press("hide");
      await until("the preview URL to be revoked", () => page.evaluate("__urls.revoked.length === 1"));
      expect(await page.evaluate("__violations")).toEqual([]);
    }
  });
});
