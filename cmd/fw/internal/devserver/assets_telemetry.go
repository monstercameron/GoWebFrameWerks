package devserver

// telemetryClientJS is the console, network and wait module of the dev client.
// It runs first, so it sees what the page logs while it loads, and exposes
// window.__FW_DEV_TELEMETRY__ for the agent RPCs "console", "network" and
// "waitFor". It is the capture for tabs a person opened; a browser the dev
// server owns is read through the DevTools protocol instead. Everything it
// returns is scrubbed again on the Go side before an agent sees it.
//
// It uses no eval, no Function constructor and no inline script or style.
const telemetryClientJS = `(() => {
  "use strict";
  if (window.__FW_DEV_TELEMETRY__) return;
  // The module is optional: any missing browser API leaves that capture off
  // instead of stopping the dev client that follows it in the same file.
  if (typeof document === "undefined" || typeof document.querySelector !== "function") return;
  const metaEl = document.querySelector('meta[name="fw-dev-session"]');
  if (!metaEl || !metaEl.getAttribute("content")) return;

  const CONSOLE_CAP = 500;
  const NETWORK_CAP = 200;
  const BODY_CAP = 8192;
  const INFRA = ["/_fw/dev", "/_fw/agent-ws", "/_fw/mcp"];
  const RANK = { debug: 0, log: 1, info: 2, warn: 3, error: 4 };
  const consoleRing = [];
  const networkRing = [];
  let consoleSeq = 0;
  let networkSeq = 0;
  let inflight = 0;
  let lastNet = 0;
  const watchers = new Set();
  const T = { sink: null };

  function notify() {
    watchers.forEach((fn) => { try { fn(); } catch (_) {} });
  }

  function trim(ring, cap) {
    while (ring.length > cap) ring.shift();
  }

  function normLevel(level) {
    if (level === "warning" || level === "warn") return "warn";
    if (level === "error" || level === "assert") return "error";
    if (level === "info") return "info";
    if (level === "debug" || level === "verbose") return "debug";
    return "log";
  }

  function parseStack(stack) {
    if (typeof stack !== "string") return [];
    const out = [];
    const lines = stack.split("\n");
    for (let i = 0; i < lines.length && out.length < 40; i++) {
      const line = lines[i].trim();
      // A Wasm frame has a function index and a byte offset in place of a line
      // and column. The dev server maps the offset, kept as column - 1.
      const w = /^(?:at (?:(.*?) \()?|(.*?)@)(wasm:[^\s()]*?|[^\s()]*?\.wasm):wasm-function\[\d+\]:0x([0-9a-fA-F]+)\)?$/.exec(line);
      if (w) {
        out.push({ function: w[1] || w[2] || "", url: w[3], line: 1, column: parseInt(w[4], 16) + 1 });
        continue;
      }
      let m = /^at (?:(.*?) \()?(.*?):(\d+):(\d+)\)?$/.exec(line);
      if (m) {
        out.push({ function: m[1] || "", url: m[2], line: Number(m[3]), column: Number(m[4]) });
        continue;
      }
      m = /^(.*?)@(.*?):(\d+):(\d+)$/.exec(line);
      if (m) out.push({ function: m[1] || "", url: m[2], line: Number(m[3]), column: Number(m[4]) });
    }
    return out;
  }

  // wasmBuild is the file name of the Wasm module the page last fetched, so the
  // dev server maps positions with the module they came from.
  let wasmBuild = "";
  const WASM_BUILD = /\/(app\.[0-9a-f]{12}(?:\.simd)?\.wasm)(?:$|\?)/;

  function noteWasm(url) {
    const m = WASM_BUILD.exec(url);
    if (m) wasmBuild = m[1];
  }

  function wasmBuildName() {
    if (wasmBuild) return wasmBuild;
    const meta = document.querySelector('meta[name="fw-wasm"]');
    if (meta) noteWasm(meta.getAttribute("content") || "");
    return wasmBuild;
  }

  function findCode(text) {
    const m = /\bFW-[A-Z0-9]+(?:-[A-Z0-9]+)+\b/.exec(text);
    return m ? m[0] : "";
  }

  function classify(kind, text, frames) {
    const t = text.trim();
    if (t.indexOf("Content Security Policy") >= 0) return "csp";
    if (/^(panic:|fatal error:|runtime error:|goroutine |\[signal |exit status )/.test(t)) return "go";
    if (findCode(text)) return "framework";
    if (kind === "exception" || kind === "rejection") {
      for (let i = 0; i < frames.length; i++) if (/\.wasm$|^wasm:/.test(frames[i].url)) return "go";
      return "js";
    }
    for (let i = 0; i < frames.length; i++) if (frames[i].url.indexOf("wasm_exec") >= 0) return "go";
    if (/^(time=\S+ level=|\{"time":)/.test(t)) return "go";
    return "js";
  }

  function add(level, kind, text, frames, extra) {
    text = String(text);
    if (text.length > 4096) text = text.slice(0, 4096) + "…";
    consoleSeq++;
    const e = {
      seq: consoleSeq,
      time: new Date().toISOString(),
      level: normLevel(level),
      kind: kind,
      source: classify(kind, text, frames),
      text: text
    };
    const code = findCode(text);
    if (code) e.code = code;
    if ((e.source === "go" || e.source === "framework") && /^(panic:|fatal error:|\[fw\] unhandled error)|FW-[A-Z0-9-]*-PANIC/.test(text.trim())) e.level = "error";
    if (frames.some((f) => /^wasm:|\.wasm$/.test(f.url)) || text.indexOf("wasm-function[") >= 0) {
      const build = wasmBuildName();
      if (build) e.build = build;
    }
    if (frames.length) {
      e.stack = frames;
      e.url = frames[0].url;
      e.line = frames[0].line;
    }
    if (extra) {
      if (extra.source) e.source = extra.source;
      if (extra.url) e.url = extra.url;
      if (extra.line) e.line = extra.line;
    }
    consoleRing.push(e);
    trim(consoleRing, CONSOLE_CAP);
    alertFor(e);
    notify();
  }

  function alertFor(e) {
    let name = "";
    if (e.source === "csp") name = "csp-violation";
    else if (e.kind === "exception" || e.kind === "rejection") name = "uncaught-exception";
    else if (e.level === "error") name = "console-error";
    if (!name || typeof T.sink !== "function") return;
    try {
      T.sink({ name: name, payload: { seq: e.seq, level: e.level, source: e.source, kind: e.kind, code: e.code || "", text: e.text.slice(0, 300) } });
    } catch (_) {}
  }

  function argText(a) {
    if (typeof a === "string") return a;
    if (a instanceof Error) return a.stack || (a.name + ": " + a.message);
    if (a === undefined) return "undefined";
    try {
      const s = JSON.stringify(a);
      return s === undefined ? String(a) : s;
    } catch (_) {
      return String(a);
    }
  }

  const levels = ["log", "info", "debug", "warn", "error"];
  levels.forEach((name) => {
    if (typeof console === "undefined") return;
    const orig = console[name];
    if (typeof orig !== "function") return;
    console[name] = function () {
      try {
        const parts = [];
        for (let i = 0; i < arguments.length; i++) parts.push(argText(arguments[i]));
        // Go's print reaches console.log through several Wasm frames, so more
        // than the default ten are needed to see the code that logged.
        const limit = Error.stackTraceLimit;
        Error.stackTraceLimit = 40;
        const stack = new Error().stack;
        Error.stackTraceLimit = limit;
        const frames = parseStack(stack).slice(1);
        add(name, "console", parts.join(" "), frames);
      } catch (_) {}
      return orig.apply(this, arguments);
    };
  });

  const on = (target, name, fn, capture) => {
    if (target && typeof target.addEventListener === "function") target.addEventListener(name, fn, capture);
  };

  on(window, "error", (ev) => {
    if (!ev || (ev.target && ev.target !== window)) return;
    const err = ev.error;
    const text = err ? argText(err) : String(ev.message || "Script error");
    const frames = err && err.stack ? parseStack(err.stack) : [];
    add("error", "exception", text.indexOf("Uncaught") === 0 ? text : "Uncaught " + text, frames, { url: ev.filename || "", line: ev.lineno || 0 });
  }, true);

  on(window, "unhandledrejection", (ev) => {
    const r = ev && ev.reason;
    const frames = r && r.stack ? parseStack(r.stack) : [];
    add("error", "rejection", "Uncaught (in promise) " + argText(r), frames);
  });

  on(document, "securitypolicyviolation", (ev) => {
    const text = "Refused by Content Security Policy directive " + ev.violatedDirective + ": blocked " + (ev.blockedURI || "inline") +
      (ev.disposition === "report" ? " (report only)" : "");
    add(ev.disposition === "report" ? "warn" : "error", "log", text, [], { source: "csp", url: ev.sourceFile || "", line: ev.lineNumber || 0 });
  }, true);

  function isInfra(path) {
    for (let i = 0; i < INFRA.length; i++) if (path === INFRA[i] || path.indexOf(INFRA[i] + "/") === 0) return true;
    return false;
  }

  function sensitiveName(name) {
    return /password|passwd|secret|token|api[_-]?key|authorization|cookie|credential|csrf|xsrf|session|signature/i.test(name);
  }

  function headerMap(headers) {
    const out = {};
    if (!headers) return out;
    const put = (k, v) => { out[String(k)] = sensitiveName(String(k)) ? "[REDACTED]" : String(v); };
    try {
      if (typeof headers.forEach === "function" && !Array.isArray(headers)) {
        headers.forEach((v, k) => put(k, v));
      } else if (Array.isArray(headers)) {
        headers.forEach((p) => put(p[0], p[1]));
      } else {
        Object.keys(headers).forEach((k) => put(k, headers[k]));
      }
    } catch (_) {}
    return out;
  }

  function codeFromBody(text) {
    if (typeof text !== "string" || text.charAt(0) !== "{") return "";
    try {
      const v = JSON.parse(text);
      return v && typeof v.code === "string" && v.code.length <= 80 ? v.code : "";
    } catch (_) {
      return "";
    }
  }

  const origFetch = window.fetch;
  if (typeof origFetch === "function") {
    window.fetch = function (input, init) {
      let rec = null;
      try {
        const req = typeof input === "string" || input instanceof URL ? null : input;
        const abs = new URL(req ? req.url : String(input), location.href);
        noteWasm(abs.pathname);
        if (!isInfra(abs.pathname)) {
          networkSeq++;
          rec = {
            seq: networkSeq,
            time: new Date().toISOString(),
            method: String((init && init.method) || (req && req.method) || "GET").toUpperCase(),
            url: abs.href,
            path: abs.pathname,
            type: "fetch",
            pending: true,
            requestHeaders: headerMap((init && init.headers) || (req && req.headers))
          };
          if (init && typeof init.body === "string") rec.requestBody = init.body.slice(0, BODY_CAP);
          rec.started = performance.now();
          networkRing.push(rec);
          trim(networkRing, NETWORK_CAP);
          inflight++;
          lastNet = Date.now();
          notify();
        }
      } catch (_) {
        rec = null;
      }
      const p = origFetch.apply(this, arguments);
      if (!rec) return p;
      const finish = () => {
        rec.pending = false;
        rec.durationMs = performance.now() - rec.started;
        delete rec.started;
        inflight = Math.max(0, inflight - 1);
        lastNet = Date.now();
        notify();
      };
      // Return the derived promise, not p: handling p here and handing it back
      // would stop the browser from reporting a rejection the app ignores.
      return p.then((resp) => {
        rec.status = resp.status;
        rec.statusText = resp.statusText;
        rec.mimeType = (resp.headers && resp.headers.get("content-type")) || "";
        rec.responseHeaders = headerMap(resp.headers);
        const len = Number(resp.headers && resp.headers.get("content-length"));
        if (len > 0) rec.size = len;
        if (resp.status >= 400 || rec.path.indexOf("/_fw/rpc/") === 0 || rec.path.indexOf("/_rpc/") === 0) {
          resp.clone().text().then((t) => {
            rec.responseBody = t.slice(0, BODY_CAP);
            const c = codeFromBody(t);
            if (c) rec.code = c;
            if (!rec.size) rec.size = t.length;
            finish();
          }, finish);
        } else {
          finish();
        }
        return resp;
      }, (err) => {
        rec.failed = true;
        rec.errorText = String(err && err.message ? err.message : err);
        finish();
        throw err;
      });
    };
  }

  function matchConsole(p, e) {
    if (e.seq <= (Number(p.since) || 0)) return false;
    if (p.level && RANK[normLevel(p.level)] > RANK[e.level]) return false;
    if (p.source && e.source !== p.source) return false;
    return true;
  }

  T.console = (p) => {
    p = p || {};
    let list = consoleRing.filter((e) => matchConsole(p, e));
    const first = consoleRing.length ? consoleRing[0].seq : 0;
    const since = Number(p.since) || 0;
    const missed = since > 0 && first > since + 1 ? first - since - 1 : 0;
    const limit = Number(p.limit) || 0;
    if (limit > 0 && list.length > limit) list = list.slice(list.length - limit);
    return { entries: list, lastSeq: consoleSeq, missed: missed };
  };

  T.network = (p) => {
    p = p || {};
    const since = Number(p.since) || 0;
    const filter = typeof p.filter === "string" ? p.filter.toLowerCase() : "";
    let list = networkRing.filter((e) => {
      if (e.seq <= since) return false;
      if (p.failed && !e.failed && !(e.status >= 400)) return false;
      if (filter) {
        const hay = (e.url + " " + (e.code || "") + " " + e.method + " " + (e.status || "")).toLowerCase();
        if (hay.indexOf(filter) < 0) return false;
      }
      return true;
    }).map((e) => {
      const c = Object.assign({}, e);
      if (!p.includeBodies) { delete c.requestBody; delete c.responseBody; }
      if (!p.includeHeaders) { delete c.requestHeaders; delete c.responseHeaders; }
      return c;
    });
    const limit = Number(p.limit) || 0;
    if (limit > 0 && list.length > limit) list = list.slice(list.length - limit);
    return { entries: list, lastSeq: networkSeq, inFlight: inflight };
  };

  function isVisible(el) {
    if (!el || typeof el.getClientRects !== "function" || el.getClientRects().length === 0) return false;
    const cs = getComputedStyle(el);
    return cs.visibility !== "hidden" && cs.display !== "none";
  }

  function signalValue(key) {
    const dt = window.__FW_DEVTOOLS__;
    if (!dt || typeof dt.signals !== "function") return { found: false, error: "devtools signals are unavailable (build with -tags fwdev)" };
    const list = dt.signals();
    if (Array.isArray(list)) {
      for (let i = 0; i < list.length; i++) {
        if (list[i] && list[i].key === key) return { found: true, value: list[i].value };
      }
    }
    return { found: false, error: "no signal with key " + key };
  }

  // check returns {ok, detail, entry} for one evaluation of a condition.
  function check(p) {
    switch (p.condition) {
      case "selectorVisible": {
        const el = document.querySelector(p.selector);
        if (!el) return { ok: false, detail: "no element matches the selector" };
        if (!isVisible(el)) return { ok: false, detail: "the element exists but is not visible" };
        return { ok: true, detail: "element " + el.tagName.toLowerCase() + " is visible" };
      }
      case "textPresent": {
        const body = document.body;
        const text = body ? (body.innerText || body.textContent || "") : "";
        return text.indexOf(p.text) >= 0
          ? { ok: true, detail: "text found" }
          : { ok: false, detail: "text not found in the page" };
      }
      case "signalEquals": {
        const sig = signalValue(p.key);
        if (!sig.found) return { ok: false, detail: sig.error };
        const have = JSON.stringify(sig.value);
        const want = JSON.stringify(p.value);
        return have === want
          ? { ok: true, detail: "signal " + p.key + " = " + have }
          : { ok: false, detail: "signal " + p.key + " is " + have };
      }
      case "noPendingResources": {
        if (inflight > 0) return { ok: false, detail: inflight + " request(s) in flight" };
        return { ok: true, detail: "no request in flight" };
      }
      case "networkIdle": {
        const quiet = Number(p.quietMs) > 0 ? Number(p.quietMs) : 500;
        if (inflight > 0) return { ok: false, detail: inflight + " request(s) in flight" };
        const idle = Date.now() - lastNet;
        return idle >= quiet
          ? { ok: true, detail: "no request in flight for " + quiet + "ms" }
          : { ok: false, detail: "network quiet for only " + idle + "ms" };
      }
      case "consoleMatch": {
        for (let i = 0; i < consoleRing.length; i++) {
          const e = consoleRing[i];
          if (!matchConsole(p, e)) continue;
          if (p.contains && e.text.indexOf(p.contains) < 0) continue;
          return { ok: true, detail: "console entry " + e.seq + " (" + e.source + ", " + e.level + ")", entry: e };
        }
        return { ok: false, detail: "no matching console entry" };
      }
      default:
        throw new Error("unknown wait condition: " + p.condition);
    }
  }

  // waitFor resolves when the condition holds or the timeout passes. DOM
  // mutations and ring changes re-check at once; a 100ms timer covers what
  // neither signals, such as signal values and layout.
  T.waitFor = (p) => new Promise((resolve) => {
    p = p || {};
    const started = Date.now();
    const timeout = Number(p.timeoutMs) > 0 ? Number(p.timeoutMs) : 10000;
    let done = false;
    let last = { ok: false, detail: "" };
    let observer = null;
    let timer = 0;
    let deadline = 0;
    const end = (matched) => {
      if (done) return;
      done = true;
      watchers.delete(run);
      if (observer) observer.disconnect();
      clearInterval(timer);
      clearTimeout(deadline);
      resolve({ matched: matched, detail: last.detail, entry: last.entry, elapsedMs: Date.now() - started });
    };
    const run = () => {
      if (done) return;
      last = check(p);
      if (last.ok) end(true);
    };
    try {
      run();
    } catch (err) {
      done = true;
      resolve({ matched: false, detail: String(err && err.message ? err.message : err), elapsedMs: 0 });
      return;
    }
    if (done) return;
    watchers.add(run);
    if (typeof MutationObserver === "function" && document.documentElement) {
      observer = new MutationObserver(run);
      observer.observe(document.documentElement, { childList: true, subtree: true, attributes: true, characterData: true });
    }
    timer = setInterval(() => { try { run(); } catch (_) {} }, 100);
    deadline = setTimeout(() => end(false), timeout);
  });

  window.__FW_DEV_TELEMETRY__ = T;
})();
`
