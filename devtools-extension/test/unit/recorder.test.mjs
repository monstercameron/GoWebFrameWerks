import { test, describe } from "node:test";
import assert from "node:assert/strict";
import { convertRecording, cssSelector, pathOf, stringifyRecording, REPLAY_FORMAT_VERSION } from "../../lib/recorder.js";

const recording = {
  title: "cart",
  steps: [
    { type: "setViewport", width: 800, height: 600 },
    { type: "navigate", url: "http://127.0.0.1:8080/shop?x=1#top" },
    { type: "click", selectors: [["aria/Add[role=\"button\"]"], ["#add"], ["xpath//*[@id=\"add\"]"]], target: "main" },
    { type: "change", value: "3", selectors: [["input[name=\"qty\"]"]] },
    { type: "submit", selectors: [["form.cart"]] },
    { type: "keyDown", key: "Enter", selectors: [["#qty"]] },
    { type: "click", selectors: [["aria/Only"]] }
  ]
};

describe("convertRecording", () => {
  test("converts navigate, click, change and submit into replay steps", () => {
    const { session, skipped } = convertRecording(recording);
    assert.equal(session.formatVersion, REPLAY_FORMAT_VERSION);
    assert.equal(session.initialURL, "/shop?x=1#top");
    assert.deepEqual(session.steps.map((s) => s.kind), ["navigate", "click", "input", "submit"]);
    assert.equal(session.steps[1].selector, "#add");
    assert.equal(session.steps[2].value, "3");
    assert.equal(session.steps[2].selector, 'input[name="qty"]');
    assert.equal(session.steps[3].selector, "form.cart");
    assert.deepEqual(session.steps.map((s) => s.seq), [1, 2, 3, 4]);
    assert.equal(skipped.length, 3);
  });

  test("steps that cannot be replayed are listed with a reason, not guessed", () => {
    const { skipped } = convertRecording(recording);
    assert.deepEqual(skipped.map((s) => s.type), ["setViewport", "keyDown", "click"]);
    assert.equal(skipped[0].reason, "no replay form for setViewport");
    assert.equal(skipped[2].reason, "no CSS selector candidate");
  });

  test("a navigate step with an unparseable URL and no leading slash is skipped", () => {
    const { session, skipped } = convertRecording({ steps: [{ type: "navigate", url: "nope" }] });
    assert.equal(session.steps.length, 0);
    assert.equal(skipped[0].reason, "navigate has no same-origin path");
    assert.equal(session.initialURL, "/");
  });

  test("the first navigate sets initialURL and later navigates stay steps", () => {
    const { session } = convertRecording({
      steps: [
        { type: "navigate", url: "https://a.test/one" },
        { type: "navigate", url: "https://a.test/two" }
      ]
    });
    assert.equal(session.initialURL, "/one");
    assert.equal(session.steps[1].target, "/two");
  });

  test("an empty or missing recording converts to an empty session", () => {
    assert.deepEqual(convertRecording({}).session.steps, []);
    assert.equal(convertRecording(undefined).session.initialURL, "/");
  });

  test("a non-array steps field is treated as empty", () => {
    assert.deepEqual(convertRecording({ steps: "click" }).session.steps, []);
  });

  test("step fields use replay.Step names and only the fields that kind needs", () => {
    const { session } = convertRecording(recording);
    assert.deepEqual(Object.keys(session.steps[0]).sort(), ["kind", "offsetMs", "seq", "target"]);
    assert.deepEqual(Object.keys(session.steps[1]).sort(), ["kind", "offsetMs", "selector", "seq"]);
    assert.deepEqual(Object.keys(session.steps[2]).sort(), ["kind", "offsetMs", "selector", "seq", "value"]);
  });
});

describe("cssSelector", () => {
  test("picks the first candidate that is plain CSS", () => {
    assert.equal(cssSelector([["aria/Go"], ["#go"]]), "#go");
  });
  test("skips every strategy prefix the driver cannot run", () => {
    assert.equal(cssSelector([["aria/x"], ["text/x"], ["xpath//a"], ["pierce/a"]]), "");
  });
  test("accepts a bare string candidate and rejects control characters", () => {
    assert.equal(cssSelector(["#a"]), "#a");
    assert.equal(cssSelector([["#a\u0001"]]), "");
  });
  test("an overlong candidate is ignored", () => {
    assert.equal(cssSelector([["#" + "a".repeat(600)]]), "");
  });
  test("a non-array gives no selector", () => {
    assert.equal(cssSelector(undefined), "");
  });
});

describe("pathOf", () => {
  test("keeps path, query and hash of an absolute URL", () => {
    assert.equal(pathOf("http://h/a/b?c#d"), "/a/b?c#d");
  });
  test("keeps a relative path and rejects anything else", () => {
    assert.equal(pathOf("/rel"), "/rel");
    assert.equal(pathOf("rel"), "");
    assert.equal(pathOf(""), "");
    assert.equal(pathOf(42), "");
  });
});

describe("stringifyRecording", () => {
  test("produces parseable JSON with a trailing newline that the replay format accepts", () => {
    const text = stringifyRecording(recording);
    const parsed = JSON.parse(text);
    assert.equal(parsed.formatVersion, 1);
    assert.ok(text.endsWith("\n"));
  });
});

describe("committed export", () => {
  test("test/replay/counter.fwreplay.json is reproduced exactly from its recording", async () => {
    const fs = await import("node:fs");
    const path = await import("node:path");
    const { fileURLToPath } = await import("node:url");
    const dir = path.join(path.dirname(fileURLToPath(import.meta.url)), "..", "replay");
    const rec = JSON.parse(fs.readFileSync(path.join(dir, "counter.recording.json"), "utf8"));
    const want = fs.readFileSync(path.join(dir, "counter.fwreplay.json"), "utf8");
    assert.equal(stringifyRecording(rec), want);
  });
});
