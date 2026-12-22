// The GoWebFrameWerks panel. It reads and writes the page through
// chrome.devtools.inspectedWindow.eval, using the expressions in lib/bridge.js, and it
// renders only with textContent (see lib/dom.js).
import {
  breaksExpr,
  causalExpr,
  componentExpr,
  componentsExpr,
  configureBreakExpr,
  highlightOwnerExpr,
  parseResult,
  perfTracksExpr,
  probeDisableExpr,
  probeEnableExpr,
  probeReadExpr,
  probesExpr,
  revealOwnerExpr,
  selectionOwnerExpr,
  signalSetExpr,
  signalsExpr
} from "./lib/bridge.js";
import {
  DEFAULT_EDITOR_TEMPLATE,
  OLD_DEFAULT_EDITOR_TEMPLATE,
  breakRows,
  buildComponentTree,
  causalForComponent,
  causalRows,
  filterComponents,
  formatValue,
  normalizeEffects,
  normalizeReads,
  probeRows,
  signalRows,
  sourceHref
} from "./lib/model.js";
import { el, fill } from "./lib/dom.js";

const POLL_MS = 1000;
const EDITOR_KEY = "fw.devtools.editorTemplate";

const state = {
  tab: "components",
  paused: false,
  connected: false,
  ownerId: 0,
  tree: [],
  signals: [],
  filter: "",
  detailNote: ""
};

const $ = (id) => document.getElementById(id);

// bridge evaluates one expression in the inspected page and resolves with the parsed
// value. A missing bridge rejects with unavailable set, so the status line can say why.
function bridge(expr) {
  return new Promise((resolve, reject) => {
    chrome.devtools.inspectedWindow.eval(expr, (raw, exception) => {
      const r = parseResult(raw, exception);
      if (!r.ok) {
        const err = new Error(r.error);
        err.unavailable = Boolean(r.unavailable);
        reject(err);
        return;
      }
      resolve(r.value);
    });
  });
}

// busy reports whether focus is inside a region the poll would rebuild. A rebuild would
// drop a value being typed, so the poll skips that region until focus leaves it.
function busy(container) {
  const a = document.activeElement;
  return Boolean(a && a !== container && container.contains(a));
}

function setStatus(text, isError) {
  const s = $("status");
  s.textContent = text;
  s.classList.toggle("error", Boolean(isError));
}

function errorLine(err) {
  return el("p", { class: "error", role: "alert" }, err && err.message ? err.message : "Unknown error");
}

// ---- components -----------------------------------------------------------

async function refreshTree() {
  const value = await bridge(componentsExpr());
  state.tree = buildComponentTree(value.components);
  if (!busy($("tree"))) renderTree();
}

function renderTree() {
  const nodes = filterComponents(state.tree, state.filter);
  const items = nodes.map((n) => {
    const button = el(
      "button",
      {
        type: "button",
        role: "option",
        "aria-selected": n.ownerId === state.ownerId ? "true" : "false",
        "data-owner": n.ownerId,
        onclick: () => selectOwner(n.ownerId),
        ondblclick: () => revealOwner(n.ownerId),
        onmouseenter: () => outlineOwner(n.ownerId),
        onmouseleave: () => outlineOwner(0),
        onfocus: () => outlineOwner(n.ownerId),
        onblur: () => outlineOwner(0)
      },
      n.name || "(unnamed)",
      n.key ? el("span", { class: "key" }, "key " + n.key) : null,
      n.file ? el("span", { class: "file" }, n.file + (n.line ? ":" + n.line : "")) : null
    );
    const li = el("li", null, button);
    li.style.paddingLeft = n.depth * 14 + "px";
    return li;
  });
  fill($("tree"), items);
  if (items.length === 0) {
    fill($("tree"), [el("li", { class: "muted" }, state.tree.length ? "No match." : "No components registered.")]);
  }
}

// markSelected moves the selection mark in the tree. It keeps the rows, so the focused row
// keeps focus and a double click stays on one row.
function markSelected() {
  for (const b of $("tree").querySelectorAll("[data-owner]")) {
    b.setAttribute("aria-selected", String(Number(b.dataset.owner) === state.ownerId));
  }
}

// selectOwner selects a component in the panel and loads its details. It does not touch
// Elements: DevTools switches to the Elements panel whenever a node is revealed there, so
// the details would be out of sight. "Show in Elements" and a double click do that.
async function selectOwner(ownerId) {
  state.ownerId = ownerId;
  state.detailNote = "";
  markSelected();
  await renderDetail();
}

