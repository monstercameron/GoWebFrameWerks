import { test, describe } from "node:test";
import assert from "node:assert/strict";
import * as m from "../../lib/model.js";

const comp = (ownerId, parentId, name, extra = {}) => ({
  ownerId, parentId, name, kind: "component", seq: ownerId, ...extra
});

describe("buildComponentTree", () => {
  test("nests children under parents in creation order with depth", () => {
    const tree = m.buildComponentTree([
      comp(3, 1, "CartRow", { hasKey: true, key: "42", file: "ui/cart.go", line: 12 }),
      comp(1, 0, "FixtureApp", { file: "main.go", line: 9 }),
      comp(2, 1, "Header")
    ]);
    assert.deepEqual(tree.map((n) => [n.name, n.depth]), [["FixtureApp", 0], ["Header", 1], ["CartRow", 1]]);
    assert.equal(tree[2].key, "42");
    assert.equal(tree[2].line, 12);
  });

  test("an orphan with a missing parent becomes a root", () => {
    const tree = m.buildComponentTree([comp(5, 99, "Lost")]);
    assert.equal(tree[0].depth, 0);
  });

  test("a self-parented component does not loop", () => {
    const tree = m.buildComponentTree([comp(7, 7, "Loop")]);
    assert.equal(tree.length, 1);
    assert.equal(tree[0].depth, 0);
  });

  test("a cycle between two components does not hang or duplicate", () => {
    const tree = m.buildComponentTree([comp(1, 2, "A"), comp(2, 1, "B")]);
    assert.ok(tree.length <= 2);
  });

  test("the list is capped", () => {
    const many = Array.from({ length: m.LIMITS.components + 50 }, (_, i) => comp(i + 1, 0, "C" + i));
    assert.equal(m.buildComponentTree(many).length, m.LIMITS.components);
  });

  test("non-object entries are ignored and names are bounded", () => {
    const tree = m.buildComponentTree([null, "x", comp(1, 0, "N".repeat(5000))]);
    assert.equal(tree.length, 1);
    assert.ok(tree[0].name.length <= m.LIMITS.text + 3);
  });

  test("a non-array input gives an empty tree", () => {
    assert.deepEqual(m.buildComponentTree(undefined), []);
  });
});

describe("filterComponents", () => {
  const nodes = [
    { name: "CartRow", key: "42", file: "ui/cart.go", route: "", kind: "component" },
    { name: "Header", key: "", file: "ui/head.go", route: "/x", kind: "component" }
  ];
  test("matches name, key, file and route, case-insensitively", () => {
    assert.equal(m.filterComponents(nodes, "cartrow").length, 1);
    assert.equal(m.filterComponents(nodes, "42").length, 1);
    assert.equal(m.filterComponents(nodes, "ui/").length, 2);
    assert.equal(m.filterComponents(nodes, "/x").length, 1);
  });
  test("an empty query keeps everything", () => {
    assert.equal(m.filterComponents(nodes, "  ").length, 2);
  });
});

describe("signalRows", () => {
  test("only dev-keyed signals are editable", () => {
    const rows = m.signalRows([
      { key: "fixture.count", typeTag: "int", auto: false, value: 3 },
      { key: "ui/cart.go:12", typeTag: "int", auto: true, value: 1 }
    ]);
    assert.equal(rows[0].editable, true);
    assert.equal(rows[1].editable, false);
  });
  test("values are shown as JSON text", () => {
    const rows = m.signalRows([{ key: "k", typeTag: "string", auto: false, value: "<b>x</b>" }]);
    assert.equal(rows[0].value, '"<b>x</b>"');
  });
  test("an empty key is never editable", () => {
    assert.equal(m.signalRows([{ key: "", auto: false, value: 0 }])[0].editable, false);
  });
});

describe("formatValue", () => {
  test("handles undefined, circular values and long values", () => {
    assert.equal(m.formatValue(undefined), "undefined");
    const cyc = {};
    cyc.self = cyc;
    assert.ok(m.formatValue(cyc).length > 0);
    assert.ok(m.formatValue("x".repeat(1000)).length <= m.LIMITS.text + 3);
  });
});

