// Proves that the async stacks of the framework's scheduled work include the code that
// scheduled it, in a real Chrome. The fixture's work each ends in __asyncProbe, which
// schedules a timer that throws; the uncaught exception's async stack
// (Debugger.setAsyncCallStackDepth) lists the tasks that led to it:
//   - an effect, run by a click (the click handler is the outer task);
//   - a debounced handler, whose timer was set by the click;
//   - an RPC completion, whose request was made by the click;
//   - a subscription's message callback, and an upload's progress callback and completion.
// A blocked RPC must not stop the page (its wait is outside the task).
//
// FW_ASYNC_HOOKS_OFF=1 sets window.__FW_ASYNC_STACKS=false before the app starts. The
// stack assertions must then fail, which shows the chains come from the hooks and not from
// the browser. Run it that way to check the tests are sensitive.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { buildFixture, startFixtureServer, tempDir } from "./fixture-server.mjs";
import { findChrome, launchChrome, until } from "./cdp.mjs";

const chromeBin = findChrome();
const hooksOff = process.env.FW_ASYNC_HOOKS_OFF === "1";
const skip = !chromeBin && process.env.FW_DEVTOOLS_E2E_REQUIRED !== "1" && "no Chrome (set FW_CHROME)";
const WAIT = 20000;

// openPage starts the fixture in a fresh Chrome and returns helpers. Every wait is bounded
// by until(); close() must run in a finally.
async function openPage(tmp) {
  const wasm = buildFixture(tmp);
  const server = await startFixtureServer(wasm);
  const chrome = await launchChrome(chromeBin, { profileDir: path.join(tmp, "profile") });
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
  const evaluate = (expression) => cdp.send("Runtime.evaluate", { expression, returnByValue: true }, sid).then((r) => r.result.value);
  await until(() => evaluate('Boolean(document.getElementById("inc") && window.__asyncProbe)'), "the fixture to start", WAIT);
  return {
    evaluate,
    click: (id) => evaluate(`document.getElementById("${id}").click()`),
    text: (id) => evaluate(`document.getElementById("${id}")?.textContent || ""`),
    // waitThrow resolves with the exception whose text includes needle, and its parent tasks.
    async waitThrow(needle) {
      const ex = await until(() => thrown.find((d) => d.exception && String(d.exception.description || "").includes(needle)), `the throw "${needle}"`, WAIT);
      const parents = [];
      for (let p = (ex.stackTrace || {}).parent; p; p = p.parent) parents.push(p.description || "");
      return parents;
    },
    close: async () => {
      await chrome.close();
      await server.close();
    },
  };
}

function withTmp(fn) {
  return async (t) => {
    const tmp = tempDir("fw-async-");
    try {
      await fn(t, tmp);
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  };
}

test("an effect's async stack includes the click handler that caused it", { skip, timeout: 600000 }, withTmp(async (t, tmp) => {
  const page = await openPage(tmp);
  try {
    await page.click("inc");
    const parents = await page.waitThrow("async probe 1");
    t.diagnostic("effect parents=" + JSON.stringify(parents));
    assert.ok(parents.includes("effect"), "the effect task is an async parent: " + JSON.stringify(parents));
    assert.ok(parents.includes("event:click"), "the click handler task is an async parent of the effect: " + JSON.stringify(parents));
    assert.ok(parents.indexOf("event:click") > parents.indexOf("effect"), "the click is the outer task: " + JSON.stringify(parents));

    // A panic in an effect crosses the task. Its error boundary must still catch it, and the
    // rest of the page must keep working.
    await page.click("boom");
    await until(async () => (await page.text("caught")).includes("fixture effect panic"), "the error boundary to show the effect's panic", WAIT);
    await page.click("inc");
    await until(async () => (await page.text("count")) === "2", "the counter to work after the panic", WAIT);
  } finally {
    await page.close();
  }
}));

test("a debounced timer's async stack includes the click that set the timer", { skip, timeout: 600000 }, withTmp(async (t, tmp) => {
  const page = await openPage(tmp);
  try {
    await page.click("debounce");
    const parents = await page.waitThrow("async probe debounce");
    t.diagnostic("timer parents=" + JSON.stringify(parents));
    assert.ok(parents.includes("event:click"), "the click that scheduled the timer is an async parent: " + JSON.stringify(parents));
  } finally {
    await page.close();
  }
}));

test("an RPC completion's async stack includes the request that started it", { skip, timeout: 600000 }, withTmp(async (t, tmp) => {
  const page = await openPage(tmp);
  try {
    await page.click("rpc");
    const parents = await page.waitThrow("async probe rpc");
    t.diagnostic("rpc parents=" + JSON.stringify(parents));
    assert.ok(parents.includes("rpc:awaitPromise"), "the request that started the RPC is an async parent: " + JSON.stringify(parents));
  } finally {
    await page.close();
  }
}));

test("a subscription's message callback includes the request in its async stack", { skip, timeout: 600000 }, withTmp(async (t, tmp) => {
  const page = await openPage(tmp);
  try {
    await page.click("rpc-stream");
    const parents = await page.waitThrow("async probe stream");
    t.diagnostic("stream parents=" + JSON.stringify(parents));
    assert.ok(parents.includes("rpc:awaitPromise"), "the read that delivered the message is an async parent: " + JSON.stringify(parents));
  } finally {
    await page.close();
  }
}));

test("an upload's progress callback and completion include the upload in their async stacks", { skip, timeout: 600000 }, withTmp(async (t, tmp) => {
  const page = await openPage(tmp);
  try {
    await page.click("rpc-upload");
    for (const probe of ["progress", "uploaded"]) {
      const parents = await page.waitThrow("async probe " + probe);
      t.diagnostic(probe + " parents=" + JSON.stringify(parents));
      assert.ok(parents.includes("rpc:upload"), "the upload is an async parent of " + probe + ": " + JSON.stringify(parents));
    }
  } finally {
    await page.close();
  }
}));

test("a pending RPC does not stop the page", { skip, timeout: 600000 }, withTmp(async (t, tmp) => {
  const page = await openPage(tmp);
  try {
    await page.click("rpc-slow");
    await page.click("inc");
    await until(async () => (await page.text("count")) === "1", "the counter to work while an RPC is pending", WAIT);
  } finally {
    await page.close();
  }
}));
