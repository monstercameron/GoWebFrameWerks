#!/usr/bin/env node
/**
 * PERF-18: Multi-Run Benchmark Stability Wrapper
 *
 * Runs `node bench/vs-react/run.mjs --target=all` N times (default: 5) with
 * explicit warmup iterations before timing, drops min/max outlier runs when
 * runs >= 4, aggregates per-scenario cross-run median, min, max, IQR, MAD, and
 * relative spread (`spreadPct`), writes `bench/vs-react/results-multi.json`,
 * and prints a human-readable stability table with confidence badges and
 * high-variance warnings.
 *
 * Zero external dependencies; leaves `bench/vs-react/run.mjs` untouched.
 */

import fs from "node:fs";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const RUN_SCRIPT = path.join(__dirname, "run.mjs");
const COMPARE_JSON = path.join(__dirname, "results-compare.json");
const DEFAULT_OUT = path.join(__dirname, "results-multi.json");

function parseArgs(argv) {
  const opts = {
    runs: 5,
    target: "all",
    warmups: 5,
    iterations: null,
    scenario: null,
    dropOutliers: true,
    outPath: DEFAULT_OUT
  };

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === "-h" || arg === "--help") {
      console.log(
        "Usage: node bench/vs-react/multi-run.mjs [--runs=5] [--target=all|both] " +
          "[--warmups=5] [--iterations=N] [--scenario=NAME] [--no-drop-outliers] [--out=PATH]"
      );
      process.exit(0);
    } else if (arg.startsWith("--runs=")) {
      opts.runs = Number.parseInt(arg.slice("--runs=".length), 10);
    } else if (arg === "--runs" && i + 1 < argv.length) {
      opts.runs = Number.parseInt(argv[++i], 10);
    } else if (arg.startsWith("--target=")) {
      opts.target = arg.slice("--target=".length);
    } else if (arg === "--target" && i + 1 < argv.length) {
      opts.target = argv[++i];
    } else if (arg.startsWith("--warmups=")) {
      opts.warmups = Number.parseInt(arg.slice("--warmups=".length), 10);
    } else if (arg.startsWith("--iterations=")) {
      opts.iterations = Number.parseInt(arg.slice("--iterations=".length), 10);
    } else if (arg.startsWith("--scenario=")) {
      opts.scenario = arg.slice("--scenario=".length);
    } else if (arg === "--no-drop-outliers") {
      opts.dropOutliers = false;
    } else if (arg === "--drop-outliers") {
      opts.dropOutliers = true;
    } else if (arg.startsWith("--out=")) {
      opts.outPath = path.resolve(arg.slice("--out=".length));
    } else if (arg === "--out" && i + 1 < argv.length) {
      opts.outPath = path.resolve(argv[++i]);
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  if (!Number.isInteger(opts.runs) || opts.runs < 1) {
    throw new Error(`Invalid --runs=${opts.runs}: must be an integer >= 1`);
  }
  if (opts.target !== "all" && opts.target !== "both") {
    throw new Error(`Invalid --target=${opts.target}: multi-run requires comparison output ("all" or "both")`);
  }
  if (opts.warmups !== null && (!Number.isInteger(opts.warmups) || opts.warmups < 0)) {
    throw new Error(`Invalid --warmups=${opts.warmups}: must be an integer >= 0`);
  }
  if (opts.iterations !== null && (!Number.isInteger(opts.iterations) || opts.iterations < 1)) {
    throw new Error(`Invalid --iterations=${opts.iterations}: must be an integer >= 1`);
  }
  return opts;
}

function round3(n) {
  return Math.round(n * 1000) / 1000;
}

function round2(n) {
  return Math.round(n * 100) / 100;
}

function quantile(sorted, q) {
  if (sorted.length === 0) return null;
  if (sorted.length === 1) return sorted[0];
  const pos = (sorted.length - 1) * q;
  const lo = Math.floor(pos);
  const hi = Math.ceil(pos);
  if (lo === hi) return sorted[lo];
  return sorted[lo] + (sorted[hi] - sorted[lo]) * (pos - lo);
}

