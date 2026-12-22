// Tests the Chrome Web Store upload against a stubbed fetch. Nothing reaches the network.
import { describe, test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { SETTINGS, missingSettings, publish } from "../../scripts/store-publish.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, "../../..");
const script = path.join(repo, "devtools-extension", "scripts", "store-publish.mjs");
const env = {
  CWS_PUBLISHER_ID: "publisher-1",
  CWS_ITEM_ID: "abcdefghijklmnopabcdefghijklmnop",
  CWS_CLIENT_ID: "client-id-value",
  CWS_CLIENT_SECRET: "client-secret-value",
  CWS_REFRESH_TOKEN: "refresh-token-value"
};
const TOKEN = "access-token-value";
const zip = Buffer.from("zip bytes");

// run publishes with one canned [status, body] reply per request, in order.
async function run(replies) {
  const calls = [];
  const logs = [];
  let waits = 0;
  const result = await publish({
    env,
    zip,
    log: (line) => logs.push(line),
    wait: async () => void waits++,
    request: async (url, init) => {
      calls.push({ url, method: init.method || "GET", headers: init.headers || {}, body: init.body });
      const reply = replies[calls.length - 1];
      if (reply instanceof Error) throw reply;
      assert.ok(reply, "unexpected request " + url);
      return new Response(typeof reply[1] === "string" ? reply[1] : JSON.stringify(reply[1]), { status: reply[0] });
    }
  }).then((state) => ({ state }), (error) => ({ error }));
  return { ...result, calls, logs, waits };
}

const gotToken = [200, { access_token: TOKEN, expires_in: 3600 }];
const ITEM = "publishers/publisher-1/items/abcdefghijklmnopabcdefghijklmnop";

describe("store-publish", () => {
  test("uploads the zip and submits it with the v2 API", async () => {
    const r = await run([gotToken, [200, { uploadState: "SUCCEEDED", crxVersion: "1.21.0" }], [200, { state: "PENDING_REVIEW" }]]);
    assert.equal(r.error, undefined);
    assert.equal(r.state, "PENDING_REVIEW");
    assert.deepEqual(r.calls.map((c) => c.method + " " + c.url), [
      "POST https://oauth2.googleapis.com/token",
      "POST https://chromewebstore.googleapis.com/upload/v2/" + ITEM + ":upload",
      "POST https://chromewebstore.googleapis.com/v2/" + ITEM + ":publish"
    ]);
    assert.equal(r.calls[0].body.get("grant_type"), "refresh_token");
    assert.equal(r.calls[0].body.get("refresh_token"), env.CWS_REFRESH_TOKEN);
    assert.equal(r.calls[1].body, zip);
    assert.equal(r.calls[1].headers.Authorization, "Bearer " + TOKEN);
  });

  test("waits for an upload that is still being processed", async () => {
    for (const pending of ["IN_PROGRESS", "UPLOAD_IN_PROGRESS"]) {
      const r = await run([gotToken, [200, { uploadState: pending }], [200, { lastAsyncUploadState: pending }], [200, { lastAsyncUploadState: "SUCCEEDED" }], [200, { state: "PENDING_REVIEW" }]]);
      assert.equal(r.error, undefined);
      assert.equal(r.waits, 2);
      assert.equal(r.calls[2].method + " " + r.calls[2].url, "GET https://chromewebstore.googleapis.com/v2/" + ITEM + ":fetchStatus");
    }
  });

  test("a failed upload is not submitted", async () => {
    for (const reply of [[200, { uploadState: "FAILED" }], [200, {}], [400, { error: { message: "bad version" } }]]) {
      const r = await run([gotToken, reply]);
      assert.match(r.error.message, /upload/);
      assert.equal(r.calls.length, 2);
    }
  });

  test("no setting or token reaches a log line or an error", async () => {
    const all = [...Object.values(env), TOKEN];
    const echo = all.join(" ");
    const runs = [
      [[400, { error: "invalid_grant", error_description: Object.values(env).join(" ") }]],
      [gotToken, [403, { error: { message: echo } }]],
      [gotToken, new Error(echo)],
      [gotToken, [200, { uploadState: echo }]],
      [gotToken, [500, echo]],
      [gotToken, [200, { uploadState: "SUCCEEDED", crxVersion: echo }], [200, { state: echo, warningInfo: { warnings: [{ reason: echo, description: echo }] } }]]
    ];
    for (const replies of runs) {
      const r = await run(replies);
      const shown = r.logs.join("\n") + ((r.error && r.error.message) || "");
      assert.notEqual(shown, "");
      for (const secret of all) assert.ok(!shown.includes(secret), "shown: " + shown);
    }
  });

  test("without its settings the script skips, exits 0 and names what is missing", () => {
    assert.deepEqual(missingSettings(env), []);
    assert.deepEqual(missingSettings({ ...env, CWS_REFRESH_TOKEN: " " }), ["CWS_REFRESH_TOKEN"]);
    const bare = { ...process.env };
    for (const name of SETTINGS) delete bare[name];
    const out = execFileSync(process.execPath, [script, "missing.zip"], { env: { ...bare, CWS_ITEM_ID: env.CWS_ITEM_ID }, encoding: "utf8" });
    assert.match(out, /skipped\. Not set: CWS_PUBLISHER_ID, CWS_CLIENT_ID/);
    assert.ok(!out.includes(env.CWS_ITEM_ID));
  });
});

// The workflow is text here: the repository has no YAML parser for Node.
describe("release workflow", () => {
  const yml = fs.readFileSync(path.join(repo, ".github", "workflows", "release.yml"), "utf8").replace(/\r\n/g, "\n");
  const job = yml.slice(yml.indexOf("\n  chrome-web-store:"));

  test("the store job cannot fail a release", () => {
    assert.ok(yml.includes("\n  chrome-web-store:"), "the job exists and is the last one");
    assert.match(job, /\n    needs:\n      - release\n/);
    assert.match(job, /\n    continue-on-error: true\n/);
    assert.ok(!/needs:[^\n]*(\n\s+- [^\n]*)*chrome-web-store/.test(yml), "no job waits for it");
  });

  test("only the store job sees the secrets, and every setting is passed", () => {
    assert.ok(!yml.slice(0, yml.length - job.length).includes("secrets.CWS_"));
    for (const name of SETTINGS) assert.ok(job.includes(`${name}: \${{ secrets.${name} }}`), name);
    assert.match(job, /\n    permissions:\n      contents: read\n/);
  });

  test("actions are pinned by commit", () => {
    for (const [, ref] of yml.matchAll(/uses: ([^\s]+)/g)) assert.match(ref, /@[0-9a-f]{40}$/);
  });
});
