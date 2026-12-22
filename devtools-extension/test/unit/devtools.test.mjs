// devtools.js runs at import time and calls the chrome.devtools APIs, so this test loads it
// with a stubbed `chrome` global and records what it registers.
import { test, before, after, describe } from "node:test";
import assert from "node:assert/strict";
import { REPLAY_MEDIA_TYPE, stringifyRecording } from "../../lib/recorder.js";

const recording = {
  title: "counter",
  steps: [
    { type: "navigate", url: "http://h/" },
    { type: "click", selectors: [["#inc"]] },
    { type: "keyDown", key: "a", selectors: [["#inc"]] }
  ]
};

let calls;
before(async () => {
  calls = { panels: [], plugins: [] };
  globalThis.chrome = {
    devtools: {
      panels: { create: (...args) => calls.panels.push(args) },
      recorder: {
        registerRecorderExtensionPlugin: (plugin, name, mediaType) => calls.plugins.push({ plugin, name, mediaType })
      }
    }
  };
  await import("../../devtools.js");
});

after(() => {
  delete globalThis.chrome;
});

describe("devtools.js registration", () => {
  test("creates the GoWebFrameWerks panel on panel.html", () => {
    assert.deepEqual(calls.panels, [["GoWebFrameWerks", "", "panel.html"]]);
  });

  test("registers one Recorder plugin with (plugin, name, mediaType) in that order", () => {
    assert.equal(calls.plugins.length, 1);
    const [reg] = calls.plugins;
    assert.equal(typeof reg.plugin, "object");
    assert.equal(reg.name, "GoWebFrameWerks replay");
    assert.equal(reg.mediaType, REPLAY_MEDIA_TYPE);
    assert.equal(REPLAY_MEDIA_TYPE, "application/vnd.gowebframewerks.fwreplay+json");
  });

  test("defines stringify and stringifyStep only, so Chrome offers no Replay button", () => {
    const { plugin } = calls.plugins[0];
    assert.deepEqual(Object.keys(plugin).sort(), ["stringify", "stringifyStep"]);
    assert.equal("replay" in plugin, false);
    assert.equal("stringifySection" in plugin, false);
  });

  test("stringify resolves to the .fwreplay.json text of the recording", async () => {
    const text = await calls.plugins[0].plugin.stringify(recording);
    assert.equal(text, stringifyRecording(recording));
    const session = JSON.parse(text);
    assert.equal(session.formatVersion, 1);
    assert.deepEqual(session.steps.map((s) => s.kind), ["navigate", "click"]);
  });

  test("stringifyStep resolves to the converted step as JSON, and to empty text for an unsupported step", async () => {
    const { plugin } = calls.plugins[0];
    const click = JSON.parse(await plugin.stringifyStep({ type: "click", selectors: [["#inc"]] }));
    assert.deepEqual(click, { seq: 1, offsetMs: 0, kind: "click", selector: "#inc" });
    assert.equal(await plugin.stringifyStep({ type: "keyDown", selectors: [["#inc"]] }), "");
  });
});
