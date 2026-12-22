// Proves that `fw replay run` plays a file exported by the Recorder converter. The
// committed test/replay/counter.fwreplay.json was produced from
// test/replay/counter.recording.json by lib/recorder.js (the unit test checks that the
// export is reproducible). This test builds fw from cmd/fw and runs it on that file
// against examples/01-counter, whose ids (#inc, #count) match the recording. The testkit
// target runs natively; the browser target needs a managed session, which this test does not start.
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../../..");
const exported = path.join("devtools-extension", "test", "replay", "counter.fwreplay.json");

test("fw replay run plays a Recorder export and every step matches", { timeout: 600000 }, () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-replay-bin-"));
  try {
    const fw = path.join(dir, "fw");
    execFileSync("go", ["build", "-C", path.join(repo, "cmd", "fw"), "-o", fw, "."], { stdio: "pipe" });
    const out = execFileSync(
      fw,
      ["replay", "run", exported, "--app-factory", "counter.NewApp()",
        "--import", "github.com/monstercameron/GoWebFrameWerks/examples/01-counter", "--json"],
      { cwd: repo, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], timeout: 540000 }
    );
    const envelope = JSON.parse(out);
    assert.equal(envelope.ok, true, "envelope: " + out.slice(0, 500));
    assert.equal(envelope.data.target, "testkit");
    assert.equal(envelope.data.ok, true);
    const steps = envelope.data.steps;
    assert.deepEqual(steps.map((s) => s.kind), ["navigate", "click", "click"]);
    assert.ok(steps.every((s) => s.status === "ok"), "every step is ok: " + JSON.stringify(steps));
    // The two clicks move the counter, so the DOM hash changes between them.
    assert.notEqual(steps[1].domHash, steps[2].domHash, "the second click changed the DOM");
    assert.equal(envelope.data.finalDOMHash, steps[2].domHash);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
