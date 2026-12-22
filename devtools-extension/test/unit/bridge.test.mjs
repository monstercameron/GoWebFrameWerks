import { test, describe } from "node:test";
import assert from "node:assert/strict";
import * as bridge from "../../lib/bridge.js";

// compiles checks that an expression is valid JavaScript without running it.
function compiles(expr) {
  assert.doesNotThrow(() => new Function("return " + expr), "expression must compile: " + expr.slice(0, 120));
}

describe("bridge expressions", () => {
  test("every builder returns a compiling, self-invoking expression", () => {
    const exprs = [
      bridge.componentsExpr(),
      bridge.componentExpr(42),
      bridge.signalsExpr(),
      bridge.signalSetExpr("fixture.count", 3),
      bridge.causalExpr(),
      bridge.breaksExpr(),
      bridge.configureBreakExpr("cart.add", "pause"),
      bridge.probesExpr(),
      bridge.probeEnableExpr("cart.*"),
      bridge.probeDisableExpr("cart.*"),
      bridge.probeReadExpr("cart.add", 0),
      bridge.perfTracksExpr(true),
      bridge.perfTracksExpr(),
      bridge.selectionOwnerExpr(),
      bridge.revealOwnerExpr(7)
    ];
    for (const e of exprs) {
      compiles(e);
      assert.match(e, /^\(function \(\) \{/);
    }
  });

  test("bridge bodies read window.__FW_DEVTOOLS__ and return JSON strings", () => {
    assert.match(bridge.componentsExpr(), /window\.__FW_DEVTOOLS__/);
    assert.match(bridge.componentsExpr(), /JSON\.stringify/);
    assert.match(bridge.signalSetExpr("k", 1), /restoreSignals/);
  });

  test("a hostile signal key and value arrive as data, never as code", () => {
    const key = 'x"); globalThis.pwned = 1; ("';
    const value = { a: "</script>\u2028\u2029" };
    const expr = bridge.signalSetExpr(key, value);
    compiles(expr);
    let captured = null;
    globalThis.window = { __FW_DEVTOOLS__: { restoreSignals(s) { captured = s; return 1; } } };
    try {
      const reply = new Function("return " + expr)();
      assert.equal(JSON.parse(reply).updated, 1);
    } finally {
      delete globalThis.window;
    }
    assert.equal(globalThis.pwned, undefined, "the key must not run as code");
    const snapshot = JSON.parse(captured);
    assert.deepEqual(Object.keys(snapshot), [key]);
    assert.deepEqual(snapshot[key].value, value);
  });

  test("probe patterns and labels are escaped as literals", () => {
    const expr = bridge.probeReadExpr('a"b\\c\n', 5);
    compiles(expr);
    assert.ok(!expr.includes('a"b\\c\n'), "label must be escaped, not inlined");
  });

  test("literal refuses objects, arrays, functions and non-finite numbers", () => {
    for (const bad of [{}, [], () => 1, Number.NaN, Number.POSITIVE_INFINITY, undefined]) {
      assert.throws(() => bridge.literal(bad), TypeError, "literal(" + String(bad) + ") must throw");
    }
  });

  test("literal accepts JSON-safe scalars", () => {
    assert.equal(bridge.literal(3), "3");
    assert.equal(bridge.literal("a"), '"a"');
    assert.equal(bridge.literal(true), "true");
    assert.equal(bridge.literal(null), "null");
  });

  test("configureBreak rejects an unknown mode before any page code runs", () => {
    assert.throws(() => bridge.configureBreakExpr("x", "eval"), RangeError);
    assert.throws(() => bridge.configureBreakExpr("x", "record;alert(1)"), RangeError);
  });

  test("configureBreak carries condition and hitLimit only when set", () => {
    const expr = bridge.configureBreakExpr("cart.add", "record", "qty > 2", 5);
    compiles(expr);
    assert.match(expr, /hitLimit/);
  });

  test("the perfTracks argument is passed only when a boolean is given", () => {
    assert.match(bridge.perfTracksExpr(), /dt\.perfTracks\(\)/);
    assert.match(bridge.perfTracksExpr(false), /dt\.perfTracks\(false\)/);
  });
});

describe("parseResult", () => {
  test("decodes a JSON reply", () => {
    assert.deepEqual(bridge.parseResult('{"components":[]}'), { ok: true, value: { components: [] } });
  });

  test("reports an inspectedWindow exception as text", () => {
    const r = bridge.parseResult(undefined, { isError: true, value: "boom" });
    assert.equal(r.ok, false);
    assert.equal(r.error, "boom");
  });

  test("caps a long page exception", () => {
    const r = bridge.parseResult(undefined, { value: "x".repeat(2000) });
    assert.equal(r.error.length, 500);
  });

  test("marks a page with no bridge as unavailable", () => {
    const r = bridge.parseResult('{"unavailable":true}');
    assert.equal(r.ok, false);
    assert.equal(r.unavailable, true);
  });

  test("rejects a reply that is not a string", () => {
    assert.equal(bridge.parseResult({ not: "a string" }).ok, false);
    assert.equal(bridge.parseResult(undefined).ok, false);
  });

  test("rejects malformed JSON", () => {
    assert.match(bridge.parseResult("{nope").error, /malformed/);
  });
});

describe("highlightOwnerExpr", () => {
  test("takes only a literal owner and clears with 0", () => {
    assert.match(bridge.highlightOwnerExpr(42), /dt\.highlight\(el\)/);
    assert.throws(() => bridge.highlightOwnerExpr({}), TypeError);
    assert.throws(() => bridge.highlightOwnerExpr(NaN), TypeError);
  });
});
