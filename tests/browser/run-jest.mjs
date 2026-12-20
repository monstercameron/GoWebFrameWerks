#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

function createMatchers(actual, negated = false) {
  const check = (pass, messageFn) => {
    const ok = negated ? !pass : pass;
    if (!ok) {
      throw new Error(messageFn());
    }
  };

  return {
    toBe(expected) {
      check(Object.is(actual, expected), () =>
        `Expected ${JSON.stringify(actual)} ${negated ? "not " : ""}to be ${JSON.stringify(expected)}`
      );
    },
    toEqual(expected) {
      check(isDeepStrictEqual(actual, expected), () =>
        `Expected ${JSON.stringify(actual)} ${negated ? "not " : ""}to equal ${JSON.stringify(expected)}`
      );
    },
    toContain(expected) {
      const has = typeof actual === "string"
        ? actual.includes(String(expected))
        : Array.isArray(actual)
          ? actual.includes(expected)
          : false;
      check(has, () =>
        `Expected ${JSON.stringify(actual)} ${negated ? "not " : ""}to contain ${JSON.stringify(expected)}`
      );
    },
    toBeTruthy() {
      check(Boolean(actual), () =>
        `Expected ${JSON.stringify(actual)} ${negated ? "not " : ""}to be truthy`
      );
    },
    toBeFalsy() {
      check(!actual, () =>
        `Expected ${JSON.stringify(actual)} ${negated ? "not " : ""}to be falsy`
      );
    },
    toHaveLength(expected) {
      const len = actual != null && typeof actual.length === "number" ? actual.length : -1;
      check(len === expected, () =>
        `Expected length ${len} ${negated ? "not " : ""}to be ${expected}`
      );
    },
    toBeGreaterThan(expected) {
      check(typeof actual === "number" && actual > expected, () =>
        `Expected ${actual} ${negated ? "not " : ""}to be greater than ${expected}`
      );
    }
  };
}

function expect(actual) {
  const api = createMatchers(actual, false);
  api.not = createMatchers(actual, true);
  return api;
}

// Hook deadlines. beforeAll builds Go to Wasm, so it gets a generous bound;
// everything else only starts or stops a process.
const HOOK_DEADLINES_MS = { beforeAll: 180000, afterAll: 30000, beforeEach: 60000, afterEach: 60000 };
// The run fails if nothing is printed for this long.
const IDLE_LIMIT_MS = Number(process.env.FW_BROWSER_IDLE_MS) || 5 * 60 * 1000;

let lastOutputAt = Date.now();
const where = { file: "", test: "" };
for (const name of ["log", "error"]) {
  const orig = console[name].bind(console);
  console[name] = (...args) => { lastOutputAt = Date.now(); orig(...args); };
}

// runHook runs one hook and rejects when it does not settle by its deadline, so a
// launch or build that never finishes fails the run instead of hanging it.
function runHook(kind, label, fn) {
  const ms = HOOK_DEADLINES_MS[kind];
  let timer;
  const deadline = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new Error(`${kind} hook of "${label || where.file}" did not finish within ${ms / 1000}s`)), ms);
  });
  return Promise.race([Promise.resolve().then(fn), deadline]).finally(() => clearTimeout(timer));
}

// A run whose event loop drains before main() finishes would otherwise exit 0
// without a summary.
let finished = false;
process.on("exit", () => {
  if (!finished) {
    console.error(`Runner exited before finishing (file "${where.file}", test "${where.test}").`);
    process.exitCode = 1;
  }
});

function startWatchdog() {
  const timer = setInterval(() => {
    const idle = Date.now() - lastOutputAt;
    if (idle < IDLE_LIMIT_MS) return;
    console.error(`WATCHDOG: no output for ${Math.round(idle / 1000)}s while running file "${where.file}", test "${where.test || "(hook)"}"`);
    process.exit(1);
  }, 5000);
  return () => clearInterval(timer);
}

