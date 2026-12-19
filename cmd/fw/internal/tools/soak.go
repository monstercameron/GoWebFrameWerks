package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// SoakOptions configures `fw soak`.
type SoakOptions struct {
	URL        string        `json:"url"`
	Duration   time.Duration `json:"duration"`
	Actions    int           `json:"actions"`
	Seed       int64         `json:"seed"`
	IntervalMs int           `json:"intervalMs"`
}

// SoakSample records memory and DOM telemetry at start, midpoint, or end.
type SoakSample struct {
	Label       string `json:"label"`
	AtMs        int64  `json:"atMs"`
	Actions     int    `json:"actions"`
	JSHeapBytes int64  `json:"jsHeapBytes"`
	GoHeapBytes int64  `json:"goHeapBytes"`
	Goroutines  int    `json:"goroutines"`
	DOMNodes    int    `json:"domNodes"`
}

// SoakInvariantFailure describes a runtime invariant failure reported by
// window.__FW_CHECK_INVARIANTS__() during a soak run.
type SoakInvariantFailure struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

type soakReplayStep struct {
	Seq      int    `json:"seq,omitempty"`
	OffsetMs int64  `json:"offsetMs,omitempty"`
	Kind     string `json:"kind"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
	Target   string `json:"target,omitempty"`
}

type soakReplaySession struct {
	SchemaVersion int              `json:"schemaVersion"`
	FormatVersion int              `json:"formatVersion"`
	InitialURL    string           `json:"initialURL"`
	Seed          int64            `json:"seed,omitempty"`
	Steps         []soakReplayStep `json:"steps"`
}

// SoakResult is the structured summary returned by RunSoak and emitted by `fw soak --json`.
type SoakResult struct {
	URL               string                 `json:"url,omitempty"`
	Seed              int64                  `json:"seed,omitempty"`
	Actions           int                    `json:"actions"`
	DurationMs        int64                  `json:"durationMs"`
	Errors            []string               `json:"errors"`
	InvariantFailures []SoakInvariantFailure `json:"invariantFailures,omitempty"`
	ReplaySessionJSON string                 `json:"replaySessionJSON,omitempty"`
	GeneratedTestCode string                 `json:"generatedTestCode,omitempty"`
	JSHeapStartBytes  int64                  `json:"jsHeapStartBytes"`
	JSHeapEndBytes    int64                  `json:"jsHeapEndBytes"`
	GoHeapStartBytes  int64                  `json:"goHeapStartBytes"`
	GoHeapEndBytes    int64                  `json:"goHeapEndBytes"`
	GoroutinesStart   int                    `json:"goroutinesStart"`
	GoroutinesEnd     int                    `json:"goroutinesEnd"`
	DOMNodesStart     int                    `json:"domNodesStart,omitempty"`
	DOMNodesEnd       int                    `json:"domNodesEnd"`
	Samples           []SoakSample           `json:"samples,omitempty"`
	OK                bool                   `json:"ok"`
	Diagnostics       []diag.Diagnostic      `json:"diagnostics,omitempty"`
}

// ValidateSoakOptions validates and fills default values for SoakOptions.
func ValidateSoakOptions(opts SoakOptions) (SoakOptions, error) {
	opts.URL = strings.TrimSpace(opts.URL)
	if opts.URL == "" {
		return opts, errors.New("--url is required for fw soak (e.g. --url http://127.0.0.1:8080)")
	}
	parsed, err := url.Parse(opts.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return opts, fmt.Errorf("invalid --url %q: expected http:// or https:// URL with host", opts.URL)
	}
	if opts.Duration < 0 {
		return opts, fmt.Errorf("invalid --duration %s: must be non-negative", opts.Duration)
	}
	if opts.Actions < 0 {
		return opts, fmt.Errorf("invalid --actions %d: must be non-negative", opts.Actions)
	}
	if opts.IntervalMs < 0 {
		return opts, fmt.Errorf("invalid --interval-ms %d: must be non-negative", opts.IntervalMs)
	}
	if opts.Duration == 0 && opts.Actions == 0 {
		opts.Duration = 30 * time.Second
	}
	if opts.Seed == 0 {
		opts.Seed = 1
	}
	return opts, nil
}

// SoakScriptJS returns a self-contained zero-dependency Node.js CDP soak driver
// using native WebSocket and local Chromium discovery.
func SoakScriptJS() string {
	return `// GoWebFrameWerks zero-dependency Node CDP soak driver (fw soak).
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawn } from "node:child_process";

function parseArgs(argv) {
  const cfg = {
    url: process.env.FW_SOAK_URL || "",
    durationMs: Number(process.env.FW_SOAK_DURATION_MS || 30000),
    actions: Number(process.env.FW_SOAK_ACTIONS || 0),
    seed: Number(process.env.FW_SOAK_SEED || 1),
    intervalMs: Number(process.env.FW_SOAK_INTERVAL_MS || 25)
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--url" && i + 1 < argv.length) cfg.url = argv[++i];
    else if (a.startsWith("--url=")) cfg.url = a.slice("--url=".length);
    else if (a === "--duration-ms" && i + 1 < argv.length) cfg.durationMs = Number(argv[++i]);
    else if (a.startsWith("--duration-ms=")) cfg.durationMs = Number(a.slice("--duration-ms=".length));
    else if (a === "--actions" && i + 1 < argv.length) cfg.actions = Number(argv[++i]);
    else if (a.startsWith("--actions=")) cfg.actions = Number(a.slice("--actions=".length));
    else if (a === "--seed" && i + 1 < argv.length) cfg.seed = Number(argv[++i]);
    else if (a.startsWith("--seed=")) cfg.seed = Number(a.slice("--seed=".length));
    else if (a === "--interval-ms" && i + 1 < argv.length) cfg.intervalMs = Number(argv[++i]);
    else if (a.startsWith("--interval-ms=")) cfg.intervalMs = Number(a.slice("--interval-ms=".length));
  }
  return cfg;
}