function summarizeSeries(rawValues, dropOutliers = true) {
  const vals = rawValues.filter((v) => typeof v === "number" && Number.isFinite(v));
  if (vals.length === 0) return null;
  const sorted = vals.slice().sort((a, b) => a - b);
  const min = sorted[0];
  const max = sorted[sorted.length - 1];
  const q1 = quantile(sorted, 0.25);
  const median = quantile(sorted, 0.5);
  const q3 = quantile(sorted, 0.75);
  const iqr = q3 - q1;

  // Median Absolute Deviation (MAD) is robust to single-run GC/OS spikes.
  const absDevs = sorted.map((v) => Math.abs(v - median)).sort((a, b) => a - b);
  const mad = quantile(absDevs, 0.5);
  const madPct = median > 0 ? round2((mad / median) * 100) : 0;

  // Drop single min and max outlier run when >= 4 runs are available.
  const shouldTrim = dropOutliers && sorted.length >= 4;
  const trimmed = shouldTrim ? sorted.slice(1, sorted.length - 1) : sorted;
  const outlierCount = shouldTrim ? 2 : 0;
  const trimmedMin = trimmed[0];
  const trimmedMax = trimmed[trimmed.length - 1];
  const trimmedMean = trimmed.reduce((acc, v) => acc + v, 0) / trimmed.length;
  const trimmedSpread = trimmedMax - trimmedMin;

  const spread = max - min;
  const spreadPct = median > 0 ? round2((spread / median) * 100) : 0;
  const trimmedSpreadPct = median > 0 ? round2((trimmedSpread / median) * 100) : 0;
  const iqrPct = median > 0 ? round2((iqr / median) * 100) : 0;
  return {
    runs: vals.map(round3),
    median: round3(median),
    min: round3(min),
    max: round3(max),
    q1: round3(q1),
    q3: round3(q3),
    iqr: round3(iqr),
    mad: round3(mad),
    madPct,
    trimmedMean: round3(trimmedMean),
    trimmedMin: round3(trimmedMin),
    trimmedMax: round3(trimmedMax),
    trimmedSpread: round3(trimmedSpread),
    trimmedSpreadPct,
    outlierCount,
    spread: round3(spread),
    spreadPct,
    relSpreadPct: spreadPct,
    iqrPct
  };
}

function buildSpreadMeta(stats, runCount, metric) {
  if (!stats) return null;
  return {
    runs: runCount,
    ...(metric ? { metric } : {}),
    min: stats.min,
    median: stats.median,
    max: stats.max,
    iqr: stats.iqr,
    mad: stats.mad,
    madPct: stats.madPct,
    trimmedMean: stats.trimmedMean,
    trimmedSpreadPct: stats.trimmedSpreadPct,
    outlierCount: stats.outlierCount,
    relSpreadPct: stats.spreadPct,
    iqrPct: stats.iqrPct,
    values: stats.runs
  };
}

function aggregateTargetReports(runReports, key, scenarioNames) {
  const firstTarget = runReports[0]?.[key];
  if (!firstTarget || typeof firstTarget !== "object") return null;
  const aggScenarios = {};
  for (const name of scenarioNames) {
    const entries = runReports.map((r) => r?.[key]?.scenarios?.[name]).filter(Boolean);
    if (entries.length === 0) continue;
    const base = entries[0];
    const medStats = summarizeSeries(entries.map((e) => e.median));
    const p95Stats = summarizeSeries(entries.map((e) => e.p95));
    const meanStats = summarizeSeries(entries.map((e) => e.mean));
    const minStats = summarizeSeries(entries.map((e) => e.min));
    const maxStats = summarizeSeries(entries.map((e) => e.max));
    aggScenarios[name] = {
      median: medStats ? medStats.median : base.median,
      p95: p95Stats ? p95Stats.median : base.p95,
      mean: meanStats ? meanStats.median : base.mean,
      min: minStats ? minStats.min : base.min,
      max: maxStats ? maxStats.max : base.max,
      samples: entries.flatMap((e) => (Array.isArray(e.samples) ? e.samples : [])),
      domNodes: base.domNodes,
      checksum: base.checksum
    };
  }
  return {
    ...firstTarget,
    scenarios: aggScenarios
  };
}

