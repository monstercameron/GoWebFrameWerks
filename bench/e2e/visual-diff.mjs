#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import zlib from "node:zlib";
import crypto from "node:crypto";
import { spawn, execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const DIST_DIR = path.join(__dirname, "dist");
export const DEFAULT_ROUTES = ["/", "/stream", "/parallel", "/stress", "/coi"];
export const VIEWPORT = { width: 1280, height: 800 };
export const MANIFEST_PATH = path.join(__dirname, "baselines", "manifest.json");
const PNG_SIGNATURE = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);

const CSP_LISTENER_SCRIPT = `
  window.__fwCSPViolations = [];
  document.addEventListener("securitypolicyviolation", (e) => {
    window.__fwCSPViolations.push({
      violatedDirective: e.violatedDirective,
      effectiveDirective: e.effectiveDirective,
      blockedURI: e.blockedURI
    });
  });
`;

const DISABLE_ANIMATIONS_CSS = `
  *, *::before, *::after {
    animation-duration: 0s !important;
    animation-delay: 0s !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0s !important;
    transition-delay: 0s !important;
    scroll-behavior: auto !important;
    caret-color: transparent !important;
  }
`;

// Precompute IEEE 802.3 CRC32 lookup table for PNG chunk checksums.
const CRC32_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) {
    c = CRC32_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function paethPredictor(a, b, c) {
  const p = a + b - c;
  const pa = Math.abs(p - a);
  const pb = Math.abs(p - b);
  const pc = Math.abs(p - c);
  if (pa <= pb && pa <= pc) return a;
  if (pb <= pc) return b;
  return c;
}

/**
 * Pure Node PNG decoder using node:zlib inflateSync and PNG scanline unfiltering.
 * Supports non-interlaced PNGs (color types 0, 2, 3, 4, 6; bit depths 1, 2, 4, 8, 16)
 * and normalizes pixels to tight 8-bit RGBA (width * height * 4).
 */
export function decodePNG(buffer) {
  const buf = Buffer.isBuffer(buffer) ? buffer : Buffer.from(buffer);
  if (buf.length < 8 || !buf.subarray(0, 8).equals(PNG_SIGNATURE)) {
    throw new Error("Invalid PNG signature");
  }

  let ihdr = null;
  let plte = null;
  let trns = null;
  const idatChunks = [];
  let offset = 8;

  while (offset + 12 <= buf.length) {
    const length = buf.readUInt32BE(offset);
    const type = buf.toString("ascii", offset + 4, offset + 8);
    const dataStart = offset + 8;
    const dataEnd = dataStart + length;
    if (dataEnd + 4 > buf.length) {
      throw new Error(`Truncated PNG chunk "${type}"`);
    }
    const data = buf.subarray(dataStart, dataEnd);
    offset = dataEnd + 4;

    if (type === "IHDR") {
      if (length !== 13) throw new Error(`Invalid IHDR length ${length}`);
      ihdr = {
        width: data.readUInt32BE(0),
        height: data.readUInt32BE(4),
        bitDepth: data[8],
        colorType: data[9],
        compression: data[10],
        filter: data[11],
        interlace: data[12]
      };
    } else if (type === "PLTE") {
      plte = data;
    } else if (type === "tRNS") {
      trns = data;
    } else if (type === "IDAT") {
      idatChunks.push(data);
    } else if (type === "IEND") {
      break;
    }
  }

  if (!ihdr) throw new Error("Missing PNG IHDR chunk");
  if (ihdr.compression !== 0 || ihdr.filter !== 0) {
    throw new Error(`Unsupported PNG compression/filter (${ihdr.compression}/${ihdr.filter})`);
  }
  if (ihdr.interlace !== 0) {
    throw new Error(`Unsupported interlaced PNG (interlace=${ihdr.interlace})`);
  }

  const channelsByType = { 0: 1, 2: 3, 3: 1, 4: 2, 6: 4 };
  const channels = channelsByType[ihdr.colorType];
  if (!channels) {
    throw new Error(`Unsupported PNG colorType=${ihdr.colorType}`);
  }
  if (![1, 2, 4, 8, 16].includes(ihdr.bitDepth)) {
    throw new Error(`Unsupported PNG bitDepth=${ihdr.bitDepth}`);
  }

  const { width, height, bitDepth, colorType } = ihdr;
  const bitsPerPixel = channels * bitDepth;
  const stride = Math.ceil((width * bitsPerPixel) / 8);
  const bpp = Math.max(1, Math.floor(bitsPerPixel / 8));
  const raw = zlib.inflateSync(Buffer.concat(idatChunks));
  const expectedLen = height * (stride + 1);
  if (raw.length < expectedLen) {
    throw new Error(`Decompressed IDAT too short: got ${raw.length}, expected ${expectedLen}`);
  }

  const unfiltered = new Uint8Array(height * stride);
  for (let y = 0; y < height; y++) {
    const srcRowStart = y * (stride + 1);
    const filterType = raw[srcRowStart];
    const dstRowStart = y * stride;
    const prevRowStart = (y - 1) * stride;

    for (let i = 0; i < stride; i++) {
      const filt = raw[srcRowStart + 1 + i];
      const left = i >= bpp ? unfiltered[dstRowStart + i - bpp] : 0;
      const up = y > 0 ? unfiltered[prevRowStart + i] : 0;
      const upLeft = y > 0 && i >= bpp ? unfiltered[prevRowStart + i - bpp] : 0;
      let val;
      switch (filterType) {
        case 0:
          val = filt;
          break;
        case 1:
          val = (filt + left) & 0xff;
          break;
        case 2:
          val = (filt + up) & 0xff;
          break;
        case 3:
          val = (filt + ((left + up) >> 1)) & 0xff;
          break;
        case 4:
          val = (filt + paethPredictor(left, up, upLeft)) & 0xff;
          break;
        default:
          throw new Error(`Unsupported PNG scanline filter type ${filterType} at row ${y}`);
      }
      unfiltered[dstRowStart + i] = val;
    }
  }

  const rgba = new Uint8Array(width * height * 4);
  const readSubByteSample = (rowStart, bitIndex) => {
    const byteVal = unfiltered[rowStart + (bitIndex >> 3)];
    const shift = 8 - bitDepth - (bitIndex & 7);
    const mask = (1 << bitDepth) - 1;
    return (byteVal >> shift) & mask;
  };
  const scaleSample = (val) => (bitDepth === 8 ? val : Math.round((val * 255) / ((1 << bitDepth) - 1)));

  for (let y = 0; y < height; y++) {
    const rowStart = y * stride;
    for (let x = 0; x < width; x++) {
      const outIdx = (y * width + x) * 4;
      if (colorType === 6 && bitDepth === 8) {
        const src = rowStart + x * 4;
        rgba[outIdx] = unfiltered[src];
        rgba[outIdx + 1] = unfiltered[src + 1];
        rgba[outIdx + 2] = unfiltered[src + 2];
        rgba[outIdx + 3] = unfiltered[src + 3];
      } else if (colorType === 6 && bitDepth === 16) {
        const src = rowStart + x * 8;
        rgba[outIdx] = unfiltered[src];
        rgba[outIdx + 1] = unfiltered[src + 2];
        rgba[outIdx + 2] = unfiltered[src + 4];
        rgba[outIdx + 3] = unfiltered[src + 6];
      } else if (colorType === 2) {
        const step = bitDepth === 16 ? 2 : 1;
        const src = rowStart + x * 3 * step;
        const r = unfiltered[src];
        const g = unfiltered[src + step];
        const b = unfiltered[src + step * 2];
        rgba[outIdx] = r;
        rgba[outIdx + 1] = g;
        rgba[outIdx + 2] = b;
        rgba[outIdx + 3] = 255;
      } else if (colorType === 0) {
        let g;
        if (bitDepth < 8) {
          g = scaleSample(readSubByteSample(rowStart, x * bitDepth));
        } else {
          g = unfiltered[rowStart + x * (bitDepth === 16 ? 2 : 1)];
        }
        rgba[outIdx] = g;
        rgba[outIdx + 1] = g;
        rgba[outIdx + 2] = g;
        rgba[outIdx + 3] = 255;
      } else if (colorType === 4) {
        const step = bitDepth === 16 ? 2 : 1;
        const src = rowStart + x * 2 * step;
        const g = unfiltered[src];
        const a = unfiltered[src + step];
        rgba[outIdx] = g;
        rgba[outIdx + 1] = g;
        rgba[outIdx + 2] = g;
        rgba[outIdx + 3] = a;
      } else if (colorType === 3) {
        if (!plte) throw new Error("Indexed PNG missing PLTE chunk");
        const idx = bitDepth < 8
          ? readSubByteSample(rowStart, x * bitDepth)
          : unfiltered[rowStart + x];
        const pOff = idx * 3;
        rgba[outIdx] = plte[pOff] ?? 0;
        rgba[outIdx + 1] = plte[pOff + 1] ?? 0;
        rgba[outIdx + 2] = plte[pOff + 2] ?? 0;
        rgba[outIdx + 3] = trns && idx < trns.length ? trns[idx] : 255;
      }
    }
  }

  return { width, height, rgba };
}

function makePNGChunk(type, data) {
  const typeBuf = Buffer.from(type, "ascii");
  const lenBuf = Buffer.alloc(4);
  lenBuf.writeUInt32BE(data.length, 0);
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
  return Buffer.concat([lenBuf, typeBuf, data, crcBuf]);
}

/**
 * Pure Node RGBA PNG encoder using node:zlib deflateSync.
 * Supports optional scanline filter selection (0..4) for self-testing and diff PNG output.
 */
export function encodePNG(width, height, rgba, filterMode = 0) {
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bitDepth
  ihdr[9] = 6; // RGBA
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;

  const stride = width * 4;
  const raw = Buffer.alloc(height * (stride + 1));
  for (let y = 0; y < height; y++) {
    const rowMode = filterMode === "mixed" ? (y % 5) : filterMode;
    const dstStart = y * (stride + 1);
    raw[dstStart] = rowMode;
    const srcStart = y * stride;
    const prevStart = (y - 1) * stride;
    for (let i = 0; i < stride; i++) {
      const cur = rgba[srcStart + i];
      const left = i >= 4 ? rgba[srcStart + i - 4] : 0;
      const up = y > 0 ? rgba[prevStart + i] : 0;
      const upLeft = y > 0 && i >= 4 ? rgba[prevStart + i - 4] : 0;
      let val;
      switch (rowMode) {
        case 0:
          val = cur;
          break;
        case 1:
          val = (cur - left) & 0xff;
          break;
        case 2:
          val = (cur - up) & 0xff;
          break;
        case 3:
          val = (cur - ((left + up) >> 1)) & 0xff;
          break;
        case 4:
          val = (cur - paethPredictor(left, up, upLeft)) & 0xff;
          break;
        default:
          throw new Error(`Invalid encodePNG filterMode=${rowMode}`);
      }
      raw[dstStart + 1 + i] = val;
    }
  }

  const idat = zlib.deflateSync(raw);
  return Buffer.concat([
    PNG_SIGNATURE,
    makePNGChunk("IHDR", ihdr),
    makePNGChunk("IDAT", idat),
    makePNGChunk("IEND", Buffer.alloc(0))
  ]);
}

/**
 * Computes exact per-pixel RGBA diff ratio between two PNG buffers.
 */
export function diffPNGs(baselineBuf, actualBuf, options = {}) {
  const channelTolerance = options.channelTolerance ?? 0;
  const emitDiffImage = options.emitDiffImage ?? false;
  const base = decodePNG(baselineBuf);
  const act = decodePNG(actualBuf);

  if (base.width !== act.width || base.height !== act.height) {
    return {
      dimensionMismatch: true,
      baselineDimensions: { width: base.width, height: base.height },
      actualDimensions: { width: act.width, height: act.height },
      totalPixels: Math.max(base.width * base.height, act.width * act.height),
      diffPixels: Math.max(base.width * base.height, act.width * act.height),
      diffRatio: 1,
      maxChannelDelta: 255,
      diffPng: null
    };
  }

  const totalPixels = base.width * base.height;
  let diffPixels = 0;
  let maxChannelDelta = 0;
  const diffRgba = emitDiffImage ? new Uint8Array(totalPixels * 4) : null;

  for (let i = 0; i < totalPixels; i++) {
    const off = i * 4;
    const dr = Math.abs(base.rgba[off] - act.rgba[off]);
    const dg = Math.abs(base.rgba[off + 1] - act.rgba[off + 1]);
    const db = Math.abs(base.rgba[off + 2] - act.rgba[off + 2]);
    const da = Math.abs(base.rgba[off + 3] - act.rgba[off + 3]);
    const maxDelta = Math.max(dr, dg, db, da);
    if (maxDelta > maxChannelDelta) maxChannelDelta = maxDelta;

    const changed = maxDelta > channelTolerance;
    if (changed) diffPixels++;

    if (diffRgba) {
      if (changed) {
        diffRgba[off] = 255;
        diffRgba[off + 1] = 32;
        diffRgba[off + 2] = 96;
        diffRgba[off + 3] = 255;
      } else {
        diffRgba[off] = Math.round(act.rgba[off] * 0.35);
        diffRgba[off + 1] = Math.round(act.rgba[off + 1] * 0.35);
        diffRgba[off + 2] = Math.round(act.rgba[off + 2] * 0.35);
        diffRgba[off + 3] = 255;
      }
    }
  }

  return {
    dimensionMismatch: false,
    dimensions: { width: base.width, height: base.height },
    totalPixels,
    diffPixels,
    diffRatio: totalPixels > 0 ? diffPixels / totalPixels : 0,
    maxChannelDelta,
    diffPng: diffRgba ? encodePNG(base.width, base.height, diffRgba) : null
  };
}

function runSelfTest() {
  const width = 32;
  const height = 24;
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

  // Test all 5 PNG scanline filters (0=None, 1=Sub, 2=Up, 3=Avg, 4=Paeth) via mixed rows.
  const pngNone = encodePNG(width, height, rgba, 0);
  const pngMixed = encodePNG(width, height, rgba, "mixed");

  const sameResult = diffPNGs(pngNone, pngMixed);
  if (sameResult.dimensionMismatch || sameResult.diffPixels !== 0 || sameResult.diffRatio !== 0) {
    throw new Error(`Self-test failed for identical PNGs across filters: ${JSON.stringify(sameResult)}`);
  }

  // Modify 12 pixels out of 768 => exact ratio = 12 / 768 = 0.015625.
  const modified = new Uint8Array(rgba);
  for (let p = 0; p < 12; p++) {
    modified[p * 4] = (modified[p * 4] + 40) & 0xff;
  }
  const pngModified = encodePNG(width, height, modified, "mixed");
  const diffResult = diffPNGs(pngNone, pngModified, { emitDiffImage: true });
  const expectedRatio = 12 / (width * height);
  if (diffResult.diffPixels !== 12 || Math.abs(diffResult.diffRatio - expectedRatio) > 1e-12) {
    throw new Error(`Self-test failed for modified PNG: ${JSON.stringify(diffResult)}`);
  }
  if (!diffResult.diffPng || decodePNG(diffResult.diffPng).width !== width) {
    throw new Error("Self-test failed to encode/decode diff PNG");
  }

  // Verify dimension mismatch triggers failure ratio = 1.
  const smallerPng = encodePNG(16, 12, new Uint8Array(16 * 12 * 4), 0);
  const dimResult = diffPNGs(pngNone, smallerPng);
  if (!dimResult.dimensionMismatch || dimResult.diffRatio !== 1) {
    throw new Error(`Self-test failed for dimension mismatch: ${JSON.stringify(dimResult)}`);
  }

  console.log(
    JSON.stringify(
      {
        selfTest: "PASS",
        identicalDiffRatio: sameResult.diffRatio,
        modifiedDiffPixels: diffResult.diffPixels,
        modifiedDiffRatio: diffResult.diffRatio,
        dimensionMismatchHandled: dimResult.dimensionMismatch
      },
      null,
      2
    )
  );
}

/**
 * Evaluates a diffPNGs() result against a max allowed diff ratio threshold.
 * Dimension mismatches always fail regardless of threshold.
 */
export function evaluateDiffResult(diff, threshold = 0.01) {
  if (!diff || typeof diff !== "object") {
    throw new Error("Invalid diff result object");
  }
  if (!Number.isFinite(threshold) || threshold < 0 || threshold > 1) {
    throw new Error(`Invalid threshold "${threshold}". Expected number in [0, 1]`);
  }
  if (diff.dimensionMismatch) {
    const b = diff.baselineDimensions;
    const a = diff.actualDimensions;
    return {
      passed: false,
      reason: `Dimension mismatch: baseline=${b?.width}x${b?.height}, actual=${a?.width}x${a?.height}`
    };
  }
  if (!Number.isFinite(diff.diffRatio)) {
    throw new Error(`Invalid diffRatio "${diff.diffRatio}"`);
  }
  if (diff.diffRatio > threshold) {
    return {
      passed: false,
      reason: `Pixel diff ratio ${diff.diffRatio.toFixed(6)} exceeds threshold ${threshold}`
    };
  }
  return { passed: true, reason: null };
}

/**
 * Validates the declarative baselines manifest JSON structure.
 * Returns an array of validation error strings (empty when valid).
 */
export function validateManifest(manifest) {
  const errors = [];
  if (!manifest || typeof manifest !== "object" || Array.isArray(manifest)) {
    return ["Manifest must be a JSON object"];
  }
  if (typeof manifest.schemaVersion !== "string" || manifest.schemaVersion.trim() === "") {
    errors.push("Missing or invalid schemaVersion");
  }
  if (manifest.harness !== "visual-diff") {
    errors.push(`Unexpected harness "${manifest.harness}" (expected "visual-diff")`);
  }
  if (typeof manifest.updateCommand !== "string" || !manifest.updateCommand.includes("--update-baselines")) {
    errors.push('updateCommand must include "--update-baselines"');
  }
  if (typeof manifest.checkCommand !== "string" || !manifest.checkCommand.includes("--check")) {
    errors.push('checkCommand must include "--check"');
  }

  const vp = manifest.viewport;
  if (!vp || !Number.isInteger(vp.width) || vp.width <= 0 || !Number.isInteger(vp.height) || vp.height <= 0) {
    errors.push("Manifest viewport must have positive integer width and height");
  }

  if (!Number.isFinite(manifest.defaultThreshold) || manifest.defaultThreshold < 0 || manifest.defaultThreshold > 1) {
    errors.push("defaultThreshold must be a finite number in [0, 1]");
  }
  if (
    !Number.isFinite(manifest.defaultChannelTolerance) ||
    manifest.defaultChannelTolerance < 0 ||
    manifest.defaultChannelTolerance > 255
  ) {
    errors.push("defaultChannelTolerance must be a finite number in [0, 255]");
  }

  if (!Array.isArray(manifest.routes) || manifest.routes.length === 0) {
    errors.push("routes must be a non-empty array");
    return errors;
  }

  const seenRoutes = new Set();
  const seenSlugs = new Set();
  for (let i = 0; i < manifest.routes.length; i++) {
    const entry = manifest.routes[i];
    if (!entry || typeof entry !== "object") {
      errors.push(`routes[${i}] must be an object`);
      continue;
    }
    if (typeof entry.route !== "string" || !entry.route.startsWith("/")) {
      errors.push(`routes[${i}].route must be a string starting with "/"`);
    } else if (seenRoutes.has(entry.route)) {
      errors.push(`Duplicate route "${entry.route}"`);
    } else {
      seenRoutes.add(entry.route);
    }

    const expectedSlug = typeof entry.route === "string" ? routeToFileSlug(entry.route) : null;
    if (typeof entry.slug !== "string" || entry.slug.trim() === "") {
      errors.push(`routes[${i}].slug must be a non-empty string`);
    } else {
      if (seenSlugs.has(entry.slug)) {
        errors.push(`Duplicate slug "${entry.slug}"`);
      } else {
        seenSlugs.add(entry.slug);
      }
      if (expectedSlug && entry.slug !== expectedSlug) {
        errors.push(`routes[${i}].slug "${entry.slug}" does not match routeToFileSlug("${entry.route}") = "${expectedSlug}"`);
      }
    }

    if (typeof entry.baselineFile !== "string" || !entry.baselineFile.endsWith(".png")) {
      errors.push(`routes[${i}].baselineFile must end with ".png"`);
    } else if (entry.slug && entry.baselineFile !== `${entry.slug}.png`) {
      errors.push(`routes[${i}].baselineFile "${entry.baselineFile}" must match "${entry.slug}.png"`);
    }

    const rvp = entry.viewport;
    if (!rvp || !Number.isInteger(rvp.width) || rvp.width <= 0 || !Number.isInteger(rvp.height) || rvp.height <= 0) {
      errors.push(`routes[${i}].viewport must have positive integer width and height`);
    }

    if (!Number.isFinite(entry.maxDiffRatio) || entry.maxDiffRatio < 0 || entry.maxDiffRatio > 1) {
      errors.push(`routes[${i}].maxDiffRatio must be a finite number in [0, 1]`);
    }
    if (
      !Number.isFinite(entry.channelTolerance) ||
      entry.channelTolerance < 0 ||
      entry.channelTolerance > 255
    ) {
      errors.push(`routes[${i}].channelTolerance must be a finite number in [0, 255]`);
    }
  }
  return errors;
}

function loadManifestIfExists(manifestPath) {
  if (!manifestPath || !fs.existsSync(manifestPath)) return null;
  const parsed = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
  const errs = validateManifest(parsed);
  if (errs.length > 0) {
    throw new Error(`Invalid visual-diff manifest at ${manifestPath}:\n- ${errs.join("\n- ")}`);
  }
  return parsed;
}

export function parseArgs(argv) {
  const opts = {
    mode: "check",
    update: false,
    checkExplicit: false,
    updateExplicit: false,
    selfTest: false,
    browser: "chromium",
    threshold: 0.01,
    thresholdExplicit: false,
    channelTolerance: 0,
    channelToleranceExplicit: false,
    routes: [...DEFAULT_ROUTES],
    baselineDir: null,
    manifestPath: MANIFEST_PATH,
    diffDir: null,
    reportPath: null,
    url: null
  };

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "--update" || arg === "--update-baselines") {
      opts.update = true;
      opts.updateExplicit = true;
      opts.mode = "update-baselines";
    } else if (arg === "--check") {
      opts.checkExplicit = true;
      opts.mode = "check";
    } else if (arg === "--self-test") {
      opts.selfTest = true;
    } else if (arg === "-h" || arg === "--help") {
      console.log(
        "Usage: node bench/e2e/visual-diff.mjs [--check | --update-baselines] [--browser=chromium|firefox|webkit] " +
          "[--threshold=0.01] [--channel-tolerance=0] [--routes=/,/stream,/parallel,/stress,/coi] " +
          "[--baseline-dir=DIR] [--manifest=FILE] [--diff-dir=DIR] [--report=FILE] [--url=URL] [--self-test]"
      );
      process.exit(0);
    } else if (arg.startsWith("--browser=")) {
      opts.browser = arg.slice("--browser=".length).trim().toLowerCase();
    } else if (arg === "--browser" && i + 1 < argv.length) {
      opts.browser = argv[++i].trim().toLowerCase();
    } else if (arg.startsWith("--threshold=")) {
      opts.threshold = Number(arg.slice("--threshold=".length));
      opts.thresholdExplicit = true;
    } else if (arg === "--threshold" && i + 1 < argv.length) {
      opts.threshold = Number(argv[++i]);
      opts.thresholdExplicit = true;
    } else if (arg.startsWith("--channel-tolerance=")) {
      opts.channelTolerance = Number(arg.slice("--channel-tolerance=".length));
      opts.channelToleranceExplicit = true;
    } else if (arg === "--channel-tolerance" && i + 1 < argv.length) {
      opts.channelTolerance = Number(argv[++i]);
      opts.channelToleranceExplicit = true;
    } else if (arg.startsWith("--routes=")) {
      opts.routes = arg.slice("--routes=".length).split(",").map((s) => s.trim()).filter(Boolean);
    } else if (arg === "--routes" && i + 1 < argv.length) {
      opts.routes = argv[++i].split(",").map((s) => s.trim()).filter(Boolean);
    } else if (arg.startsWith("--baseline-dir=")) {
      opts.baselineDir = path.resolve(arg.slice("--baseline-dir=".length));
    } else if (arg === "--baseline-dir" && i + 1 < argv.length) {
      opts.baselineDir = path.resolve(argv[++i]);
    } else if (arg.startsWith("--manifest=")) {
      opts.manifestPath = path.resolve(arg.slice("--manifest=".length));
    } else if (arg === "--manifest" && i + 1 < argv.length) {
      opts.manifestPath = path.resolve(argv[++i]);
    } else if (arg.startsWith("--diff-dir=")) {
      opts.diffDir = path.resolve(arg.slice("--diff-dir=".length));
    } else if (arg === "--diff-dir" && i + 1 < argv.length) {
      opts.diffDir = path.resolve(argv[++i]);
    } else if (arg.startsWith("--report=")) {
      opts.reportPath = path.resolve(arg.slice("--report=".length));
    } else if (arg === "--report" && i + 1 < argv.length) {
      opts.reportPath = path.resolve(argv[++i]);
    } else if (arg.startsWith("--url=")) {
      opts.url = arg.slice("--url=".length).trim().replace(/\/+$/, "");
    } else if (arg === "--url" && i + 1 < argv.length) {
      opts.url = argv[++i].trim().replace(/\/+$/, "");
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  if (opts.checkExplicit && opts.updateExplicit) {
    throw new Error("Cannot combine --check with --update / --update-baselines");
  }
  if (!new Set(["chromium", "firefox", "webkit"]).has(opts.browser)) {
    throw new Error(`Invalid --browser "${opts.browser}". Expected chromium|firefox|webkit`);
  }
  if (!Number.isFinite(opts.threshold) || opts.threshold < 0 || opts.threshold > 1) {
    throw new Error(`Invalid --threshold "${opts.threshold}". Expected number in [0, 1]`);
  }
  if (!Number.isFinite(opts.channelTolerance) || opts.channelTolerance < 0 || opts.channelTolerance > 255) {
    throw new Error(`Invalid --channel-tolerance "${opts.channelTolerance}". Expected number in [0, 255]`);
  }
  if (opts.routes.length === 0) {
    throw new Error("At least one route must be specified");
  }
  if (!opts.baselineDir) {
    opts.baselineDir = path.join(__dirname, "baselines", opts.browser);
  }
  return opts;
}

export function routeToFileSlug(route) {
  if (route === "/") return "home";
  return route.replace(/^\/+/, "").replace(/[^a-zA-Z0-9_-]+/g, "_") || "route";
}

function findPlaywrightChromium(cacheDir) {
  if (!cacheDir || !fs.existsSync(cacheDir)) return null;
  const entries = fs
    .readdirSync(cacheDir)
    .filter((d) => d.startsWith("chromium-") || d.startsWith("chromium_headless_shell-"))
    .sort()
    .reverse();
  for (const dir of entries) {
    const base = path.join(cacheDir, dir);
    const subpaths =
      process.platform === "win32"
        ? [
            path.join("chrome-win64", "chrome.exe"),
            path.join("chrome-win", "chrome.exe"),
            path.join("chrome-headless-shell-win64", "chrome-headless-shell.exe")
          ]
        : process.platform === "darwin"
          ? [
              path.join("chrome-mac-arm64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"),
              path.join("chrome-mac-x64", "Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing")
            ]
          : [
              path.join("chrome-linux64", "chrome"),
              path.join("chrome-linux", "chrome"),
              path.join("chrome-headless-shell-linux64", "chrome-headless-shell")
            ];
    for (const sub of subpaths) {
      const full = path.join(base, sub);
      if (fs.existsSync(full)) return full;
    }
  }
  return null;
}

function findChromiumBinary() {
  if (process.env.FW_CHROME_BIN && fs.existsSync(process.env.FW_CHROME_BIN)) {
    return process.env.FW_CHROME_BIN;
  }
  const localAppData = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local");
  const pwFound =
    findPlaywrightChromium(path.join(localAppData, "ms-playwright")) ||
    findPlaywrightChromium(path.join(os.homedir(), ".cache", "ms-playwright")) ||
    findPlaywrightChromium(path.join(os.homedir(), "Library", "Caches", "ms-playwright"));
  if (pwFound) return pwFound;

  const candidates =
    process.platform === "win32"
      ? [
          "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
          "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe"
        ]
      : process.platform === "darwin"
        ? [
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Chromium.app/Contents/MacOS/Chromium"
          ]
        : ["/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("Could not find a local Chromium/Chrome/Edge executable.");
}

async function loadPlaywright(browserName) {
  const pkgNames = ["playwright", "playwright-core"];
  for (const name of pkgNames) {
    try {
      const mod = await import(name);
      return mod.default || mod;
    } catch {}
  }
  const extraDirs = (process.env.NODE_PATH || "")
    .split(path.delimiter)
    .map((s) => s.trim())
    .filter(Boolean);
  for (const dir of extraDirs) {
    for (const name of pkgNames) {
      for (const entry of ["index.mjs", "index.js"]) {
        const file = path.join(dir, name, entry);
        if (fs.existsSync(file)) {
          const mod = await import(pathToFileURL(file).href);
          return mod.default || mod;
        }
      }
    }
  }
  throw new Error(
    `Playwright is required for browser "${browserName}", but neither "playwright" nor "playwright-core" could be imported.`
  );
}

function buildServerBinary() {
  const binName = process.platform === "win32" ? "e2e-server.exe" : "e2e-server";
  const binPath = path.join(os.tmpdir(), `fw-visual-${Date.now()}-${binName}`);
  execFileSync("go", ["build", "-o", binPath, "./bench/e2e/server"], {
    cwd: REPO_ROOT,
    stdio: "inherit"
  });
  return binPath;
}

function killProcessTree(proc) {
  if (!proc || proc.killed || !proc.pid) return;
  try {
    if (process.platform === "win32") {
      execFileSync("taskkill", ["/PID", String(proc.pid), "/T", "/F"], { stdio: "ignore" });
    } else {
      proc.kill("SIGTERM");
    }
  } catch {
    try {
      proc.kill();
    } catch {}
  }
}

function startGoServer(binPath) {
  return new Promise((resolve, reject) => {
    const proc = spawn(binPath, ["-dist", DIST_DIR, "-addr", "127.0.0.1:0"], {
      cwd: REPO_ROOT,
      stdio: ["ignore", "pipe", "pipe"]
    });
    let stdout = "";
    let stderr = "";
    let settled = false;
    const fail = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      killProcessTree(proc);
      reject(err);
    };
    const timer = setTimeout(() => {
      fail(new Error(`Timed out waiting for Go E2E server. stderr:\n${stderr}`));
    }, 15000);

    proc.stdout.on("data", (chunk) => {
      stdout += chunk.toString();
      const m = stdout.match(/E2E_SERVER_LISTENING=(http:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        resolve({ proc, baseUrl: m[1] });
      }
    });
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
    });
    proc.on("error", (err) => fail(new Error(`Go E2E server error: ${err.message}`)));
    proc.on("exit", (code) => fail(new Error(`Go E2E server exited early (${code}). stderr:\n${stderr}`)));
  });
}