function mulberry32(a) {
  let state = (Number(a) || 1) >>> 0;
  return function next() {
    state = (state + 0x6D2B79F5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function scanPlaywrightCache(rootDir) {
  const found = [];
  if (!rootDir || !fs.existsSync(rootDir)) return found;
  let entries = [];
  try {
    entries = fs.readdirSync(rootDir, { withFileTypes: true });
  } catch {
    return found;
  }
  entries.sort((a, b) => b.name.localeCompare(a.name));
  for (const entry of entries) {
    if (!entry.isDirectory()) continue;
    const base = path.join(rootDir, entry.name);
    if (entry.name.startsWith("chromium-")) {
      const subCandidates = [
        path.join(base, "chrome-win64", "chrome.exe"),
        path.join(base, "chrome-win", "chrome.exe"),
        path.join(base, "chrome-linux", "chrome"),
        path.join(base, "chrome-linux64", "chrome"),
        path.join(base, "chrome-mac-arm64", "Chromium.app", "Contents", "MacOS", "Chromium"),
        path.join(base, "chrome-mac", "Chromium.app", "Contents", "MacOS", "Chromium")
      ];
      for (const p of subCandidates) {
        if (fs.existsSync(p)) found.push(p);
      }
    } else if (entry.name.startsWith("chromium_headless_shell-")) {
      const subCandidates = [
        path.join(base, "chrome-headless-shell-win64", "chrome-headless-shell.exe"),
        path.join(base, "chrome-headless-shell-linux64", "chrome-headless-shell"),
        path.join(base, "chrome-headless-shell-mac-arm64", "chrome-headless-shell"),
        path.join(base, "chrome-headless-shell-mac-x64", "chrome-headless-shell")
      ];
      for (const p of subCandidates) {
        if (fs.existsSync(p)) found.push(p);
      }
    }
  }
  return found;
}

function findChromiumBinary() {
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const pwRoots = [
    path.join(localAppData, "ms-playwright"),
    path.join(os.homedir(), ".cache", "ms-playwright"),
    path.join(os.homedir(), "Library", "Caches", "ms-playwright")
  ];
  const candidates = [
    process.env.CHROME_BIN,
    ...pwRoots.flatMap(scanPlaywrightCache),
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
    "C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe",
    "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
    "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/google-chrome",
    "/usr/bin/microsoft-edge"
  ].filter(Boolean);

  for (const p of candidates) {
    try {
      if (fs.existsSync(p) && fs.statSync(p).isFile()) return p;
    } catch {}
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable (set CHROME_BIN to override).");
}

// profileRoot is the per-run directory Go creates and removes after the run, so
// profiles left by a killed Node process are still cleaned up.
function profileRoot() {
  return process.env.FW_SOAK_PROFILE_ROOT || os.tmpdir();
}

function launchChromiumOnce(binaryPath, timeoutMs = 30000) {
  return new Promise((resolve, reject) => {
    // A fresh profile per attempt: reusing one races the previous browser's shutdown.
    // Chromium puts its SingletonSocket inside this directory, and Unix socket paths
    // are limited to 108 bytes. The prefix is kept short so a long TMPDIR (macOS and CI
    // runners often have one) still fits: the socket path is then TMPDIR + ~45 bytes.
    const userDataDir = fs.mkdtempSync(path.join(profileRoot(), "chr-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      "--remote-debugging-port=0",
      "--user-data-dir=" + userDataDir,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-background-timer-throttling",
      "--disable-backgrounding-occluded-windows",
      "--disable-renderer-backgrounding",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "--enable-precise-memory-info",
      "about:blank"
    ];

    // Chromium writes its own temp files under TEMP; point it at the run root so
    // they are removed with the profile instead of accumulating in the system temp.
    const tempEnv = { ...process.env, TEMP: profileRoot(), TMP: profileRoot(), TMPDIR: profileRoot() };
    const proc = spawn(binaryPath, args, { stdio: ["ignore", "pipe", "pipe"], env: tempEnv });
    let stderr = "";
    let settled = false;

    const cleanupFailure = () => {
      try { proc.kill(); } catch {}
      try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
    };

    const timer = setTimeout(() => {
      if (!settled) {
        settled = true;
        cleanupFailure();
        reject(new Error("Timed out after " + timeoutMs + "ms waiting for Chromium DevTools port. stderr:\n" + stderr));
      }
    }, timeoutMs);

    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        const wsUrl = new URL(m[1]);
        resolve({ proc, port: Number(wsUrl.port), userDataDir });
      }
    });

    proc.on("error", (err) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        cleanupFailure();
        reject(err);
      }
    });

    proc.on("exit", (code) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        cleanupFailure();
        reject(new Error("Chromium exited early with code " + code + ". stderr:\n" + stderr));
      }
    });
  });
}

// stopChromium kills the browser, waits for it to exit so its files are released,
// and then removes the profile. Only the browser is killed here; Go kills the
// whole process tree if this script is cut short.
async function stopChromium(chrome) {
  const exited = new Promise((resolve) => {
    if (chrome.proc.exitCode !== null || chrome.proc.signalCode !== null) {
      resolve();
      return;
    }
    chrome.proc.once("exit", () => resolve());
  });
  try { chrome.proc.kill(); } catch {}
  await Promise.race([exited, new Promise((r) => setTimeout(r, 5000))]);
  try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
}

