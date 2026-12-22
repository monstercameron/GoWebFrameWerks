// device.File.Shrink in real Chromium: photos with every EXIF orientation come
// out upright and at the asked size, transparency survives, only the header of
// a large photo is copied into Wasm memory, every ImageBitmap is closed, and
// the strict CSP reports nothing.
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

// The framework's default policy, which has no img-src.
const NONCE = crypto.randomBytes(16).toString("base64url");
const STRICT_CSP = `default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'nonce-${NONCE}'; style-src 'self' 'nonce-${NONCE}'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'`;

// Records what Shrink asks of the browser. __noWebP makes the canvas write a PNG
// for image/webp, as Safari does. __hold keeps a decode waiting.
const SPY = `
window.__violations = [];
document.addEventListener("securitypolicyviolation", (e) => window.__violations.push(e.violatedDirective + " " + e.blockedURI));
window.__read = 0;
window.__bitmaps = [];
window.__shrink = { edge: 300 };
{
  const read = Blob.prototype.arrayBuffer;
  Blob.prototype.arrayBuffer = function () { window.__read += this.size; return read.call(this); };
  const create = window.createImageBitmap.bind(window);
  window.createImageBitmap = async (blob, opts) => {
    const b = await create(blob, opts);
    const rec = { w: b.width, h: b.height, closed: false };
    window.__bitmaps.push(rec);
    const close = b.close.bind(b);
    b.close = () => { rec.closed = true; close(); };
    if (window.__hold) await new Promise((r) => { window.__release = r; });
    return b;
  };
  const write = OffscreenCanvas.prototype.convertToBlob;
  OffscreenCanvas.prototype.convertToBlob = function (o) {
    return write.call(this, window.__noWebP && o.type === "image/webp" ? { type: "image/png" } : o);
  };
}`;

// Draws a picture whose four quarters differ: red, green / blue, white, or a
// transparent last quarter, or noise that does not compress.
const DRAW = `(w, h, type, kind) => {
  const c = document.createElement("canvas");
  c.width = w; c.height = h;
  const g = c.getContext("2d");
  if (kind === "noise") {
    const d = g.createImageData(w, h);
    for (let i = 0; i < d.data.length; i++) d.data[i] = i % 4 === 3 ? 255 : Math.random() * 256;
    g.putImageData(d, 0, 0);
  } else {
    const colors = ["#f00", "#0f0", "#00f", "#fff"];
    colors.forEach((color, i) => {
      if (kind === "transparent" && i === 3) return;
      g.fillStyle = color;
      g.fillRect((i % 2) * w / 2, (i >> 1) * h / 2, w / 2, h / 2);
    });
  }
  return c.toDataURL(type, 0.95).split(",")[1];
}`;

// Names the color in the middle of each quarter of an <img>, row by row.
const QUARTERS = `(img) => {
  const c = document.createElement("canvas");
  c.width = img.naturalWidth; c.height = img.naturalHeight;
  const g = c.getContext("2d");
  g.drawImage(img, 0, 0);
  const at = (fx, fy) => {
    const [r, gr, b, a] = g.getImageData(Math.floor(c.width * fx), Math.floor(c.height * fy), 1, 1).data;
    if (a < 10) return "clear";
    const name = [r, gr, b].map((v) => (v > 200 ? "1" : v < 55 ? "0" : "?")).join("");
    return { "100": "red", "010": "green", "001": "blue", "111": "white" }[name] || name;
  };
  return [at(.25, .25), at(.75, .25), at(.25, .75), at(.75, .75)].join(" ");
}`;

// withOrientation adds an EXIF segment with the given orientation to a JPEG.
function withOrientation(jpg, orient) {
  const body = Buffer.concat([
    Buffer.from("Exif\0\0MM\0*", "latin1"),
    Buffer.from([0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, orient, 0, 0, 0, 0, 0, 0])
  ]);
  const head = Buffer.from([0xff, 0xe1, 0, body.length + 2]);
  return Buffer.concat([jpg.subarray(0, 2), head, body, jpg.subarray(2)]);
}