function launchChromium(binaryPath) {
  return new Promise((resolve, reject) => {
    const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "fw-visual-chrome-"));
    const isHeadlessShell = binaryPath.toLowerCase().includes("headless-shell");
    const args = [
      ...(isHeadlessShell ? [] : ["--headless=new"]),
      ...(process.platform === "linux" ? ["--no-sandbox", "--disable-dev-shm-usage"] : []),
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      `--window-size=${VIEWPORT.width},${VIEWPORT.height}`,
      "--force-device-scale-factor=1",
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-background-timer-throttling",
      "--disable-backgrounding-occluded-windows",
      "--disable-renderer-backgrounding",
      "--disable-extensions",
      "--disable-sync",
      "--mute-audio",
      "about:blank"
    ];

    const proc = spawn(binaryPath, args, { stdio: ["ignore", "pipe", "pipe"] });
    let stderr = "";
    let settled = false;
    const fail = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      killProcessTree(proc);
      try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
      reject(err);
    };
    const timer = setTimeout(() => {
      fail(new Error(`Timed out waiting for Chromium DevTools port. stderr:\n${stderr}`));
    }, 15000);

    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m && !settled) {
        settled = true;
        clearTimeout(timer);
        const wsUrl = new URL(m[1]);
        resolve({ proc, port: Number(wsUrl.port), userDataDir });
      }
    });
    proc.on("error", (err) => fail(new Error(`Chromium spawn error: ${err.message}`)));
    proc.on("exit", (code) => fail(new Error(`Chromium exited early (${code}). stderr:\n${stderr}`)));
  });
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.events = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", () => resolve());
      this.ws.addEventListener("error", (err) => reject(err));
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(typeof ev.data === "string" ? ev.data : ev.data.toString());
      if (msg.id !== undefined) {
        const entry = this.pending.get(msg.id);
        if (entry) {
          this.pending.delete(msg.id);
          if (msg.error) entry.reject(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
          else entry.resolve(msg.result);
        }
      } else if (msg.method) {
        const list = this.events.get(msg.method);
        if (list) for (const fn of list) fn(msg.params);
      }
    });
  }

  async send(method, params = {}) {
    await this.ready;
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    if (!this.events.has(method)) this.events.set(method, []);
    this.events.get(method).push(fn);
  }

  off(method, fn) {
    const list = this.events.get(method);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
  }

  async evalAsync(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true
    });
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text || "Eval failed");
    }
    return res.result?.value;
  }

  async waitFor(fnExpr, timeoutMs = 15000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const val = await this.evalAsync(fnExpr);
      if (val) return val;
      await new Promise((r) => setTimeout(r, 40));
    }
    throw new Error(`Timed out waiting for: ${fnExpr}`);
  }

  close() {
    this.ws.close();
  }
}

