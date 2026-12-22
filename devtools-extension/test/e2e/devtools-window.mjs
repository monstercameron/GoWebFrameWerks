// Opens the real DevTools for a page and shows the extension's panel in it, so that
// chrome.devtools is Chrome's own. It uses the CDP method Target.openDevTools and finds
// the panel's tab in the DevTools page by its label.
import fs from "node:fs";
import path from "node:path";
import { until } from "./cdp.mjs";

export const PANEL_TITLE = "GoWebFrameWerks";

// devtoolsProfile makes a Chrome profile whose DevTools opens in its own window, so that
// its width can be set. DevTools keeps this setting in the profile's Preferences file.
export function devtoolsProfile(dir) {
  fs.mkdirSync(path.join(dir, "Default"), { recursive: true });
  const preferences = { currentDockState: JSON.stringify("undocked") };
  fs.writeFileSync(path.join(dir, "Default", "Preferences"), JSON.stringify({ devtools: { preferences } }));
  return dir;
}

// attach attaches to a target and returns {sessionId, evaluate}.
export async function attach(cdp, targetId) {
  const { sessionId } = await cdp.send("Target.attachToTarget", { targetId, flatten: true });
  return {
    sessionId,
    async evaluate(expression) {
      const r = await cdp.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true, includeCommandLineAPI: true }, sessionId);
      if (r.exceptionDetails) throw new Error((r.exceptionDetails.exception && r.exceptionDetails.exception.description) || r.exceptionDetails.text);
      return r.result.value;
    }
  };
}

// resize sets the viewport of a session.
export function resize(cdp, sessionId, width, height) {
  return cdp.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: false }, sessionId);
}

// TAB finds a DevTools tab by its text. The tabs are in shadow roots.
const TAB = (title) => `(function () {
  var found = null;
  (function walk(root) {
    for (const e of root.querySelectorAll("*")) {
      if (e.getAttribute("role") === "tab" && e.textContent.trim() === ${JSON.stringify(title)}) found = e;
      if (e.shadowRoot) walk(e.shadowRoot);
    }
  })(document);
  return found;
})()`;

// showTab selects a DevTools tab with the event that a mouse press sends.
export async function showTab(frontend, title) {
  await until(() => frontend.evaluate(`Boolean(${TAB(title)})`), "the DevTools tab " + title);
  await frontend.evaluate(`${TAB(title)}.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, button: 0, buttons: 1 })), true`);
}

// isShown reports whether a DevTools tab is the selected one.
export function isShown(frontend, title) {
  return frontend.evaluate(`${TAB(title)}?.getAttribute("aria-selected") === "true"`);
}

// openPanel opens DevTools for a page and resolves with sessions for the DevTools page
// (frontend) and the extension panel inside it (panel).
export async function openPanel(cdp, pageTargetId, extensionId) {
  const { targetId } = await cdp.send("Target.openDevTools", { targetId: pageTargetId });
  const frontend = await attach(cdp, targetId);
  // In a narrow window the tab of an extension is in the overflow menu.
  await resize(cdp, frontend.sessionId, 2600, 900);
  await showTab(frontend, PANEL_TITLE);
  const url = `chrome-extension://${extensionId}/panel.html`;
  const info = await until(async () => {
    const { targetInfos } = await cdp.send("Target.getTargets", { filter: [{}] });
    return targetInfos.find((t) => t.url === url);
  }, "the panel page inside DevTools");
  const panel = await attach(cdp, info.targetId);
  await until(() => panel.evaluate('document.getElementById("status").textContent.startsWith("Connected")'), "the panel to connect");
  return { frontend, panel };
}
