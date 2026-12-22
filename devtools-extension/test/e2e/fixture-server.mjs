// Builds the fwdev fixture and serves it on a loopback port, for the browser tests that
// need the page without the panel. The wasm is built with the same go binary from PATH.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
export const repo = path.resolve(here, "../../..");

// PAGE_HTML loads wasm_exec.js and boot.js. The probe is defined before the wasm starts,
// so the effect can call it on every count change.
export const PAGE_HTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>fixture</title></head>
<body><div id="app"></div>
<script>window.__asyncProbe = function (n) { setTimeout(function probeTimer() { throw new Error("async probe " + n); }, 0); };</script>
<script>(function () {
  // Answers the fixture's RPC queries without a server. fixture.slow never settles.
  var real = window.fetch.bind(window);
  window.fetch = function (url, opts) {
    var u = String(url);
    if (u.indexOf("/_fw/rpc/fixture.ping") === 0) return Promise.resolve(new Response('{"Pong":"pong"}', { status: 200, headers: { "Content-Type": "application/json" } }));
    if (u.indexOf("/_fw/rpc/fixture.ticks") === 0) return Promise.resolve(new Response('data: {"Pong":"tick"}\\n\\nevent: end\\ndata: {}\\n\\n', { status: 200, headers: { "Content-Type": "text/event-stream" } }));
    if (u.indexOf("/_fw/rpc/fixture.slow") === 0) return new Promise(function () {});
    return real(url, opts);
  };
})();</script>
<script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`;
const BOOT_JS = `const go = new Go();
WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject).then((r) => go.run(r.instance));`;

// buildFixture compiles the fixture with -tags fwdev into dir and returns the wasm path.
export function buildFixture(dir) {
  const wasm = path.join(dir, "main.wasm");
  execFileSync("go", ["build", "-tags", "fwdev", "-o", wasm, "./devtools-extension/test/fixture"], {
    cwd: repo,
    env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
    stdio: "pipe"
  });
  return wasm;
}

// startFixtureServer serves PAGE_HTML and the built wasm. It resolves with {url, close}.
export async function startFixtureServer(wasm) {
  const wasmExec = path.join(execFileSync("go", ["env", "GOROOT"], { encoding: "utf8" }).trim(), "lib", "wasm", "wasm_exec.js");
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, "http://x");
    const send = (type, body) => {
      res.writeHead(200, { "Content-Type": type });
      res.end(body);
    };
    if (url.pathname === "/" || url.pathname === "/index.html") return send("text/html; charset=utf-8", PAGE_HTML);
    if (url.pathname === "/boot.js") return send("text/javascript", BOOT_JS);
    if (url.pathname === "/wasm_exec.js") return send("text/javascript", fs.readFileSync(wasmExec));
    if (url.pathname === "/main.wasm") return send("application/wasm", fs.readFileSync(wasm));
    if (url.pathname === "/upload") {
      req.resume();
      return req.on("end", () => send("application/json", '{"Pong":"stored"}'));
    }
    res.writeHead(404).end();
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  return {
    url: "http://127.0.0.1:" + server.address().port + "/",
    close: () => new Promise((resolve) => server.close(resolve))
  };
}

export function tempDir(prefix) {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix));
}