// revealOwner selects the component's element in Elements, which DevTools then shows.
async function revealOwner(ownerId) {
  try {
    const { revealed } = await bridge(revealOwnerExpr(ownerId));
    if (!revealed) setStatus("That component has no element on the page", true);
  } catch (err) {
    setStatus(err.message, true);
  }
}

// outlineOwner outlines the component in the page while the pointer or focus is on its
// row. Owner 0 clears the outline.
function outlineOwner(ownerId) {
  bridge(highlightOwnerExpr(ownerId)).catch(() => {});
}

async function renderDetail() {
  const detail = $("detail");
  if (!state.ownerId) {
    fill(detail, [el("p", { class: "muted" }, "Select a component.")]);
    return;
  }
  let value;
  try {
    value = await bridge(componentExpr(state.ownerId));
  } catch (err) {
    fill(detail, [errorLine(err)]);
    return;
  }
  const c = value.component;
  // Editable reads are the dev-keyed signals, the same set the Signals tab edits.
  const editable = await editableKeys();
  if (!c) {
    fill(detail, [el("p", { class: "muted" }, "That component is gone. It was unmounted or re-created.")]);
    return;
  }
  const reads = normalizeReads(c.reads);
  const effects = normalizeEffects(c.effects);
  const events = causalForComponent(causalRows(await causalEvents()), c);
  const source = c.file
    ? sourceNode(c.file, c.line, c.path, " (no safe editor link)")
    : el("span", { class: "muted" }, "no source location");
  fill(detail, [
    el("h2", null, c.name || "(unnamed)"),
    el("button", { id: "reveal", type: "button", onclick: () => revealOwner(c.ownerId) }, "Show in Elements"),
    el("dl", null,
      el("dt", null, "owner"), el("dd", null, String(c.ownerId)),
      el("dt", null, "kind"), el("dd", null, c.kind || ""),
      el("dt", null, "key"), el("dd", null, c.hasKey ? formatValue(c.key) : "none"),
      el("dt", null, "source"), el("dd", null, source),
      el("dt", null, "route"), el("dd", null, c.route || "none")
    ),
    el("h3", null, "Signals read"),
    el("p", { id: "detail-note", class: "error", role: "status" }, state.detailNote),
    reads.length
      ? el("ul", { class: "rows" }, reads.map((r) => readRow(r, editable)))
      : el("p", { class: "muted" }, "No signal reads recorded."),
    el("h3", null, "Effects"),
    effects.length
      ? el("ul", { class: "rows" }, effects.map((e) => el("li", null,
          e.name, " (", e.kind, ") runs ", String(e.runs), ", last ", e.lastDurationMs.toFixed(2), " ms")))
      : el("p", { class: "muted" }, "No effects."),
    el("h3", null, "Recent causal events"),
    events.length
      ? el("ol", { class: "timeline" }, events.slice(-20).map((ev) => el("li", null, ev.kind + " " + ev.target + " " + ev.detail)))
      : el("p", { class: "muted" }, "None match this component's name or reads.")
  ]);
}

// sourceNode links a Go source location to the editor. Without a safe link it is text,
// followed by note.
function sourceNode(file, line, path, note) {
  const text = file + (line ? ":" + line : "");
  const href = sourceHref(editorTemplate(), file, line, path);
  return href
    ? el("a", { href, target: "_blank", rel: "noopener noreferrer" }, text)
    : el("span", null, text + (note || ""));
}

// editableKeys returns the keys of the dev-keyed signals, which are the only ones that can be written.
async function editableKeys() {
  const value = await bridge(signalsExpr());
  return new Set(signalRows(value.signals).filter((s) => s.editable).map((s) => s.key));
}

// readRow shows one signal a component reads. A dev-keyed signal gets an input and Save.
function readRow(r, editable) {
  const label = el("code", null, r.key || "(auto)");
  const value = r.hasValue ? " = " + r.value : "";
  if (!editable.has(r.key)) return el("li", null, label, " ", r.kind, value);
  const input = el("input", { type: "text", spellcheck: "false", "aria-label": "New JSON value for " + r.key });
  const save = el("button", { type: "button", onclick: () => saveSignal(r.key, input, "detail-note") }, "Save");
  return el("li", null, label, " ", r.kind, value, " ", input, " ", save);
}

// ---- Elements selection, both ways ----------------------------------------

async function onElementSelected() {
  let value;
  try {
    value = await bridge(selectionOwnerExpr());
  } catch {
    return;
  }
  const ownerId = Number(value.ownerId) || 0;
  if (ownerId === state.ownerId) return;
  state.ownerId = ownerId;
  state.detailNote = "";
  markSelected();
  if (state.tab === "components") await renderDetail();
}

