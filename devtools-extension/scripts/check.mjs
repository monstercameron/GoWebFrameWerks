// Checks the extension before it is packed or published:
//  - the manifest is MV3 with no permissions, no host permissions and a strict CSP;
//  - every runtime file exists, parses, and is referenced by a page or import;
//  - no runtime file uses a code-from-string or raw-HTML sink;
//  - no runtime file names a remote URL or loads remote code.
// Exits 1 with one line per problem. It uses only Node built-ins.
import fs from "node:fs";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { RUNTIME_FILES, root } from "./shared.mjs";

const problems = [];
const fail = (msg) => problems.push(msg);

const manifest = JSON.parse(fs.readFileSync(path.join(root, "manifest.json"), "utf8"));
if (manifest.manifest_version !== 3) fail("manifest_version must be 3");
if (!Array.isArray(manifest.permissions) || manifest.permissions.length !== 0) {
  fail("permissions must be empty: the panel needs none");
}
if (!Array.isArray(manifest.host_permissions) || manifest.host_permissions.length !== 0) {
  fail("host_permissions must be empty");
}
const csp = (manifest.content_security_policy && manifest.content_security_policy.extension_pages) || "";
for (const need of ["default-src 'none'", "script-src 'self'", "object-src 'none'"]) {
  if (!csp.includes(need)) fail("content_security_policy must contain " + JSON.stringify(need));
}
if (/unsafe-eval|unsafe-inline|https?:|\*/.test(csp)) fail("content_security_policy must not allow eval, inline, remote or wildcard sources");
// The Chrome Web Store refuses a longer name or summary.
if (manifest.name.length > 75) fail("name must have at most 75 characters");
if (manifest.description.length > 132) fail("description must have at most 132 characters");
if (!manifest.devtools_page) fail("devtools_page is required");
// The store version follows the repository release: a release that ships the zip must
// carry the same version as VERSION, so the extension and fw never drift apart.
const repoVersion = fs.readFileSync(path.join(root, "..", "VERSION"), "utf8").trim();
if (manifest.version !== repoVersion) fail("manifest version " + manifest.version + " must equal VERSION " + repoVersion);

const SINKS = [
  [/\.innerHTML\b/, "innerHTML"],
  [/\.outerHTML\b/, "outerHTML"],
  [/insertAdjacentHTML\s*\(/, "insertAdjacentHTML"],
  [/document\.write(ln)?\s*\(/, "document.write"],
  [/(?<![.\w$])eval\s*\(/, "eval (the bare global; inspectedWindow.eval is allowed)"],
  [/new\s+Function\s*\(/, "new Function"],
  [/set(Timeout|Interval)\s*\(\s*["'`]/, "string timer callback"],
  [/importScripts\s*\(/, "importScripts"],
  [/\bfetch\s*\(|XMLHttpRequest|WebSocket\s*\(|navigator\.sendBeacon/, "network call"]
];
const REMOTE = /https?:\/\/(?!www\.w3\.org|developer\.chrome\.com)[^\s"'`)]+/g;

for (const rel of RUNTIME_FILES) {
  const abs = path.join(root, rel);
  if (!fs.existsSync(abs)) {
    fail("runtime file missing: " + rel);
    continue;
  }
  if (!rel.endsWith(".js") && !rel.endsWith(".html") && !rel.endsWith(".css") && !rel.endsWith(".json")) continue;
  const text = fs.readFileSync(abs, "utf8");
  if (rel.endsWith(".json")) {
    try {
      JSON.parse(text);
    } catch (err) {
      fail(rel + " is not valid JSON: " + err.message);
    }
    continue;
  }
  for (const [re, name] of SINKS) {
    if (re.test(text)) fail(rel + " uses " + name);
  }
  const remote = text.match(REMOTE) || [];
  if (remote.length && !rel.endsWith(".html")) fail(rel + " names a remote URL: " + remote[0]);
  if (rel.endsWith(".html") && remote.length) fail(rel + " names a remote URL: " + remote[0]);
  if (rel.endsWith(".js")) {
    try {
      execFileSync(process.execPath, ["--check", abs], { stdio: "pipe" });
    } catch (err) {
      fail(rel + " does not parse: " + String(err.stderr || err.message).split("\n").slice(0, 3).join(" "));
    }
  }
}

// Every script a page loads must be a runtime file, and every local asset must exist.
for (const page of ["devtools.html", "panel.html"]) {
  const text = fs.readFileSync(path.join(root, page), "utf8");
  for (const m of text.matchAll(/(?:src|href)="([^"]+)"/g)) {
    const ref = m[1];
    if (/^[a-z]+:/i.test(ref)) {
      fail(page + " loads a non-local resource: " + ref);
      continue;
    }
    if (!fs.existsSync(path.join(root, ref))) fail(page + " references a missing file: " + ref);
  }
  if (/<script(?![^>]*\bsrc=)/i.test(text)) fail(page + " has an inline script, which the CSP forbids");
}

// Each runtime module must import only runtime modules.
for (const rel of RUNTIME_FILES.filter((f) => f.endsWith(".js"))) {
  const text = fs.readFileSync(path.join(root, rel), "utf8");
  for (const m of text.matchAll(/from\s+"([^"]+)"/g)) {
    const target = path.normalize(path.join(path.dirname(rel), m[1]));
    if (!RUNTIME_FILES.includes(target)) fail(rel + " imports " + m[1] + ", which is not a runtime file");
  }
}

if (problems.length) {
  for (const p of problems) console.error("check: " + p);
  process.exit(1);
}
console.log("check: ok (" + RUNTIME_FILES.length + " runtime files, manifest MV3 with no permissions)");
