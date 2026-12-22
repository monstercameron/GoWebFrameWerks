// Real-Chrome test of the in-page dev overlay (devtools.MountOverlay): the Signals, Tree
// and Why tabs. It needs no extension. Keys and the mouse are sent as trusted input.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { buildFixture, startFixtureServer, tempDir } from "./fixture-server.mjs";
import { findChrome, launchChrome, until } from "./cdp.mjs";

const chromeBin = findChrome();
const required = process.env.FW_DEVTOOLS_E2E_REQUIRED === "1";

test("the dev overlay edits signals, outlines components and explains an update", { skip: !chromeBin && !required && "no Chrome (set FW_CHROME)", timeout: 300000 }, async (t) => {
  assert.ok(chromeBin, "no Chrome found: set FW_CHROME");
  const tmp = tempDir("fw-overlay-");
  let server, chrome;
  try {
    server = await startFixtureServer(buildFixture(tmp));
    chrome = await launchChrome(chromeBin, { profileDir: path.join(tmp, "profile") });
    const cdp = chrome.cdp;
    const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
    const sid = (await cdp.send("Target.attachToTarget", { targetId, flatten: true })).sessionId;
    const evaluate = async (expression) => {
      const r = await cdp.send("Runtime.evaluate", { expression, returnByValue: true }, sid);
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
      return r.result.value;
    };
    const press = async (key, code, vk, modifiers = 0, text) => {
      await cdp.send("Input.dispatchKeyEvent", { type: text ? "keyDown" : "rawKeyDown", key, code, windowsVirtualKeyCode: vk, modifiers, text }, sid);
      await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", key, code, windowsVirtualKeyCode: vk, modifiers }, sid);
    };
    const mouse = (type, x, y) => cdp.send("Input.dispatchMouseEvent", { type, x, y, button: type === "mouseMoved" ? "none" : "left", clickCount: type === "mouseMoved" ? 0 : 1 }, sid);
    // centre scrolls the element that expr returns into view and gives its middle.
    const centre = (expr) => evaluate(`(function () {
      var e = ${expr}; if (!e) return null;
      e.scrollIntoView({ block: "center" });
      var r = e.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 };
    })()`);
    const click = async (expr) => {
      const p = await until(() => centre(expr), expr);
      await mouse("mouseMoved", p.x, p.y);
      await mouse("mousePressed", p.x, p.y);
      await mouse("mouseReleased", p.x, p.y);
    };
    const PANEL = 'document.querySelector("[data-fw-devtools-panel]")';
    const tab = (name) => `Array.from(${PANEL}.querySelectorAll("button")).find((b) => b.textContent === ${JSON.stringify(name)})`;
    const row = (text) => `Array.from(document.querySelectorAll("[data-fw-devtools-owner]")).find((b) => b.textContent.includes(${JSON.stringify(text)}))`;
    const field = 'document.querySelector("[data-fw-devtools-signal=\\"fixture.count\\"]")';

    await cdp.send("Page.navigate", { url: server.url }, sid);
    await until(() => evaluate('Boolean(window.__FW_DEVTOOLS__ && document.getElementById("count"))'), "the fixture to start");
    assert.equal(await evaluate(`Boolean(${PANEL})`), false, "the overlay is off until it is asked for");

    // Ctrl+Shift+D opens it. The three inspection tabs come first and Signals is open.
    await press("D", "KeyD", 68, 2 | 8);
    await until(() => evaluate(`Boolean(${PANEL})`), "the overlay to open");
    assert.deepEqual(await evaluate(`Array.from(${PANEL}.querySelectorAll("button[aria-pressed]")).slice(0, 3).map((b) => b.textContent)`), ["Signals", "Tree", "Why"]);

    // Only the named signal has a field. The page must not see what is typed in it.
    assert.deepEqual(await evaluate('Array.from(document.querySelectorAll("[data-fw-devtools-signal]")).map((i) => i.getAttribute("data-fw-devtools-signal"))'), ["fixture.count"]);
    await evaluate('window.__keys = []; window.addEventListener("keydown", (e) => window.__keys.push(e.key)); true');
    await click(field);
    await evaluate(`${field}.select()`);
    await cdp.send("Input.insertText", { text: "7" }, sid);
    // The overlay renders once a second. Wait for a value it would show, then check the draft.
    const before = await evaluate(`window.__field = ${field}, true`);
    assert.ok(before);
    await evaluate('window.__ticks = 0; setInterval(() => window.__ticks++, 100); true');
    await until(() => evaluate("window.__ticks > 15"), "a refresh interval to pass");
    assert.equal(await evaluate(`${field} === window.__field && ${field}.value`), "7", "a refresh leaves the field being edited alone");
    await press("Enter", "Enter", 13, 0, "\r");
    await until(() => evaluate('document.getElementById("count").textContent === "7"'), "the page count to become 7");
    assert.deepEqual(await evaluate("window.__keys"), [], "the page saw no key typed in the overlay");

    // A value of the wrong type is refused, says so, and changes nothing. The Set button works too.
    await click(field);
    await evaluate(`${field}.select()`);
    await cdp.send("Input.insertText", { text: '"text"' }, sid);
    await click('document.querySelector("[data-fw-devtools-save=\\"fixture.count\\"]")');
    await until(() => evaluate(`(${PANEL}.querySelector("[role=alert]") || {}).textContent?.startsWith("Not updated")`), "the refusal");
    assert.equal(await evaluate('document.getElementById("count").textContent'), "7");

    // Tree: names, keys and source lines. Pointing at a row outlines its element.
    await click(tab("Tree"));
    await until(() => evaluate(`Boolean(${row("key 42")})`), "the component tree");
    assert.match(await evaluate(`${row("key 42")}.textContent`), /CartRow.*main\.go:\d+/);
    assert.equal(await evaluate(`${PANEL}.querySelectorAll("img").length`), 0, "a component named with markup stays text");
    const OUTLINE = 'document.querySelector("[data-fw-devtools-overlay]:not([data-fw-devtools-panel])")';
    const p = await centre(row("key 42"));
    await mouse("mouseMoved", p.x, p.y);
    await until(() => evaluate(`Boolean(${OUTLINE})`), "the outline");
    const [box, want] = await evaluate(`[${OUTLINE}, Array.from(document.querySelectorAll("[data-row]"))[1]].map((e) => { var r = e.getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map(Math.round); })`);
    assert.deepEqual(box, want, "the outline covers the key 42 row");
    await mouse("mouseMoved", 5, 5);
    await until(() => evaluate(`!${OUTLINE}`), "the outline to go when the mouse leaves");

    // Why: selecting a component explains its last update, and follows the next one.
    await click(row("FixtureApp"));
    await until(() => evaluate(`${PANEL}.textContent.includes("signal.set fixture.count (now 7)")`), "the write that caused the update");
    const why = await evaluate(`${PANEL}.textContent`);
    assert.match(why, /effect \S+ ran .* ago/, "the effect that ran: " + why);
    assert.match(await evaluate(`${PANEL}.querySelector("a").href`), /^vscode:\/\/file\/.*\/devtools-extension\/test\/fixture\/main\.go:\d+$/);
    await evaluate('document.getElementById("inc").click()');
    await until(() => evaluate(`${PANEL}.textContent.includes("signal.set fixture.count (now 8)")`), "the next update");

    await press("D", "KeyD", 68, 2 | 8);
    await until(() => evaluate(`getComputedStyle(${PANEL}).display === "none"`), "the overlay to hide");
    t.diagnostic("overlay ok");
  } finally {
    if (chrome) await chrome.close();
    if (server) await server.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});