async function createCDPDriver() {
  const binaryPath = findChromiumBinary();
  const chrome = await launchChromium(binaryPath);
  const targetsRes = await (async () => {
    for (let i = 0; i < 20; i++) {
      const res = await fetch(`http://127.0.0.1:${chrome.port}/json/list`);
      const targets = await res.json();
      const t = targets.find((x) => x.type === "page" && x.webSocketDebuggerUrl);
      if (t) return t;
      await new Promise((r) => setTimeout(r, 100));
    }
    throw new Error(`No CDP page target on port ${chrome.port}`);
  })();

  const cdp = new CDPClient(targetsRes.webSocketDebuggerUrl);
  await cdp.send("Page.enable");
  await cdp.send("Runtime.enable");
  await cdp.send("Emulation.setDeviceMetricsOverride", {
    width: VIEWPORT.width,
    height: VIEWPORT.height,
    deviceScaleFactor: 1,
    mobile: false
  });
  await cdp.send("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-reduced-motion", value: "reduce" }]
  });
  await cdp.send("Page.addScriptToEvaluateOnNewDocument", { source: CSP_LISTENER_SCRIPT });

  const pageErrors = [];
  cdp.on("Runtime.exceptionThrown", (params) => {
    pageErrors.push(params?.exceptionDetails?.exception?.description || params?.exceptionDetails?.text || "exception");
  });
  cdp.on("Runtime.consoleAPICalled", (params) => {
    if (params.type === "error") {
      pageErrors.push(params.args.map((a) => a.value ?? a.description).join(" "));
    }
  });

  return {
    engine: "cdp",
    pageErrors,
    async navigate(url) {
      const loaded = new Promise((resolve) => {
        const handler = () => {
          cdp.off("Page.loadEventFired", handler);
          resolve();
        };
        cdp.on("Page.loadEventFired", handler);
      });
      await cdp.send("Page.navigate", { url });
      await loaded;
    },
    evalAsync: (expr) => cdp.evalAsync(expr),
    waitFor: (expr, timeoutMs) => cdp.waitFor(expr, timeoutMs),
    async captureScreenshot() {
      const { data } = await cdp.send("Page.captureScreenshot", {
        format: "png",
        fromSurface: true
      });
      return Buffer.from(data, "base64");
    },
    async close() {
      try { cdp.close(); } catch {}
      killProcessTree(chrome.proc);
      try { fs.rmSync(chrome.userDataDir, { recursive: true, force: true }); } catch {}
    }
  };
}

