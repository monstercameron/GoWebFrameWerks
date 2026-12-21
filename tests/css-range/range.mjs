// Checks that the css range pseudo-element helpers take effect in a real
// browser. Usage:
//   node tests/css-range/range.mjs --browser=chromium|firefox|webkit
//   node tests/css-range/range.mjs --browser=chromium --chrome=<path to chrome>
// The first form needs the `playwright` npm package and its browser (CI).
// The second drives a local Chrome or Chromium over the DevTools protocol so
// the Chromium leg runs without Playwright.
//
// The page comes from tests/css-range/gen and holds the css package's output
// for RangeThumbWebKit/RangeTrackWebKit and RangeThumbGecko/RangeTrackGecko/
// RangeProgressGecko. No engine reports ::-webkit-slider-* styles through
// getComputedStyle, and Gecko's support for ::-moz-range-* there is not
// relied on, so every assertion measures painted pixels in a screenshot.
import { execFileSync, spawn } from "node:child_process";
import { mkdtempSync, rmSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import url from "node:url";
import { createRequire } from "node:module";
import zlib from "node:zlib";

const args = Object.fromEntries(process.argv.slice(2).map((a) => {
  const [k, v = "true"] = a.replace(/^--/, "").split("=");
  return [k, v];
}));
const browserName = args.browser || "chromium";
const here = path.dirname(url.fileURLToPath(import.meta.url));
const root = path.resolve(here, "..", "..");
const work = mkdtempSync(path.join(tmpdir(), "fw-css-range-"));
const pageFile = path.join(work, "page.html");
execFileSync("go", ["run", "./tests/css-range/gen", pageFile], { cwd: root, stdio: "inherit" });
const pageURL = url.pathToFileURL(pageFile).href;
const clip = { x: 0, y: 0, width: 400, height: 220 };

const RED = [220, 38, 38], YELLOW = [250, 204, 21], GREEN = [22, 163, 74];

function decodePng(buf) {
  let off = 8, width = 0, height = 0, bpp = 4;
  const idat = [];
  while (off < buf.length) {
    const len = buf.readUInt32BE(off);
    const type = buf.toString("ascii", off + 4, off + 8);
    const body = buf.subarray(off + 8, off + 8 + len);
    if (type === "IHDR") { width = body.readUInt32BE(0); height = body.readUInt32BE(4); bpp = body[9] === 6 ? 4 : 3; }
    else if (type === "IDAT") idat.push(body);
    off += 12 + len;
  }
  const raw = zlib.inflateSync(Buffer.concat(idat));
  const stride = width * bpp;
  const data = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y++) {
    const ft = raw[y * (stride + 1)];
    for (let x = 0; x < stride; x++) {
      const v = raw[y * (stride + 1) + 1 + x];
      const a = x >= bpp ? data[y * stride + x - bpp] : 0;
      const b = y > 0 ? data[(y - 1) * stride + x] : 0;
      const c = x >= bpp && y > 0 ? data[(y - 1) * stride + x - bpp] : 0;
      let add = 0;
      if (ft === 1) add = a;
      else if (ft === 2) add = b;
      else if (ft === 3) add = (a + b) >> 1;
      else if (ft === 4) {
        const p = a + b - c;
        const pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c);
        add = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
      }
      data[y * stride + x] = (v + add) & 255;
    }
  }
  return { width, height, bpp, data };
}

// bounds returns the pixel count and bounding box of an exact colour inside
// the rows [y0, y1).
function bounds(px, rgb, y0, y1) {
  let x0 = 1e9, ya = 1e9, x1 = -1, yb = -1, n = 0;
  for (let y = y0; y < y1; y++) for (let x = 0; x < px.width; x++) {
    const i = (y * px.width + x) * px.bpp;
    if (px.data[i] === rgb[0] && px.data[i + 1] === rgb[1] && px.data[i + 2] === rgb[2]) {
      n++; x0 = Math.min(x0, x); ya = Math.min(ya, y); x1 = Math.max(x1, x); yb = Math.max(yb, y);
    }
  }
  return { n, x0, x1, w: n ? x1 - x0 + 1 : 0, h: n ? yb - ya + 1 : 0 };
}

async function screenshotPlaywright() {
  // ES modules ignore NODE_PATH, so resolve the package from PLAYWRIGHT_DIR
  // (the folder that holds node_modules/playwright) when it is set.
  const dir = process.env.PLAYWRIGHT_DIR;
  const pw = dir ? createRequire(path.join(dir, "x.js"))("playwright") : await import("playwright");
  const browser = await pw[browserName].launch();
  try {
    const page = await browser.newPage({ viewport: { width: 400, height: 220 }, deviceScaleFactor: 1 });
    await page.goto(pageURL);
    const info = await page.evaluate(() => {
      const gcs = (sel) => {
        const el = document.getElementById("styled");
        const s = getComputedStyle(el, sel);
        return `${s.width} x ${s.height} bg ${s.backgroundColor}`;
      };
      return {
        engine: navigator.userAgent,
        moz: { thumb: gcs("::-moz-range-thumb"), track: gcs("::-moz-range-track") },
        webkit: { thumb: gcs("::-webkit-slider-thumb"), track: gcs("::-webkit-slider-runnable-track") },
      };
    });
    console.log("info (not asserted):", JSON.stringify(info));
    return await page.screenshot({ clip });
  } finally {
    await browser.close();
  }
}

