// Shared file lists for the check and pack scripts. Only RUNTIME lists what Chrome loads,
// so tests, fixtures and scripts never reach the store package.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

export const RUNTIME_FILES = [
  "manifest.json",
  "devtools.html",
  "devtools.js",
  "panel.html",
  "panel.css",
  "panel.js",
  "lib/bridge.js",
  "lib/model.js",
  "lib/recorder.js",
  "lib/dom.js",
  "icons/icon128.png"
];

// readRuntime returns each runtime file's bytes, failing when one is missing.
export function readRuntime() {
  return RUNTIME_FILES.map((rel) => {
    const abs = path.join(root, rel);
    if (!fs.existsSync(abs)) throw new Error("missing runtime file " + rel);
    return { rel, data: fs.readFileSync(abs) };
  });
}