async function createPlaywrightDriver(browserName) {
  const pw = await loadPlaywright(browserName);
  const browserType = pw[browserName];
  if (!browserType) {
    throw new Error(`Playwright does not expose "${browserName}"`);
  }
  const launchOpts = { headless: true };
  if (browserName === "chromium" && process.platform === "linux") {
    launchOpts.args = ["--no-sandbox", "--disable-dev-shm-usage"];
  }
  const browser = await browserType.launch(launchOpts);
  const context = await browser.newContext({
    viewport: VIEWPORT,
    deviceScaleFactor: 1,
    reducedMotion: "reduce"
  });
  await context.addInitScript(CSP_LISTENER_SCRIPT);
  const page = await context.newPage();

  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(err?.message || String(err)));
  page.on("console", (msg) => {
    if (msg.type() === "error") pageErrors.push(msg.text());
  });

  return {
    engine: "playwright",
    pageErrors,
    async navigate(url) {
      await page.goto(url, { waitUntil: "load" });
    },
    evalAsync: (expr) => page.evaluate(expr),
    async waitFor(expr, timeoutMs = 15000) {
      const deadline = Date.now() + timeoutMs;
      while (Date.now() < deadline) {
        try {
          const val = await page.evaluate(expr);
          if (val) return val;
        } catch {}
        await new Promise((r) => setTimeout(r, 40));
      }
      throw new Error(`Timed out waiting for: ${expr}`);
    },
    async captureScreenshot() {
      return await page.screenshot({
        type: "png",
        animations: "disabled"
      });
    },
    async close() {
      try { await context.close(); } catch {}
      try { await browser.close(); } catch {}
    }
  };
}

