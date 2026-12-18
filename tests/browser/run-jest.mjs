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
  for (const fn of suite.beforeAll) {
    await fn();
  }

  const befores = [...inheritedBefore, ...suite.beforeEach];
  const afters = [...suite.afterEach, ...inheritedAfter];

  try {
    for (const t of suite.tests) {
      const label = fullPrefix ? `${fullPrefix} > ${t.name}` : t.name;
      try {
        for (const fn of befores) await fn();
        await t.fn();
        for (const fn of afters) await fn();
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
    for (const fn of suite.afterAll) {
      try {
        await fn();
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

    console.log(`\nRunning ${file}...`);
    const fileUrl = `${pathToFileURL(path.join(__dirname, file)).href}?t=${Date.now()}`;
    await import(fileUrl);
    const stats = await runSuiteTree(harness.rootSuite);
    totalPassed += stats.passed;
    totalFailed += stats.failed;
  }

  console.log(`\n=== Browser Conformance Summary: ${totalPassed}/${totalPassed + totalFailed} PASSED ===`);
  if (totalFailed > 0) {
    process.exitCode = 1;
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