async function launchChromiumWithRetry(binaryPath, maxAttempts = 2) {
  let lastErr = null;
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    try {
      return await launchChromiumOnce(binaryPath, 30000);
    } catch (err) {
      lastErr = err;
      if (attempt < maxAttempts) {
        await new Promise((r) => setTimeout(r, 300));
      }
    }
  }
  throw lastErr || new Error("Failed to launch Chromium");
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.events = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
    });
    this.ws.addEventListener("close", () => {
      for (const [, entry] of this.pending) {
        entry.reject(new Error("CDP WebSocket closed"));
      }
      this.pending.clear();
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const entry = this.pending.get(msg.id);
        if (entry) {
          this.pending.delete(msg.id);
          if (msg.error) entry.reject(new Error("CDP error " + msg.error.code + ": " + msg.error.message));
          else entry.resolve(msg.result);
        }
      } else if (msg.method) {
        const listeners = this.events.get(msg.method);
        if (listeners) {
          for (const fn of listeners) fn(msg.params);
        }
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
    if (!this.events.has(method)) this.events.set(method, []);
    this.events.get(method).push(fn);
  }

  async evalAsync(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true
    });
    if (res.exceptionDetails) {
      const desc =
        (res.exceptionDetails.exception && res.exceptionDetails.exception.description) ||
        res.exceptionDetails.text ||
        "Evaluation failed";
      throw new Error(desc);
    }
    return res.result ? res.result.value : undefined;
  }

  close() {
    try { this.ws.close(); } catch {}
  }
}