function createHarness() {
  const rootSuite = {
    name: "",
    beforeAll: [],
    afterAll: [],
    beforeEach: [],
    afterEach: [],
    tests: [],
    children: []
  };
  let current = rootSuite;

  const describe = (name, fn) => {
    const child = {
      name,
      beforeAll: [],
      afterAll: [],
      beforeEach: [],
      afterEach: [],
      tests: [],
      children: []
    };
    current.children.push(child);
    const prev = current;
    current = child;
    try {
      fn();
    } finally {
      current = prev;
    }
  };

  const test = (name, fn) => {
    current.tests.push({ name, fn });
  };
  const it = test;
  const beforeAll = (fn) => { current.beforeAll.push(fn); };
  const afterAll = (fn) => { current.afterAll.push(fn); };
  const beforeEach = (fn) => { current.beforeEach.push(fn); };
  const afterEach = (fn) => { current.afterEach.push(fn); };

  return { rootSuite, describe, test, it, beforeAll, afterAll, beforeEach, afterEach };
}

async function runSuiteTree(suite, prefix = "", inheritedBefore = [], inheritedAfter = [], stats = { passed: 0, failed: 0 }) {
  const fullPrefix = prefix ? (suite.name ? `${prefix} > ${suite.name}` : prefix) : suite.name;
  const befores = [...inheritedBefore, ...suite.beforeEach];
  const afters = [...suite.afterEach, ...inheritedAfter];

  try {
    let setupFailed = false;
    where.test = `beforeAll ${fullPrefix}`;
    for (const fn of suite.beforeAll) {
      try {
        await runHook("beforeAll", fullPrefix, fn);
      } catch (err) {
        setupFailed = true;
        stats.failed++;
        console.error(`FAIL (beforeAll ${fullPrefix}): ${err?.stack || err?.message || err}`);
        break;
      }
    }
    if (setupFailed) return stats;

    for (const t of suite.tests) {
      const label = fullPrefix ? `${fullPrefix} > ${t.name}` : t.name;
      where.test = label;
      try {
        for (const fn of befores) await runHook("beforeEach", label, fn);
        await t.fn();
        for (const fn of afters) await runHook("afterEach", label, fn);
        stats.passed++;
        console.log(`PASS: ${label}`);
      } catch (err) {
        stats.failed++;
        console.error(`FAIL: ${label}\n  ${err?.stack || err?.message || err}`);
      }
    }
    for (const child of suite.children) {
      await runSuiteTree(child, fullPrefix, befores, afters, stats);
    }
  } finally {
    where.test = `afterAll ${fullPrefix}`;
    for (const fn of suite.afterAll) {
      try {
        await runHook("afterAll", fullPrefix, fn);
      } catch (err) {
        stats.failed++;
        console.error(`FAIL (afterAll ${fullPrefix}): ${err?.stack || err?.message || err}`);
      }
    }
  }
  return stats;
}

async function main() {
  const filterArg = process.argv.slice(2).find((a) => !a.startsWith("-"));
  const entries = fs.readdirSync(__dirname)
    .filter((f) => f.endsWith(".test.mjs"))
    .filter((f) => !filterArg || f.includes(filterArg))
    .sort();

  if (entries.length === 0) {
    console.error("No *.test.mjs files found.");
    process.exit(1);
  }

  let totalPassed = 0;
  let totalFailed = 0;
  const stopWatchdog = startWatchdog();

  for (const file of entries) {
    const harness = createHarness();
    globalThis.describe = harness.describe;
    globalThis.test = harness.test;
    globalThis.it = harness.it;
    globalThis.beforeAll = harness.beforeAll;
    globalThis.afterAll = harness.afterAll;
    globalThis.beforeEach = harness.beforeEach;
    globalThis.afterEach = harness.afterEach;
    globalThis.expect = expect;

    where.file = file;
    where.test = "";
    console.log(`\nRunning ${file}...`);
    const fileUrl = `${pathToFileURL(path.join(__dirname, file)).href}?t=${Date.now()}`;
    await import(fileUrl);
    const stats = await runSuiteTree(harness.rootSuite);
    totalPassed += stats.passed;
    totalFailed += stats.failed;
  }

  stopWatchdog();
  finished = true;
  console.log(`\n=== Browser Conformance Summary: ${totalPassed}/${totalPassed + totalFailed} PASSED ===`);
  // Exit explicitly: a leaked server or child handle must not keep the run alive.
  process.exit(totalFailed > 0 ? 1 : 0);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