describe("device.File.Shrink in Chromium", () => {
  let server, base, chrome, cdp, dir;
  const errors = [];
  const ev = (expr) => cdp.evaluate(expr);
  const q = (id) => `document.querySelector('[data-testid="${id}"]')`;
  const waitFor = (cond) => ev(`new Promise((resolve, reject) => {
    const end = performance.now() + 60000;
    const poll = () => {
      if (${cond}) resolve(true);
      else if (performance.now() > end) reject(new Error(${JSON.stringify("timed out: " + cond)}));
      else setTimeout(poll, 10);
    };
    poll();
  })`);

  beforeAll(async () => {
    dir = trackTemp(fs.mkdtempSync(path.join(os.tmpdir(), "fw-shrink-")));
    const wasmPath = path.join(dir, "app.wasm");
    execFileSync("go", ["build", "-trimpath", "-o", wasmPath, "./tests/browser/conformance-app"], {
      cwd: REPO_ROOT, env: { ...process.env, GOOS: "js", GOARCH: "wasm" }, stdio: "inherit", timeout: 170000
    });
    const goroot = execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim();
    const files = {
      "/app.wasm": ["application/wasm", fs.readFileSync(wasmPath)],
      "/wasm_exec.js": ["application/javascript", fs.readFileSync(path.join(goroot, "lib", "wasm", "wasm_exec.js"))],
      "/boot.js": ["application/javascript", `(async () => {
        const go = new Go();
        const mod = await WebAssembly.compile(await (await fetch("/app.wasm")).arrayBuffer());
        go.run(await WebAssembly.instantiate(mod, go.importObject));
      })();`]
    };
    const page = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Shrink</title><style data-fw-css nonce="${NONCE}"></style></head>
      <body><div id="app"></div><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`;
    server = http.createServer((req, res) => {
      const p = (req.url || "/").split("?")[0];
      if (files[p]) {
        res.writeHead(200, { "Content-Type": files[p][0] });
        res.end(files[p][1]);
      } else if (p === "/" || p === "/strict") {
        const csp = p === "/" ? STRICT_CSP + "; img-src 'self' blob:" : STRICT_CSP;
        res.writeHead(200, { "Content-Type": "text/html; charset=utf-8", "Content-Security-Policy": csp });
        res.end(page);
      } else {
        res.writeHead(404);
        res.end();
      }
    });
    await new Promise((r) => server.listen(0, "127.0.0.1", r));
    base = `http://127.0.0.1:${server.address().port}`;
    chrome = await launchChromium(findChromium());
    cdp = await connectPage(chrome.port);
    cdp.on("Runtime.exceptionThrown", (p) => errors.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text));
    cdp.on("Runtime.consoleAPICalled", (p) => { if (p.type === "error") errors.push(p.args.map((a) => a.value ?? a.description).join(" ")); });
    await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: SPY });
  });

  afterAll(async () => {
    if (cdp) cdp.close();
    if (chrome) releaseEntry(chrome.entry);
    if (server) server.close();
    if (dir) fs.rmSync(dir, { recursive: true, force: true });
  });

  async function load(pathName = "/") {
    const loaded = cdp.nextEvent("Page.loadEventFired");
    await cdp.send("Page.navigate", { url: `${base}${pathName}?scenario=shrink` });
    await loaded;
    await waitFor(`!!${q("file-input")}`);
  }

  const draw = async (w, h, type, kind = "") => Buffer.from(await ev(`(${DRAW})(${w}, ${h}, "${type}", "${kind}")`), "base64");

  // choose gives the file input a file with the given content.
  async function choose(name, data) {
    const file = path.join(dir, name);
    fs.writeFileSync(file, data);
    const doc = await cdp.send("DOM.getDocument", { depth: 0 });
    const input = await cdp.send("DOM.querySelector", { nodeId: doc.root.nodeId, selector: '[data-testid="file-input"]' });
    await cdp.send("DOM.setFileInputFiles", { nodeId: input.nodeId, files: [file] });
  }

  // shrink runs one file through the page and returns what came out.
  async function shrink(name, data, opts = {}) {
    await ev(`window.__shrink = ${JSON.stringify({ edge: 300, ...opts })}`);
    await choose(name, data);
    await waitFor(`!!${q("result")}`);
    const text = await ev(`${q("result")}.textContent`);
    const [outName, type, size, same] = text.split("|");
    const out = { text, name: outName, type, size: Number(size), same: same === "true" };
    out.bitmaps = await ev(`window.__bitmaps`);
    out.read = await ev(`window.__read`);
    if (same !== undefined && !opts.noPreview) {
      await waitFor(`${q("preview")}.complete && ${q("preview")}.naturalWidth > 0`);
      out.dims = await ev(`${q("preview")}.naturalWidth + "x" + ${q("preview")}.naturalHeight`);
      out.quarters = await ev(`(${QUARTERS})(${q("preview")})`);
      out.src = await ev(`${q("preview")}.getAttribute("src")`);
    }
    return out;
  }

  // shownByBrowser is how the browser itself shows data in an <img>.
  const shownByBrowser = (data) => ev(`(async () => {
    const bytes = Uint8Array.from(atob("${data.toString("base64")}"), (c) => c.charCodeAt(0));
    const img = new Image();
    img.src = URL.createObjectURL(new Blob([bytes], { type: "image/jpeg" }));
    await img.decode();
    return { quarters: (${QUARTERS})(img), portrait: img.naturalHeight > img.naturalWidth };
  })()`);

  test("a photo turned by EXIF comes out upright, decoded at the target size", async () => {
    await load();
    const jpg = await draw(1200, 800, "image/jpeg");
    const got = await shrink("IMG_1.JPG", withOrientation(jpg, 6));
    // Orientation 6: the stored top left is shown at the top right.
    expect(got.quarters).toBe("blue red white green");
    expect(got.dims).toBe("200x300");
    expect(got.name).toBe("IMG_1.JPG");
    expect(got.type).toBe("image/jpeg");
    expect(got.same).toBe(false);
    expect(got.src.startsWith("blob:")).toBe(true);
    expect(got.bitmaps).toEqual([{ w: 300, h: 200, closed: true }]);
    expect(await ev(`window.__violations`)).toEqual([]);
  });

  test("every EXIF orientation matches how the browser shows the photo", async () => {
    for (const [w, h] of [[1200, 800], [800, 1200]]) {
      for (let orient = 1; orient <= 8; orient++) {
        await load();
        const photo = withOrientation(await draw(w, h, "image/jpeg"), orient);
        const want = await shownByBrowser(photo);
        const got = await shrink("photo.jpg", photo);
        expect(`${orient}: ${got.quarters} ${got.dims}`).toBe(`${orient}: ${want.quarters} ${want.portrait ? "200x300" : "300x200"}`);
      }
    }
  });

  test("only the header of a large photo is copied into Wasm memory", async () => {
    await load();
    const jpg = withOrientation(await draw(2400, 1600, "image/jpeg", "noise"), 8);
    expect(jpg.length > 2 << 20).toBe(true);
    const got = await shrink("big.jpg", jpg, { quality: 0.5 });
    expect(got.dims).toBe("200x300");
    expect(got.read <= 64 << 10).toBe(true);
    await load();
    const best = await shrink("big.jpg", jpg, { quality: 1 });
    expect(got.size < best.size).toBe(true);
  });

  test("a picture that is small enough is returned as it is, without decoding", async () => {
    await load();
    const got = await shrink("small.jpg", withOrientation(await draw(300, 200, "image/jpeg"), 6));
    expect(got.same).toBe(true);
    expect(got.dims).toBe("200x300");
    expect(got.bitmaps).toEqual([]);
  });

  test("transparency survives in PNG and WebP and becomes white in JPEG", async () => {
    const cases = [
      { from: "image/png", type: "", want: "image/png", name: "a.png", last: "clear" },
      { from: "image/webp", type: "", want: "image/webp", name: "a.webp", last: "clear" },
      { from: "image/png", type: "image/webp", want: "image/webp", name: "a.webp", last: "clear" },
      { from: "image/png", type: "image/jpeg", want: "image/jpeg", name: "a.jpg", last: "white" }
    ];
    for (const c of cases) {
      await load();
      const got = await shrink("a." + c.from.slice(6), await draw(900, 600, c.from, "transparent"), { type: c.type });
      expect(`${got.name} ${got.type} ${got.dims} ${got.quarters}`).toBe(`${c.name} ${c.want} 300x200 red green blue ${c.last}`);
    }
  });

  test("a browser that cannot write WebP gives a JPEG, or a PNG for a transparent picture", async () => {
    for (const [kind, want, last] of [["", "a.jpg image/jpeg", "white"], ["transparent", "a.png image/png", "clear"]]) {
      await load();
      await ev(`void (window.__noWebP = true)`);
      const got = await shrink("a.png", await draw(900, 600, "image/png", kind), { type: "image/webp" });
      expect(`${got.name} ${got.type} ${got.quarters}`).toBe(`${want} red green blue ${last}`);
    }
  });

  test("files the browser cannot read are unsupported", async () => {
    const heic = Buffer.concat([Buffer.from("\0\0\0\x18ftypheic\0\0\0\0mif1heic", "latin1"), Buffer.alloc(200)]);
    const cases = [["a.heic", heic], ["a.txt", Buffer.from("hello")], ["empty.jpg", Buffer.alloc(0)],
      ["a.svg", Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="900" height="900"/>')]];
    for (const [name, data] of cases) {
      await load();
      expect(`${name}: ${(await shrink(name, data)).text}`).toBe(`${name}: unsupported`);
    }
  });

  test("cancelling during the decode returns at once and closes the late bitmap", async () => {
    await load();
    const jpg = await draw(1200, 800, "image/jpeg");
    await ev(`void (window.__hold = true)`);
    await choose("a.jpg", jpg);
    await waitFor(`!!window.__release`);
    await ev(`${q("cancel")}.click()`);
    await waitFor(`!!${q("result")}`);
    expect(await ev(`${q("result")}.textContent`)).toBe("cancelled");
    expect(await ev(`window.__bitmaps[0].closed`)).toBe(false);
    await ev(`window.__release()`);
    await waitFor(`window.__bitmaps[0].closed`);
  });

  test("Shrink needs nothing from the strict Content-Security-Policy", async () => {
    await load("/strict");
    const got = await shrink("a.jpg", withOrientation(await draw(1200, 800, "image/jpeg"), 3), { noPreview: true });
    expect(got.type).toBe("image/jpeg");
    expect(got.same).toBe(false);
    expect(await ev(`window.__violations`)).toEqual([]);
  });

  test("Zero uncaught page exceptions or console errors", async () => {
    expect(errors).toEqual([]);
  });
});
