// Runs the extension inside Chrome's real DevTools. Nothing is mocked: Chrome creates the
// panel, and chrome.devtools is its own. It covers what panel.e2e.test.mjs has to stub:
// inspectedWindow.eval, the Elements selection in both directions, and the Recorder plugin.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { buildFixture, startFixtureServer, tempDir } from "./fixture-server.mjs";
import { findChrome, launchChrome, until } from "./cdp.mjs";
import { PANEL_TITLE, attach, devtoolsProfile, isShown, openPanel, showTab } from "./devtools-window.mjs";
import { readRuntime } from "../../scripts/shared.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const chromeBin = findChrome();
const required = process.env.FW_DEVTOOLS_E2E_REQUIRED === "1";

test("the panel works inside Chrome's own DevTools", { skip: !chromeBin && !required && "no Chrome (set FW_CHROME)", timeout: 300000 }, async (t) => {
  assert.ok(chromeBin, "no Chrome found: set FW_CHROME");
  const tmp = tempDir("fw-real-devtools-");
  let server, chrome;
  try {
    server = await startFixtureServer(buildFixture(tmp));
    const ext = path.join(tmp, "extension");
    for (const f of readRuntime()) {
      fs.mkdirSync(path.dirname(path.join(ext, f.rel)), { recursive: true });
      fs.writeFileSync(path.join(ext, f.rel), f.data);
    }
    chrome = await launchChrome(chromeBin, { profileDir: devtoolsProfile(path.join(tmp, "profile")) });
    const cdp = chrome.cdp;
    const { id } = await cdp.send("Extensions.loadUnpacked", { path: ext });
    const { targetId } = await cdp.send("Target.createTarget", { url: server.url });
    const page = await attach(cdp, targetId);
    await until(() => page.evaluate('Boolean(window.__FW_DEVTOOLS__ && document.getElementById("count"))'), "the fixture to start");

    const { frontend, panel } = await openPanel(cdp, targetId, id);
    const heading = 'document.querySelector("#detail h2")?.textContent';
    const select = (text) => panel.evaluate(`Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.includes(${JSON.stringify(text)})).click()`);
    // inspected runs in the page through chrome.devtools, where $0 is the Elements selection.
    const inspected = (expression) => panel.evaluate(`new Promise((done) => chrome.devtools.inspectedWindow.eval(${JSON.stringify(expression)}, done))`);

    await until(() => panel.evaluate('document.querySelectorAll("#tree [data-owner]").length >= 5'), "the component tree");

    await t.test("a component can be read in the panel and then shown in Elements", async () => {
      // The outline in the page follows the pointer over the tree.
      const outline = 'document.querySelector("[data-fw-devtools-overlay]")';
      const hover = (type) => panel.evaluate(`Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.includes("key 42")).dispatchEvent(new MouseEvent(${JSON.stringify(type)})), true`);
      await hover("mouseenter");
      await until(() => page.evaluate(`Boolean(${outline})`), "the outline in the page");
      await hover("mouseleave");
      await until(() => page.evaluate(`!${outline}`), "the outline to go");

      await select("key 42");
      await until(() => panel.evaluate(`${heading} === "CartRow"`), "the CartRow details");
      assert.equal(await isShown(frontend, PANEL_TITLE), true, "selecting a component keeps the panel in view");
      await panel.evaluate('document.getElementById("reveal").click()');
      await until(() => inspected("$0 && $0.textContent").then((v) => v === "pears"), "$0 to be the key 42 row");
      await until(() => isShown(frontend, "Elements"), "DevTools to switch to Elements");
      await showTab(frontend, PANEL_TITLE);
    });

    await t.test("a double click on a component shows its element in Elements", async () => {
      const p = await panel.evaluate(`(function () {
        var r = Array.from(document.querySelectorAll("#tree button")).find((b) => b.textContent.includes("key 43")).getBoundingClientRect();
        return { x: r.x + 20, y: r.y + r.height / 2 };
      })()`);
      for (const clickCount of [1, 2]) {
        for (const type of ["mousePressed", "mouseReleased"]) {
          await cdp.send("Input.dispatchMouseEvent", { type, ...p, button: "left", clickCount }, panel.sessionId);
        }
      }
      await until(() => inspected("$0 && $0.textContent").then((v) => v === "plums"), "$0 to be the key 43 row");
      await until(() => isShown(frontend, "Elements"), "DevTools to switch to Elements");
      await showTab(frontend, PANEL_TITLE);
    });

    await t.test("selecting an element in Elements selects its component", async () => {
      // inspect() selects the node in Elements, and DevTools then tells the panel.
      await inspected('inspect(document.getElementById("count")), true');
      await until(() => panel.evaluate(`${heading} === "FixtureApp"`), "FixtureApp to be selected");
    });

    await t.test("a signal edit updates the page", async () => {
      await panel.evaluate(`(function () {
        document.querySelector('[data-tab="signals"]').click();
      })()`);
      const row = 'Array.from(document.querySelectorAll("#signal-rows tr")).find((r) => r.querySelector("code").textContent === "fixture.count")';
      await until(() => panel.evaluate(`Boolean(${row})`), "the signal row");
      await panel.evaluate(`(function () { var r = ${row}; r.querySelector("input").value = "7"; r.querySelector("button").click(); })()`);
      await until(() => page.evaluate('document.getElementById("count").textContent === "7"'), "the page count to become 7");
    });

    await t.test("the Recorder plugin exports a replay file", async (st) => {
      // This part reads DevTools' own list of Recorder plugins, a module that a Chrome
      // release may move. The panel tests above do not depend on it.
      const loaded = await frontend.evaluate(`import("./models/extensions/extensions.js").then((m) => typeof m.RecorderPluginManager?.RecorderPluginManager?.instance === "function", () => false)`);
      if (!loaded) return st.skip("this Chrome has no DevTools module with the Recorder plugin list");
      const recording = JSON.parse(fs.readFileSync(path.join(here, "../replay/counter.recording.json"), "utf8"));
      const out = await until(() => frontend.evaluate(`(async function () {
        const m = await import("./models/extensions/extensions.js");
        const p = m.RecorderPluginManager.RecorderPluginManager.instance().plugins().find((x) => x.getName() === "GoWebFrameWerks replay");
        return p ? JSON.stringify({ capabilities: p.getCapabilities(), type: p.getMediaType(), text: await p.stringify(${JSON.stringify(recording)}) }) : "";
      })()`), "the Recorder plugin");
      const plugin = JSON.parse(out);
      assert.deepEqual(plugin.capabilities, ["export"], "the plugin offers export and no replay");
      assert.equal(plugin.type, "application/vnd.gowebframewerks.fwreplay+json");
      // replay-run.e2e.test.mjs plays this same file with fw replay run.
      assert.equal(plugin.text, fs.readFileSync(path.join(here, "../replay/counter.fwreplay.json"), "utf8"));
    });
  } finally {
    if (chrome) await chrome.close();
    if (server) await server.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});