function geoMean(values) {
  const valid = values.filter((v) => typeof v === "number" && Number.isFinite(v) && v > 0);
  if (valid.length === 0) return null;
  const sumLog = valid.reduce((acc, v) => acc + Math.log(v), 0);
  return round3(Math.exp(sumLog / valid.length));
}

function classifyConfidence(primaryStats, fwMsStats, runCount) {
  if (runCount < 2) return "SINGLE-RUN";
  if (!primaryStats) return "N/A";
  // Sub-millisecond scenarios suffer 0.1ms performance.now() quantization where
  // a single clock tick (0.1ms..0.2ms) looks like a large percentage spread.
  if (fwMsStats && fwMsStats.median <= 1.0) {
    if (fwMsStats.spread <= 0.200001) return "HIGH (sub-ms)";
    if (fwMsStats.spread <= 0.400001) return "MEDIUM (sub-ms)";
    return "LOW (noisy)";
  }
  if (primaryStats.spreadPct <= 5.0 && primaryStats.iqrPct <= 4.0 && primaryStats.madPct <= 2.5) return "HIGH";
  if (primaryStats.spreadPct <= 10.0 && primaryStats.iqrPct <= 7.0 && primaryStats.madPct <= 4.0) return "MEDIUM";
  return "LOW (noisy)";
}

function executeSingleRun(runIndex, totalRuns, opts) {
  const args = [RUN_SCRIPT, `--target=${opts.target}`];
  if (opts.warmups !== null) args.push(`--warmups=${opts.warmups}`);
  if (opts.iterations !== null) args.push(`--iterations=${opts.iterations}`);
  if (opts.scenario) args.push(`--scenario=${opts.scenario}`);

  console.log(`\n========== Multi-Run ${runIndex}/${totalRuns}: node bench/vs-react/run.mjs ${args.slice(1).join(" ")} ==========`);

  try {
    fs.rmSync(COMPARE_JSON, { force: true });
  } catch {}

  const res = spawnSync(process.execPath, args, {
    cwd: path.resolve(__dirname, "..", ".."),
    stdio: "inherit"
  });
  if (res.error) {
    throw new Error(`Run ${runIndex}/${totalRuns} failed to spawn run.mjs: ${res.error.message}`);
  }
  if (!fs.existsSync(COMPARE_JSON)) {
    throw new Error(`Run ${runIndex}/${totalRuns} exited with status ${res.status} without producing ${COMPARE_JSON}`);
  }

  const raw = fs.readFileSync(COMPARE_JSON, "utf8");
  const parsed = JSON.parse(raw);
  if (!parsed || typeof parsed !== "object" || !parsed.comparison) {
    throw new Error(`Run ${runIndex}/${totalRuns} produced invalid comparison JSON in ${COMPARE_JSON}`);
  }
  return parsed;
}

