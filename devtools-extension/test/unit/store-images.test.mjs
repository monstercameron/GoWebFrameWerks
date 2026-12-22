// Checks the committed store images against the sizes the Chrome Web Store asks for.
// scripts/store-images.mjs makes them.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { root } from "../../scripts/shared.mjs";

// pngInfo reads the size and the colour type from a PNG's header.
function pngInfo(file) {
  const b = fs.readFileSync(path.join(root, file));
  assert.equal(b.toString("latin1", 1, 4), "PNG", file);
  return { width: b.readUInt32BE(16), height: b.readUInt32BE(20), alpha: b[25] === 4 || b[25] === 6 };
}

test("the store images have the required sizes", () => {
  const files = fs.readdirSync(path.join(root, "store", "images")).filter((f) => f.endsWith(".png"));
  const shots = files.filter((f) => /^\d-/.test(f));
  assert.equal(shots.length, 5, "the store takes at most five screenshots");
  for (const f of shots) assert.deepEqual(pngInfo("store/images/" + f), { width: 1280, height: 800, alpha: false }, f);
  assert.deepEqual(pngInfo("store/images/tile-440x280.png"), { width: 440, height: 280, alpha: false });
  assert.deepEqual(pngInfo("icons/icon128.png"), { width: 128, height: 128, alpha: true });
});