async function createDriver(browserName) {
  if (browserName === "chromium") {
    try {
      return await createCDPDriver();
    } catch (cdpErr) {
      try {
        return await createPlaywrightDriver("chromium");
      } catch {
        throw cdpErr;
      }
    }
  }
  return await createPlaywrightDriver(browserName);
}

async function waitForRouteReady(driver, route) {
  await driver.waitFor(`!!window.__FW_LOADER__`, 15000);
  if (route === "/") {
    await driver.waitFor(`!!document.getElementById("home-title") && !!document.getElementById("inc-btn")`, 15000);
  } else if (route === "/stream") {
    await driver.waitFor(`document.getElementById("stream-resolved")?.textContent === "Streamed Async Payload"`, 15000);
  } else if (route === "/parallel") {
    await driver.waitFor(`!!document.getElementById("run-worker-btn")`, 15000);
  } else if (route === "/stress") {
    await driver.waitFor(`!!document.getElementById("run-stress-btn")`, 15000);
  } else if (route === "/coi") {
    await driver.waitFor(`!!document.getElementById("test-sab-btn")`, 15000);
  }
}

async function freezeAnimationsAndSettle(driver) {
  await driver.evalAsync(`(async () => {
    const css = ${JSON.stringify(DISABLE_ANIMATIONS_CSS)};
    if (!document.getElementById("__fw_visual_no_anim")) {
      const nonceEl = document.querySelector("style[nonce], script[nonce]");
      const nonce = nonceEl ? (nonceEl.nonce || nonceEl.getAttribute("nonce") || "") : "";
      if (nonce) {
        const style = document.createElement("style");
        style.id = "__fw_visual_no_anim";
        style.setAttribute("nonce", nonce);
        style.textContent = css;
        document.head.appendChild(style);
      } else if (typeof CSSStyleSheet !== "undefined" && "adoptedStyleSheets" in document) {
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(css);
        document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
      }
    }
    if (typeof document.getAnimations === "function") {
      for (const anim of document.getAnimations()) {
        try { anim.finish(); } catch {}
      }
    }
    if (document.fonts && document.fonts.ready) {
      await document.fonts.ready;
    }
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  })()`);
}