function aggregateRuns(runReports, opts) {
  const first = runReports[0];
  const scenarioNames = Object.keys(first.comparison);
  const mountScenarios = Array.isArray(first.mountSubset?.scenarios) ? first.mountSubset.scenarios.slice() : [];
  const hasVanilla = runReports.every((r) => Boolean(r.vanilla));

  const scenarios = {};
  const comparison = {};
  const sanityWarnings = [];
  let parityPassedCount = 0;
  let allComparisonPassed = true;
  let highConfidenceCount = 0;
  let mediumConfidenceCount = 0;
  let lowConfidenceCount = 0;

  for (const name of scenarioNames) {
    const entries = runReports.map((r, idx) => {
      const e = r.comparison[name];
      if (!e || e.error) {
        throw new Error(`Scenario "${name}" missing or errored in run ${idx + 1}: ${e?.error || "missing"}`);
      }
      return e;
    });

    const dropOutliers = opts.dropOutliers !== false;
    const fwMs = summarizeSeries(entries.map((e) => e.fwMedianMs), dropOutliers);
    const fwP95Ms = summarizeSeries(entries.map((e) => e.fwP95Ms), dropOutliers);
    const reactMs = summarizeSeries(entries.map((e) => e.reactMedianMs), dropOutliers);
    const reactP95Ms = summarizeSeries(entries.map((e) => e.reactP95Ms), dropOutliers);
    const vanillaMs = hasVanilla ? summarizeSeries(entries.map((e) => e.vanillaMedianMs), dropOutliers) : null;
    const vanillaP95Ms = hasVanilla ? summarizeSeries(entries.map((e) => e.vanillaP95Ms), dropOutliers) : null;
    const speedupRatio = summarizeSeries(entries.map((e) => e.speedupRatio).filter((v) => v != null && v > 0), dropOutliers);
    const fwVsVanillaRatio = hasVanilla
      ? summarizeSeries(entries.map((e) => e.fwVsVanillaRatio).filter((v) => v != null && v > 0), dropOutliers)
      : null;

    const domParityAllRuns = entries.every((e) => e.domParity === true);
    if (domParityAllRuns) parityPassedCount++;

    const primaryMetric = fwVsVanillaRatio ? "fwVsVanillaRatio" : speedupRatio ? "speedupRatio" : "fwMedianMs";
    const primaryStats = fwVsVanillaRatio || speedupRatio || fwMs;
    const confidence = classifyConfidence(primaryStats, fwMs, runReports.length);
    if (confidence.startsWith("HIGH")) highConfidenceCount++;
    else if (confidence.startsWith("MEDIUM")) mediumConfidenceCount++;
    else if (confidence.startsWith("LOW")) lowConfidenceCount++;

    const spreadMeta = buildSpreadMeta(primaryStats, runReports.length, primaryMetric);

    scenarios[name] = {
      primaryMetric,
      fwMs,
      reactMs,
      ...(hasVanilla ? { vanillaMs } : {}),
      speedupRatio,
      ...(hasVanilla ? { fwVsVanillaRatio } : {}),
      domParityAllRuns,
      spreadPct: primaryStats ? primaryStats.spreadPct : 0,
      relSpreadPct: primaryStats ? primaryStats.spreadPct : 0,
      iqrPct: primaryStats ? primaryStats.iqrPct : 0,
      madPct: primaryStats ? primaryStats.madPct : 0,
      spread: spreadMeta,
      confidence
    };

    const fwMedian = fwMs ? fwMs.median : 0;
    const reactMedian = reactMs ? reactMs.median : 0;
    const vanillaMedian = vanillaMs ? vanillaMs.median : 0;
    const compSpeedup = fwMedian > 0 && speedupRatio ? speedupRatio.median : null;
    const compFwVsVanilla = hasVanilla && vanillaMedian > 0 && fwVsVanillaRatio ? fwVsVanillaRatio.median : null;
    const compPassed = domParityAllRuns && compSpeedup !== null && compSpeedup >= 2.0;
    if (!compPassed) allComparisonPassed = false;

    const compEntry = {
      reactMedianMs: reactMedian,
      reactP95Ms: reactP95Ms ? reactP95Ms.median : 0,
      fwMedianMs: fwMedian,
      fwP95Ms: fwP95Ms ? fwP95Ms.median : 0,
      speedupRatio: compSpeedup,
      domParity: domParityAllRuns,
      passed: compPassed
    };
    if (hasVanilla) {
      const sanityWarn = vanillaMedian > 0 && fwMedian < vanillaMedian * 0.85;
      const sanityFlag = sanityWarn ? "SANITY_WARN (beats vanilla ceiling!)" : "OK";
      if (sanityWarn) sanityWarnings.push(name);
      compEntry.vanillaMedianMs = vanillaMedian;
      compEntry.vanillaP95Ms = vanillaP95Ms ? vanillaP95Ms.median : 0;
      compEntry.fwVsVanillaRatio = compFwVsVanilla;
      compEntry.sanityWarn = sanityWarn;
      compEntry.sanityFlag = sanityFlag;
    }
    if (spreadMeta) {
      compEntry.spread = spreadMeta;
    }
    comparison[name] = compEntry;
  }

  const allEntries = Object.values(scenarios);
  const mountEntries = mountScenarios.filter((s) => scenarios[s]).map((s) => scenarios[s]);
  const mountCompEntries = mountScenarios.filter((s) => comparison[s]).map((s) => comparison[s]);
  const mountPassedCount = mountCompEntries.filter((e) => e.passed).length;

  const perRunMountPrimary = hasVanilla
    ? runReports.map((r) => r.mountSubset?.geoMeanFwVsVanilla).filter((v) => typeof v === "number" && Number.isFinite(v) && v > 0)
    : runReports.map((r) => r.mountSubset?.geoMeanSpeedupVsReact).filter((v) => typeof v === "number" && Number.isFinite(v) && v > 0);
  const mountSpreadMetric = hasVanilla ? "geoMeanFwVsVanilla" : "geoMeanSpeedupVsReact";
  const mountSpreadStats = summarizeSeries(perRunMountPrimary, opts.dropOutliers !== false);
  const mountSpreadMeta = buildSpreadMeta(mountSpreadStats, runReports.length, mountSpreadMetric);

  const aggVanilla = hasVanilla ? aggregateTargetReports(runReports, "vanilla", scenarioNames) : null;
  const aggReact = aggregateTargetReports(runReports, "react", scenarioNames);
  const aggFw = aggregateTargetReports(runReports, "fw", scenarioNames);

  return {
    timestamp: new Date().toISOString(),
    runs: runReports.length,
    target: opts.target,
    warmups: first.fw?.warmups ?? opts.warmups,
    iterations: first.fw?.iterations ?? opts.iterations,
    fwWasmSha256: first.fwWasmSha256 ?? null,
    fwWasmBytes: first.fwWasmBytes ?? null,
    gitCommit: first.gitCommit ?? null,
    allPassed: allComparisonPassed,
    allParityPassed: parityPassedCount === scenarioNames.length,
    ...(hasVanilla ? { sanityWarnings } : {}),
    runTimestamps: runReports.map((r) => r.timestamp),
    overall: {
      totalCount: scenarioNames.length,
      parityPassedCount,
      geoMeanSpeedupVsReact: geoMean(allEntries.map((s) => s.speedupRatio?.median)),
      ...(hasVanilla ? { geoMeanFwVsVanilla: geoMean(allEntries.map((s) => s.fwVsVanillaRatio?.median)) } : {})
    },
    mountSubset: {
      scenarios: mountScenarios,
      passedCount: mountPassedCount,
      totalCount: mountEntries.length,
      geoMeanSpeedupVsReact: geoMean(mountEntries.map((s) => s.speedupRatio?.median)),
      ...(hasVanilla ? { geoMeanFwVsVanilla: geoMean(mountEntries.map((s) => s.fwVsVanillaRatio?.median)) } : {}),
      ...(mountSpreadMeta ? { spread: mountSpreadMeta } : {})
    },
    stability: {
      highConfidenceCount,
      mediumConfidenceCount,
      lowConfidenceCount
    },
    ...(aggVanilla ? { vanilla: aggVanilla } : {}),
    ...(aggReact ? { react: aggReact } : {}),
    ...(aggFw ? { fw: aggFw } : {}),
    comparison,
    scenarios
  };
}

