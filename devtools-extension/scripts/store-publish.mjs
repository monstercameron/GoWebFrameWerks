// Uploads a packed extension to the Chrome Web Store and submits it for review, with the
// Chrome Web Store API v2 (https://developer.chrome.com/docs/webstore/using-api). It uses
// only Node built-ins. The release workflow runs it; see docs/devtools-extension-store.md.
//
//   node scripts/store-publish.mjs path/to/extension.zip
//
// The settings come from the environment. When any is missing the script says which,
// uploads nothing and exits 0. It never prints a setting's value or an access token.
import fs from "node:fs";
import { pathToFileURL } from "node:url";

export const SETTINGS = ["CWS_PUBLISHER_ID", "CWS_ITEM_ID", "CWS_CLIENT_ID", "CWS_CLIENT_SECRET", "CWS_REFRESH_TOKEN"];

const TOKEN_URL = "https://oauth2.googleapis.com/token";
const API = "https://chromewebstore.googleapis.com";
const REQUEST_TIMEOUT_MS = 120000;
const POLL_MS = 5000;
const MAX_POLLS = 60;

// missingSettings returns the names of the settings that are not set.
export function missingSettings(env) {
  return SETTINGS.filter((name) => !(env[name] || "").trim());
}

// publish uploads zip and submits it for review. It returns the state of the submission.
// request and wait replace fetch and the poll delay in tests.
export async function publish({ env, zip, log = console.log, request = fetch, wait = sleep }) {
  const cfg = Object.fromEntries(SETTINGS.map((name) => [name, env[name].trim()]));
  const secrets = Object.values(cfg);
  // clean removes every setting and token from text that came from a server.
  const clean = (text) => secrets.reduce((s, secret) => s.split(secret).join("***"), String(text)).replace(/\s+/g, " ").slice(0, 500);

  async function call(what, url, init) {
    let res;
    let text;
    try {
      res = await request(url, { ...init, redirect: "error", signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS) });
      text = await res.text();
    } catch (err) {
      throw new Error(what + " failed: " + clean((err && err.message) || err));
    }
    let body = {};
    try {
      body = JSON.parse(text);
    } catch {
      // The status below says what went wrong.
    }
    if (!res.ok) {
      const error = body.error || {};
      const reason = typeof error === "string" ? error + " " + (body.error_description || "") : error.message || "";
      throw new Error(what + " failed: HTTP " + res.status + " " + clean(reason));
    }
    return body;
  }

  const token = await call("Getting an access token", TOKEN_URL, {
    method: "POST",
    body: new URLSearchParams({
      client_id: cfg.CWS_CLIENT_ID,
      client_secret: cfg.CWS_CLIENT_SECRET,
      refresh_token: cfg.CWS_REFRESH_TOKEN,
      grant_type: "refresh_token"
    })
  });
  if (typeof token.access_token !== "string" || !token.access_token) throw new Error("Getting an access token failed: the reply has no token");
  secrets.push(token.access_token);
  const headers = { Authorization: "Bearer " + token.access_token };
  const item = "v2/publishers/" + encodeURIComponent(cfg.CWS_PUBLISHER_ID) + "/items/" + encodeURIComponent(cfg.CWS_ITEM_ID);

  const uploaded = await call("The upload", API + "/upload/" + item + ":upload", { method: "POST", headers, body: zip });
  let state = uploaded.uploadState;
  // The API's enum says IN_PROGRESS and its upload page says UPLOAD_IN_PROGRESS.
  for (let polls = 0; state === "IN_PROGRESS" || state === "UPLOAD_IN_PROGRESS"; polls++) {
    if (polls >= MAX_POLLS) throw new Error("The upload is still being processed. Submit it in the Developer Dashboard.");
    await wait(POLL_MS);
    state = (await call("Reading the upload status", API + "/" + item + ":fetchStatus", { headers })).lastAsyncUploadState;
  }
  if (state !== "SUCCEEDED") throw new Error("The upload ended in state " + clean(state));
  log("Uploaded" + (uploaded.crxVersion ? " version " + clean(uploaded.crxVersion) : "") + ".");

  const submitted = await call("The submission for review", API + "/" + item + ":publish", { method: "POST", headers });
  for (const w of (submitted.warningInfo && submitted.warningInfo.warnings) || []) log("Store warning: " + clean(w.reason) + ": " + clean(w.description));
  log("Submitted for review. State: " + clean(submitted.state));
  return submitted.state;
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function main() {
  const missing = missingSettings(process.env);
  if (missing.length) {
    console.log("Chrome Web Store: skipped. Not set: " + missing.join(", "));
    return;
  }
  const file = process.argv[2];
  if (!file) throw new Error("usage: node scripts/store-publish.mjs extension.zip");
  await publish({ env: process.env, zip: fs.readFileSync(file) });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch((err) => {
    console.error("Chrome Web Store: " + err.message);
    process.exitCode = 1;
  });
}
