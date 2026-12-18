"use strict";

(function () {
  const { createElement: h, memo, useState, useLayoutEffect } = React;
  const { createRoot } = ReactDOM;
  const flushSync = typeof ReactDOM.flushSync === "function" ? ReactDOM.flushSync : null;

  // Deterministic Krause adjective/colour/noun tables
  const ADJECTIVES = [
    "pretty", "large", "big", "small", "tall", "short", "long", "handsome",
    "plain", "quaint", "clean", "elegant", "easy", "angry", "crazy", "helpful",
    "mushy", "odd", "unsightly", "adorable", "important", "inexpensive",
    "cheap", "expensive", "fancy"
  ];
  const COLOURS = [
    "red", "yellow", "blue", "green", "pink", "brown", "purple", "brown",
    "white", "black", "orange"
  ];
  const NOUNS = [
    "table", "chair", "house", "bbq", "desk", "car", "pony", "cookie",
    "sandwich", "burger", "pizza", "mouse", "keyboard"
  ];

  function buildKrauseRows(count, startId) {
    const rows = new Array(count);
    for (let i = 0; i < count; i++) {
      const id = startId + i;
      const adj = ADJECTIVES[(id * 7) % ADJECTIVES.length];
      const col = COLOURS[(id * 11) % COLOURS.length];
      const noun = NOUNS[(id * 13) % NOUNS.length];
      rows[i] = { id, label: `${adj} ${col} ${noun}` };
    }
    return rows;
  }

  function buildPrimitiveItems(count, suffix) {
    const items = new Array(count);
    for (let i = 0; i < count; i++) {
      items[i] = {
        id: i + 1,
        label: `Prim ${i + 1}`,
        val: suffix ? `v-${i + 1}-${suffix}` : `v-${i + 1}`,
        active: (i & 1) === 0
      };
    }
    return items;
  }

  function buildCoreItems(count) {
    const items = new Array(count);
    for (let i = 0; i < count; i++) {
      const id = i + 1;
      items[i] = {
        id,
        text: `Row ${String(id).padStart(4, "0")} / lane ${(id % 11) + 1} / cluster ${(id % 7) + 1}`,
        badge: `b-${id % 5}`
      };
    }
    return items;
  }

  function buildDeepTree(depth, maxDepth, path, revision) {
    const node = {
      id: path,
      label: `Node ${path} r${revision}`,
      children: []
    };
    if (depth < maxDepth) {
      node.children.push(buildDeepTree(depth + 1, maxDepth, `${path}.0`, revision));
      node.children.push(buildDeepTree(depth + 1, maxDepth, `${path}.1`, revision));
    }
    return node;
  }

  function cloneAndMutateDeep(node, targetMidId, targetLeafId, revision) {
    if (node.id === targetMidId || node.id === targetLeafId) {
      return {
        ...node,
        label: `Node ${node.id} r${revision} updated`,
        children: node.children.map((c) => cloneAndMutateDeep(c, targetMidId, targetLeafId, revision))
      };
    }
    if (node.children.length === 0) return node;
    let changed = false;
    const nextChildren = node.children.map((c) => {
      const nc = cloneAndMutateDeep(c, targetMidId, targetLeafId, revision);
      if (nc !== c) changed = true;
      return nc;
    });
    return changed ? { ...node, children: nextChildren } : node;
  }

  function buildContentCards(count, updated) {
    const cards = new Array(count);
    for (let i = 0; i < count; i++) {
      cards[i] = {
        id: i + 1,
        title: `Article ${i + 1}`,
        summary: updated
          ? `Updated summary for card ${i + 1} with deterministic benchmark payload.`
          : `Initial summary for card ${i + 1} exercising nested content blocks.`,
        status: updated ? "published" : "draft",
        meta: `Section ${(i % 4) + 1}`,
        tags: ["perf", "dom", `t-${i % 5}`]
      };
    }
    return cards;
  }

  function buildEnterpriseDashboard(updatedLeaf) {
    // 8 sections * 6 records * 7 metrics + section/record wrappers (497 DOM nodes)
    const sections = [];
    for (let s = 0; s < 8; s++) {
      const records = [];
      for (let r = 0; r < 6; r++) {
        const metrics = [];
        for (let m = 0; m < 7; m++) {
          const isTarget = updatedLeaf && s === 3 && r === 2 && m === 1;
          metrics.push({
            id: `m-${s}-${r}-${m}`,
            label: isTarget ? `M${m}:999` : `M${m}:${(s * 17 + r * 7 + m) % 100}`
          });
        }
        records.push({
          id: `r-${s}-${r}`,
          name: `Record ${s}-${r}`,
          metrics
        });
      }
      sections.push({
        id: `s-${s}`,
        title: `Section ${s + 1}`,
        records
      });
    }
    return sections;
  }

  function cloneAndMutateEnterprise(sections, targetSecIdx, targetRecIdx, targetMetricIdx, newLabel) {
    return sections.map((sec, s) => {
      if (s !== targetSecIdx) return sec;
      return {
        ...sec,
        records: sec.records.map((rec, r) => {
          if (r !== targetRecIdx) return rec;
          return {
            ...rec,
            metrics: rec.metrics.map((m, mi) =>
              mi === targetMetricIdx ? { ...m, label: newLabel } : m
            )
          };
        })
      };
    });
  }

  // --- Components ---

  const PrimRow = memo(function PrimRow({ item }) {
    return h(
      "div",
      {
        className: item.active ? "prim-row is-active" : "prim-row",
        "data-id": item.id,
        "data-state": item.active ? "on" : "off"
      },
      h("span", { className: "prim-label" }, item.label),
      h("span", { className: "prim-val" }, item.val)
    );
  });

  function PrimitiveView({ items }) {
    return h(
      "div",
      { className: "prim-list", "data-view": "primitive" },
      items.map((item) => h(PrimRow, { key: item.id, item }))
    );
  }

  const CoreRow = memo(function CoreRow({ item }) {
    return h(
      "div",
      {
        className: item.updated ? "core-row is-updated" : "core-row",
        "data-id": item.id
      },
      h("span", { className: "core-text" }, item.text),
      h("span", { className: "core-badge" }, item.badge)
    );
  });

  function CoreListView({ items, refreshToken }) {
    return h(
      "div",
      { className: "core-list", "data-view": "core", "data-refresh": refreshToken },
      items.map((item) => h(CoreRow, { key: item.id, item }))
    );
  }

  const DeepTreeNode = memo(function DeepTreeNode({ node }) {
    return h(
      "div",
      { className: "deep-node", "data-node-id": node.id },
      h("span", { className: "deep-label" }, node.label),
      node.children.map((child) => h(DeepTreeNode, { key: child.id, node: child }))
    );
  });

  const ContentCard = memo(function ContentCard({ card }) {
    return h(
      "article",
      { className: "content-card", "data-card-id": card.id },
      h("header", { className: "card-head" },
        h("h3", { className: "card-title" }, card.title),
        h("span", { className: "card-status", "data-status": card.status }, card.status)
      ),
      h("p", { className: "card-summary" }, card.summary),
      h("div", { className: "card-meta" }, card.meta),
      h(
        "div",
        { className: "card-tags" },
        card.tags.map((tag) => h("span", { key: tag, className: "card-tag" }, tag))
      )
    );
  });

  function ContentGridView({ cards }) {
    return h(
      "div",
      { className: "content-grid", "data-view": "content" },
      cards.map((card) => h(ContentCard, { key: card.id, card }))
    );
  }

  const EntRecord = memo(function EntRecord({ rec }) {
    return h(
      "div",
      { className: "ent-record", "data-record-id": rec.id },
      h("span", { className: "ent-rec-name" }, rec.name),
      h(
        "div",
        { className: "ent-metrics" },
        rec.metrics.map((m) =>
          h("span", { key: m.id, className: "ent-metric", "data-metric-id": m.id }, m.label)
        )
      )
    );
  });

  const EntSection = memo(function EntSection({ sec }) {
    return h(
      "section",
      { className: "ent-section", "data-section-id": sec.id },
      h("h4", { className: "ent-title" }, sec.title),
      sec.records.map((rec) => h(EntRecord, { key: rec.id, rec }))
    );
  });

  function EnterpriseView({ sections }) {
    return h(
      "div",
      { className: "ent-dashboard", "data-view": "enterprise" },
      sections.map((sec) => h(EntSection, { key: sec.id, sec }))
    );
  }

  const KrauseRow = memo(function KrauseRow({ row, selected }) {
    return h(
      "tr",
      {
        className: selected ? "danger" : "",
        "data-row-id": row.id
      },
      h("td", { className: "col-md-1" }, String(row.id)),
      h("td", { className: "col-md-4" }, h("a", null, row.label)),
      h(
        "td",
        { className: "col-md-1" },
        h("a", null, h("span", { className: "remove-icon", "aria-hidden": "true" }, "x"))
      ),
      h("td", { className: "col-md-6" })
    );
  });

  function KrauseTableView({ rows, selectedId }) {
    return h(
      "table",
      { className: "krause-table", "data-view": "krause" },
      h(
        "tbody",
        null,
        rows.map((row) =>
          h(KrauseRow, { key: row.id, row, selected: row.id === selectedId })
        )
      )
    );
  }

  function BenchmarkApp({ bridgeRef, commitNotifyRef }) {
    const [state, setState] = useState({ mode: "empty", data: null, extra: 0 });
    bridgeRef.current = setState;

    useLayoutEffect(() => {
      if (commitNotifyRef.current) {
        const fn = commitNotifyRef.current;
        commitNotifyRef.current = null;
        fn();
      }
    });

    let content = null;
    switch (state.mode) {
      case "primitive":
        content = h(PrimitiveView, { items: state.data });
        break;
      case "core":
        content = h(CoreListView, { items: state.data, refreshToken: state.extra });
        break;
      case "deep":
        content = h("div", { className: "deep-root", "data-view": "deep" }, h(DeepTreeNode, { node: state.data }));
        break;
      case "content":
        content = h(ContentGridView, { cards: state.data });
        break;
      case "enterprise":
        content = h(EnterpriseView, { sections: state.data });
        break;
      case "krause":
        content = h(KrauseTableView, { rows: state.data, selectedId: state.extra });
        break;
      default:
        content = h("div", { "data-view": "empty" });
        break;
    }

    return h("div", { id: "bench-root" }, content);
  }

  // Deterministic FNV-1a checksum over observable DOM structure, classes, data-* attributes, and text
  function computeDomChecksum(root) {
    let hash = 0x811c9dc5;
    function mixStr(str) {
      for (let i = 0; i < str.length; i++) {
        hash ^= str.charCodeAt(i);
        hash = Math.imul(hash, 0x01000193);
      }
    }
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    let node;
    let domNodes = 0;
    while ((node = walker.nextNode())) {
      if (node.nodeType === 1) {
        domNodes++;
        mixStr(node.tagName);
        if (node.className) mixStr(String(node.className));
        const attrs = node.attributes;
        for (let i = 0; i < attrs.length; i++) {
          const a = attrs[i];
          if (a.name.startsWith("data-")) {
            mixStr(a.name);
            mixStr(a.value);
          }
        }
      } else if (node.nodeType === 3) {
        const txt = node.nodeValue;
        if (txt) mixStr(txt);
      }
    }
    return {
      domNodes,
      checksum: (hash >>> 0).toString(16).padStart(8, "0")
    };
  }

  function nextFrame() {
    return new Promise((resolve) => requestAnimationFrame(() => resolve()));
  }

  const bridgeRef = { current: null };
  const commitNotifyRef = { current: null };
  const appEl = document.getElementById("app");
  const root = createRoot(appEl);

  let initialResolve = null;
  const initialReady = new Promise((resolve) => {
    initialResolve = resolve;
  });
  commitNotifyRef.current = () => {
    const statusEl = document.getElementById("bench-status");
    if (statusEl) statusEl.textContent = "Ready (React 19.2.4)";
    initialResolve();
  };
  root.render(h(BenchmarkApp, { bridgeRef, commitNotifyRef }));

  function commit(nextState) {
    if (flushSync) {
      flushSync(() => {
        bridgeRef.current(nextState);
      });
      return;
    }
    return new Promise((resolve) => {
      commitNotifyRef.current = resolve;
      bridgeRef.current(nextState);
    });
  }

  const SCENARIOS = {
    "primitive-text-update": () => {
      const initial = buildPrimitiveItems(200, "");
      const updated = buildPrimitiveItems(200, "u1");
      return {
        setup: () => commit({ mode: "primitive", data: initial, extra: 0 }),
        run: () => commit({ mode: "primitive", data: updated, extra: 0 }),
        verify: (el) => el.querySelectorAll(".prim-row").length === 200
      };
    },
    "primitive-attribute-update": () => {
      const initial = buildPrimitiveItems(200, "");
      const updated = initial.map((it) => ({ ...it, active: !it.active }));
      return {
        setup: () => commit({ mode: "primitive", data: initial, extra: 0 }),
        run: () => commit({ mode: "primitive", data: updated, extra: 0 }),
        verify: (el) => el.querySelectorAll(".prim-row.is-active").length === 100
      };
    },
    "primitive-append": () => {
      const initial = buildPrimitiveItems(200, "");
      const appended = initial.concat(
        Array.from({ length: 50 }, (_, i) => ({
          id: 201 + i,
          label: `Prim ${201 + i}`,
          val: `v-${201 + i}`,
          active: (i & 1) === 0
        }))
      );
      return {
        setup: () => commit({ mode: "primitive", data: initial, extra: 0 }),
        run: () => commit({ mode: "primitive", data: appended, extra: 0 }),
        verify: (el) => el.querySelectorAll(".prim-row").length === 250
      };
    },
    "primitive-remove": () => {
      const initial = buildPrimitiveItems(200, "");
      const removed = initial.slice(0, 150);
      return {
        setup: () => commit({ mode: "primitive", data: initial, extra: 0 }),
        run: () => commit({ mode: "primitive", data: removed, extra: 0 }),
        verify: (el) => el.querySelectorAll(".prim-row").length === 150
      };
    },
    "core-list-render": () => {
      const items = buildCoreItems(200);
      return {
        setup: () => commit({ mode: "empty", data: null, extra: 0 }),
        run: () => commit({ mode: "core", data: items, extra: 1 }),
        verify: (el) => el.querySelectorAll(".core-row").length === 200
      };
    },
    "core-update": () => {
      const initial = buildCoreItems(200);
      const updated = initial.map((it, idx) =>
        idx < 50 ? { ...it, text: `${it.text} (updated)`, updated: true } : it
      );
      return {
        setup: () => commit({ mode: "core", data: initial, extra: 1 }),
        run: () => commit({ mode: "core", data: updated, extra: 2 }),
        verify: (el) => el.querySelectorAll(".core-row.is-updated").length === 50
      };
    },
    "core-append": () => {
      const initial = buildCoreItems(200);
      const extra = Array.from({ length: 100 }, (_, i) => {
        const id = 201 + i;
        return {
          id,
          text: `Row ${String(id).padStart(4, "0")} / lane ${(id % 11) + 1} / cluster ${(id % 7) + 1}`,
          badge: `b-${id % 5}`
        };
      });
      const appended = initial.concat(extra);
      return {
        setup: () => commit({ mode: "core", data: initial, extra: 1 }),
        run: () => commit({ mode: "core", data: appended, extra: 2 }),
        verify: (el) => el.querySelectorAll(".core-row").length === 300
      };
    },
    "core-filter": () => {
      const initial = buildCoreItems(200);
      const filtered = initial.filter((it) => it.id % 3 === 0);
      return {
        setup: () => commit({ mode: "core", data: initial, extra: 1 }),
        run: () => commit({ mode: "core", data: filtered, extra: 2 }),
        verify: (el) => el.querySelectorAll(".core-row").length === 66
      };
    },
    "core-refresh": () => {
      const items = buildCoreItems(200);
      return {
        setup: () => commit({ mode: "core", data: items, extra: 1 }),
        run: () => commit({ mode: "core", data: items.slice(), extra: 2 }),
        verify: (el) => el.querySelectorAll(".core-row").length === 200
      };
    },
    "core-stress-update": () => {
      const initial = buildCoreItems(200);
      const stressed = initial.map((it, idx) =>
        idx % 2 === 0 ? { ...it, text: `${it.text} [stress]`, updated: true } : it
      );
      return {
        setup: () => commit({ mode: "core", data: initial, extra: 1 }),
        run: () => commit({ mode: "core", data: stressed, extra: 2 }),
        verify: (el) => el.querySelectorAll(".core-row.is-updated").length === 100
      };
    },
    "deep-render": () => {
      const tree = buildDeepTree(0, 7, "0", 1); // depth 8 (levels 0..7) = 255 nodes
      return {
        setup: () => commit({ mode: "empty", data: null, extra: 0 }),
        run: () => commit({ mode: "deep", data: tree, extra: 1 }),
        verify: (el) => el.querySelectorAll(".deep-node").length === 255
      };
    },
    "deep-update": () => {
      const tree = buildDeepTree(0, 7, "0", 1);
      const updated = cloneAndMutateDeep(tree, "0.1.0", "0.1.0.1.1.0.1", 2);
      return {
        setup: () => commit({ mode: "deep", data: tree, extra: 1 }),
        run: () => commit({ mode: "deep", data: updated, extra: 2 }),
        verify: (el) => el.querySelectorAll(".deep-node").length === 255
      };
    },
    "deep-refresh": () => {
      const tree = buildDeepTree(0, 7, "0", 1);
      const cloned = { ...tree };
      return {
        setup: () => commit({ mode: "deep", data: tree, extra: 1 }),
        run: () => commit({ mode: "deep", data: cloned, extra: 2 }),
        verify: (el) => el.querySelectorAll(".deep-node").length === 255
      };
    },
    "content-render": () => {
      const cards = buildContentCards(60, false);
      return {
        setup: () => commit({ mode: "empty", data: null, extra: 0 }),
        run: () => commit({ mode: "content", data: cards, extra: 0 }),
        verify: (el) => el.querySelectorAll(".content-card").length === 60
      };
    },
    "content-update": () => {
      const initial = buildContentCards(60, false);
      const updated = buildContentCards(60, true);
      return {
        setup: () => commit({ mode: "content", data: initial, extra: 0 }),
        run: () => commit({ mode: "content", data: updated, extra: 1 }),
        verify: (el) => el.querySelectorAll('.card-status[data-status="published"]').length === 60
      };
    },
    "enterprise-subtree-update": () => {
      const initial = buildEnterpriseDashboard(false);
      const updated = cloneAndMutateEnterprise(initial, 3, 2, 1, "M1:999");
      return {
        setup: () => commit({ mode: "enterprise", data: initial, extra: 0 }),
        run: () => commit({ mode: "enterprise", data: updated, extra: 1 }),
        verify: (el) => {
          const target = el.querySelector('[data-metric-id="m-3-2-1"]');
          return target && target.textContent === "M1:999";
        }
      };
    },
    "krause-create-1k": () => {
      const rows = buildKrauseRows(1000, 1);
      return {
        setup: () => commit({ mode: "krause", data: [], extra: 0 }),
        run: () => commit({ mode: "krause", data: rows, extra: 0 }),
        verify: (el) => el.querySelectorAll("tbody tr").length === 1000
      };
    },
    "krause-replace-1k": () => {
      const initial = buildKrauseRows(1000, 1);
      const next = buildKrauseRows(1000, 1001);
      return {
        setup: () => commit({ mode: "krause", data: initial, extra: 0 }),
        run: () => commit({ mode: "krause", data: next, extra: 0 }),
        verify: (el) => {
          const first = el.querySelector("tbody tr td");
          return el.querySelectorAll("tbody tr").length === 1000 && first && first.textContent === "1001";
        }
      };
    },
    "krause-update-10th": () => {
      const initial = buildKrauseRows(1000, 1);
      const updated = initial.map((r, i) =>
        i % 10 === 0 ? { id: r.id, label: `${r.label} !!!` } : r
      );
      return {
        setup: () => commit({ mode: "krause", data: initial, extra: 0 }),
        run: () => commit({ mode: "krause", data: updated, extra: 0 }),
        verify: (el) => {
          const firstLink = el.querySelector("tbody tr a");
          return firstLink && firstLink.textContent.endsWith(" !!!");
        }
      };
    },
    "krause-select-row": () => {
      const initial = buildKrauseRows(1000, 1);
      const targetId = initial[500].id;
      return {
        setup: () => commit({ mode: "krause", data: initial, extra: 0 }),
        run: () => commit({ mode: "krause", data: initial, extra: targetId }),
        verify: (el) => {
          const sel = el.querySelector("tbody tr.danger");
          return sel && sel.getAttribute("data-row-id") === String(targetId);
        }
      };
    },
    "krause-swap-rows": () => {
      const initial = buildKrauseRows(1000, 1);
      const swapped = initial.slice();
      const tmp = swapped[1];
      swapped[1] = swapped[998];
      swapped[998] = tmp;
      return {
        setup: () => commit({ mode: "krause", data: initial, extra: 0 }),
        run: () => commit({ mode: "krause", data: swapped, extra: 0 }),
        verify: (el) => {
          const rows = el.querySelectorAll("tbody tr");
          return rows.length === 1000 &&
            rows[1].getAttribute("data-row-id") === "999" &&
            rows[998].getAttribute("data-row-id") === "2";
        }
      };
    },
    "krause-remove-row": () => {
      const initial = buildKrauseRows(1000, 1);
      const removed = initial.slice(0, 500).concat(initial.slice(501));
      return {
        setup: () => commit({ mode: "krause", data: initial, extra: 0 }),
        run: () => commit({ mode: "krause", data: removed, extra: 0 }),
        verify: (el) => el.querySelectorAll("tbody tr").length === 999
      };
    },
    "krause-clear-1k": () => {
      const initial = buildKrauseRows(1000, 1);
      return {
        setup: () => commit({ mode: "krause", data: initial, extra: 0 }),
        run: () => commit({ mode: "krause", data: [], extra: 0 }),
        verify: (el) => el.querySelectorAll("tbody tr").length === 0
      };
    }
  };

  window.__BENCH__ = {
    framework: "react",
    version: React.version,
    scenarios: Object.keys(SCENARIOS),
    async runScenario(name) {
      await initialReady;
      const factory = SCENARIOS[name];
      if (!factory) throw new Error(`Unknown scenario: ${name}`);
      const sc = factory();

      // Unmeasured setup + frame settle
      const maybeSetup = sc.setup();
      if (maybeSetup && typeof maybeSetup.then === "function") {
        await maybeSetup;
      }
      await nextFrame();

      const benchRoot = document.getElementById("bench-root");
      // Pre-run layout flush so setup layout never leaks into t0
      void benchRoot.offsetHeight;
      const t0 = performance.now();
      const maybeRun = sc.run();
      if (maybeRun && typeof maybeRun.then === "function") {
        await maybeRun;
      }
      // Synchronous layout flush ensures DOM + style/layout work is accounted for
      void benchRoot.offsetHeight;
      const ms = performance.now() - t0;

      // Ensure paint completes before returning
      await nextFrame();

      if (!sc.verify(benchRoot)) {
        throw new Error(`Scenario verification failed: ${name}`);
      }
      const { domNodes, checksum } = computeDomChecksum(benchRoot);
      return { ms, domNodes, checksum };
    }
  };
})();