function printSummaryTable(report) {
  const hasVanilla = report.overall.geoMeanFwVsVanilla !== undefined;
  const header =
    "Scenario".padEnd(28) +
    "FW Med(ms)".padStart(11) +
    "FW Min..Max".padStart(16) +
    (hasVanilla ? "FW/Van Med".padStart(11) : "") +
    "vsReact".padStart(10) +
    "Spread%".padStart(10) +
    "IQR%".padStart(9) +
    "MAD%".padStart(9) +
    "Parity".padStart(8) +
    "  Confidence";
  const sep = "-".repeat(header.length + 12);

  console.log(`\n=== Multi-Run Stability Report (${report.runs} runs, warmups=${report.warmups ?? "default"}, target=${report.target}) ===`);
  console.log(
    `Overall (${report.overall.totalCount} scenarios): ` +
      `${report.overall.parityPassedCount}/${report.overall.totalCount} DOM Parity OK | ` +
      `GeoMean vs React: ${report.overall.geoMeanSpeedupVsReact != null ? report.overall.geoMeanSpeedupVsReact.toFixed(2) + "x" : "N/A"}` +
      (hasVanilla
        ? ` | GeoMean FW/Vanilla: ${report.overall.geoMeanFwVsVanilla != null ? report.overall.geoMeanFwVsVanilla.toFixed(2) + "x" : "N/A"}`
        : "")
  );
  console.log(
    `Mount Subset (${report.mountSubset.totalCount} scenarios): ` +
      `GeoMean vs React: ${report.mountSubset.geoMeanSpeedupVsReact != null ? report.mountSubset.geoMeanSpeedupVsReact.toFixed(2) + "x" : "N/A"}` +
      (hasVanilla
        ? ` | GeoMean FW/Vanilla: ${report.mountSubset.geoMeanFwVsVanilla != null ? report.mountSubset.geoMeanFwVsVanilla.toFixed(2) + "x" : "N/A"}`
        : "")
  );
  console.log(
    `Confidence Breakdown: HIGH=${report.stability.highConfidenceCount}, ` +
      `MEDIUM=${report.stability.mediumConfidenceCount}, LOW=${report.stability.lowConfidenceCount}\n`
  );

  const highSpread = Object.entries(report.scenarios)
    .filter(([, s]) => s.spreadPct > 10.0 || s.confidence.startsWith("LOW"))
    .map(([name, s]) => `${name} (${s.spreadPct.toFixed(1)}%)`);
  if (highSpread.length > 0) {
    console.warn(`[WARN] High variance (>10% spread or LOW confidence): ${highSpread.join(", ")}\n`);
  }

  console.log(header);
  console.log(sep);
  for (const [name, s] of Object.entries(report.scenarios)) {
    const fwMed = s.fwMs ? s.fwMs.median.toFixed(2) : "N/A";
    const fwRange = s.fwMs ? `${s.fwMs.min.toFixed(1)}..${s.fwMs.max.toFixed(1)}` : "N/A";
    const fwVan = hasVanilla
      ? (s.fwVsVanillaRatio ? `${s.fwVsVanillaRatio.median.toFixed(2)}x` : "N/A").padStart(11)
      : "";
    const vsReact = (s.speedupRatio ? `${s.speedupRatio.median.toFixed(2)}x` : "N/A").padStart(10);
    const spreadStr = `${s.spreadPct.toFixed(1)}%`.padStart(10);
    const iqrStr = `${s.iqrPct.toFixed(1)}%`.padStart(9);
    const madVal = typeof s.madPct === "number" ? s.madPct : s.spread?.madPct ?? 0;
    const madStr = `${madVal.toFixed(1)}%`.padStart(9);
    const parityStr = (s.domParityAllRuns ? "OK" : "DIFF").padStart(8);
    console.log(
      name.padEnd(28) +
        fwMed.padStart(11) +
        fwRange.padStart(16) +
        fwVan +
        vsReact +
        spreadStr +
        iqrStr +
        madStr +
        parityStr +
        `  ${s.confidence}`
    );
  }
}

function main() {
  const opts = parseArgs(process.argv.slice(2));
  const runReports = [];
  for (let i = 1; i <= opts.runs; i++) {
    runReports.push(executeSingleRun(i, opts.runs, opts));
  }
  const aggregated = aggregateRuns(runReports, opts);
  fs.writeFileSync(opts.outPath, JSON.stringify(aggregated, null, 2) + "\n");
  printSummaryTable(aggregated);
  console.log(`\nSaved multi-run stability report to ${opts.outPath}`);
  if (!aggregated.allParityPassed) {
    console.error("Multi-run FAILED: DOM parity mismatch detected in one or more runs.");
    process.exitCode = 1;
  }
}

export { parseArgs, summarizeSeries, buildSpreadMeta, aggregateRuns, printSummaryTable };

const isDirectRun =
  process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);

if (isDirectRun) {
  try {
    main();
  } catch (err) {
    console.error(`[multi-run] ERROR: ${err.message}`);
    process.exit(1);
  }
}