async function screenshotCDP(chrome) {
  const profile = mkdtempSync(path.join(tmpdir(), "fw-css-range-profile-"));
  const child = spawn(chrome, [
    "--headless=new", "--remote-debugging-port=0", `--user-data-dir=${profile}`,
    "--no-first-run", "--disable-gpu", "--hide-scrollbars", "--force-device-scale-factor=1", "about:blank",
  ], { stdio: ["ignore", "ignore", "pipe"] });
  try {
    const wsURL = await new Promise((resolve, reject) => {
      let buf = "";
      const timer = setTimeout(() => reject(new Error("browser did not report a DevTools URL")), 20000);
      child.stderr.on("data", (d) => {
        buf += d;
        const m = /DevTools listening on (ws:\/\/\S+)/.exec(buf);
        if (m) { clearTimeout(timer); resolve(m[1]); }
      });
      child.on("exit", () => reject(new Error("browser exited early")));
    });
    const port = new URL(wsURL).port;
    const target = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: "PUT" })).json();
    const ws = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((r) => ws.addEventListener("open", r));
    let id = 0;
    const pending = new Map();
    ws.addEventListener("message", (m) => {
      const msg = JSON.parse(m.data);
      if (msg.id && pending.has(msg.id)) { pending.get(msg.id)(msg); pending.delete(msg.id); }
    });
    const send = (method, params = {}) => new Promise((resolve, reject) => {
      const n = ++id;
      pending.set(n, (msg) => (msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result)));
      ws.send(JSON.stringify({ id: n, method, params }));
    });
    await send("Emulation.setDeviceMetricsOverride", { width: 400, height: 220, deviceScaleFactor: 1, mobile: false });
    await send("Page.enable");
    const loaded = new Promise((r) => ws.addEventListener("message", (m) => { if (JSON.parse(m.data).method === "Page.loadEventFired") r(); }));
    await send("Page.navigate", { url: pageURL });
    await loaded;
    const shot = await send("Page.captureScreenshot", { format: "png", clip: { ...clip, scale: 1 } });
    ws.close();
    return Buffer.from(shot.data, "base64");
  } finally {
    const exited = new Promise((r) => child.once("exit", r));
    child.kill();
    await Promise.race([exited, new Promise((r) => setTimeout(r, 5000))]);
    try {
      rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
    } catch (err) {
      console.warn(`could not remove ${profile}: ${err.message}`);
    }
  }
}

const failures = [];
function check(name, ok, detail) {
  console.log(`${ok ? "PASS" : "FAIL"} ${name}${ok ? "" : ` (${detail})`}`);
  if (!ok) failures.push(name);
}
const near = (got, want, tol = 1) => Math.abs(got - want) <= tol;

try {
  const png = args.chrome ? await screenshotCDP(args.chrome) : await screenshotPlaywright();
  const px = decodePng(png);
  // The styled input sits at y=40..80 and the unstyled control at y=140..180.
  const thumb = bounds(px, RED, 0, 100);
  const track = bounds(px, YELLOW, 0, 100);
  const progress = bounds(px, GREEN, 0, 100);
  console.log(`engine=${browserName} thumb=${JSON.stringify(thumb)} track=${JSON.stringify(track)} progress=${JSON.stringify(progress)}`);
  check(`${browserName}: thumb is a 31x31 red square`, near(thumb.w, 31) && near(thumb.h, 31) && thumb.n >= 29 * 29, JSON.stringify(thumb));
  check(`${browserName}: track is a 14px tall yellow bar`, near(track.h, 14) && track.w > 100, JSON.stringify(track));
  if (browserName === "firefox") {
    // Only Gecko has ::-moz-range-progress; it fills the track left of the thumb.
    check("firefox: ::-moz-range-progress paints green left of the thumb", progress.n > 0 && progress.x1 < thumb.x0 + 31, JSON.stringify(progress));
  } else {
    check(`${browserName}: ::-moz-range-progress rule is ignored`, progress.n === 0, JSON.stringify(progress));
  }
  const plain = [RED, YELLOW, GREEN].map((c) => bounds(px, c, 120, 220).n);
  check(`${browserName}: an input with no author rules paints none of the colours`, plain.every((n) => n === 0), plain.join(","));
} finally {
  rmSync(work, { recursive: true, force: true });
}
if (failures.length) {
  console.error(`${failures.length} check(s) failed on ${browserName}`);
  process.exit(1);
}
console.log(`ALL CHECKS PASSED on ${browserName}`);
