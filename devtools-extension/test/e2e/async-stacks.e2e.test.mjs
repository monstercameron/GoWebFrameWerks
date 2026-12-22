// Proves that an effect's async stack includes the event handler that caused it.
// The fixture's click handler sets a signal; an rx.Effect runs inside the same task and
// calls __asyncProbe, which schedules a timer that throws. The uncaught exception's async
// stack (Debugger.setAsyncCallStackDepth) must have the effect task as a parent and the
// event task as the parent of that, labelled by name.
//
// FW_ASYNC_HOOKS_OFF=1 sets window.__FW_ASYNC_STACKS=false before the app starts. The same
// assertions must then fail, which shows the chain comes from the hooks and not from the
// browser. Run it that way to check the test is sensitive.
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { buildFixture, startFixtureServer, tempDir } from "./fixture-server.mjs";
import { findChrome, launchChrome, until } from "./cdp.mjs";

const chromeBin = findChrome();
const hooksOff = process.env.FW_ASYNC_HOOKS_OFF === "1";

test("an effect's async stack includes the click handler that caused it", { skip: !chromeBin && "no Chrome (set FW_CHROME)", timeout: 600000 }, async (t) => {
  const tmp = tempDir("fw-async-");
  let chrome, server;
  try {
    const wasm = buildFixture(tmp);
    server = await startFixtureServer(wasm);
    chrome = await launchChrome(chromeBin, { profileDir: path.join(tmp, "profile") });
    const cdp = chrome.cdp;
    const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
    const sid = (await cdp.send("Target.attachToTarget", { targetId, flatten: true })).sessionId;
    await cdp.send("Runtime.enable", {}, sid);
    await cdp.send("Debugger.enable", {}, sid);
    await cdp.send("Debugger.setAsyncCallStackDepth", { maxDepth: 32 }, sid);
    if (hooksOff) {
      await cdp.send("Page.enable", {}, sid);
      await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: "window.__FW_ASYNC_STACKS = false;" }, sid);
    }
    const thrown = [];
    cdp.on(sid, "Runtime.exceptionThrown", (ev) => thrown.push(ev.exceptionDetails));
    await cdp.send("Page.navigate", { url: server.url }, sid);
    await until(() => cdp.send("Runtime.evaluate", { expression: 'Boolean(document.getElementById("inc") && window.__asyncProbe)', returnByValue: true }, sid).then((r) => r.result.value), "the fixture to start");

    // The click is a real DOM click: the handler runs in the event task, and the effect it
    // triggers runs in a nested effect task.
    await cdp.send("Runtime.evaluate", { expression: 'document.getElementById("inc").click()' }, sid);
    const ex = await until(() => thrown.find((d) => d.exception && String(d.exception.description || "").includes("async probe")), "the timer's exception", 20000);
    const trace = ex.stackTrace || {};
    const parents = [];
    for (let p = trace.parent; p; p = p.parent) parents.push(p.description || "");
    t.diagnostic("probe stack: top=" + (trace.callFrames || [])[0]?.functionName + " async parents=" + JSON.stringify(parents));
    assert.ok(parents.includes("effect"), "the effect task is an async parent: " + JSON.stringify(parents));
    assert.ok(parents.includes("event:click"), "the click handler task is an async parent of the effect: " + JSON.stringify(parents));
    assert.ok(parents.indexOf("event:click") > parents.indexOf("effect"), "the click is the outer task: " + JSON.stringify(parents));

    // A panic in an effect crosses the task. Its error boundary must still catch it, and the
    // rest of the page must keep working.
    const evaluate = (expression) => cdp.send("Runtime.evaluate", { expression, returnByValue: true }, sid).then((r) => r.result.value);
    const text = (id) => evaluate(`document.getElementById("${id}")?.textContent || ""`);
    await evaluate('document.getElementById("boom").click()');
    await until(async () => (await text("caught")).includes("fixture effect panic"), "the error boundary to show the effect's panic", 20000);
    await evaluate('document.getElementById("inc").click()');
    await until(async () => (await text("count")) === "2", "the counter to work after the panic", 20000);
  } finally {
    if (chrome) await chrome.close();
    if (server) await server.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});
