import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import {
  DEFAULT_ROUTES,
  MANIFEST_PATH,
  VIEWPORT,
  decodePNG,
  diffPNGs,
  encodePNG,
  evaluateDiffResult,
  parseArgs,
  routeToFileSlug,
  validateManifest
} from "./visual-diff.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const VISUAL_DIFF_SCRIPT = path.join(__dirname, "visual-diff.mjs");

function makeTestRGBA(width, height) {
  const rgba = new Uint8Array(width * height * 4);
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const off = (y * width + x) * 4;
      rgba[off] = (x * 7 + y * 3) & 0xff;
      rgba[off + 1] = (y * 11 + x) & 0xff;
      rgba[off + 2] = ((x ^ y) * 13) & 0xff;
      rgba[off + 3] = 255;
    }
  }
  return rgba;
}

test("PNG encode/decode round-trips identically across all scanline filters", () => {
  const width = 20;
  const height = 15;
  const rgba = makeTestRGBA(width, height);
  const baseline = encodePNG(width, height, rgba, 0);

  for (const mode of [0, 1, 2, 3, 4, "mixed"]) {
    const encoded = encodePNG(width, height, rgba, mode);
    const decoded = decodePNG(encoded);
    assert.equal(decoded.width, width);
    assert.equal(decoded.height, height);
    assert.deepEqual(decoded.rgba, rgba, `RGBA mismatch for filterMode=${mode}`);

    const diff = diffPNGs(baseline, encoded);
    assert.equal(diff.dimensionMismatch, false);
    assert.equal(diff.totalPixels, width * height);
    assert.equal(diff.diffPixels, 0);
    assert.equal(diff.diffRatio, 0);
    assert.equal(diff.maxChannelDelta, 0);
    assert.equal(diff.diffPng, null);
  }
});

test("diffPNGs computes exact pixel counts, ratios, maxChannelDelta, and diff PNG", () => {
  const width = 16;
  const height = 12;
  const totalPixels = width * height;
  const rgba = makeTestRGBA(width, height);
  const modified = new Uint8Array(rgba);

  // Alter 6 RGB pixels by delta=25 and 2 alpha pixels by delta=50.
  for (let i = 0; i < 6; i++) {
    const off = i * 4;
    modified[off] = modified[off] >= 128 ? modified[off] - 25 : modified[off] + 25;
  }
  for (let i = 6; i < 8; i++) {
    const off = i * 4 + 3;
    modified[off] = 205; // 255 - 50
  }

  const basePng = encodePNG(width, height, rgba, 0);
  const actPng = encodePNG(width, height, modified, "mixed");
  const diff = diffPNGs(basePng, actPng, { emitDiffImage: true });

  assert.equal(diff.dimensionMismatch, false);
  assert.equal(diff.totalPixels, totalPixels);
  assert.equal(diff.diffPixels, 8);
  assert.equal(diff.diffRatio, 8 / totalPixels);
  assert.equal(diff.maxChannelDelta, 50);
  assert.ok(Buffer.isBuffer(diff.diffPng));

  const decodedDiff = decodePNG(diff.diffPng);
  assert.equal(decodedDiff.width, width);
  assert.equal(decodedDiff.height, height);
  // First modified pixel is highlighted in magenta-red (255, 32, 96, 255).
  assert.deepEqual(Array.from(decodedDiff.rgba.subarray(0, 4)), [255, 32, 96, 255]);
});

test("diffPNGs respects per-channel tolerance", () => {
  const width = 10;
  const height = 10;
  const rgba = new Uint8Array(width * height * 4).fill(100);
  const modified = new Uint8Array(rgba);

  // 4 pixels drift by 3 (within tolerance=3), 2 pixels drift by 4 (above tolerance=3).
  for (let i = 0; i < 4; i++) {
    modified[i * 4] = 103;
  }
  for (let i = 4; i < 6; i++) {
    modified[i * 4 + 1] = 104;
  }

  const basePng = encodePNG(width, height, rgba, 0);
  const actPng = encodePNG(width, height, modified, 0);

  const exact = diffPNGs(basePng, actPng, { channelTolerance: 0 });
  assert.equal(exact.diffPixels, 6);
  assert.equal(exact.maxChannelDelta, 4);

  const tolerant = diffPNGs(basePng, actPng, { channelTolerance: 3 });
  assert.equal(tolerant.diffPixels, 2);
  assert.equal(tolerant.diffRatio, 2 / 100);
  assert.equal(tolerant.maxChannelDelta, 4);
});

test("evaluateDiffResult enforces threshold boundaries and fails on dimension mismatch", () => {
  const basePng = encodePNG(10, 10, new Uint8Array(10 * 10 * 4).fill(120), 0);
  const modified = new Uint8Array(10 * 10 * 4).fill(120);
  // Change 2 / 100 = 0.02 pixels.
  modified[0] = 200;
  modified[4] = 200;
  const modPng = encodePNG(10, 10, modified, 0);

  const diff = diffPNGs(basePng, modPng);
  assert.equal(diff.diffRatio, 0.02);

  assert.deepEqual(evaluateDiffResult(diff, 0.05), { passed: true, reason: null });
  assert.deepEqual(evaluateDiffResult(diff, 0.02), { passed: true, reason: null });

  const over = evaluateDiffResult(diff, 0.01);
  assert.equal(over.passed, false);
  assert.match(over.reason, /exceeds threshold/);

  const wrongSize = encodePNG(12, 10, new Uint8Array(12 * 10 * 4).fill(120), 0);
  const dimDiff = diffPNGs(basePng, wrongSize);
  assert.equal(dimDiff.dimensionMismatch, true);
  assert.equal(dimDiff.diffRatio, 1);
  assert.deepEqual(dimDiff.baselineDimensions, { width: 10, height: 10 });
  assert.deepEqual(dimDiff.actualDimensions, { width: 12, height: 10 });

  // Dimension mismatch must fail even when threshold is 1.0.
  const dimVerdict = evaluateDiffResult(dimDiff, 1.0);
  assert.equal(dimVerdict.passed, false);
  assert.match(dimVerdict.reason, /Dimension mismatch/);
});

