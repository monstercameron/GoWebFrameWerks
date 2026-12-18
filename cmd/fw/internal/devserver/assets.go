package devserver

// ClientJS is the strict-CSP-compliant external dev client script served at
// /_fw/dev/client.js. It uses zero inline scripts/styles, connects to SSE +
// AgentHub WS, performs 3-step .wasm hot swap, and renders accessible
// role="alertdialog" compile error overlays.
const ClientJS = `(() => {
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

  function connectAgentWS(predecessor) {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(proto + "//" + location.host + "/_fw/agent-ws");
    ws.addEventListener("open", () => {
      ws.send(JSON.stringify({
        type: "auth",
        token: sessionToken,
        sessionId: tabSessionID,
        predecessor: predecessor || "",
        url: location.href
      }));
    });
    ws.addEventListener("message", (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.type === "navigate" && msg.url) {
        location.assign(msg.url);
      } else if (msg.type === "reload") {
        if (msg.hard || !msg.wasmURL) {
          reloadWithState(!msg.hard && msg.preserveState !== false);
        } else {
          hotSwapWasm(msg.wasmURL, msg.preserveState);
        }
      } else if (msg.type === "signal:set" && window.__FW_HOTSWAP__ && window.__FW_HOTSWAP__.setSignal) {
        window.__FW_HOTSWAP__.setSignal(msg.key, msg.value);
      }
    });
    agentWS = ws;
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
    try {
      // Step 1: Deterministic teardown (snapshot signals, dispose owners/workers, close WS 4000).
      const oldRunPromise = hs.teardown();
      if (agentWS && agentWS.readyState === WebSocket.OPEN) {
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
      const nextRunPromise = go.run(inst);
      if (window.__FW_HOTSWAP__ && window.__FW_HOTSWAP__.setRunPromise) {
        window.__FW_HOTSWAP__.setRunPromise(nextRunPromise);
      }
      clearStoredHMRState();
      if (hmrState) {
        restoreHMRState(hmrState);
      }
      connectAgentWS(tabSessionID);
    } catch (_) {
      location.reload();
    }
  }

  // Subscribe to SSE live-reload & build diagnostic stream.
  const es = new EventSource("/_fw/dev/events?token=" + encodeURIComponent(sessionToken));
  es.addEventListener("build-error", (ev) => {
    try {
      renderErrorOverlay(JSON.parse(ev.data));
    } catch (_) {}
  });
  es.addEventListener("build-ok", (ev) => {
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
  });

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
