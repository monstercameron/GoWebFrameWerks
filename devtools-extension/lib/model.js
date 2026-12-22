// Pure view models for the panel. Nothing here touches the DOM or chrome.*, so the
// unit tests can run them under Node. Page data is untrusted: every function caps
// sizes and coerces types, and the panel renders the results with textContent only.

export const LIMITS = Object.freeze({
  components: 500,
  signals: 500,
  causal: 200,
  breaks: 100,
  probeRecords: 200,
  text: 300,
  depth: 64
});

// clampText converts any value to a bounded string.
export function clampText(v, max = LIMITS.text) {
  const s = v === undefined || v === null ? "" : String(v);
  return s.length > max ? s.slice(0, max) + "..." : s;
}

function asArray(v) {
  return Array.isArray(v) ? v : [];
}

// buildComponentTree returns the components as a forest ordered by creation (seq).
// A component whose parent is not in the list becomes a root, so a partial list
// still renders. Each node carries depth for indentation.
export function buildComponentTree(components) {
  const list = asArray(components).slice(0, LIMITS.components).filter((c) => c && typeof c === "object");
  const byId = new Map();
  for (const c of list) byId.set(c.ownerId, c);
  const kids = new Map();
  const roots = [];
  const sorted = list.slice().sort((a, b) => (Number(a.seq) || 0) - (Number(b.seq) || 0));
  for (const c of sorted) {
    if (c.parentId && byId.has(c.parentId) && c.parentId !== c.ownerId) {
      if (!kids.has(c.parentId)) kids.set(c.parentId, []);
      kids.get(c.parentId).push(c);
    } else {
      roots.push(c);
    }
  }
  const out = [];
  const visit = (c, depth) => {
    if (depth > LIMITS.depth || out.length >= LIMITS.components) return;
    out.push({
      ownerId: Number(c.ownerId) || 0,
      name: clampText(c.name),
      kind: clampText(c.kind, 40),
      key: c.hasKey ? clampText(c.key, 120) : "",
      hasKey: Boolean(c.hasKey),
      route: clampText(c.route, 200),
      file: clampText(c.file, 300),
      line: Number(c.line) || 0,
      childCount: Number(c.childCount) || 0,
      depth
    });
    for (const k of kids.get(c.ownerId) || []) visit(k, depth + 1);
  };
  for (const r of roots) visit(r, 0);
  return out;
}

// filterComponents keeps the nodes whose name, key, file or route contains the query
// (case-insensitive). An empty query keeps everything.
export function filterComponents(nodes, query) {
  const q = String(query || "").trim().toLowerCase();
  if (!q) return nodes;
  return nodes.filter((n) =>
    [n.name, n.key, n.file, n.route, n.kind].some((s) => s.toLowerCase().includes(q))
  );
}

// signalRows shapes the signal list. Only dev-keyed signals (auto === false) can be
// edited, because an automatically named signal has no stable key to write to.
export function signalRows(signals) {
  return asArray(signals)
    .slice(0, LIMITS.signals)
    .filter((s) => s && typeof s === "object")
    .map((s) => ({
      key: clampText(s.key, 200),
      typeTag: clampText(s.typeTag, 120),
      auto: Boolean(s.auto),
      editable: !s.auto && typeof s.key === "string" && s.key.length > 0,
      value: formatValue(s.value)
    }));
}

// formatValue renders a bridge value as bounded JSON text for display.
export function formatValue(v) {
  if (v === undefined) return "undefined";
  let text;
  try {
    text = JSON.stringify(v);
  } catch {
    text = String(v);
  }
  return clampText(text === undefined ? String(v) : text, LIMITS.text);
}

// causalRows shapes the causal ring as a timeline, oldest first, with a sequence number.
export function causalRows(events) {
  return asArray(events)
    .slice(-LIMITS.causal)
    .filter((e) => e && typeof e === "object")
    .map((e, i) => ({
      index: i + 1,
      kind: clampText(e.kind, 80),
      target: clampText(e.target, 200),
      detail: clampText(e.detail, 300)
    }));
}

// causalForComponent returns the causal events that name one of the component's reads
// or its own name. The bridge does not tag causal events by owner, so this is a match on
// the target, not an exact join.
export function causalForComponent(rows, component) {
  const names = new Set([clampText(component.name, 200)]);
  for (const r of asArray(component.reads)) {
    if (r && typeof r.key === "string") names.add(r.key);
  }
  return rows.filter((r) => names.has(r.target));
}

// normalizeReads shapes the signals one component reads, as returned by component(id).
export function normalizeReads(reads) {
  return asArray(reads)
    .slice(0, LIMITS.signals)
    .filter((r) => r && typeof r === "object")
    .map((r) => ({
      key: clampText(r.key, 200),
      kind: clampText(r.kind, 80),
      hasValue: Boolean(r.hasValue),
      value: r.hasValue ? formatValue(r.value) : ""
    }));
}