// connectPageCDP attaches to a page target. /json/list can report a page before
// its WebSocket accepts connections, so the socket must open before the target
// is used; a socket that fails during the handshake is closed and the target is
// listed again, within one bounded deadline.
async function connectPageCDP(debugPort) {
  let lastErr = null;
  for (let i = 0; i < 30; i++) {
    let pageTarget = null;
    try {
      const res = await fetch("http://127.0.0.1:" + debugPort + "/json/list");
      const targets = await res.json();
      pageTarget = targets.find((t) => t.type === "page" && t.webSocketDebuggerUrl);
      if (!pageTarget) {
        const created = await fetch("http://127.0.0.1:" + debugPort + "/json/new?about:blank", { method: "PUT" });
        if (created.ok) pageTarget = await created.json();
      }
    } catch (err) {
      lastErr = err;
    }
    if (pageTarget && pageTarget.webSocketDebuggerUrl) {
      const client = new CDPClient(pageTarget.webSocketDebuggerUrl);
      try {
        await client.ready;
        await client.send("Page.enable");
        await client.send("Runtime.enable");
        await client.send("Performance.enable").catch(() => {});
        return client;
      } catch (err) {
        lastErr = err;
        client.close();
      }
    }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error("No attachable page target on CDP port " + debugPort + (lastErr ? ": " + lastErr.message : ""));
}

function readPageMetricsInBrowser() {
  let perfUsed = null;
  if (typeof performance !== "undefined" && performance.memory) {
    perfUsed = Number(performance.memory.usedJSHeapSize) || 0;
  }
  let goHeapBytes = 0;
  let goroutines = 0;
  if (typeof window.__FW_SOAK_MEM__ === "function") {
    try {
      const m = window.__FW_SOAK_MEM__();
      if (m && typeof m === "object") {
        if (Number.isFinite(Number(m.heapAllocBytes))) goHeapBytes = Number(m.heapAllocBytes);
        if (Number.isFinite(Number(m.goroutines))) goroutines = Number(m.goroutines);
      }
    } catch {}
  }
  if (window.__FW_DEVTOOLS__ && typeof window.__FW_DEVTOOLS__.memory === "function") {
    try {
      const m = window.__FW_DEVTOOLS__.memory();
      if (m && typeof m === "object") {
        if (!goHeapBytes && Number.isFinite(Number(m.heapAllocBytes))) goHeapBytes = Number(m.heapAllocBytes);
        if (!goroutines && Number.isFinite(Number(m.goroutines))) goroutines = Number(m.goroutines);
      }
    } catch {}
  }
  return {
    perfUsed,
    goHeapBytes,
    goroutines,
    domNodes: document.querySelectorAll("*").length
  };
}

async function sampleMetrics(cdp, label, startMs, actions) {
  const [heapUsage, pageStats] = await Promise.all([
    cdp.send("Runtime.getHeapUsage").catch(() => null),
    cdp
      .evalAsync("(" + readPageMetricsInBrowser.toString() + ")()")
      .catch(() => ({ perfUsed: null, goHeapBytes: 0, goroutines: 0, domNodes: 0 }))
  ]);

  const jsHeapBytes =
    pageStats && pageStats.perfUsed !== null && pageStats.perfUsed > 0
      ? Math.round(pageStats.perfUsed)
      : heapUsage && Number.isFinite(Number(heapUsage.usedSize))
      ? Math.round(Number(heapUsage.usedSize))
      : 0;

  return {
    label,
    atMs: Date.now() - startMs,
    actions,
    jsHeapBytes,
    goHeapBytes: Math.round(Number(pageStats && pageStats.goHeapBytes) || 0),
    goroutines: Math.round(Number(pageStats && pageStats.goroutines) || 0),
    domNodes: Math.round(Number(pageStats && pageStats.domNodes) || 0)
  };
}

function checkInvariantsInBrowser() {
  if (typeof window.__FW_CHECK_INVARIANTS__ !== "function") {
    return [];
  }
  try {
    const raw = window.__FW_CHECK_INVARIANTS__();
    if (!Array.isArray(raw) || raw.length === 0) return [];
    return raw.map((item) => ({
      name: item && item.name ? String(item.name) : "invariant",
      error: item && (item.error || item.err) ? String(item.error || item.err) : "invariant failed"
    }));
  } catch (err) {
    return [{
      name: "__FW_CHECK_INVARIANTS__",
      error: err instanceof Error ? err.message : String(err)
    }];
  }
}

function runSoakActionInBrowser({ rKind, rPick, rVal, step }) {
  const isVisible = (el) => {
    if (!el || el.disabled) return false;
    const st = getComputedStyle(el);
    if (st.display === "none" || st.visibility === "hidden" || Number(st.opacity) === 0) return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };

  const escapeAttr = (s) => String(s).replace(/\\/g, "\\\\").replace(/"/g, '\\"');

  const describeSelector = (el) => {
    if (!el || !el.tagName) return "body";
    if (el.id) return "#" + el.id;
    const testID = el.getAttribute && el.getAttribute("data-testid");
    if (testID) return "testid:" + testID;
    const nameAttr = el.getAttribute && el.getAttribute("name");
    const tag = el.tagName.toLowerCase();
    if (nameAttr) return tag + '[name="' + escapeAttr(nameAttr) + '"]';
    const aria = el.getAttribute && el.getAttribute("aria-label");
    if (aria) return "label:" + aria;
    if (tag === "button" || tag === "a") {
      const txt = String(el.textContent || "").trim().replace(/\s+/g, " ");
      if (txt && txt.length <= 40) return "text:" + txt;
    }
    return tag;
  };

  const pick = (arr) => arr[Math.floor(rPick * arr.length) % arr.length];

  const doClick = () => {
    const candidates = Array.from(
      document.querySelectorAll('button, [role="button"], [role="tab"], a[href], input[type="checkbox"], input[type="radio"], summary')
    ).filter((el) => {
      if (!isVisible(el)) return false;
      if (el.tagName === "A") {
        const href = el.getAttribute("href") || "";
        if (!href || href.startsWith("mailto:") || href.startsWith("tel:") || href.startsWith("javascript:")) return false;
        if (el.getAttribute("target") === "_blank") return false;
        try {
          const targetUrl = new URL(el.href, location.href);
          if (targetUrl.origin !== location.origin) return false;
        } catch {
          return false;
        }
      }
      return true;
    });
    if (candidates.length === 0) return null;
    const el = pick(candidates);
    const beforePath = location.pathname + location.search;
    const selector = describeSelector(el);
    el.click();
    const events = [{ kind: "click", selector }];
    const afterPath = location.pathname + location.search;
    if (afterPath !== beforePath) {
      events.push({ kind: "navigate", target: afterPath, value: afterPath });
    }
    return events;
  };

  const doType = () => {
    const inputs = Array.from(
      document.querySelectorAll('input:not([type]), input[type="text"], input[type="search"], input[type="email"], input[type="url"], input[type="number"], textarea')
    ).filter((el) => isVisible(el) && !el.readOnly);
    if (inputs.length === 0) return null;
    const el = pick(inputs);
    const t = (el.getAttribute("type") || "text").toLowerCase();
    const corpus = ["alpha", "beta", "gamma", "soak-" + step, "test " + (step % 17)];
    let val = corpus[Math.floor(rVal * corpus.length) % corpus.length];
    if (t === "number") val = String(Math.floor(rVal * 100));
    else if (t === "email") val = "soak" + (step % 9) + "@example.test";
    else if (t === "url") val = "https://example.test/" + step;
    const selector = describeSelector(el);
    el.focus();
    el.value = val;
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return [{ kind: "input", selector, value: val }];
  };

  const doKey = () => {
    const keys = ["Escape", "ArrowDown", "Tab"];
    const key = keys[Math.floor(rPick * keys.length) % keys.length];
    const target = document.activeElement && document.activeElement !== document.body ? document.activeElement : document.body;
    const selector = describeSelector(target);
    if (target) {
      target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
      target.dispatchEvent(new KeyboardEvent("keyup", { key, bubbles: true, cancelable: true }));
    }
    if (key === "Tab") {
      const focusable = Array.from(document.querySelectorAll('button, a[href], input, select, textarea, [tabindex]:not([tabindex="-1"])')).filter(isVisible);
      if (focusable.length > 0) {
        const idx = focusable.indexOf(document.activeElement);
        focusable[(idx + 1) % focusable.length].focus();
      }
    }
    return [{ kind: "key", selector, value: key }];
  };

  const doScroll = () => {
    const scrollables = Array.from(document.querySelectorAll("*")).filter((el) => {
      if (!isVisible(el)) return false;
      const st = getComputedStyle(el);
      return (st.overflowY === "auto" || st.overflowY === "scroll") && el.scrollHeight > el.clientHeight + 4;
    });
    const delta = Math.round((rVal - 0.5) * 400);
    if (scrollables.length > 0) {
      const el = pick(scrollables);
      el.scrollTop = Math.max(0, Math.min(el.scrollHeight - el.clientHeight, el.scrollTop + delta));
      el.dispatchEvent(new Event("scroll", { bubbles: false }));
    } else {
      window.scrollBy(0, delta);
    }
    return [];
  };

  const order =
    rKind < 0.45 ? [doClick, doType, doKey, doScroll] :
    rKind < 0.70 ? [doType, doClick, doKey, doScroll] :
    rKind < 0.85 ? [doKey, doClick, doScroll, doType] :
    [doScroll, doClick, doKey, doType];

  for (const fn of order) {
    const res = fn();
    if (res !== null) return res;
  }
  return [];
}

function buildActionExpression(rKind, rPick, rVal, stepIndex) {
  return "(" + runSoakActionInBrowser.toString() + ")(" + JSON.stringify({
    rKind: Number(rKind),
    rPick: Number(rPick),
    rVal: Number(rVal),
    step: Number(stepIndex)
  }) + ")";
}

function installFwExitHookInBrowser() {
  if (window.__FW_SOAK_EXIT_HOOKED__) return;
  window.__FW_SOAK_EXIT_HOOKED__ = true;
  window.addEventListener("fw:exit", (ev) => {
    const detail = ev && ev.detail !== undefined ? ev.detail : null;
    let msg = "wasm runtime exited";
    try {
      msg = typeof detail === "string" ? detail : JSON.stringify(detail);
    } catch {}
    console.error("[fw:exit] " + msg);
  });
}

async function main() {
  const cfg = parseArgs(process.argv.slice(2));
  if (!cfg.url) {
    throw new Error("--url is required");
  }

  const binaryPath = findChromiumBinary();
  let chrome = null;
  let cdp = null;
  const errors = [];
  const startedAt = Date.now();

  try {
    chrome = await launchChromiumWithRetry(binaryPath, 2);
    cdp = await connectPageCDP(chrome.port);

    cdp.on("Runtime.exceptionThrown", (params) => {
      const desc =
        (params && params.exceptionDetails && params.exceptionDetails.exception && params.exceptionDetails.exception.description) ||
        (params && params.exceptionDetails && params.exceptionDetails.text) ||
        "uncaught page exception";
      errors.push("[pageerror] " + desc);
    });

    cdp.on("Runtime.consoleAPICalled", (params) => {
      if (!params || params.type !== "error") return;
      const text = (params.args || [])
        .map((a) => (a && a.value !== undefined ? a.value : a && a.description !== undefined ? a.description : ""))
        .join(" ")
        .trim();
      if (text.startsWith("[fw:exit]")) {
        errors.push(text);
      } else {
        errors.push("[console.error] " + (text || "console.error"));
      }
    });

    await cdp.send("Page.addScriptToEvaluateOnNewDocument", {
      source: "(" + installFwExitHookInBrowser.toString() + ")();"
    });

    let loadResolved = false;
    const loadPromise = new Promise((resolve) => {
      let loadTimer = null;
      const done = () => {
        if (!loadResolved) {
          loadResolved = true;
          if (loadTimer !== null) {
            clearTimeout(loadTimer);
            loadTimer = null;
          }
          resolve();
        }
      };
      cdp.on("Page.loadEventFired", done);
      loadTimer = setTimeout(done, 15000);
    });

    await cdp.send("Page.navigate", { url: cfg.url });
    await loadPromise;
    await cdp.evalAsync("new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))").catch(() => {});

    const rand = mulberry32(cfg.seed);
    const loopStart = Date.now();
    const samples = [];
    const startSample = await sampleMetrics(cdp, "start", loopStart, 0);
    samples.push(startSample);

    let actionsDone = 0;
    let midpointSampled = false;
    let replaySeq = 0;
    const MAX_REPLAY_STEPS = 200;
    const INVARIANT_CHECK_INTERVAL = 10;
    const replaySteps = [];
    let invariantFailures = [];
    let initialPath = "/";
    try {
      const u = new URL(cfg.url);
      initialPath = (u.pathname || "/") + (u.search || "");
    } catch {}
    const recordReplayEvents = (events) => {
      if (!Array.isArray(events)) return;
      const offsetMs = Math.max(0, Date.now() - loopStart);
      for (const ev of events) {
        if (!ev || !ev.kind) continue;
        replaySeq++;
        const step = {
          seq: replaySeq,
          offsetMs,
          kind: String(ev.kind)
        };
        if (ev.selector) step.selector = String(ev.selector);
        if (ev.value !== undefined && ev.value !== "") step.value = String(ev.value);
        if (ev.target) step.target = String(ev.target);
        replaySteps.push(step);
        if (replaySteps.length > MAX_REPLAY_STEPS) {
          replaySteps.shift();
        }
      }
    };
    const runInvariantCheck = async () => {
      try {
        const failures = await cdp.evalAsync("(" + checkInvariantsInBrowser.toString() + ")()");
        if (Array.isArray(failures) && failures.length > 0) {
          invariantFailures = failures;
          for (const f of failures) {
            errors.push("[invariant:" + f.name + "] " + f.error);
          }
          return true;
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        invariantFailures = [{ name: "__FW_CHECK_INVARIANTS__", error: msg }];
        errors.push("[invariant:__FW_CHECK_INVARIANTS__] " + msg);
        return true;
      }
      return false;
    };
    const hasActionLimit = cfg.actions > 0;
    const hasDurationLimit = cfg.durationMs > 0;
    const deadline = hasDurationLimit ? loopStart + cfg.durationMs : Infinity;

    while (true) {
      if (hasActionLimit && actionsDone >= cfg.actions) break;
      if (!hasActionLimit && Date.now() >= deadline) break;
      if (hasActionLimit && hasDurationLimit && Date.now() >= deadline) break;

      const rKind = rand();
      const rPick = rand();
      const rVal = rand();
      try {
        const events = await cdp.evalAsync(buildActionExpression(rKind, rPick, rVal, actionsDone));
        recordReplayEvents(events);
      } catch (err) {
        errors.push("[action] " + (err instanceof Error ? err.message : String(err)));
      }
      actionsDone++;

      if (actionsDone % INVARIANT_CHECK_INTERVAL === 0) {
        if (await runInvariantCheck()) break;
      }

      if (!midpointSampled) {
        const atMidpoint = hasActionLimit
          ? actionsDone >= Math.max(1, Math.floor(cfg.actions / 2))
          : Date.now() - loopStart >= cfg.durationMs / 2;
        if (atMidpoint) {
          midpointSampled = true;
          samples.push(await sampleMetrics(cdp, "midpoint", loopStart, actionsDone));
        }
      }

      if (cfg.intervalMs > 0) {
        await new Promise((r) => setTimeout(r, cfg.intervalMs));
      }
    }

    if (invariantFailures.length === 0) {
      await runInvariantCheck();
    }

    if (!midpointSampled) {
      samples.push(await sampleMetrics(cdp, "midpoint", loopStart, actionsDone));
    }
    const endSample = await sampleMetrics(cdp, "end", loopStart, actionsDone);
    samples.push(endSample);

    const ok = errors.length === 0 && invariantFailures.length === 0;
    const summary = {
      url: cfg.url,
      seed: cfg.seed,
      actions: actionsDone,
      durationMs: Date.now() - startedAt,
      errors,
      jsHeapStartBytes: startSample.jsHeapBytes,
      jsHeapEndBytes: endSample.jsHeapBytes,
      goHeapStartBytes: startSample.goHeapBytes,
      goHeapEndBytes: endSample.goHeapBytes,
      goroutinesStart: startSample.goroutines,
      goroutinesEnd: endSample.goroutines,
      domNodesStart: startSample.domNodes,
      domNodesEnd: endSample.domNodes,
      samples,
      ok
    };
    if (invariantFailures.length > 0) {
      summary.invariantFailures = invariantFailures;
    }
    if (!ok && replaySteps.length > 0) {
      summary.replaySession = {
        schemaVersion: 1,
        formatVersion: 1,
        initialURL: initialPath,
        seed: cfg.seed,
        steps: replaySteps
      };
    }
    process.stdout.write(JSON.stringify(summary) + "\n");
    process.exitCode = summary.ok ? 0 : 1;
  } finally {
    if (cdp) {
      try { cdp.close(); } catch {}
    }
    if (chrome) {
      await stopChromium(chrome);
    }
  }
}

main().catch((err) => {
  process.stderr.write((err && err.stack ? err.stack : String(err)) + "\n");
  process.exit(1);
});
`
}

// ParseSoakResult parses the JSON summary emitted by the soak driver and
// populates structured FW-SOAK-FAILED diagnostics when errors are present.
func ParseSoakResult(raw []byte) (SoakResult, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return SoakResult{}, errors.New("soak driver produced empty output")
	}

	candidate := extractLastJSONLine(trimmed)
	if len(candidate) == 0 {
		return SoakResult{}, fmt.Errorf("soak driver did not emit JSON summary: %s", compactBrowserOutput(string(trimmed)))
	}

	var wire struct {
		URL               string                 `json:"url"`
		Seed              int64                  `json:"seed"`
		Actions           int                    `json:"actions"`
		DurationMs        int64                  `json:"durationMs"`
		Errors            []json.RawMessage      `json:"errors"`
		InvariantFailures []SoakInvariantFailure `json:"invariantFailures"`
		ReplaySession     *soakReplaySession     `json:"replaySession"`
		ReplaySessionJSON string                 `json:"replaySessionJSON"`
		GeneratedTestCode string                 `json:"generatedTestCode"`
		JSHeapStartBytes  int64                  `json:"jsHeapStartBytes"`
		JSHeapEndBytes    int64                  `json:"jsHeapEndBytes"`
		GoHeapStartBytes  int64                  `json:"goHeapStartBytes"`
		GoHeapEndBytes    int64                  `json:"goHeapEndBytes"`
		GoroutinesStart   int                    `json:"goroutinesStart"`
		GoroutinesEnd     int                    `json:"goroutinesEnd"`
		DOMNodesStart     int                    `json:"domNodesStart"`
		DOMNodesEnd       int                    `json:"domNodesEnd"`
		Samples           []SoakSample           `json:"samples"`
		OK                bool                   `json:"ok"`
	}
	if err := json.Unmarshal(candidate, &wire); err != nil {
		return SoakResult{}, fmt.Errorf("parse soak summary JSON: %w", err)
	}

	errMsgs := make([]string, 0, len(wire.Errors))
	for _, rawErr := range wire.Errors {
		var asStr string
		if err := json.Unmarshal(rawErr, &asStr); err == nil {
			if strings.TrimSpace(asStr) != "" {
				errMsgs = append(errMsgs, asStr)
			}
			continue
		}
		var asObj struct {
			Source  string `json:"source"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(rawErr, &asObj); err == nil && (asObj.Message != "" || asObj.Source != "") {
			if asObj.Source != "" {
				errMsgs = append(errMsgs, fmt.Sprintf("[%s] %s", asObj.Source, asObj.Message))
			} else {
				errMsgs = append(errMsgs, asObj.Message)
			}
			continue
		}
		errMsgs = append(errMsgs, strings.TrimSpace(string(rawErr)))
	}

	res := SoakResult{
		URL:               wire.URL,
		Seed:              wire.Seed,
		Actions:           wire.Actions,
		DurationMs:        wire.DurationMs,
		Errors:            errMsgs,
		InvariantFailures: wire.InvariantFailures,
		ReplaySessionJSON: wire.ReplaySessionJSON,
		GeneratedTestCode: wire.GeneratedTestCode,
		JSHeapStartBytes:  wire.JSHeapStartBytes,
		JSHeapEndBytes:    wire.JSHeapEndBytes,
		GoHeapStartBytes:  wire.GoHeapStartBytes,
		GoHeapEndBytes:    wire.GoHeapEndBytes,
		GoroutinesStart:   wire.GoroutinesStart,
		GoroutinesEnd:     wire.GoroutinesEnd,
		DOMNodesStart:     wire.DOMNodesStart,
		DOMNodesEnd:       wire.DOMNodesEnd,
		Samples:           wire.Samples,
		OK:                wire.OK && len(errMsgs) == 0 && len(wire.InvariantFailures) == 0,
	}

	if len(res.InvariantFailures) > 0 {
		res.OK = false
		for _, inv := range res.InvariantFailures {
			msg := fmt.Sprintf("[invariant:%s] %s", inv.Name, inv.Error)
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-SOAK-INVARIANT",
				Severity: "error",
				Message:  msg,
				Hint:     "Review the captured replay session and generated regression test to reproduce the invariant failure.",
			})
		}
	}

	if len(res.Errors) > 0 {
		res.OK = false
		for _, msg := range res.Errors {
			if len(res.InvariantFailures) > 0 && strings.HasPrefix(msg, "[invariant:") {
				continue
			}
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-SOAK-FAILED",
				Severity: "error",
				Message:  msg,
				Hint:     "Inspect browser console errors, uncaught page exceptions, and Wasm fw:exit events.",
			})
		}
	} else if !res.OK && len(res.InvariantFailures) == 0 {
		res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
			Code:     "FW-SOAK-FAILED",
			Severity: "error",
			Message:  "soak test reported failure",
			Hint:     "Inspect target application health and re-run fw soak.",
		})
	}

	sess := wire.ReplaySession
	if sess == nil && res.ReplaySessionJSON != "" {
		var parsed soakReplaySession
		if err := json.Unmarshal([]byte(res.ReplaySessionJSON), &parsed); err == nil {
			sess = &parsed
		}
	}
	if !res.OK && sess != nil && len(sess.Steps) > 0 {
		if sess.SchemaVersion == 0 {
			sess.SchemaVersion = 1
		}
		if sess.FormatVersion == 0 {
			sess.FormatVersion = 1
		}
		if sess.InitialURL == "" {
			sess.InitialURL = "/"
		}
		if res.ReplaySessionJSON == "" {
			if rawSess, err := json.Marshal(sess); err == nil {
				res.ReplaySessionJSON = string(rawSess)
			}
		}
		if res.GeneratedTestCode == "" {
			res.GeneratedTestCode = generateSoakRegressionTest("soak_test", "TestSoakRegression", *sess, res.InvariantFailures)
		}
	}

	return res, nil
}