// ---- signals ----------------------------------------------------------------

// refreshSignals rebuilds the table. The poll passes force=false and skips a rebuild
// while focus is in the table; a save passes force=true so its own result shows at once.
async function refreshSignals(force = false) {
  const value = await bridge(signalsExpr());
  state.signals = signalRows(value.signals);
  if (!force && busy($("signal-rows"))) return;
  const rows = state.signals.map((s) => {
    const input = el("input", { type: "text", spellcheck: "false", "aria-label": "New JSON value for " + s.key, value: "" });
    const save = el("button", { type: "button", onclick: () => saveSignal(s.key, input, "signal-note") }, "Save");
    return el("tr", null,
      el("td", null, el("code", null, s.key || "(auto)")),
      el("td", null, s.typeTag),
      el("td", null, el("code", null, s.value)),
      el("td", null, s.editable ? el("span", { class: "inline" }, input, save) : el("span", { class: "muted" }, "auto-named: not editable")));
  });
  fill($("signal-rows"), rows);
  // A refused edit stays readable until the next edit.
  if ($("signal-note").className === "error") return;
  $("signal-note").textContent = state.signals.length
    ? "Only dev-keyed signals (DevKey) are editable. Edits go through the same signalSet path as fw_signal_set."
    : "No signals registered.";
}

// saveSignal writes the JSON in input to a signal. A refusal is shown in the note element
// noteId, next to the input.
async function saveSignal(key, input, noteId) {
  const refuse = (text) => {
    if (noteId === "detail-note") state.detailNote = text;
    const note = $(noteId);
    if (!note) return;
    note.textContent = text;
    note.className = "error";
  };
  let parsed;
  try {
    parsed = JSON.parse(input.value);
  } catch {
    refuse("Not valid JSON: " + JSON.stringify(input.value.slice(0, 40)));
    return;
  }
  try {
    const res = await bridge(signalSetExpr(key, parsed));
    if (!res.updated) {
      refuse("Not updated: the value does not fit the signal's type, or the key is gone.");
      return;
    }
    refuse("");
    $("signal-note").className = "muted";
    input.value = "";
    if (state.tab === "signals") await refreshSignals(true);
    if (state.tab === "components") await renderDetail();
  } catch (err) {
    refuse(err.message);
  }
}

// ---- causality ----------------------------------------------------------------

async function causalEvents() {
  const value = await bridge(causalExpr());
  return value.events || [];
}

async function refreshCausality() {
  const events = causalRows(await causalEvents());
  fill($("causal"), events.map((ev) => el("li", null, el("code", null, ev.kind), " ", ev.target, " ", ev.detail)));
  if (!events.length) fill($("causal"), [el("li", { class: "muted" }, "No causal events yet.")]);
  const perf = await bridge(perfTracksExpr());
  $("perf").checked = Boolean(perf.enabled);
}

// ---- breaks -------------------------------------------------------------------

// openStacks holds the snapshots whose stack is unfolded, so that the poll keeps them so.
const openStacks = new Set();

function stackNode(snap) {
  const id = snap.label + " " + snap.seq;
  const node = el("details", { open: openStacks.has(id) },
    el("summary", null, "Go stack (" + snap.frames.length + " frames)"),
    el("ol", { class: "frames" }, snap.frames.map((f) =>
      el("li", null, f.function, " ", f.file ? sourceNode(f.file, f.line, f.file) : null))));
  node.addEventListener("toggle", () => {
    if (node.open) openStacks.add(id);
    else openStacks.delete(id);
  });
  return node;
}

// refreshBreaks rebuilds the switches and the snapshots. The poll passes force=false and
// leaves the switches alone while one is in use, so a mode being chosen is not reset.
async function refreshBreaks(force = false) {
  const value = await bridge(breaksExpr());
  const { snaps, switches } = breakRows(value.breaks, value.points);
  if (force || !busy($("break-points"))) fill($("break-points"), switches.length
    ? switches.map((p) => {
        const select = el("select", { "aria-label": "Mode for " + p.label },
          ["off", "record", "pause"].map((m) => el("option", { value: m, selected: m === p.mode }, m)));
        const apply = el("button", {
          type: "button",
          onclick: async () => {
            try {
              const r = await bridge(configureBreakExpr(p.label, select.value));
              if (!r.ok) setStatus(r.error || "not updated", true);
            } catch (err) {
              setStatus(err.message, true);
            }
            await refreshBreaks(true);
          }
        }, "Apply");
        return el("li", null, el("code", null, p.label), " ", select, " hits ", String(p.hits), " ", apply);
      })
    : [el("li", { class: "muted" }, "No break points. Break is set in Go with devtools.Break (fwdev).")]);
  fill($("break-snaps"), snaps.length
    ? snaps.map((b) => el("li", null,
        el("strong", null, b.label), " ", b.mode, " hit ", String(b.hit), b.paused ? " (paused)" : "",
        b.fields.length ? el("div", null, b.fields.join("  ")) : null,
        b.frames.length ? stackNode(b) : null,
        b.causal.length ? el("div", { class: "muted" }, b.causal.join(" | ")) : null))
    : [el("li", { class: "muted" }, "No snapshots recorded.")]);
}

