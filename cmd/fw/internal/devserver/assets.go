package devserver

// ClientJS is the strict-CSP-compliant external dev client script served at
// /_fw/dev/client.js. It uses zero inline scripts/styles, connects to SSE +
// AgentHub WS, performs 3-step .wasm hot swap, and renders accessible
// role="alertdialog" compile error overlays. The telemetry module runs first
// so it sees what the page logs while it loads.
const ClientJS = telemetryClientJS + clientCoreJS

const clientCoreJS = `(() => {
  "use strict";
  const meta = (name) => {
    const el = document.querySelector('meta[name="' + name + '"]');
    return el ? el.getAttribute("content") || "" : "";
  };
  const sessionToken = meta("fw-dev-session");
  if (!sessionToken) return;

  const OVERLAY_ID = "fw-dev-error-overlay";
  const OVERLAY_CSS_ID = "fw-dev-overlay-css";
  const LAST_ERROR_ID = "fw-last-error";
  const HMR_STATE_KEY = "__fw_hmr_state__";
  const stateSnapshotEnabled = meta("fw-dev-state-snapshot") !== "0";

  function getSignalSnapshot() {
    try {
      if (window.__FW_HOTSWAP__ && typeof window.__FW_HOTSWAP__.snapshotSignals === "function") {
        const snap = window.__FW_HOTSWAP__.snapshotSignals();
        if (snap) return typeof snap === "string" ? snap : JSON.stringify(snap);
      }
      if (window.__FW_DEVTOOLS__ && typeof window.__FW_DEVTOOLS__.snapshotSignals === "function") {
        const snap = window.__FW_DEVTOOLS__.snapshotSignals();
        if (snap) return typeof snap === "string" ? snap : JSON.stringify(snap);
      }
    } catch (_) {}
    return "";
  }

  function applySignalSnapshot(snap) {
    if (!snap) return true;
    try {
      if (window.__FW_HOTSWAP__ && typeof window.__FW_HOTSWAP__.restoreSignals === "function") {
        window.__FW_HOTSWAP__.restoreSignals(snap);
        return true;
      }
      if (window.__FW_DEVTOOLS__ && typeof window.__FW_DEVTOOLS__.restoreSignals === "function") {
        window.__FW_DEVTOOLS__.restoreSignals(snap);
        return true;
      }
    } catch (_) {
      return true;
    }
    return false;
  }

  function captureFocusedElement() {
    try {
      const active = document.activeElement;
      if (!active || active === document.body || active === document.documentElement) return null;
      const tag = (active.tagName || "").toUpperCase();
      const isFormEl = tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
      if (!isFormEl && !active.isContentEditable) return null;
      const id = typeof active.id === "string" ? active.id : "";
      const name = typeof active.getAttribute === "function" ? (active.getAttribute("name") || "") : "";
      if (!id && !name) return null;
      const info = {
        id: id,
        name: name,
        tag: tag,
        type: typeof active.type === "string" ? active.type : ""
      };
      if (tag === "INPUT" && (info.type === "checkbox" || info.type === "radio")) {
        info.checked = Boolean(active.checked);
      } else if (isFormEl && typeof active.value === "string") {
        info.value = active.value;
      } else if (active.isContentEditable) {
        info.textContent = active.textContent || "";
      }
      try {
        if (typeof active.selectionStart === "number") info.selectionStart = active.selectionStart;
        if (typeof active.selectionEnd === "number") info.selectionEnd = active.selectionEnd;
      } catch (_) {}
      return info;
    } catch (_) {
      return null;
    }
  }

  function findFocusedTarget(focus) {
    if (!focus) return null;
    if (focus.id && typeof document.getElementById === "function") {
      const byId = document.getElementById(focus.id);
      if (byId) return byId;
    }
    if (focus.name && typeof document.getElementsByName === "function") {
      const nodes = document.getElementsByName(focus.name);
      for (let i = 0; i < nodes.length; i++) {
        const el = nodes[i];
        if (!el) continue;
        const tag = (el.tagName || "").toUpperCase();
        if (focus.tag && tag !== focus.tag) continue;
        if (focus.type && typeof el.type === "string" && el.type !== focus.type) continue;
        return el;
      }
    }
    return null;
  }

  function restoreFocusedElement(focus) {
    if (!focus) return true;
    try {
      const el = findFocusedTarget(focus);
      if (!el) return false;
      if (focus.tag === "INPUT" && (focus.type === "checkbox" || focus.type === "radio")) {
        if (typeof focus.checked === "boolean") el.checked = focus.checked;
      } else if (typeof focus.value === "string" && "value" in el) {
        el.value = focus.value;
      } else if (typeof focus.textContent === "string" && el.isContentEditable) {
        el.textContent = focus.textContent;
      }
      if (typeof el.focus === "function") {
        try { el.focus({ preventScroll: true }); } catch (_) { el.focus(); }
      }
      if (typeof focus.selectionStart === "number" && typeof el.setSelectionRange === "function") {
        const end = typeof focus.selectionEnd === "number" ? focus.selectionEnd : focus.selectionStart;
        try { el.setSelectionRange(focus.selectionStart, end); } catch (_) {}
      }
      return true;
    } catch (_) {
      return true;
    }
  }

  function captureHMRState() {
    if (!stateSnapshotEnabled) return null;
    const state = {
      url: (location.pathname || "") + (location.search || ""),
      scrollX: typeof window.scrollX === "number" ? window.scrollX : 0,
      scrollY: typeof window.scrollY === "number" ? window.scrollY : 0,
      signals: getSignalSnapshot(),
      focus: captureFocusedElement()
    };
    try {
      sessionStorage.setItem(HMR_STATE_KEY, JSON.stringify(state));
    } catch (_) {}
    return state;
  }

  function clearStoredHMRState() {
    try {
      sessionStorage.removeItem(HMR_STATE_KEY);
    } catch (_) {}
  }

  function consumeStoredHMRState() {
    try {
      const raw = sessionStorage.getItem(HMR_STATE_KEY);
      if (!raw) return null;
      sessionStorage.removeItem(HMR_STATE_KEY);
      return JSON.parse(raw);
    } catch (_) {
      clearStoredHMRState();
      return null;
    }
  }

  function restoreHMRState(state) {
    if (!state || typeof state !== "object") return;
    const curURL = (location.pathname || "") + (location.search || "");
    if (state.url && curURL && state.url !== curURL) return;
    let signalsDone = !state.signals;
    let focusDone = !state.focus;
    let scrollDone = typeof state.scrollY !== "number";
    let attempts = 0;
    const maxAttempts = 25;

    function step() {
      attempts++;
      if (!signalsDone) {
        signalsDone = applySignalSnapshot(state.signals);
      }
      if (!focusDone) {
        focusDone = restoreFocusedElement(state.focus);
      }
      if (!scrollDone && typeof window.scrollTo === "function") {
        try {
          window.scrollTo(typeof state.scrollX === "number" ? state.scrollX : 0, state.scrollY);
        } catch (_) {}
        if (signalsDone && focusDone) {
          scrollDone = true;
        }
      }
      if ((!signalsDone || !focusDone || !scrollDone) && attempts < maxAttempts) {
        setTimeout(step, 40);
      }
    }
    step();
  }

  function reloadWithState(preserve) {
    if (preserve !== false && stateSnapshotEnabled) {
      captureHMRState();
    } else {
      clearStoredHMRState();
    }
    location.reload();
  }

  function ensureOverlayCSS() {
    if (document.getElementById(OVERLAY_CSS_ID)) return;
    const link = document.createElement("link");
    link.id = OVERLAY_CSS_ID;
    link.rel = "stylesheet";
    link.href = "/_fw/dev/overlay.css";
    document.head.appendChild(link);
  }

  function clearErrorOverlay() {
    const existing = document.getElementById(OVERLAY_ID);
    if (existing) existing.remove();
  }

  function renderErrorOverlay(payload) {
    ensureOverlayCSS();
    clearErrorOverlay();

    let lastErrScript = document.getElementById(LAST_ERROR_ID);
    if (!lastErrScript) {
      lastErrScript = document.createElement("script");
      lastErrScript.type = "application/json";
      lastErrScript.id = LAST_ERROR_ID;
      document.body.appendChild(lastErrScript);
    }
    lastErrScript.textContent = JSON.stringify(payload, null, 2);
    window.__FW_DEVTOOLS__ = Object.assign(window.__FW_DEVTOOLS__ || {}, { lastError: payload });

    const backdrop = document.createElement("div");
    backdrop.id = OVERLAY_ID;
    backdrop.className = "fw-dev-overlay";

    const dialog = document.createElement("div");
    dialog.className = "fw-dev-dialog";
    dialog.setAttribute("role", "alertdialog");
    dialog.setAttribute("aria-modal", "true");
    dialog.setAttribute("aria-labelledby", "fw-dev-dialog-title");

    const header = document.createElement("div");
    header.className = "fw-dev-header";

    const title = document.createElement("h2");
    title.id = "fw-dev-dialog-title";
    title.className = "fw-dev-title";
    title.textContent = "GoWebFrameWerks Build Error";

    const actions = document.createElement("div");
    actions.className = "fw-dev-actions";

    const copyBtn = document.createElement("button");
    copyBtn.type = "button";
    copyBtn.className = "fw-dev-btn fw-dev-btn-primary";
    copyBtn.textContent = "Copy LLM Debug JSON";
    copyBtn.addEventListener("click", () => {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(JSON.stringify(payload, null, 2)).catch(() => {});
        copyBtn.textContent = "Copied!";
        setTimeout(() => { copyBtn.textContent = "Copy LLM Debug JSON"; }, 1500);
      }
    });

    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "fw-dev-btn";
    closeBtn.textContent = "Dismiss";
    closeBtn.addEventListener("click", clearErrorOverlay);

    actions.appendChild(copyBtn);
    actions.appendChild(closeBtn);
    header.appendChild(title);
    header.appendChild(actions);
    dialog.appendChild(header);

    const list = document.createElement("div");
    list.className = "fw-dev-diag-list";
    const diags = Array.isArray(payload.diagnostics) ? payload.diagnostics : [];
    for (const d of diags) {
      const item = document.createElement("div");
      item.className = "fw-dev-diag";

      const loc = document.createElement("div");
      loc.className = "fw-dev-diag-loc";
      loc.textContent = "[" + (d.code || "FW-BUILD") + "] " + (d.file || "") + (d.line ? ":" + d.line : "");

      const msg = document.createElement("pre");
      msg.className = "fw-dev-diag-msg";
      msg.textContent = d.message || "";

      item.appendChild(loc);
      item.appendChild(msg);
      if (d.hint) {
        const hint = document.createElement("div");
        hint.className = "fw-dev-diag-hint";
        hint.textContent = "Hint: " + d.hint;
        item.appendChild(hint);
      }
      list.appendChild(item);
    }
    dialog.appendChild(list);
    backdrop.appendChild(dialog);
    document.body.appendChild(backdrop);
  }

  let agentWS = null;
  let tabSessionID = sessionStorage.getItem("fw_tab_session_id") || (crypto.randomUUID ? crypto.randomUUID() : String(Date.now()));
  sessionStorage.setItem("fw_tab_session_id", tabSessionID);

  // --- Live Browser Observability & Driving RPC Client ---
  const refMap = (window.__FW_REFS__ instanceof Map) ? window.__FW_REFS__ : new Map();
  window.__FW_REFS__ = refMap;
  const elToRef = (typeof WeakMap === "function") ? new WeakMap() : null;
  let refSeq = 0;

  function getDT() {
    return window.__FW_DEVTOOLS__ && typeof window.__FW_DEVTOOLS__ === "object"
      ? window.__FW_DEVTOOLS__
      : null;
  }

  function getRoute() {
    return (location.pathname || "") + (location.search || "") + (location.hash || "");
  }

  function nowMs() {
    if (typeof performance !== "undefined" && performance && typeof performance.now === "function") {
      return performance.now();
    }
    return Date.now();
  }

  function waitFrames(count) {
    let remaining = count > 0 ? count : 1;
    return new Promise((resolve) => {
      function tick() {
        remaining--;
        if (remaining <= 0) {
          resolve();
          return;
        }
        if (typeof requestAnimationFrame === "function") {
          requestAnimationFrame(tick);
        } else {
          setTimeout(tick, 16);
        }
      }
      if (typeof requestAnimationFrame === "function") {
        requestAnimationFrame(tick);
      } else {
        setTimeout(tick, 16);
      }
    });
  }

  function pruneRefs() {
    for (const [id, el] of refMap.entries()) {
      if (!el || el.isConnected === false) {
        refMap.delete(id);
      }
    }
  }

  function assignRef(el) {
    if (!el || typeof el !== "object") return "";
    if (elToRef && elToRef.has(el)) {
      const existing = elToRef.get(el);
      if (existing) {
        refMap.set(existing, el);
        return existing;
      }
    }
    for (const [id, cur] of refMap.entries()) {
      if (cur === el) return id;
    }
    refSeq++;
    const nextId = "e" + refSeq;
    refMap.set(nextId, el);
    if (elToRef) {
      try { elToRef.set(el, nextId); } catch (_) {}
    }
    return nextId;
  }

  // fw dev names the elements of Chrome's accessibility tree with the same refs.
  window.__FW_ASSIGN_REFS__ = function(els) {
    pruneRefs();
    return els.map((el) => el ? assignRef(el) : "");
  };

  function resolveTarget(ref, selector) {
    if (ref) {
      return refMap.get(ref) || null;
    }
    if (!selector) return null;
    if (selector.indexOf("ref:") === 0) {
      return refMap.get(selector.slice(4)) || null;
    }
    if (typeof document.querySelector === "function") {
      return document.querySelector(selector);
    }
    return null;
  }

  function safeAttr(el, name) {
    if (!el || typeof el.getAttribute !== "function") return "";
    const v = el.getAttribute(name);
    return typeof v === "string" ? v : "";
  }

  function inferRole(el) {
    const explicit = safeAttr(el, "role");
    if (explicit) return explicit;
    const tag = (el.tagName || "").toUpperCase();
    switch (tag) {
      case "BUTTON": return "button";
      case "A": return safeAttr(el, "href") ? "link" : "";
      case "INPUT": {
        const typ = (typeof el.type === "string" ? el.type : safeAttr(el, "type") || "text").toLowerCase();
        if (typ === "checkbox") return "checkbox";
        if (typ === "radio") return "radio";
        if (typ === "button" || typ === "submit" || typ === "reset") return "button";
        if (typ === "range") return "slider";
        if (typ === "search") return "searchbox";
        return "textbox";
      }
      case "TEXTAREA": return "textbox";
      case "SELECT": return "combobox";
      case "IMG": return "img";
      case "NAV": return "navigation";
      case "MAIN": return "main";
      case "HEADER": return "banner";
      case "FOOTER": return "contentinfo";
      case "FORM": return "form";
      case "UL":
      case "OL": return "list";
      case "LI": return "listitem";
      case "TABLE": return "table";
      case "TR": return "row";
      case "TD": return "cell";
      case "TH": return "columnheader";
      case "DIALOG": return "dialog";
      case "H1":
      case "H2":
      case "H3":
      case "H4":
      case "H5":
      case "H6": return "heading";
      default: return "";
    }
  }

  function directText(el) {
    if (!el) return "";
    const children = el.childNodes;
    if (!children || typeof children.length !== "number") {
      return typeof el.textContent === "string" ? el.textContent.trim() : "";
    }
    let out = "";
    for (let i = 0; i < children.length; i++) {
      const c = children[i];
      if (c && c.nodeType === 3 && typeof c.textContent === "string") {
        out += c.textContent;
      }
    }
    return out.replace(/\s+/g, " ").trim();
  }

  function accessibleName(el, role) {
    const ariaLabel = safeAttr(el, "aria-label").trim();
    if (ariaLabel) return ariaLabel;
    const labelledBy = safeAttr(el, "aria-labelledby").trim();
    if (labelledBy && typeof document.getElementById === "function") {
      const parts = labelledBy.split(/\s+/);
      const texts = [];
      for (let i = 0; i < parts.length; i++) {
        const refEl = document.getElementById(parts[i]);
        if (refEl && typeof refEl.textContent === "string") {
          const t = refEl.textContent.trim();
          if (t) texts.push(t);
        }
      }
      if (texts.length > 0) return texts.join(" ");
    }
    if (el.id && typeof document.querySelector === "function") {
      const lbl = document.querySelector('label[for="' + el.id.replace(/"/g, '\\"') + '"]');
      if (lbl && typeof lbl.textContent === "string" && lbl.textContent.trim()) {
        return lbl.textContent.trim();
      }
    }
    // A control inside its label.
    if (el.labels && el.labels.length) {
      const wrapped = (el.labels[0].textContent || "").replace(/\s+/g, " ").trim();
      if (wrapped) return wrapped;
    }
    const placeholder = safeAttr(el, "placeholder").trim();
    if (placeholder) return placeholder;
    const alt = safeAttr(el, "alt").trim();
    if (alt) return alt;
    const title = safeAttr(el, "title").trim();
    if (title) return title;
    if (role === "button" || role === "link" || role === "heading" || role === "tab" || role === "menuitem") {
      const txt = (typeof el.textContent === "string" ? el.textContent : "").replace(/\s+/g, " ").trim();
      if (txt) return txt.slice(0, 120);
    }
    return "";
  }

  function isElementVisible(el) {
    if (!el || typeof el !== "object") return false;
    if (el.hidden === true) return false;
    if (safeAttr(el, "aria-hidden") === "true") return false;
    if (typeof window.getComputedStyle === "function") {
      try {
        const st = window.getComputedStyle(el);
        if (st && (st.display === "none" || st.visibility === "hidden" || st.opacity === "0")) {
          return false;
        }
      } catch (_) {}
    }
    return true;
  }

  function parseBoolAttr(el, attr) {
    const raw = safeAttr(el, attr);
    if (raw === "true") return true;
    if (raw === "false") return false;
    return null;
  }

  function sanitizeSignals(raw) {
    if (!Array.isArray(raw)) return [];
    const out = [];
    for (let i = 0; i < raw.length; i++) {
      const s = raw[i];
      if (!s || typeof s !== "object") continue;
      out.push({
        key: typeof s.key === "string" ? s.key : "",
        typeTag: typeof s.typeTag === "string" ? s.typeTag : "",
        auto: s.auto === true,
        value: s.value
      });
    }
    return out;
  }

  function sanitizeScaleProfile(raw) {
    const src = (raw && typeof raw === "object") ? raw : {};
    const listCopies = Array.isArray(src.listCopies) ? src.listCopies.map((e) => ({
      key: typeof e.key === "string" ? e.key : "",
      copies: Number(e.copies) || 0,
      totalRows: Number(e.totalRows) || 0,
      maxRows: Number(e.maxRows) || 0
    })) : [];
    const recomputes = Array.isArray(src.recomputes) ? src.recomputes.map((e) => ({
      name: typeof e.name === "string" ? e.name : "",
      runs: Number(e.runs) || 0,
      totalMs: Number(e.totalMs) || 0,
      maxMs: Number(e.maxMs) || 0
    })) : [];
    return { listCopies: listCopies, recomputes: recomputes };
  }

  function handleInspectRPC() {
    const dt = getDT();
    const ownerCount = dt && typeof dt.owners === "function" ? Number(dt.owners()) || 0 : 0;
    const signals = dt && typeof dt.signals === "function" ? sanitizeSignals(dt.signals()) : [];
    const scaleProfile = dt && typeof dt.scaleProfile === "function"
      ? sanitizeScaleProfile(dt.scaleProfile())
      : { listCopies: [], recomputes: [] };
    let memory = null;
    if (dt && typeof dt.memory === "function") {
      try {
        const m = dt.memory();
        if (m && typeof m === "object") {
          memory = {
            heapAllocBytes: Number(m.heapAllocBytes) || 0,
            heapSysBytes: Number(m.heapSysBytes) || 0,
            heapObjects: Number(m.heapObjects) || 0,
            wasmLinearBytes: Number(m.wasmLinearBytes) || 0,
            numGC: Number(m.numGC) || 0,
            lastGCPauseUs: Number(m.lastGCPauseUs) || 0,
            goroutines: Number(m.goroutines) || 0
          };
        }
      } catch (_) {}
    }
    let invariants = null;
    if (typeof window.__FW_CHECK_INVARIANTS__ === "function") {
      try { invariants = window.__FW_CHECK_INVARIANTS__(); } catch (err) {
        invariants = { ok: false, error: String(err && err.message ? err.message : err) };
      }
    }
    return {
      route: getRoute(),
      ownerCount: ownerCount,
      signals: signals,
      scaleProfile: scaleProfile,
      memory: memory,
      invariants: invariants,
      timestamp: new Date().toISOString()
    };
  }

  function isSkippedTag(tag) {
    return tag === "SCRIPT" || tag === "STYLE" || tag === "NOSCRIPT" || tag === "META" || tag === "LINK" || tag === "TEMPLATE";
  }

  function isInteractiveRole(role, tag) {
    if (role === "button" || role === "link" || role === "textbox" || role === "searchbox" ||
        role === "checkbox" || role === "radio" || role === "combobox" || role === "slider" ||
        role === "tab" || role === "menuitem" || role === "switch" || role === "option") {
      return true;
    }
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || tag === "BUTTON" || tag === "A";
  }

  function handleSnapshotRPC() {
    pruneRefs();
    const maxNodes = 500;
    let visited = 0;

    function walk(el, depth) {
      if (!el || depth > 40 || visited >= maxNodes) return [];
      const tag = (el.tagName || "").toUpperCase();
      if (!tag || isSkippedTag(tag)) return [];
      if (el.id === OVERLAY_ID) return [];
      if (!isElementVisible(el)) return [];

      const role = inferRole(el);
      const name = accessibleName(el, role);
      const text = directText(el).slice(0, 120);
      const isInteractive = isInteractiveRole(role, tag);
      const hasValue = (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") && typeof el.value === "string";
      const keep = isInteractive || Boolean(role) || Boolean(name) || Boolean(text) || hasValue || Boolean(el.id);

      const childNodes = [];
      const rawChildren = el.children || [];
      for (let i = 0; i < rawChildren.length && visited < maxNodes; i++) {
        const sub = walk(rawChildren[i], depth + 1);
        for (let j = 0; j < sub.length; j++) {
          childNodes.push(sub[j]);
        }
      }

      if (!keep) {
        return childNodes;
      }

      visited++;
      const node = { tag: tag.toLowerCase() };
      if (isInteractive || role === "heading" || role === "dialog" || Boolean(name) || Boolean(el.id)) {
        node.ref = assignRef(el);
      }
      if (role) node.role = role;
      if (name) node.name = name;
      if (text && text !== name) node.text = text;
      if (hasValue) node.value = el.value;
      if (typeof el.checked === "boolean") node.checked = el.checked;
      if (typeof el.disabled === "boolean") node.disabled = el.disabled;
      const expanded = parseBoolAttr(el, "aria-expanded");
      if (expanded !== null) node.expanded = expanded;
      const selected = parseBoolAttr(el, "aria-selected");
      if (selected !== null) node.selected = selected;
      if (childNodes.length > 0) node.children = childNodes;
      return [node];
    }

    const nodes = document.body ? walk(document.body, 0) : [];
    return {
      route: getRoute(),
      refCount: refMap.size,
      nodes: nodes,
      timestamp: new Date().toISOString()
    };
  }

  function handleWhyRPC(params) {
    const ref = typeof params.ref === "string" ? params.ref : "";
    const selector = typeof params.selector === "string" ? params.selector : "";
    const targetLabel = ref ? ("ref:" + ref) : selector;
    const el = resolveTarget(ref, selector);
    if (!el) {
      return {
        target: targetLabel,
        found: false,
        causal: [],
        explanation: "No element found for " + targetLabel
      };
    }

    const dt = getDT();
    let owner = null;
    if (dt && typeof dt.inspect === "function") {
      try {
        const raw = dt.inspect(el);
        if (raw && typeof raw === "object") {
          owner = {
            id: Number(raw.id) || 0,
            name: typeof raw.name === "string" ? raw.name : "",
            parentId: Number(raw.parentId) || 0,
            bindCount: Number(raw.bindCount) || 0,
            signals: Array.isArray(raw.signals) ? raw.signals.filter((s) => typeof s === "string") : []
          };
        }
      } catch (_) {}
    }

    const allEvents = (dt && typeof dt.causalTrace === "function")
      ? (dt.causalTrace() || [])
      : [];
    const ownerSigSet = new Set(owner && owner.signals ? owner.signals : []);
    const matched = [];
    for (let i = 0; i < allEvents.length; i++) {
      const ev = allEvents[i];
      if (!ev || typeof ev !== "object") continue;
      const kind = typeof ev.kind === "string" ? ev.kind : "";
      const target = typeof ev.target === "string" ? ev.target : "";
      const detail = typeof ev.detail === "string" ? ev.detail : "";
      const clean = { kind: kind, target: target, detail: detail };
      const isOwnerMatch = ownerSigSet.has(target) || (owner && owner.name && (target.indexOf(owner.name) !== -1 || detail.indexOf(owner.name) !== -1));
      const isRelevantKind = kind === "signal.set" || kind === "dom.update" || kind === "effect.run";
      if (isOwnerMatch || isRelevantKind) {
        matched.push(clean);
      }
    }
    const causal = matched.length > 0 ? matched.slice(-16) : allEvents.slice(-8).map((ev) => ({
      kind: typeof ev.kind === "string" ? ev.kind : "",
      target: typeof ev.target === "string" ? ev.target : "",
      detail: typeof ev.detail === "string" ? ev.detail : ""
    }));

    const parts = [];
    const tag = (el.tagName || "").toLowerCase();
    const role = inferRole(el);
    parts.push("Target " + targetLabel + " (<" + (tag || "node") + ">" + (role ? " role=" + role : "") + ").");
    if (owner && owner.name) {
      parts.push("Owned by " + owner.name + " (#" + owner.id + ", binds=" + owner.bindCount + (owner.signals.length ? ", signals=[" + owner.signals.join(", ") + "]" : "") + ").");
    } else {
      parts.push("No reactive owner metadata attached.");
    }
    if (causal.length > 0) {
      parts.push("Recent causal events: " + causal.slice(-5).map((e) => e.kind + "(" + e.target + (e.detail ? ": " + e.detail : "") + ")").join(" -> ") + ".");
    } else {
      parts.push("No recent causal events recorded.");
    }

    return {
      target: targetLabel,
      found: true,
      tag: tag,
      role: role,
      text: (typeof el.textContent === "string" ? el.textContent : "").replace(/\s+/g, " ").trim().slice(0, 120),
      owner: owner,
      causal: causal,
      explanation: parts.join(" ")
    };
  }

  function dispatchSimpleEvent(el, name, EventCtor) {
    if (!el || typeof el.dispatchEvent !== "function") return;
    const Ctor = EventCtor || (typeof Event === "function" ? Event : null);
    if (!Ctor) return;
    try {
      el.dispatchEvent(new Ctor(name, { bubbles: true, cancelable: true }));
    } catch (_) {}
  }

  function dispatchKeyEvent(el, name, key) {
    if (!el || typeof el.dispatchEvent !== "function") return;
    const Ctor = typeof KeyboardEvent === "function" ? KeyboardEvent : (typeof Event === "function" ? Event : null);
    if (!Ctor) return;
    try {
      el.dispatchEvent(new Ctor(name, { key: key, bubbles: true, cancelable: true }));
    } catch (_) {}
  }

  async function handleDriveRPC(params) {
    const actions = Array.isArray(params.actions) ? params.actions : [];
    const steps = [];
    const startedAll = nowMs();
    let allPassed = true;

    for (let i = 0; i < actions.length; i++) {
      const act = actions[i] || {};
      const type = typeof act.type === "string" ? act.type : "";
      const ref = typeof act.ref === "string" ? act.ref : "";
      const selector = typeof act.selector === "string" ? act.selector : "";
      const targetLabel = ref ? ("ref:" + ref) : selector;
      const t0 = nowMs();
      let passed = true;
      let errMsg = "";
      let detail = "";
      let mutated = false;

      try {
        switch (type) {
          case "click": {
            const el = resolveTarget(ref, selector);
            if (!el) throw new Error("target not found: " + targetLabel);
            if (typeof el.click === "function") {
              el.click();
            } else {
              dispatchSimpleEvent(el, "click");
            }
            mutated = true;
            break;
          }
          case "type": {
            const el = resolveTarget(ref, selector);
            if (!el) throw new Error("target not found: " + targetLabel);
            const val = typeof act.text === "string" ? act.text : (typeof act.value === "string" ? act.value : "");
            if (typeof el.focus === "function") {
              try { el.focus({ preventScroll: true }); } catch (_) { el.focus(); }
            }
            el.value = val;
            dispatchSimpleEvent(el, "input");
            dispatchSimpleEvent(el, "change");
            mutated = true;
            detail = "typed " + val.length + " chars";
            break;
          }
          case "clear": {
            const el = resolveTarget(ref, selector);
            if (!el) throw new Error("target not found: " + targetLabel);
            el.value = "";
            dispatchSimpleEvent(el, "input");
            dispatchSimpleEvent(el, "change");
            mutated = true;
            break;
          }
          case "key": {
            const el = (ref || selector) ? resolveTarget(ref, selector) : (document.activeElement || document.body);
            if (!el) throw new Error("target not found: " + targetLabel);
            const key = typeof act.key === "string" ? act.key : (typeof act.value === "string" ? act.value : "");
            if (!key) throw new Error("key action requires key");
            dispatchKeyEvent(el, "keydown", key);
            dispatchKeyEvent(el, "keyup", key);
            mutated = true;
            detail = "key=" + key;
            break;
          }
          case "navigate": {
            const url = typeof act.url === "string" ? act.url : (typeof act.value === "string" ? act.value : "");
            if (!url) throw new Error("navigate action requires url");
            if (url.charAt(0) === "/" && typeof history !== "undefined" && history && typeof history.pushState === "function") {
              history.pushState({}, "", url);
              if (typeof PopStateEvent === "function" && typeof window.dispatchEvent === "function") {
                window.dispatchEvent(new PopStateEvent("popstate"));
              }
            } else {
              location.assign(url);
            }
            mutated = true;
            detail = "url=" + url;
            break;
          }
          case "scroll": {
            if (ref || selector) {
              const el = resolveTarget(ref, selector);
              if (!el) throw new Error("target not found: " + targetLabel);
              if (typeof el.scrollIntoView === "function") el.scrollIntoView();
            } else if (typeof window.scrollTo === "function") {
              window.scrollTo(typeof act.x === "number" ? act.x : 0, typeof act.y === "number" ? act.y : 0);
            }
            mutated = true;
            break;
          }
          case "assertText": {
            const el = (ref || selector) ? resolveTarget(ref, selector) : document.body;
            if (!el) throw new Error("target not found: " + targetLabel);
            const want = typeof act.text === "string" ? act.text : (typeof act.value === "string" ? act.value : "");
            const actual = (typeof el.textContent === "string" ? el.textContent : "") + (typeof el.value === "string" ? " " + el.value : "");
            if (actual.indexOf(want) === -1) {
              throw new Error("expected text " + JSON.stringify(want) + " not found");
            }
            detail = "matched " + JSON.stringify(want);
            break;
          }
          case "assertVisible": {
            const el = resolveTarget(ref, selector);
            if (!el) throw new Error("target not found: " + targetLabel);
            if (!isElementVisible(el)) throw new Error("element is not visible: " + targetLabel);
            break;
          }
          case "assertNoErrors": {
            const overlay = typeof document.getElementById === "function" ? document.getElementById(OVERLAY_ID) : null;
            if (overlay && isElementVisible(overlay)) {
              throw new Error("build error overlay is visible");
            }
            const dt = getDT();
            if (dt && typeof dt.lastError === "function") {
              const le = dt.lastError();
              if (le) throw new Error("framework runtime error present");
            }
            if (window.__FW_LAST_RUNTIME_ERROR__) {
              throw new Error("uncaught runtime error present");
            }
            break;
          }
          case "waitFor": {
            const tel = window.__FW_DEV_TELEMETRY__;
            if (!tel || typeof tel.waitFor !== "function") throw new Error("the dev client has no telemetry module; reload the page");
            let want = act.value;
            if (typeof want === "string") {
              try { want = JSON.parse(want); } catch (_) {}
            }
            const limit = Number(act.timeoutMs) > 0 ? Number(act.timeoutMs) : 5000;
            const res = await tel.waitFor({
              condition: typeof act.condition === "string" ? act.condition : "",
              selector: selector, text: act.text, key: act.signalKey, value: want,
              quietMs: act.quietMs, level: act.level, contains: act.contains, timeoutMs: limit
            });
            if (!res.matched) {
              throw new Error("[FW-TELEMETRY-WAIT-TIMEOUT] " + act.condition + " did not hold within " + limit + "ms (" + res.detail + ")");
            }
            detail = res.detail;
            break;
          }
          default:
            throw new Error("unsupported drive action: " + type);
        }
        if (mutated) {
          await waitFrames(2);
        }
      } catch (err) {
        passed = false;
        allPassed = false;
        errMsg = String(err && err.message ? err.message : err);
      }

      const stepRes = {
        index: i,
        type: type,
        passed: passed,
        durationMs: Math.max(0, Math.round(nowMs() - t0))
      };
      if (targetLabel) stepRes.target = targetLabel;
      if (errMsg) stepRes.error = errMsg;
      if (detail) stepRes.detail = detail;
      steps.push(stepRes);

      if (!passed) break;
    }

    return {
      passed: allPassed,
      durationMs: Math.max(0, Math.round(nowMs() - startedAll)),
      route: getRoute(),
      steps: steps
    };
  }

  function listCopyHint(entry) {
    if (entry.maxRows >= 100) {
      return "Replace KeyedList.All() with keyed/windowed iteration or memoize the slice outside hot watchers.";
    }
    if (entry.copies >= 5) {
      return "Avoid calling KeyedList.All() repeatedly inside reactive recomputes; cache derived views in a Memo.";
    }
    return "Monitor KeyedList.All() copy frequency if list size grows.";
  }

  // The profile is measured in two calls, so the Go side can run the actions
  // as trusted input between them: "start" clears the scale profile and
  // "stop" reads it after two frames. Without a phase the call does both.
  async function handleProfileRPC(params) {
    const dt = getDT();
    const topN = (typeof params.topN === "number" && params.topN > 0) ? Math.floor(params.topN) : 10;
    const reset = params.reset === true;
    if (reset && dt && typeof dt.resetScaleProfile === "function") {
      try { dt.resetScaleProfile(); } catch (_) {}
    }
    if (params.phase === "start") return {};
    if (params.phase === "stop") await waitFrames(2);

    const raw = (dt && typeof dt.scaleProfile === "function")
      ? sanitizeScaleProfile(dt.scaleProfile())
      : { listCopies: [], recomputes: [] };

    const topWatchers = raw.recomputes.slice().sort((a, b) => {
      if (b.maxMs !== a.maxMs) return b.maxMs - a.maxMs;
      return b.totalMs - a.totalMs;
    }).slice(0, topN);

    const topListCopies = raw.listCopies.slice().sort((a, b) => {
      if (b.copies !== a.copies) return b.copies - a.copies;
      return b.totalRows - a.totalRows;
    }).slice(0, topN).map((entry) => ({
      key: entry.key,
      copies: entry.copies,
      totalRows: entry.totalRows,
      maxRows: entry.maxRows,
      hint: listCopyHint(entry)
    }));

    const lines = [];
    lines.push("Scale Profile @ " + getRoute() + (reset ? " (reset)" : ""));
    if (topWatchers.length === 0) {
      lines.push("Top watchers: none recorded.");
    } else {
      lines.push("Top watchers (by maxMs):");
      for (let i = 0; i < topWatchers.length; i++) {
        const w = topWatchers[i];
        lines.push("  " + (i + 1) + ". " + w.name + " — max " + w.maxMs.toFixed(2) + "ms, total " + w.totalMs.toFixed(2) + "ms, runs=" + w.runs);
      }
    }
    if (topListCopies.length === 0) {
      lines.push("KeyedList.All copies: none recorded.");
    } else {
      lines.push("Top KeyedList.All copies:");
      for (let i = 0; i < topListCopies.length; i++) {
        const lc = topListCopies[i];
        lines.push("  " + (i + 1) + ". " + lc.key + " — copies=" + lc.copies + ", maxRows=" + lc.maxRows + ", totalRows=" + lc.totalRows + " (Hint: " + lc.hint + ")");
      }
    }

    const report = {
      route: getRoute(),
      reset: reset,
      topWatchers: topWatchers,
      topListCopies: topListCopies,
      summary: lines.join("\n"),
      timestamp: new Date().toISOString()
    };
    return report;
  }

  // The only debugger statement the dev tools use. It sits here, in a static script the
  // page's CSP already allows, so Go never has to build code at run time to stop Chrome.
  // devtools.Break calls it for a break point in "pause" mode: it stops when DevTools is
  // open and is a no-op otherwise. The label, the fields and the Go call chain (goStack)
  // are in scope for DevTools; the Wasm frames below show the innermost Go functions.
  window.__FW_BREAK__ = function fwBreak(label, fields, goStack) {
    debugger;
    return label;
  };

  function requireDT(fn) {
    const dt = getDT();
    if (!dt || typeof dt[fn] !== "function") {
      throw new Error("[FW-DEVTOOLS-UNAVAILABLE] devtools." + fn + " is unavailable: build the app with -tags fwdev (fw dev does this)");
    }
    return dt;
  }

  function handleBreaksRPC(params) {
    const dt = requireDT("breaks");
    const label = typeof params.label === "string" ? params.label : "";
    const since = Number(params.since) || 0;
    let list = Array.isArray(dt.breaks()) ? dt.breaks() : [];
    list = list.filter((b) => b && Number(b.seq) > since && (!label || b.label === label));
    const limit = Number(params.limit) > 0 ? Math.floor(Number(params.limit)) : 0;
    if (limit > 0 && list.length > limit) list = list.slice(list.length - limit);
    return {
      route: getRoute(),
      breaks: list,
      breakPoints: typeof dt.breakPoints === "function" ? (dt.breakPoints() || []) : [],
      timestamp: new Date().toISOString()
    };
  }

  function handleBreakConfigRPC(params) {
    const dt = requireDT("configureBreak");
    const res = dt.configureBreak({
      label: typeof params.label === "string" ? params.label : "",
      mode: typeof params.mode === "string" ? params.mode : "",
      condition: typeof params.condition === "string" ? params.condition : "",
      hitLimit: Number(params.hitLimit) > 0 ? Math.floor(Number(params.hitLimit)) : 0
    });
    if (!res || res.ok !== true) {
      throw new Error(res && res.error ? String(res.error) : "configureBreak failed");
    }
    return {
      breakPoint: res.breakPoint,
      breakPoints: typeof dt.breakPoints === "function" ? (dt.breakPoints() || []) : [],
      timestamp: new Date().toISOString()
    };
  }

  function stringList(v) {
    if (typeof v === "string") return v ? [v] : [];
    if (Array.isArray(v)) return v.filter((x) => typeof x === "string" && x);
    return [];
  }

  function handleProbesRPC(params) {
    const dt = getDT();
    const probes = dt && dt.probes;
    if (!probes || typeof probes.read !== "function") {
      throw new Error("[FW-DEVTOOLS-UNAVAILABLE] devtools.probes is unavailable: build the app with -tags fwdev (fw dev does this)");
    }
    if (params.reset === true) probes.reset();
    if (params.disableAll === true) probes.disable("");
    const on = stringList(params.enable);
    for (let i = 0; i < on.length; i++) probes.enable(on[i]);
    const off = stringList(params.disable);
    for (let i = 0; i < off.length; i++) probes.disable(off[i]);
    const label = typeof params.label === "string" ? params.label : "";
    const since = Number(params.since) || 0;
    const records = probes.read(label, since) || [];
    let lastSeq = since;
    for (let i = 0; i < records.length; i++) {
      if (Number(records[i].seq) > lastSeq) lastSeq = Number(records[i].seq);
    }
    return {
      route: getRoute(),
      patterns: probes.patterns() || [],
      records: records,
      lastSeq: lastSeq,
      timestamp: new Date().toISOString()
    };
  }

  function handleStackRPC() {
    const dt = requireDT("stack");
    const dump = dt.stack() || {};
    return {
      route: getRoute(),
      text: typeof dump.text === "string" ? dump.text : "",
      goroutines: Array.isArray(dump.goroutines) ? dump.goroutines : [],
      truncated: dump.truncated === true,
      timestamp: new Date().toISOString()
    };
  }

  function telemetryRPC(method, params) {
    const tel = window.__FW_DEV_TELEMETRY__;
    if (!tel || typeof tel[method] !== "function") {
      throw new Error("the dev client has no telemetry module; reload the page");
    }
    return tel[method](params);
  }

` + componentRPCJS + stateRPCJS + `
  async function dispatchRPC(method, params) {
    switch (method) {
      case "inspect": return handleInspectRPC();
      case "snapshot": return handleSnapshotRPC();
      case "why": return handleWhyRPC(params || {});
      case "drive": return handleDriveRPC(params || {});
      case "profile": return handleProfileRPC(params || {});
      case "breaks": return handleBreaksRPC(params || {});
      case "breakConfig": return handleBreakConfigRPC(params || {});
      case "probes": return handleProbesRPC(params || {});
      case "stack": return handleStackRPC();
      case "console":
      case "network":
      case "waitFor": return telemetryRPC(method, params || {});
      case "componentTree": return handleComponentTreeRPC(params || {});
      case "component": return handleComponentRPC(params || {});
      case "highlight": return handleHighlightRPC(params || {});
      case "signals": return handleSignalsRPC();
      case "signalSet": return handleSignalSetRPC(params || {});
      case "ownerTree": return handleOwnerTreeRPC();
      case "causal": return handleCausalRPC();
      default: throw new Error("unknown RPC method: " + method);
    }
  }

  async function handleRPCRequest(ws, msg) {
    try {
      const result = await dispatchRPC(msg.method, msg.params || {});
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "rpc:response", id: msg.id, ok: true, result: result }));
      }
    } catch (err) {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({
          type: "rpc:response",
          id: msg.id,
          ok: false,
          error: String(err && err.message ? err.message : err)
        }));
      }
    }
  }

  function reloadStylesheets(ts) {
    const stamp = encodeURIComponent(String(ts || Date.now()));
    const links = typeof document.querySelectorAll === "function"
      ? document.querySelectorAll('link[rel="stylesheet"]')
      : [];
    for (let i = 0; i < links.length; i++) {
      const link = links[i];
      if (!link) continue;
      const rawHref = (typeof link.getAttribute === "function" ? link.getAttribute("href") : "") || link.href || "";
      if (!rawHref) continue;
      const hashIdx = rawHref.indexOf("#");
      const hash = hashIdx >= 0 ? rawHref.slice(hashIdx) : "";
      const withoutHash = hashIdx >= 0 ? rawHref.slice(0, hashIdx) : rawHref;
      const qIdx = withoutHash.indexOf("?");
      const base = qIdx >= 0 ? withoutHash.slice(0, qIdx) : withoutHash;
      const rawQuery = qIdx >= 0 ? withoutHash.slice(qIdx + 1) : "";
      const parts = [];
      if (rawQuery) {
        const segs = rawQuery.split("&");
        for (let j = 0; j < segs.length; j++) {
          const seg = segs[j];
          if (!seg || seg.indexOf("_fwcss=") === 0) continue;
          parts.push(seg);
        }
      }
      parts.push("_fwcss=" + stamp);
      const nextHref = base + "?" + parts.join("&") + hash;
      if ("href" in link) {
        link.href = nextHref;
      } else if (typeof link.setAttribute === "function") {
        link.setAttribute("href", nextHref);
      }
    }
  }

  // agentRetryMs is the wait before the next try after the agent socket drops:
  // none at first, then doubling up to 2s while the server is away (#180).
  let agentRetryMs = 0;
  function connectAgentWS(predecessor) {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(proto + "//" + location.host + "/_fw/agent-ws");
    ws.addEventListener("close", () => {
      // A socket closed on purpose (a hot swap, a page hide) is not retried here:
      // its closer connects again. Any other close, such as a reload or a dropped
      // connection, reconnects at once under the same session ID.
      if (agentWS !== ws || ws.fwStopped) return;
      agentWS = null;
      const wait = agentRetryMs;
      agentRetryMs = Math.min(Math.max(agentRetryMs * 2, 100), 2000);
      setTimeout(() => { if (!agentWS) connectAgentWS(tabSessionID); }, wait);
    });
    ws.addEventListener("open", () => {
      agentRetryMs = 0;
      ws.send(JSON.stringify({
        type: "auth",
        token: sessionToken,
        sessionId: tabSessionID,
        predecessor: predecessor || "",
        url: location.href,
        state: "rpc"
      }));
    });
    ws.addEventListener("message", (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.type === "navigate" && msg.url) {
        location.assign(msg.url);
      } else if (msg.type === "css-reload") {
        reloadStylesheets(msg.ts);
      } else if (msg.type === "reload") {
        if (msg.hard || !msg.wasmURL) {
          reloadWithState(!msg.hard && msg.preserveState !== false);
        } else {
          hotSwapWasm(msg.wasmURL, msg.preserveState);
        }
      } else if (msg.type === "signal:set" && window.__FW_HOTSWAP__ && window.__FW_HOTSWAP__.setSignal) {
        window.__FW_HOTSWAP__.setSignal(msg.key, msg.value);
      } else if (msg.type === "rpc:request" && msg.id && msg.method) {
        handleRPCRequest(ws, msg);
      }
    });
    agentWS = ws;
    if (window.__FW_DEV_TELEMETRY__) {
      window.__FW_DEV_TELEMETRY__.sink = (alert) => {
        if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: "telemetry:alert", alert: alert }));
      };
    }
  }

  // activeGo is the Go instance this page last hot-swapped in. The loader's
  // currentGo() is preferred when it exists.
  let activeGo = null;
  function currentGoInstance() {
    const loader = window.__FW_LOADER__;
    if (loader && typeof loader.currentGo === "function") {
      const g = loader.currentGo();
      if (g) return g;
    }
    return activeGo;
  }
  // currentRunPromise is the loader's run promise for the instance it last ran, or null.
  function currentRunPromise() {
    const loader = window.__FW_LOADER__;
    if (loader && typeof loader.currentRun === "function") return loader.currentRun() || null;
    return null;
  }
  // cancelGoTimers clears the timers wasm_exec.js scheduled for a Go instance. An
  // exited program leaves them pending, and when one fires its _resume throws
  // "Go program has already exited". It does nothing when the field is absent
  // (other wasm_exec versions).
  function cancelGoTimers(g) {
    if (!g || !g._scheduledTimeouts || typeof g._scheduledTimeouts.forEach !== "function") return;
    g._scheduledTimeouts.forEach((handle) => clearTimeout(handle));
    g._scheduledTimeouts.clear();
  }

  async function hotSwapWasm(wasmURL, preserveState) {
    clearErrorOverlay();
    const shouldPreserve = preserveState !== false && stateSnapshotEnabled;
    const hmrState = shouldPreserve ? captureHMRState() : null;
    if (!shouldPreserve) clearStoredHMRState();

    const hs = window.__FW_HOTSWAP__;
    if (!hs || typeof hs.teardown !== "function" || typeof Go !== "function") {
      location.reload();
      return;
    }
    window.__FW_HOTSWAPPING__ = true;
    try {
      // Step 1: Deterministic teardown (snapshot signals, dispose owners/workers, close WS 4000).
      const oldGo = currentGoInstance();
      // A teardown that returns no promise (the boot instance) falls back to the loader's run promise.
      const oldRunPromise = hs.teardown() || currentRunPromise();
      if (agentWS && agentWS.readyState === WebSocket.OPEN) {
        agentWS.fwStopped = true;
        agentWS.close(4000, "hot-swap");
      }
      // Step 2: Await oldRunPromise with 500ms timeout fallback to location.reload().
      if (oldRunPromise && typeof oldRunPromise.then === "function") {
        const timedOut = await Promise.race([
          oldRunPromise.then(() => false).catch(() => true),
          new Promise((resolve) => setTimeout(() => resolve(true), 500))
        ]);
        if (timedOut) {
          location.reload();
          return;
        }
        // The old program has exited: cancel the timers it left pending.
        cancelGoTimers(oldGo);
      }
      // Clear stale hotswap reference so state restoration waits for the fresh Wasm instance.
      if (window.__FW_HOTSWAP__ === hs) {
        window.__FW_HOTSWAP__ = null;
      }
      // Step 3: Stream-compile new .wasm + fresh new Go() + reconnect AgentHub.
      const go = new Go();
      const resp = fetch(wasmURL, { credentials: "same-origin", cache: "no-store" });
      let inst;
      if (WebAssembly.instantiateStreaming) {
        const res = await WebAssembly.instantiateStreaming(resp, go.importObject);
        self.__FW_WASM_MODULE__ = res.module;
        inst = res.instance;
      } else {
        const bytes = await (await resp).arrayBuffer();
        const mod = await WebAssembly.compile(bytes);
        self.__FW_WASM_MODULE__ = mod;
        inst = await WebAssembly.instantiate(mod, go.importObject);
      }
      window.__FW_HOTSWAPPING__ = false;
      const nextRunPromise = (window.__FW_LOADER__ && typeof window.__FW_LOADER__.runGo === "function")
        ? window.__FW_LOADER__.runGo(go, inst)
        : go.run(inst);
      activeGo = go;
      if (window.__FW_HOTSWAP__ && window.__FW_HOTSWAP__.setRunPromise) {
        window.__FW_HOTSWAP__.setRunPromise(nextRunPromise);
      }
      clearStoredHMRState();
      if (hmrState) {
        restoreHMRState(hmrState);
      }
      connectAgentWS(tabSessionID);
    } catch (_) {
      window.__FW_HOTSWAPPING__ = false;
      location.reload();
    }
  }

  // Subscribe to SSE live-reload & build diagnostic stream. A page the browser
  // keeps in its back/forward cache would hold the connection, and a browser
  // opens only six to one host, so after six navigations the app's own requests
  // would wait. The page closes the stream when it is hidden and opens it again
  // when it is restored.
  let es = null;
  function closeDevEvents() {
    if (es) es.close();
    es = null;
  }
  function openDevEvents() {
    closeDevEvents();
    es = new EventSource("/_fw/dev/events?token=" + encodeURIComponent(sessionToken));
    es.addEventListener("build-count", onBuildCount);
    es.addEventListener("build-error", onBuildError);
    es.addEventListener("build-ok", onBuildOK);
  }
  // seenBuilds is the build count this page is up to date with. A different count
  // on a reopened stream means a build finished while the page was away.
  let seenBuilds = null;
  function onBuildCount(ev) {
    let builds;
    try { builds = JSON.parse(ev.data).builds; } catch (_) { return; }
    if (seenBuilds !== null && builds !== seenBuilds) reloadWithState(true);
    seenBuilds = builds;
  }
  function onBuildError(ev) {
    try {
      renderErrorOverlay(JSON.parse(ev.data));
    } catch (_) {}
  }
  function onBuildOK(ev) {
    if (seenBuilds !== null) seenBuilds++;
    clearErrorOverlay();
    try {
      const data = JSON.parse(ev.data);
      if (data.wasmURL) {
        hotSwapWasm(data.wasmURL, data.preserveState);
      } else {
        reloadWithState(data.preserveState);
      }
    } catch (_) {
      reloadWithState(true);
    }
  }
  openDevEvents();
  if (typeof window.addEventListener === "function") {
    window.addEventListener("pagehide", closeDevEvents);
    window.addEventListener("pageshow", (ev) => {
      if (ev && ev.persisted) openDevEvents();
    });
  }

  // One-shot restore of state captured before a devserver reload.
  const bootHMRState = consumeStoredHMRState();
  if (bootHMRState) {
    if (document.readyState === "loading") {
      document.addEventListener("DOMContentLoaded", () => restoreHMRState(bootHMRState), { once: true });
    } else {
      restoreHMRState(bootHMRState);
    }
  }

  connectAgentWS("");

  // A page kept in the back-forward cache must not hold the agent socket: it is
  // frozen, so anything sent to it is lost. Reconnect if the page is restored.
  if (typeof window.addEventListener === "function") {
    window.addEventListener("pagehide", () => {
      if (agentWS) {
        agentWS.fwStopped = true;
        agentWS.close(1000, "pagehide");
      }
    });
    window.addEventListener("pageshow", (ev) => {
      if (ev && ev.persisted) connectAgentWS(tabSessionID);
    });
  }
})();
`