func generateSoakRegressionTest(pkgName, testName string, s soakReplaySession, failures []SoakInvariantFailure) string {
	initialURL := s.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkgName)
	b.WriteString("import (\n")
	b.WriteString("\t\"testing\"\n\n")
	b.WriteString("\t\"github.com/monstercameron/GoWebFrameWerks/testkit\"\n")
	b.WriteString(")\n\n")

	fmt.Fprintf(&b, "// %s reproduces a failing soak session (schema v%d).\n", testName, s.SchemaVersion)
	fmt.Fprintf(&b, "func %s(t *testing.T) {\n", testName)
	fmt.Fprintf(&b, "\tenv := testkit.New(t, testkit.InitialURL(%q))\n", initialURL)
	fmt.Fprintf(&b, "\tdom := env.HydrateSSR(%q)\n\n", initialURL)

	for _, st := range s.Steps {
		switch st.Kind {
		case "click":
			fmt.Fprintf(&b, "\t%s.Click()\n", formatSoakSelectorExpr(st.Selector, st.Target))
			b.WriteString("\tenv.Flush()\n")
		case "input":
			fmt.Fprintf(&b, "\t%s.Input(%q)\n", formatSoakSelectorExpr(st.Selector, st.Target), st.Value)
			b.WriteString("\tenv.Flush()\n")
		case "submit":
			sel := st.Selector
			if sel == "" {
				sel = st.Target
			}
			if sel == "" {
				b.WriteString("\tdom.ByRole(\"form\").Submit()\n")
			} else {
				fmt.Fprintf(&b, "\t%s.Submit()\n", formatSoakSelectorExpr(st.Selector, st.Target))
			}
			b.WriteString("\tenv.Flush()\n")
		case "navigate":
			target := st.Target
			if target == "" {
				target = st.Value
			}
			if target == "" {
				target = "/"
			}
			fmt.Fprintf(&b, "\tdom = env.HydrateSSR(%q)\n", target)
			b.WriteString("\tenv.Flush()\n")
		case "key":
			sel := sanitizeSoakComment(st.Selector)
			if sel == "" {
				sel = "body"
			}
			fmt.Fprintf(&b, "\t// Key press: %s key=%s\n", sel, sanitizeSoakComment(st.Value))
			b.WriteString("\tenv.Flush()\n")
		}
	}

	if len(failures) > 0 {
		b.WriteString("\n\t// Invariant failures detected:\n")
		for _, f := range failures {
			fmt.Fprintf(&b, "\t// - %s: %s\n", sanitizeSoakComment(f.Name), sanitizeSoakComment(f.Error))
		}
	}

	b.WriteString("\n\t_ = dom.HTML()\n")
	b.WriteString("\tenv.Flush()\n")
	b.WriteString("\tenv.AssertNoLeaks()\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return b.String()
	}
	return string(formatted)
}