test("decodePNG rejects invalid signatures and truncated PNG buffers", () => {
  assert.throws(() => decodePNG(Buffer.from("not-a-png")), /Invalid PNG signature/);
  const valid = encodePNG(2, 2, new Uint8Array(2 * 2 * 4).fill(255), 0);
  // Slice off IEND (12 bytes) plus 8 bytes into IDAT so the chunk length overflows the buffer.
  const truncated = valid.subarray(0, valid.length - 20);
  assert.throws(() => decodePNG(truncated), /Truncated PNG chunk/);
});

test("parseArgs handles --check, --update-baselines, --update alias, and mutual exclusion", () => {
  const defaultOpts = parseArgs([]);
  assert.equal(defaultOpts.mode, "check");
  assert.equal(defaultOpts.update, false);
  assert.deepEqual(defaultOpts.routes, DEFAULT_ROUTES);

  const checkOpts = parseArgs(["--check", "--browser=chromium", "--threshold=0.02", "--channel-tolerance=2"]);
  assert.equal(checkOpts.mode, "check");
  assert.equal(checkOpts.update, false);
  assert.equal(checkOpts.thresholdExplicit, true);
  assert.equal(checkOpts.threshold, 0.02);
  assert.equal(checkOpts.channelToleranceExplicit, true);
  assert.equal(checkOpts.channelTolerance, 2);

  const updateOpts = parseArgs(["--update-baselines", "--browser=firefox"]);
  assert.equal(updateOpts.mode, "update-baselines");
  assert.equal(updateOpts.update, true);
  assert.equal(updateOpts.browser, "firefox");

  const aliasOpts = parseArgs(["--update"]);
  assert.equal(aliasOpts.mode, "update-baselines");
  assert.equal(aliasOpts.update, true);

  assert.throws(() => parseArgs(["--check", "--update-baselines"]), /Cannot combine --check/);
  assert.throws(() => parseArgs(["--check", "--update"]), /Cannot combine --check/);
  assert.throws(() => parseArgs(["--threshold=1.5"]), /Invalid --threshold/);
  assert.throws(() => parseArgs(["--channel-tolerance=300"]), /Invalid --channel-tolerance/);
  assert.throws(() => parseArgs(["--browser=opera"]), /Invalid --browser/);
});

test("committed baselines/manifest.json passes validation and documents all 5 audited E2E routes", () => {
  assert.ok(fs.existsSync(MANIFEST_PATH), `Expected manifest at ${MANIFEST_PATH}`);
  const manifest = JSON.parse(fs.readFileSync(MANIFEST_PATH, "utf8"));
  const errors = validateManifest(manifest);
  assert.deepEqual(errors, [], `Manifest validation errors: ${errors.join("; ")}`);

  assert.equal(manifest.updateCommand, "node bench/e2e/visual-diff.mjs --update-baselines");
  assert.equal(manifest.checkCommand, "node bench/e2e/visual-diff.mjs --check");
  assert.equal(manifest.viewport.width, VIEWPORT.width);
  assert.equal(manifest.viewport.height, VIEWPORT.height);

  const expectedRoutes = ["/", "/stream", "/parallel", "/stress", "/coi"];
  assert.deepEqual(
    manifest.routes.map((r) => r.route),
    expectedRoutes
  );
  assert.deepEqual(DEFAULT_ROUTES, expectedRoutes);

  for (const entry of manifest.routes) {
    assert.equal(entry.slug, routeToFileSlug(entry.route));
    assert.equal(entry.baselineFile, `${entry.slug}.png`);
  }
});

test("validateManifest rejects malformed route slugs, bad thresholds, and missing commands", () => {
  const valid = JSON.parse(fs.readFileSync(MANIFEST_PATH, "utf8"));
  const broken = structuredClone(valid);
  broken.updateCommand = "node wrong.mjs";
  broken.routes[0].slug = "wrong-slug";
  broken.routes[1].maxDiffRatio = 2.5;
  broken.routes[2].viewport = { width: 0, height: 800 };

  const errors = validateManifest(broken);
  assert.ok(errors.some((e) => e.includes("--update-baselines")));
  assert.ok(errors.some((e) => e.includes("does not match routeToFileSlug")));
  assert.ok(errors.some((e) => e.includes("maxDiffRatio")));
  assert.ok(errors.some((e) => e.includes("viewport")));
});

test("visual-diff.mjs --self-test CLI succeeds with PASS summary", () => {
  const out = execFileSync(process.execPath, [VISUAL_DIFF_SCRIPT, "--self-test"], {
    encoding: "utf8"
  });
  const parsed = JSON.parse(out);
  assert.equal(parsed.selfTest, "PASS");
  assert.equal(parsed.identicalDiffRatio, 0);
  assert.equal(parsed.modifiedDiffPixels, 12);
  assert.equal(parsed.dimensionMismatchHandled, true);
});
