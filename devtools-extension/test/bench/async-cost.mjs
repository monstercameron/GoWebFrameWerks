// Measures what the async-stack hooks and the custom Performance tracks cost in headless
// Chrome. Not run in CI: it prints numbers for the docs, and it is not a pass/fail test.
//
//   gw node devtools-extension/test/bench/async-cost.mjs
//
// 1. createTask: a click loop on the fixture, with window.__FW_ASYNC_STACKS=false (hooks
//    off) and without it (hooks on). The fixture's probe is replaced by a no-op so the
//    cost is the event and effect tasks alone. Median of rounds, microseconds per click.
// 2. Custom tracks: per-call cost of the real emit path (__FW_DEVTOOLS__.traceSpan, which
//    calls console.timeStamp with track arguments AND performance.measure), and of each
//    call alone with the same arguments. Idle, and with Chrome tracing running.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { buildFixture, startFixtureServer, tempDir } from "../e2e/fixture-server.mjs";
import { findChrome, launchChrome, until } from "../e2e/cdp.mjs";

const ROUNDS = Number(process.env.ROUNDS || 5);
const CLICKS = Number(process.env.CLICKS || 2000);
const SPANS = Number(process.env.SPANS || 20000);

const median = (xs) => {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)];
};

async function openPage(cdp, url, pre) {
  const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
  const sid = (await cdp.send("Target.attachToTarget", { targetId, flatten: true })).sessionId;
  await cdp.send("Runtime.enable", {}, sid);
  await cdp.send("Page.enable", {}, sid);
  if (pre) await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: pre }, sid);
  await cdp.send("Page.navigate", { url }, sid);
  await until(() => cdp.send("Runtime.evaluate", { expression: 'Boolean(document.getElementById("inc") && window.__FW_DEVTOOLS__)', returnByValue: true }, sid).then((r) => r.result.value), "fixture start");
  await cdp.send("Runtime.evaluate", { expression: "window.__asyncProbe = function () {};" }, sid);
  return sid;
}

const evalIn = (cdp, sid, expression) =>
  cdp.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true }, sid).then((r) => {
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + " " + JSON.stringify(r.exceptionDetails.exception && r.exceptionDetails.exception.description));
    return r.result.value;
  });

const CLICK_LOOP = `(function (n) {
  var b = document.getElementById("inc"), t0 = performance.now();
  for (var i = 0; i < n; i++) b.click();
  return (performance.now() - t0) * 1000 / n;
})(${CLICKS})`;

const SPAN_LOOPS = `(function (n) {
  var out = {};
  var s = 0;
  var t0 = performance.now();
  for (var i = 0; i < n; i++) window.__FW_DEVTOOLS__.traceSpan("Bench", "span", 0.1, "");
  out.realTraceSpan = (performance.now() - t0) * 1000 / n;
  performance.clearMeasures();
  var meta = { color: "primary", tooltipText: "span", dataType: "track-entry", track: "Bench", trackGroup: "GoWebFrameWerks", properties: [["track", "Bench"], ["durationMs", "0.100"]] };
  t0 = performance.now();
  for (i = 0; i < n; i++) console.timeStamp("span", s, s + 0.1, "Bench", "GoWebFrameWerks", "primary");
  out.timeStampOnly = (performance.now() - t0) * 1000 / n;
  performance.clearMeasures();
  t0 = performance.now();
  for (i = 0; i < n; i++) performance.measure("span", { start: s, end: s + 0.1, detail: { devtools: meta } });
  out.measureOnly = (performance.now() - t0) * 1000 / n;
  performance.clearMeasures();
  return out;
})(${SPANS})`;

async function main() {
  const bin = findChrome();
  if (!bin) throw new Error("no Chrome: set FW_CHROME");
  const tmp = tempDir("fw-async-cost-");
  const wasm = buildFixture(tmp);
  const server = await startFixtureServer(wasm);
  const chrome = await launchChrome(bin, { profileDir: path.join(tmp, "profile") });
  const cdp = chrome.cdp;
  try {
    const on = await openPage(cdp, server.url, "");
    const off = await openPage(cdp, server.url, "window.__FW_ASYNC_STACKS = false;");
    const clicks = { on: [], off: [] };
    // Warm up both pages, then alternate rounds so drift affects both equally.
    for (const sid of [on, off]) await evalIn(cdp, sid, CLICK_LOOP);
    for (let r = 0; r < ROUNDS; r++) {
      clicks.on.push(await evalIn(cdp, on, CLICK_LOOP));
      clicks.off.push(await evalIn(cdp, off, CLICK_LOOP));
    }
    const spans = { idle: [], tracing: [] };
    const runSpans = async (bucket) => {
      for (let r = 0; r < ROUNDS; r++) spans[bucket].push(await evalIn(cdp, on, SPAN_LOOPS));
    };
    await runSpans("idle");
    await cdp.send("Tracing.start", { categories: "devtools.timeline,disabled-by-default-devtools.timeline", transferMode: "ReportEvents" });
    await runSpans("tracing");
    await cdp.send("Tracing.end").catch(() => {});
    const pick = (rows, k) => median(rows.map((x) => x[k]));
    const report = {
      rounds: ROUNDS,
      clicksPerRound: CLICKS,
      spansPerRound: SPANS,
      createTaskUsPerClick: { hooksOn: median(clicks.on), hooksOff: median(clicks.off), rounds_on: clicks.on.map((x) => +x.toFixed(2)), rounds_off: clicks.off.map((x) => +x.toFixed(2)) },
      spanUsPerCall: {
        idle: { realTraceSpan: pick(spans.idle, "realTraceSpan"), timeStampOnly: pick(spans.idle, "timeStampOnly"), measureOnly: pick(spans.idle, "measureOnly") },
        tracing: { realTraceSpan: pick(spans.tracing, "realTraceSpan"), timeStampOnly: pick(spans.tracing, "timeStampOnly"), measureOnly: pick(spans.tracing, "measureOnly") }
      }
    };
    for (const k of Object.keys(report.spanUsPerCall)) {
      for (const m of Object.keys(report.spanUsPerCall[k])) report.spanUsPerCall[k][m] = +report.spanUsPerCall[k][m].toFixed(3);
    }
    report.createTaskUsPerClick.hooksOn = +report.createTaskUsPerClick.hooksOn.toFixed(2);
    report.createTaskUsPerClick.hooksOff = +report.createTaskUsPerClick.hooksOff.toFixed(2);
    console.log(JSON.stringify(report, null, 2));
  } finally {
    await chrome.close();
    await server.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