func formatSoakSelectorExpr(selector, target string) string {
	sel := selector
	if sel == "" {
		sel = target
	}
	switch {
	case strings.HasPrefix(sel, "role:"):
		parts := strings.SplitN(strings.TrimPrefix(sel, "role:"), ":", 2)
		role := parts[0]
		if role == "" {
			role = "button"
		}
		if len(parts) == 2 && parts[1] != "" {
			return fmt.Sprintf("dom.ByRole(%q, %q)", role, parts[1])
		}
		return fmt.Sprintf("dom.ByRole(%q)", role)
	case strings.HasPrefix(sel, "label:"):
		return fmt.Sprintf("dom.ByLabel(%q)", strings.TrimPrefix(sel, "label:"))
	case strings.HasPrefix(sel, "text:"):
		return fmt.Sprintf("dom.ByText(%q)", strings.TrimPrefix(sel, "text:"))
	case strings.HasPrefix(sel, "testid:"):
		return fmt.Sprintf("dom.ByTestID(%q)", strings.TrimPrefix(sel, "testid:"))
	case strings.HasPrefix(sel, "#"), strings.HasPrefix(sel, "."), strings.HasPrefix(sel, "["):
		return fmt.Sprintf("dom.QueryAll(%q)[0]", sel)
	default:
		if sel == "" {
			return `dom.QueryAll("body")[0]`
		}
		return fmt.Sprintf("dom.QueryAll(%q)[0]", sel)
	}
}

