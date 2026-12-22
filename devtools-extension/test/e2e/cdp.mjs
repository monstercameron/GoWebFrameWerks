// A minimal Chrome DevTools Protocol client over --remote-debugging-pipe (fds 3 and 4),
// so no port is opened and no npm package is needed. Messages are NUL-terminated JSON.
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

export class Cdp {
  constructor(proc) {
    this.proc = proc;
    this.writer = proc.stdio[3];
    this.reader = proc.stdio[4];
    this.nextId = 0;
    this.pending = new Map();
    this.listeners = new Map();
    this.buf = "";
    this.reader.on("data", (chunk) => this.onData(chunk));
    this.closed = false;
    proc.on("exit", () => {
      this.closed = true;
      for (const [, p] of this.pending) p.reject(new Error("Chrome exited"));
      this.pending.clear();
    });
  }

  onData(chunk) {
    this.buf += chunk.toString("utf8");
    let i;
    while ((i = this.buf.indexOf("\0")) >= 0) {
      const raw = this.buf.slice(0, i);
      this.buf = this.buf.slice(i + 1);
      if (!raw) continue;
      const msg = JSON.parse(raw);
      if (msg.id !== undefined && this.pending.has(msg.id)) {
        const p = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) p.reject(new Error(msg.error.message + " (" + msg.error.code + ")"));
        else p.resolve(msg.result || {});
      } else if (msg.method) {
        const key = (msg.sessionId || "") + "|" + msg.method;
        for (const fn of this.listeners.get(key) || []) fn(msg.params || {});
      }
    }
  }

  send(method, params = {}, sessionId) {
    if (this.closed) return Promise.reject(new Error("Chrome is not running"));
    const id = ++this.nextId;
    const msg = { id, method, params };
    if (sessionId) msg.sessionId = sessionId;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.writer.write(JSON.stringify(msg) + "\0");
    });
  }

  on(sessionId, method, fn) {
    const key = (sessionId || "") + "|" + method;
    if (!this.listeners.has(key)) this.listeners.set(key, []);
    this.listeners.get(key).push(fn);
  }
}

// findChrome returns the Chrome binary: FW_CHROME, then the usual Linux paths.
export function findChrome() {
  const candidates = [process.env.FW_CHROME, process.env.CHROME_BIN, "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/google-chrome"].filter(Boolean);
  return candidates.find((p) => fs.existsSync(p)) || "";
}

// launchChrome starts headless Chrome with a fresh, temporary profile. The profile is
// removed on close. No installed browser setting or profile is read or changed.
export async function launchChrome(binary, { profileDir } = {}) {
  const profile = profileDir || fs.mkdtempSync(path.join(os.tmpdir(), "fw-devtools-ext-"));
  const args = [
    "--headless=new",
    "--no-first-run",
    "--no-default-browser-check",
    "--disable-background-networking",
    "--disable-component-update",
    "--window-size=1280,900",
    "--remote-debugging-pipe",
    "--enable-unsafe-extension-debugging",
    "--user-data-dir=" + profile
  ];
  // A CI runner or a root shell cannot start Chrome's sandbox.
  if ((typeof process.getuid === "function" && process.getuid() === 0) || process.env.CI) args.push("--no-sandbox");
  args.push("about:blank");
  const proc = spawn(binary, args, { stdio: ["ignore", "pipe", "pipe", "pipe", "pipe"] });
  proc.stderrTail = "";
  proc.stderr.on("data", (d) => {
    proc.stderrTail = (proc.stderrTail + d.toString()).slice(-2000);
  });
  const cdp = new Cdp(proc);
  return {
    cdp,
    proc,
    async close() {
      if (proc.exitCode === null && proc.signalCode === null) {
        // Ask the browser to exit, then force it if it does not.
        cdp.send("Browser.close").catch(() => {});
        await new Promise((resolve) => {
          if (proc.exitCode !== null || proc.signalCode !== null) return resolve();
          proc.once("exit", resolve);
          setTimeout(() => {
            if (proc.exitCode === null && proc.signalCode === null) proc.kill("SIGKILL");
          }, 5000).unref();
        });
      }
      fs.rmSync(profile, { recursive: true, force: true });
    }
  };
}

// until polls an async condition until it returns a truthy value, failing with msg on timeout.
// It waits on a condition; it never sleeps for a fixed time.
export async function until(fn, msg, timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  let last;
  for (;;) {
    try {
      last = await fn();
      if (last) return last;
    } catch (err) {
      last = err;
    }
    if (Date.now() > deadline) {
      throw new Error("timed out waiting for " + msg + " (last: " + (last && last.message ? last.message : JSON.stringify(last)) + ")");
    }
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
}