function sha256(buf) {
  return crypto.createHash("sha256").update(buf).digest("hex");
}

async function run() {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.selfTest) {
    runSelfTest();
    return;
  }

  const manifest = loadManifestIfExists(opts.manifestPath);
  const manifestByRoute = new Map(
    manifest ? manifest.routes.map((entry) => [entry.route, entry]) : []
  );

  let serverBin = null;
  let serverProc = null;
  let baseUrl = opts.url;
  let driver = null;

  try {
    if (!baseUrl) {
      serverBin = buildServerBinary();
      const srv = await startGoServer(serverBin);
      serverProc = srv.proc;
      baseUrl = srv.baseUrl;
    }

    driver = await createDriver(opts.browser);
    if (opts.update) {
      fs.mkdirSync(opts.baselineDir, { recursive: true });
    }
    if (opts.diffDir) {
      fs.mkdirSync(opts.diffDir, { recursive: true });
    }

    const routeResults = [];
    let anyFailed = false;

    for (const route of opts.routes) {
      const slug = routeToFileSlug(route);
      const baselinePath = path.join(opts.baselineDir, `${slug}.png`);

      const prevErrorsLen = driver.pageErrors.length;
      await driver.navigate(`${baseUrl}${route}`);
      await waitForRouteReady(driver, route);
      await freezeAnimationsAndSettle(driver);

      const cspViolations = await driver.evalAsync(`window.__fwCSPViolations || []`);
      const routeErrors = driver.pageErrors.slice(prevErrorsLen);
      const actualBuf = await driver.captureScreenshot();
      const decodedActual = decodePNG(actualBuf);
      const actualHash = sha256(actualBuf);

      if (routeErrors.length > 0 || cspViolations.length > 0) {
        anyFailed = true;
        routeResults.push({
          route,
          status: "FAIL",
          reason: `Runtime/CSP errors: pageErrors=${routeErrors.length}, cspViolations=${cspViolations.length}`,
          dimensions: { width: decodedActual.width, height: decodedActual.height },
          actualSha256: actualHash
        });
        continue;
      }

      if (opts.update) {
        fs.writeFileSync(baselinePath, actualBuf);
        routeResults.push({
          route,
          status: "UPDATED",
          baselinePath,
          dimensions: { width: decodedActual.width, height: decodedActual.height },
          bytes: actualBuf.length,
          sha256: actualHash
        });
        continue;
      }

      if (!fs.existsSync(baselinePath)) {
        anyFailed = true;
        routeResults.push({
          route,
          status: "FAIL",
          reason: `Missing baseline PNG at ${baselinePath} (run with --update-baselines first)`,
          baselinePath,
          dimensions: { width: decodedActual.width, height: decodedActual.height },
          actualSha256: actualHash
        });
        continue;
      }

      const manifestEntry = manifestByRoute.get(route);
      const routeThreshold = opts.thresholdExplicit
        ? opts.threshold
        : (manifestEntry?.maxDiffRatio ?? manifest?.defaultThreshold ?? opts.threshold);
      const routeChannelTolerance = opts.channelToleranceExplicit
        ? opts.channelTolerance
        : (manifestEntry?.channelTolerance ?? manifest?.defaultChannelTolerance ?? opts.channelTolerance);

      const baselineBuf = fs.readFileSync(baselinePath);
      const diff = diffPNGs(baselineBuf, actualBuf, {
        channelTolerance: routeChannelTolerance,
        emitDiffImage: Boolean(opts.diffDir)
      });

      const verdict = evaluateDiffResult(diff, routeThreshold);
      const passed = verdict.passed;
      if (!passed) anyFailed = true;

      let diffImagePath = null;
      if (opts.diffDir && diff.diffPng && (!passed || diff.diffPixels > 0)) {
        diffImagePath = path.join(opts.diffDir, `${slug}.diff.png`);
        fs.writeFileSync(diffImagePath, diff.diffPng);
      }

      routeResults.push({
        route,
        status: passed ? "PASS" : "FAIL",
        ...(verdict.reason ? { reason: verdict.reason } : {}),
        baselinePath,
        dimensions: diff.dimensions || diff.actualDimensions,
        dimensionMismatch: diff.dimensionMismatch,
        totalPixels: diff.totalPixels,
        diffPixels: diff.diffPixels,
        diffRatio: Number(diff.diffRatio.toFixed(6)),
        threshold: routeThreshold,
        channelTolerance: routeChannelTolerance,
        maxChannelDelta: diff.maxChannelDelta,
        baselineSha256: sha256(baselineBuf),
        actualSha256: actualHash,
        ...(diffImagePath ? { diffImagePath } : {})
      });
    }

    const summary = {
      harness: "visual-diff",
      mode: opts.mode,
      browser: opts.browser,
      engine: driver.engine,
      viewport: VIEWPORT,
      threshold: opts.threshold,
      channelTolerance: opts.channelTolerance,
      baselineDir: opts.baselineDir,
      manifestPath: manifest ? opts.manifestPath : null,
      passed: !anyFailed,
      routes: routeResults
    };

    const jsonOut = JSON.stringify(summary, null, 2);
    if (opts.reportPath) {
      fs.mkdirSync(path.dirname(opts.reportPath), { recursive: true });
      fs.writeFileSync(opts.reportPath, jsonOut + "\n");
    }
    console.log(jsonOut);

    if (anyFailed) {
      process.exitCode = 1;
    }
  } finally {
    if (driver) await driver.close();
    if (serverProc) killProcessTree(serverProc);
    if (serverBin) {
      try { fs.rmSync(serverBin, { force: true }); } catch {}
    }
  }
}

const isEntrypoint = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isEntrypoint) {
  run().catch((err) => {
    console.error(err?.stack || String(err));
    process.exit(1);
  });
}