func sanitizeSoakComment(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func extractLastJSONLine(raw []byte) []byte {
	if json.Valid(raw) && bytes.HasPrefix(raw, []byte("{")) {
		return raw
	}
	lines := bytes.Split(raw, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		if json.Valid(line) {
			return line
		}
	}
	return nil
}

// RunSoak launches the zero-dependency Node CDP soak driver against opts.URL,
// parses its JSON telemetry summary, and returns structured FW-SOAK-FAILED
// diagnostics if any page, console, or Wasm exit errors occurred.
func RunSoak(ctx context.Context, opts SoakOptions) (SoakResult, error) {
	validated, err := ValidateSoakOptions(opts)
	if err != nil {
		return SoakResult{
			Errors: []string{err.Error()},
			OK:     false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-SOAK-FAILED",
				Severity: "error",
				Message:  err.Error(),
			}},
		}, err
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		depErr := fmt.Errorf("%w: node not found in PATH; install Node.js 22+ to run fw soak", ErrMissingDependency)
		return SoakResult{
			URL:    validated.URL,
			Seed:   validated.Seed,
			Errors: []string{depErr.Error()},
			OK:     false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-SOAK-FAILED",
				Severity: "error",
				Message:  depErr.Error(),
				Hint:     "Install Node.js 22+ (with native WebSocket support) and ensure `node` is on PATH.",
			}},
		}, depErr
	}

	chromiumBin := FindChromiumBinary()
	if chromiumBin == "" {
		depErr := fmt.Errorf("%w: Chromium/Chrome/Edge not found (set CHROME_BIN or install Chromium/Playwright)", ErrMissingDependency)
		return SoakResult{
			URL:    validated.URL,
			Seed:   validated.Seed,
			Errors: []string{depErr.Error()},
			OK:     false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-SOAK-FAILED",
				Severity: "error",
				Message:  depErr.Error(),
				Hint:     "Install Chromium/Chrome/Edge or set CHROME_BIN to the browser executable path.",
			}},
		}, depErr
	}

	// The run root is also the parent of Chromium's user-data-dir, so its name is
	// kept short: Unix socket paths are limited to 108 bytes (see the JS driver).
	tmpDir, err := os.MkdirTemp("", "fws-*")
	if err != nil {
		return SoakResult{OK: false}, fmt.Errorf("create temp dir for soak script: %w", err)
	}
	defer removeSoakTempDir(tmpDir)

	scriptPath := filepath.Join(tmpDir, "soak.mjs")
	if err := os.WriteFile(scriptPath, []byte(SoakScriptJS()), 0o600); err != nil {
		return SoakResult{OK: false}, fmt.Errorf("write soak script: %w", err)
	}

	durationMs := validated.Duration.Milliseconds()
	// Compute a generous process timeout so Chromium startup + soak loop + teardown can finish cleanly.
	procTimeout := validated.Duration + 90*time.Second
	if validated.Actions > 0 && validated.Duration == 0 {
		perAction := time.Duration(validated.IntervalMs+250) * time.Millisecond
		est := time.Duration(validated.Actions)*perAction + 90*time.Second
		if est > procTimeout {
			procTimeout = est
		}
	}

	runCtx, cancel := context.WithTimeout(ctx, procTimeout)
	defer cancel()

	args := []string{
		scriptPath,
		"--url", validated.URL,
		"--duration-ms", strconv.FormatInt(durationMs, 10),
		"--actions", strconv.Itoa(validated.Actions),
		"--seed", strconv.FormatInt(validated.Seed, 10),
		"--interval-ms", strconv.Itoa(validated.IntervalMs),
	}
	cmd := exec.CommandContext(runCtx, nodeBin, args...)
	// Chromium outlives a killed Node process, so cancellation kills the whole
	// tree. Profiles live under tmpDir, which the deferred RemoveAll clears on
	// every exit path.
	cmd.Cancel = func() error { return killSoakProcessTree(cmd.Process) }
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = append(os.Environ(), "CHROME_BIN="+chromiumBin, "FW_SOAK_PROFILE_ROOT="+tmpDir)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if res, parseErr := ParseSoakResult(stdout.Bytes()); parseErr == nil {
		if !res.OK {
			if len(res.InvariantFailures) > 0 {
				return res, withSoakStderr(fmt.Errorf("soak failed with %d invariant failure(s) and %d error(s)", len(res.InvariantFailures), len(res.Errors)), stderr.Bytes())
			}
			return res, withSoakStderr(fmt.Errorf("soak failed with %d error(s)", len(res.Errors)), stderr.Bytes())
		}
		if runErr != nil {
			res.OK = false
			msg := compactBrowserOutput(stderr.String())
			if msg == "" {
				msg = runErr.Error()
			}
			res.Errors = append(res.Errors, msg)
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-SOAK-FAILED",
				Severity: "error",
				Message:  msg,
			})
			return res, withSoakStderr(runErr, stderr.Bytes())
		}
		return res, nil
	}

	errMsg := compactBrowserOutput(stderr.String())
	if errMsg == "" && runErr != nil {
		errMsg = runErr.Error()
	}
	if errMsg == "" {
		errMsg = "soak driver exited without producing a JSON summary"
	}
	res := SoakResult{
		URL:    validated.URL,
		Seed:   validated.Seed,
		Errors: []string{errMsg},
		OK:     false,
		Diagnostics: []diag.Diagnostic{{
			Code:     "FW-SOAK-FAILED",
			Severity: "error",
			Message:  errMsg,
			Hint:     "Verify the target URL is reachable and Chromium can launch headlessly.",
		}},
	}
	if runErr == nil {
		runErr = errors.New(errMsg)
	}
	// The driver printed no JSON summary, so its stderr (the Node stack and any
	// Chromium launch failure) is the only explanation the caller can get.
	return res, withSoakStderr(runErr, stderr.Bytes())
}

