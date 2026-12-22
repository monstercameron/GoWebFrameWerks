// The panel's only route into the inspected page is chrome.devtools.inspectedWindow.eval.
// Every expression here is built from a fixed body and literals made by JSON.stringify,
// so no page data is ever spliced into code. Each body returns a JSON string, which the
// panel parses, so the page only ever hands back data.
//
// The bodies call window.__FW_DEVTOOLS__, the same object the dev client's MCP RPC
// handlers (componentTree, component, signals, signalSet, ownerTree, causal, breaks,
// probes) read. The panel and an agent therefore see the same state.

const PREAMBLE =
  'var dt = window.__FW_DEVTOOLS__;' +
  'if (!dt || typeof dt !== "object") return JSON.stringify({ unavailable: true });';

// literal returns a JavaScript literal for a JSON-safe value. Only numbers, strings,
// booleans and null are accepted, so an object cannot smuggle an expression.
export function literal(v) {
  if (typeof v === "number") {
    if (!Number.isFinite(v)) throw new TypeError("bridge literal must be finite");
    return String(v);
  }
  if (typeof v === "string" || typeof v === "boolean" || v === null) return JSON.stringify(v);
  throw new TypeError("bridge literal must be a number, string, boolean or null");
}

// wrap turns a body into a self-invoking expression. The body must return a string.
export function wrap(body) {
  return "(function () {" + PREAMBLE + body + "})()";
}

export function componentsExpr() {
  return wrap("return JSON.stringify({ components: dt.components() || [] });");
}

export function componentExpr(ownerId) {
  return wrap(
    "return JSON.stringify({ component: dt.component(" + literal(ownerId) + ") || null });"
  );
}

export function signalsExpr() {
  return wrap("return JSON.stringify({ signals: dt.signals() || [] });");
}

// signalSetExpr writes one dev-keyed signal the same way the dev client's signalSet RPC
// does: restoreSignals takes a snapshot, so an int signal receives a decoded int and
// not a float64. The snapshot is built in the panel and passed as a string literal.
export function signalSetExpr(key, value) {
  const snapshot = {};
  snapshot[key] = { fingerprint: "", value: value === undefined ? null : value };
  return wrap(
    "var n = dt.restoreSignals(" + literal(JSON.stringify(snapshot)) + ");" +
      "return JSON.stringify({ updated: n });"
  );
}

export function causalExpr() {
  return wrap("return JSON.stringify({ events: dt.causalTrace() || [] });");
}

export function breaksExpr() {
  return wrap(
    "return JSON.stringify({ breaks: dt.breaks() || [], points: dt.breakPoints() || [] });"
  );
}

const BREAK_MODES = ["off", "record", "pause"];

export function configureBreakExpr(label, mode, condition, hitLimit) {
  if (!BREAK_MODES.includes(mode)) throw new RangeError("break mode must be off, record or pause");
  const cfg = { label, mode };
  if (condition) cfg.condition = condition;
  if (hitLimit) cfg.hitLimit = hitLimit;
  return wrap(
    "var r = dt.configureBreak(JSON.parse(" + literal(JSON.stringify(cfg)) + "));" +
      "return JSON.stringify({ ok: !!(r && r.ok), error: r && r.error ? String(r.error) : '' });"
  );
}

export function probesExpr() {
  return wrap(
    "var p = dt.probes; return JSON.stringify({ patterns: p && p.patterns ? p.patterns() : [] });"
  );
}

export function probeEnableExpr(pattern) {
  return wrap(
    "var p = dt.probes; if (!p || !p.enable) return JSON.stringify({ patterns: [] });" +
      "return JSON.stringify({ patterns: p.enable(" + literal(pattern) + ") || [] });"
  );
}

export function probeDisableExpr(pattern) {
  return wrap(
    "var p = dt.probes; if (!p || !p.disable) return JSON.stringify({ patterns: [] });" +
      "return JSON.stringify({ patterns: p.disable(" + literal(pattern) + ") || [] });"
  );
}

export function probeReadExpr(label, since) {
  return wrap(
    "var p = dt.probes; if (!p || !p.read) return JSON.stringify({ records: [] });" +
      "return JSON.stringify({ records: p.read(" + literal(label) + ", " + literal(since) + ") || [] });"
  );
}

// perfTracksExpr reads the Performance-track switch, or sets it when enabled is a boolean.
export function perfTracksExpr(enabled) {
  const arg = typeof enabled === "boolean" ? literal(enabled) : "";
  return wrap("return JSON.stringify({ enabled: !!dt.perfTracks(" + arg + ") });");
}

// selectionOwnerExpr reads the owner of the element selected in Elements ($0).
export function selectionOwnerExpr() {
  return (
    "(function () {" +
    "var el = typeof $0 !== 'undefined' ? $0 : null;" +
    "var host = el && el.closest ? el.closest('[data-fw-owner]') : null;" +
    "return JSON.stringify({ ownerId: host ? Number(host.getAttribute('data-fw-owner')) || 0 : 0 });" +
    "})()"
  );
}

// highlightOwnerExpr outlines the first element of an owner in the page. Owner 0 clears it.
export function highlightOwnerExpr(ownerId) {
  return wrap(
    "var el = document.querySelector('[data-fw-owner=\"' + " + literal(ownerId) + " + '\"]');" +
      "return JSON.stringify({ highlighted: !!dt.highlight(el) });"
  );
}

// revealOwnerExpr selects the first element of an owner in Elements, using the
// command-line inspect() that DevTools provides to inspectedWindow.eval.
export function revealOwnerExpr(ownerId) {
  return (
    "(function () {" +
    "var el = document.querySelector('[data-fw-owner=\"' + " + literal(ownerId) + " + '\"]');" +
    "if (!el) return JSON.stringify({ revealed: false });" +
    "inspect(el);" +
    "return JSON.stringify({ revealed: true });" +
    "})()"
  );
}

// parseResult decodes a bridge reply. It returns {ok, value} or {ok:false, error}.
// The reply must be a string of JSON; anything else is treated as a protocol error.
export function parseResult(raw, exception) {
  if (exception) {
    return { ok: false, error: describeException(exception) };
  }
  if (typeof raw !== "string") {
    return { ok: false, error: "the inspected page returned no data" };
  }
  let value;
  try {
    value = JSON.parse(raw);
  } catch {
    return { ok: false, error: "the inspected page returned malformed data" };
  }
  if (value && value.unavailable) {
    return { ok: false, unavailable: true, error: "no __FW_DEVTOOLS__ on this page" };
  }
  return { ok: true, value };
}

// describeException turns the inspectedWindow exception object into text. The
// message is page-controlled, so it is returned as plain text and capped.
export function describeException(exception) {
  const msg = exception && (exception.value || exception.description || exception.details);
  const text = typeof msg === "string" ? msg : "the page threw an error";
  return text.slice(0, 500);
}
