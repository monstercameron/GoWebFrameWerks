// Shared helpers for browser tests that drive a headless Chrome over DevTools.
// Browsers started here are killed, and temp dirs removed, when the process exits.
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";

const live = new Set();

export function killTree(proc) {
  if (!proc || !proc.pid || proc.exitCode !== null || proc.signalCode !== null) return;
  try {
    process.kill(-proc.pid, "SIGKILL");
  } catch {
    try { proc.kill("SIGKILL"); } catch {}
  }
}

// trackTemp registers a temp directory for removal at exit.
export function trackTemp(dir) {
  live.add({ proc: null, dir });
  return dir;
}

// trackProcess registers a child process for killing at exit.
export function trackProcess(proc) {
  const entry = { proc, dir: null };
  live.add(entry);
  return entry;
}

// releaseEntry kills and forgets a tracked browser or temp directory.
export function releaseEntry(entry) {
  killTree(entry.proc);
  if (entry.dir) fs.rmSync(entry.dir, { recursive: true, force: true });
  live.delete(entry);
}

process.on("exit", () => {
  for (const e of live) releaseEntry(e);
});
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => process.exit(130));

export function findChromium() {
  const candidates = [
    process.env.FW_CHROME,
    process.env.CHROME_BIN,
    "/usr/bin/google-chrome-stable",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome"
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("no Chrome found: set FW_CHROME or CHROME_BIN");
}

// launchChromium starts headless Chrome and resolves with its DevTools port.
export function launchChromium(binary) {
  return new Promise((resolve, reject) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-browser-"));
    const args = [
      "--headless=new",
      "--remote-debugging-port=0",
      `--user-data-dir=${dir}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "about:blank"
    ];
    const proc = spawn(binary, args, { stdio: ["ignore", "pipe", "pipe"], detached: true });
    const entry = { proc, dir };
    live.add(entry);
    let stderr = "";
    let settled = false;
    const finish = (err, port) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (err) {
        releaseEntry(entry);
        reject(err);
      } else {
        resolve({ proc, port, dir, entry });
      }
    };
    const timer = setTimeout(() => finish(new Error(`Chrome did not open DevTools: ${stderr}`)), 15000);
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on ws:\/\/[^:\s]+:(\d+)/);
      if (m) finish(null, Number(m[1]));
    });
    proc.on("error", (err) => finish(err));
    proc.on("close", (code) => finish(new Error(`Chrome exited early (code ${code}): ${stderr}`)));
  });
}

// CDP is a minimal DevTools client over one page target.
export class CDP {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.listeners = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const p = this.pending.get(msg.id);
        if (!p) return;
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
        else p.resolve(msg.result);
      } else if (msg.method) {
        for (const fn of this.listeners.get(msg.method) || []) fn(msg.params);
      }
    });
  }

  async send(method, params = {}) {
    await this.ready;
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    if (!this.listeners.has(method)) this.listeners.set(method, []);
    this.listeners.get(method).push(fn);
  }

  // nextEvent resolves with the params of the next method event, once.
  nextEvent(method) {
    return new Promise((resolve) => {
      const fn = (params) => {
        const list = this.listeners.get(method);
        list.splice(list.indexOf(fn), 1);
        resolve(params);
      };
      this.on(method, fn);
    });
  }

  async evaluate(expression) {
    const res = await this.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text);
    }
    return res.result?.value;
  }

  close() {
    this.ws.close();
  }
}

// connectPage attaches to the browser's first page target.
export async function connectPage(port) {
  for (let i = 0; i < 50; i++) {
    const res = await fetch(`http://127.0.0.1:${port}/json/list`);
    const page = (await res.json()).find((t) => t.type === "page" && t.webSocketDebuggerUrl);
    if (page) {
      const cdp = new CDP(page.webSocketDebuggerUrl);
      await cdp.send("Page.enable");
      await cdp.send("Runtime.enable");
      await cdp.send("Network.enable");
      await cdp.send("Log.enable");
      return cdp;
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("no page target");
}