// ---- probes -------------------------------------------------------------------

async function refreshProbes() {
  const value = await bridge(probesExpr());
  fill($("probe-patterns"), [String((value.patterns || []).join(", ")) || "none"]);
}

async function probeRecords() {
  const label = $("probe-pattern").value.trim();
  const value = await bridge(probeReadExpr(label, 0));
  const rows = probeRows(value.records);
  fill($("probe-records"), rows.length
    ? rows.map((r) => el("li", null, el("strong", null, r.label), " ", r.fields.join("  ")))
    : [el("li", { class: "muted" }, "No records. Enable a probe pattern and run the page.")]);
}

// ---- tabs, polling and wiring ---------------------------------------------

const REFRESH = {
  components: async () => {
    await refreshTree();
    if (state.ownerId && !busy($("detail"))) await renderDetail();
  },
  signals: () => refreshSignals(),
  causality: refreshCausality,
  breaks: () => refreshBreaks(),
  probes: async () => {
    await refreshProbes();
    await probeRecords();
  }
};

function showTab(name) {
  outlineOwner(0);
  state.tab = name;
  for (const b of document.querySelectorAll(".tabs button")) {
    b.setAttribute("aria-selected", String(b.dataset.tab === name));
  }
  for (const s of document.querySelectorAll(".tab")) s.hidden = s.id !== name;
  refreshNow();
}

async function refreshNow() {
  try {
    await REFRESH[state.tab]();
    state.connected = true;
    setStatus("Connected to a GoWebFrameWerks dev build");
  } catch (err) {
    state.connected = false;
    setStatus(err.unavailable
      ? "No __FW_DEVTOOLS__ on this page. Build the app with -tags fwdev (fw dev does)."
      : "Could not read the page: " + err.message, true);
  }
}

function editorTemplate() {
  const saved = localStorage.getItem(EDITOR_KEY);
  return saved && saved !== OLD_DEFAULT_EDITOR_TEMPLATE ? saved : DEFAULT_EDITOR_TEMPLATE;
}

function wire() {
  const editor = $("editor");
  editor.value = editorTemplate();
  editor.addEventListener("change", () => {
    localStorage.setItem(EDITOR_KEY, editor.value.trim() || DEFAULT_EDITOR_TEMPLATE);
    renderDetail();
  });
  $("filter").addEventListener("input", (e) => {
    state.filter = e.target.value;
    renderTree();
  });
  for (const b of document.querySelectorAll(".tabs button")) {
    b.addEventListener("click", () => showTab(b.dataset.tab));
  }
  $("pause").addEventListener("click", (e) => {
    state.paused = !state.paused;
    e.currentTarget.setAttribute("aria-pressed", String(state.paused));
    e.currentTarget.textContent = state.paused ? "Resume" : "Pause";
  });
  $("perf").addEventListener("change", async (e) => {
    try {
      await bridge(perfTracksExpr(e.currentTarget.checked));
    } catch (err) {
      setStatus(err.message, true);
    }
  });
  $("probe-enable").addEventListener("click", () => probeAction(probeEnableExpr));
  $("probe-disable").addEventListener("click", () => probeAction(probeDisableExpr));
  $("probe-read").addEventListener("click", () => probeRecords().catch((err) => setStatus(err.message, true)));
  chrome.devtools.panels.elements.onSelectionChanged.addListener(() => {
    onElementSelected().catch(() => {});
  });
  chrome.devtools.network.onNavigated.addListener(() => refreshNow());
}

async function probeAction(make) {
  const pattern = $("probe-pattern").value.trim();
  if (!pattern) {
    fill($("probe-patterns"), ["enter a pattern first"]);
    return;
  }
  try {
    await bridge(make(pattern));
    await refreshProbes();
  } catch (err) {
    setStatus(err.message, true);
  }
}

function loop() {
  setTimeout(async () => {
    if (!state.paused) await refreshNow();
    loop();
  }, POLL_MS);
}

wire();
showTab("components");
loop();
