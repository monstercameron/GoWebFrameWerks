import { spawn, execFileSync } from "node:child_process";
import { once } from "node:events";
import { fileURLToPath } from "node:url";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../../..", import.meta.url));
const playwrightVersion = JSON.parse(fs.readFileSync(new URL("node_modules/playwright/package.json", import.meta.url), "utf8")).version;
const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), "grpcws-browser-probe-"));
const serverPath = path.join(tempDir, "grpcws-browser-probe.exe");
try {
  execFileSync("go", ["build", "-o", serverPath, "./rpc/grpcws/browserprobe"], {
    cwd: root,
    env: { ...process.env, GOTOOLCHAIN: "go1.28rc1" },
    stdio: "inherit",
  });
} catch (error) {
  fs.rmSync(tempDir, { recursive: true, force: true });
  throw error;
}
const server = spawn(serverPath, [], {
  cwd: root,
  stdio: ["pipe", "pipe", "inherit"],
  windowsHide: true,
});

let stdout = "";
const observations = [];
let readyResolve;
let readyReject;
const ready = new Promise((resolve, reject) => {
  readyResolve = resolve;
  readyReject = reject;
});
server.stdout.setEncoding("utf8");
server.stdout.on("data", (chunk) => {
  stdout += chunk;
  for (;;) {
    const newline = stdout.indexOf("\n");
    if (newline < 0) break;
    const line = stdout.slice(0, newline);
    stdout = stdout.slice(newline + 1);
    if (line.startsWith("READY ")) readyResolve(JSON.parse(line.slice(6)));
    if (line.startsWith("OBS ")) observations.push(JSON.parse(line.slice(4)));
  }
});
server.once("error", readyReject);
server.once("exit", (code) => {
  if (code !== 0) readyReject(new Error(`Go probe exited with ${code}`));
});

let browser;
try {
  let startupTimer;
  const { url } = await Promise.race([
    ready,
    new Promise((_, reject) => {
      startupTimer = setTimeout(() => reject(new Error("Go TLS server did not start")), 60_000);
      startupTimer.unref();
    }),
  ]);
  clearTimeout(startupTimer);
  const launchOptions = { headless: true, args: ["--ignore-certificate-errors"] };
  if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE) {
    launchOptions.executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE;
  }
  browser = await chromium.launch(launchOptions);
  const context = await browser.newContext({ ignoreHTTPSErrors: true });
  const page = await context.newPage();
  page.on("requestfailed", (request) => console.error(`Chromium request failed: ${request.url()} ${request.failure()?.errorText}`));
  const pageURL = url.replace(/^wss:/, "https:");
  const wsURL = `${url}/_fw/grpc-ws`;
  await page.goto(pageURL, { waitUntil: "domcontentloaded" });
  const result = await page.evaluate((wsURL) => {
    const method = new TextEncoder().encode("/probe.Service/Echo");
    const open = new Uint8Array(2 + method.length + 8 + 2);
    const openView = new DataView(open.buffer);
    openView.setUint16(0, method.length);
    open.set(method, 2);
    const data = new TextEncoder().encode("hello chromium");
    const lpm = new Uint8Array(5 + data.length);
    lpm[0] = 0;
    new DataView(lpm.buffer).setUint32(1, data.length);
    lpm.set(data, 5);
    const encodeFrame = (type, payload = new Uint8Array()) => {
      const frame = new Uint8Array(10 + payload.length);
      const view = new DataView(frame.buffer);
      view.setUint32(0, 1);
      frame[4] = type;
      view.setUint32(6, payload.length);
      frame.set(payload, 10);
      return frame;
    };
    return new Promise((resolve, reject) => {
      const ws = new WebSocket(wsURL, "grpc-ws.v1");
      ws.binaryType = "arraybuffer";
      const timeout = setTimeout(() => {
        ws.close();
        reject(new Error("WebSocket RPC timed out"));
      }, 10_000);
      ws.onopen = () => {
        if (ws.protocol !== "grpc-ws.v1") {
          clearTimeout(timeout);
          reject(new Error(`subprotocol=${ws.protocol}`));
          return;
        }
        ws.send(encodeFrame(1, open));
        ws.send(encodeFrame(2, lpm));
        ws.send(encodeFrame(3));
      };
      ws.onerror = () => {
        clearTimeout(timeout);
        reject(new Error("Chromium WebSocket handshake failed"));
      };
      ws.onmessage = (event) => {
        const frame = new Uint8Array(event.data);
        if (frame.length < 10) return;
        if (frame[4] === 2) {
          const message = new TextDecoder().decode(frame.subarray(15));
          if (message !== "browser:hello chromium") {
            clearTimeout(timeout);
            reject(new Error(`RPC response=${message}`));
          }
        }
        if (frame[4] === 4) {
          clearTimeout(timeout);
          ws.close();
          resolve({ subprotocol: ws.protocol, rpc: "browser:hello chromium" });
        }
      };
    });
  }, wsURL);
  const runtime = {
    playwright: playwrightVersion,
    chromium: await browser.version(),
    go: execFileSync("go", ["version"], { env: { ...process.env, GOTOOLCHAIN: "go1.28rc1" }, encoding: "utf8" }).trim(),
  };
  await new Promise((resolve) => setTimeout(resolve, 100));
  await context.close();
  await browser.close();
  browser = undefined;
  server.stdin.end("stop\n");
  await once(server, "close");
  fs.rmSync(tempDir, { recursive: true, force: true });

  const front = observations.find((item) => item.hop === "browser-to-edge");
  const backend = observations.find((item) => item.hop === "proxy-to-backend");
  if (!front || front.protocol !== "HTTP/2.0" || front.method !== "CONNECT" || front.connectProtocol !== "websocket") {
    throw new Error(`Browser-to-edge hop did not use Extended CONNECT: ${JSON.stringify(front ?? null)}`);
  }
  if (!backend || backend.protocol !== "HTTP/2.0" || backend.method !== "POST") {
    throw new Error(`Proxy-to-backend hop was not HTTP/2 gRPC: ${JSON.stringify(backend ?? null)}`);
  }
  console.log(JSON.stringify({ runtime, result, hops: observations }, null, 2));
} catch (error) {
  if (browser) await browser.close();
  if (server.exitCode === null) {
    server.stdin.end("stop\n");
    await Promise.race([once(server, "close"), new Promise((resolve) => setTimeout(resolve, 5000))]);
  }
  console.error(`Observed hops before failure: ${JSON.stringify(observations)}`);
  fs.rmSync(tempDir, { recursive: true, force: true });
  throw error;
}