// soakStderrTailBytes bounds how much of the soak driver's stderr is quoted in
// an error. The tail holds the Node stack and Chromium's own last message.
const soakStderrTailBytes = 2 << 10

// withSoakStderr wraps err (with %w, so errors.Is and errors.As still see the
// exec.ExitError) with the tail of the driver's stderr. It returns err unchanged
// when stderr is empty.
func withSoakStderr(err error, stderr []byte) error {
	tail := soakStderrTail(stderr)
	if tail == "" {
		return err
	}
	return fmt.Errorf("%w\nsoak driver stderr (last %d bytes):\n%s", err, soakStderrTailBytes, tail)
}

// soakStderrTail returns at most the last soakStderrTailBytes of stderr, trimmed.
// When it cuts, it drops the partial first line so the tail starts on a line.
func soakStderrTail(stderr []byte) string {
	s := strings.TrimSpace(string(stderr))
	if len(s) <= soakStderrTailBytes {
		return s
	}
	s = s[len(s)-soakStderrTailBytes:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// killSoakProcessTree stops a soak Node process and the Chromium processes it
// started. Windows has no process groups here, so taskkill /T walks the tree;
// elsewhere only the direct process is killed.
func killSoakProcessTree(p *os.Process) error {
	if p == nil {
		return nil
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run()
	}
	return p.Kill()
}

// removeSoakTempDir deletes a run's temp directory. Windows keeps browser files
// open briefly after the process is killed, so a failed removal is retried.
func removeSoakTempDir(dir string) {
	for i := 0; i < 100; i++ {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