// normalizeEffects shapes the effects of one component.
export function normalizeEffects(effects) {
  return asArray(effects)
    .slice(0, LIMITS.signals)
    .filter((e) => e && typeof e === "object")
    .map((e) => ({
      name: clampText(e.name, 200),
      kind: clampText(e.kind, 80),
      runs: Number(e.runs) || 0,
      lastRunMs: Number(e.lastRunMs) || 0,
      lastDurationMs: Number(e.lastDurationMs) || 0
    }));
}

// breakRows shapes the break snapshots and the break point switches.
export function breakRows(breaks, points) {
  const snaps = asArray(breaks)
    .slice(-LIMITS.breaks)
    .filter((b) => b && typeof b === "object")
    .map((b) => ({
      seq: Number(b.seq) || 0,
      label: clampText(b.label, 200),
      mode: clampText(b.mode, 16),
      hit: Number(b.hit) || 0,
      paused: Boolean(b.paused),
      fields: asArray(b.fields).slice(0, 32).map(fieldText),
      frames: asArray(b.stack).slice(0, 64).map((f) => ({
        function: clampText(f && f.function, 300),
        file: clampText(f && f.file, 300),
        line: Number(f && f.line) || 0
      })),
      causal: asArray(b.causal).slice(-20).map((e) => clampText(e && e.kind, 80) + " " + clampText(e && e.target, 200))
    }));
  const switches = asArray(points)
    .slice(0, LIMITS.breaks)
    .filter((p) => p && typeof p === "object" && typeof p.label === "string")
    .map((p) => ({
      label: clampText(p.label, 200),
      mode: ["off", "record", "pause"].includes(p.mode) ? p.mode : "off",
      hits: Number(p.hits) || 0
    }));
  return { snaps, switches };
}

function fieldText(f) {
  if (!f || typeof f !== "object") return "";
  return clampText(f.key, 80) + "=" + clampText(f.value, 200);
}

// probeRows shapes probe records for display.
export function probeRows(records) {
  return asArray(records)
    .slice(-LIMITS.probeRecords)
    .filter((r) => r && typeof r === "object")
    .map((r) => ({
      seq: Number(r.seq) || 0,
      label: clampText(r.label, 200),
      atMs: Number(r.atMs) || 0,
      fields: asArray(r.fields).slice(0, 32).map(fieldText)
    }));
}

// SAFE_SOURCE_SCHEMES are the only URL schemes a source link may use. Anything else,
// including javascript:, data:, file: and https:, is refused.
export const SAFE_SOURCE_SCHEMES = Object.freeze(["vscode:", "vscode-insiders:", "cursor:", "zed:"]);

export const DEFAULT_EDITOR_TEMPLATE = "vscode://file/{path}:{line}";

// OLD_DEFAULT_EDITOR_TEMPLATE was the default in v1.20.0. {file} is only the last folder
// and the file name, so no editor could open it.
export const OLD_DEFAULT_EDITOR_TEMPLATE = "vscode://file/{file}:{line}";

// encodePath percent-encodes a path per segment, or returns null when it is not a plain
// path. A Windows drive keeps its colon, as editors expect.
function encodePath(file) {
  if (typeof file !== "string" || !file) return null;
  const parts = file.split("/");
  if (parts.some((p, i) => p === ".." || (p === "" && i > 0))) return null;
  return parts.map((p, i) => (i === 0 && /^[A-Za-z]:$/.test(p) ? p : encodeURIComponent(p))).join("/");
}

// sourceHref builds the editor link for a Go source location, or returns null when
// the template, the file or the resulting scheme is not safe. {file} is the short name
// that the page shows ("ui/app.go"), {path} is the absolute path without its leading
// slash, and {line} is an integer. A template that uses {path} gives no link when the
// build does not know the absolute path.
export function sourceHref(template, file, line, path) {
  if (typeof template !== "string") return null;
  if (/[\u0000-\u001f\u007f\s]/.test(template)) return null;
  const encFile = encodePath(file);
  if (encFile === null) return null;
  const encPath = encodePath(path);
  if (template.includes("{path}") && encPath === null) return null;
  const n = Number(line) || 0;
  if (!Number.isInteger(n) || n < 0) return null;
  const href = template
    .split("{file}").join(encFile)
    .split("{path}").join((encPath || "").replace(/^\//, ""))
    .split("{line}").join(String(n));
  let url;
  try {
    url = new URL(href);
  } catch {
    return null;
  }
  if (!SAFE_SOURCE_SCHEMES.includes(url.protocol)) return null;
  return url.href;
}