// OverlayCSS is the strict-CSP external stylesheet served at /_fw/dev/overlay.css.
const OverlayCSS = `.fw-dev-overlay {
  position: fixed;
  inset: 0;
  z-index: 2147483647;
  background: rgba(15, 23, 42, 0.78);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.fw-dev-dialog {
  background: #0f172a;
  color: #f8fafc;
  border: 1px solid #ef4444;
  border-radius: 10px;
  max-width: 820px;
  width: 100%;
  max-height: 85vh;
  overflow: auto;
  padding: 20px;
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.5);
}
.fw-dev-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}
.fw-dev-title {
  margin: 0;
  font-size: 16px;
  color: #fca5a5;
}
.fw-dev-actions {
  display: flex;
  gap: 8px;
}
.fw-dev-btn {
  background: #1e293b;
  color: #e2e8f0;
  border: 1px solid #334155;
  border-radius: 6px;
  padding: 6px 12px;
  font-size: 12px;
  cursor: pointer;
}
.fw-dev-btn-primary {
  background: #2563eb;
  border-color: #3b82f6;
  color: #ffffff;
}
.fw-dev-diag-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.fw-dev-diag {
  background: #1e293b;
  border-left: 3px solid #ef4444;
  padding: 12px;
  border-radius: 4px;
}
.fw-dev-diag-loc {
  font-weight: 700;
  color: #fde047;
  margin-bottom: 6px;
}
.fw-dev-diag-msg {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 13px;
}
.fw-dev-diag-hint {
  margin-top: 8px;
  color: #93c5fd;
  font-size: 12px;
}
`