describe("causal and breaks", () => {
  test("causalRows numbers events oldest first and keeps the last window", () => {
    const rows = m.causalRows([{ kind: "signal", target: "a", detail: "1" }, { kind: "effect", target: "b", detail: "" }]);
    assert.deepEqual(rows.map((r) => r.index), [1, 2]);
  });
  test("causalForComponent matches on the component name or a read key", () => {
    const rows = m.causalRows([
      { kind: "signal", target: "fixture.count", detail: "" },
      { kind: "signal", target: "other", detail: "" },
      { kind: "effect", target: "CartRow", detail: "" }
    ]);
    const matched = m.causalForComponent(rows, { name: "CartRow", reads: [{ key: "fixture.count" }] });
    assert.deepEqual(matched.map((r) => r.target), ["fixture.count", "CartRow"]);
  });
  test("breakRows normalizes modes and ignores bad switches", () => {
    const { snaps, switches } = m.breakRows(
      [{ seq: 1, label: "cart.add", mode: "pause", hit: 2, paused: true, fields: [{ key: "qty", value: 3 }], stack: [{ function: "main.add", file: "ui/cart.go", line: 9 }] }],
      [{ label: "cart.add", mode: "pause", hits: 2 }, { label: "x", mode: "eval" }, null]
    );
    assert.equal(snaps[0].frames[0].line, 9);
    assert.deepEqual(snaps[0].fields, ["qty=3"]);
    assert.deepEqual(switches.map((s) => s.mode), ["pause", "off"]);
  });
  test("probeRows bounds records", () => {
    const rows = m.probeRows([{ seq: 1, label: "cart.add", atMs: 1, fields: [] }, "junk"]);
    assert.equal(rows.length, 1);
  });
});

describe("normalizeReads and normalizeEffects", () => {
  test("reads keep key and bounded value text, and drop non-objects", () => {
    const reads = m.normalizeReads([{ key: "k", kind: "signal", hasValue: true, value: 2 }, 3]);
    assert.deepEqual(reads, [{ key: "k", kind: "signal", hasValue: true, value: "2" }]);
  });
  test("effects coerce run counts to numbers", () => {
    const eff = m.normalizeEffects([{ name: "e", kind: "effect", runs: "4", lastRunMs: 1, lastDurationMs: 0.5 }]);
    assert.equal(eff[0].runs, 4);
  });
});

describe("sourceHref", () => {
  const T = "vscode://file/{file}:{line}";

  test("builds a vscode link with the file encoded per segment", () => {
    assert.equal(m.sourceHref(T, "ui/cart items.go", 12), "vscode://file/ui/cart%20items.go:12");
  });

  test("every allowed scheme is accepted", () => {
    for (const t of ["vscode://file/{file}:{line}", "vscode-insiders://file/{file}:{line}", "cursor://file/{file}:{line}", "zed://file/{file}:{line}"]) {
      assert.ok(m.sourceHref(t, "a.go", 1), t);
    }
  });

  test("unsafe and unknown schemes are refused", () => {
    for (const t of [
      "javascript:alert({line})//{file}",
      "data:text/html,{file}{line}",
      "https://example.com/{file}#{line}",
      "file:///{file}#{line}",
      "x-evil://{file}/{line}"
    ]) {
      assert.equal(m.sourceHref(t, "a.go", 1), null, t);
    }
  });

  test("a template with whitespace or control characters is refused", () => {
    assert.equal(m.sourceHref("vscode://file/{file}\n:{line}", "a.go", 1), null);
    assert.equal(m.sourceHref("vscode://file/{file} {line}", "a.go", 1), null);
  });

  test("path traversal and empty segments are refused", () => {
    assert.equal(m.sourceHref(T, "../etc/passwd", 1), null);
    assert.equal(m.sourceHref(T, "ui//x.go", 1), null);
    assert.equal(m.sourceHref(T, "", 1), null);
  });

  test("a line must be a non-negative integer", () => {
    assert.equal(m.sourceHref(T, "a.go", -1), null);
    assert.equal(m.sourceHref(T, "a.go", 1.5), null);
    assert.equal(m.sourceHref(T, "a.go", 0), "vscode://file/a.go:0");
  });

  test("a file that would escape the path through a quote is encoded", () => {
    const href = m.sourceHref(T, 'a"b.go', 1);
    assert.ok(href && !href.includes('"'));
  });

  test("the default template opens the absolute path", () => {
    const D = m.DEFAULT_EDITOR_TEMPLATE;
    assert.equal(m.sourceHref(D, "ui/app.go", 7, "/home/me/my shop/ui/app.go"), "vscode://file/home/me/my%20shop/ui/app.go:7");
    assert.equal(m.sourceHref(D, "ui/app.go", 7, "C:/shop/ui/app.go"), "vscode://file/C:/shop/ui/app.go:7");
    for (const path of [undefined, "", "/a/../b.go", "/a//b.go"]) {
      assert.equal(m.sourceHref(D, "ui/app.go", 7, path), null, "no link without a usable path: " + path);
    }
  });
});
