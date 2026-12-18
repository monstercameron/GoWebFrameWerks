"use strict";

(function () {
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

  function buildPrimitiveItems(count, startId, suffix) {
    const items = new Array(count);
    for (let i = 0; i < count; i++) {
      const id = startId + i;
      items[i] = {
        id,
        label: `Prim ${id}`,
        val: suffix ? `v-${id}-${suffix}` : `v-${id}`,
        active: (i & 1) === 0
      };
    }
    return items;
  }

  function buildCoreItems(count, startId) {
    const items = new Array(count);
    for (let i = 0; i < count; i++) {
      const id = startId + i;
      items[i] = {
        id,
        text: `Row ${String(id).padStart(4, "0")} / lane ${(id % 11) + 1} / cluster ${(id % 7) + 1}`,
        badge: `b-${id % 5}`
      };
    }
    return items;
  }

  function buildDeepTreeData(depth, maxDepth, path, revision) {
    const node = {
      id: path,
      label: `Node ${path} r${revision}`,
      children: []
    };
    if (depth < maxDepth) {
      node.children.push(buildDeepTreeData(depth + 1, maxDepth, `${path}.0`, revision));
      node.children.push(buildDeepTreeData(depth + 1, maxDepth, `${path}.1`, revision));
    }
    return node;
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

  function buildEnterpriseDashboard() {
    const sections = [];
    for (let s = 0; s < 8; s++) {
      const records = [];
      for (let r = 0; r < 6; r++) {
        const metrics = [];
        for (let m = 0; m < 7; m++) {
          metrics.push({
            id: `m-${s}-${r}-${m}`,
            label: `M${m}:${(s * 17 + r * 7 + m) % 100}`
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

  // --- Prototype DOM templates (whitespace-free, exact attribute order) ---

  const primRowProto = (() => {
    const row = document.createElement("div");
    row.className = "prim-row";
    row.setAttribute("data-id", "");
    row.setAttribute("data-state", "");
    const label = document.createElement("span");
    label.className = "prim-label";
    label.appendChild(document.createTextNode(""));
    const val = document.createElement("span");
    val.className = "prim-val";
    val.appendChild(document.createTextNode(""));
    row.append(label, val);
    return row;
  })();

  const coreRowProto = (() => {
    const row = document.createElement("div");
    row.className = "core-row";
    row.setAttribute("data-id", "");
    const text = document.createElement("span");
    text.className = "core-text";
    text.appendChild(document.createTextNode(""));
    const badge = document.createElement("span");
    badge.className = "core-badge";
    badge.appendChild(document.createTextNode(""));
    row.append(text, badge);
    return row;
  })();

  const deepNodeProto = (() => {
    const div = document.createElement("div");
    div.className = "deep-node";
    div.setAttribute("data-node-id", "");
    const span = document.createElement("span");
    span.className = "deep-label";
    span.appendChild(document.createTextNode(""));
    div.appendChild(span);
    return div;
  })();

  const contentCardProto = (() => {
    const article = document.createElement("article");
    article.className = "content-card";
    article.setAttribute("data-card-id", "");

    const header = document.createElement("header");
    header.className = "card-head";
    const h3 = document.createElement("h3");
    h3.className = "card-title";
    h3.appendChild(document.createTextNode(""));
    const status = document.createElement("span");
    status.className = "card-status";
    status.setAttribute("data-status", "");
    status.appendChild(document.createTextNode(""));
    header.append(h3, status);

    const summary = document.createElement("p");
    summary.className = "card-summary";
    summary.appendChild(document.createTextNode(""));

    const meta = document.createElement("div");
    meta.className = "card-meta";
    meta.appendChild(document.createTextNode(""));

    const tags = document.createElement("div");
    tags.className = "card-tags";
    for (let i = 0; i < 3; i++) {
      const tag = document.createElement("span");
      tag.className = "card-tag";
      tag.appendChild(document.createTextNode(""));
      tags.appendChild(tag);
    }

    article.append(header, summary, meta, tags);
    return article;
  })();

  const entMetricProto = (() => {
    const span = document.createElement("span");
    span.className = "ent-metric";
    span.setAttribute("data-metric-id", "");
    span.appendChild(document.createTextNode(""));
    return span;
  })();

  const krauseRowProto = (() => {
    const tr = document.createElement("tr");
    tr.setAttribute("data-row-id", "");

    const td1 = document.createElement("td");
    td1.className = "col-md-1";
    td1.appendChild(document.createTextNode(""));

    const td2 = document.createElement("td");
    td2.className = "col-md-4";
    const a1 = document.createElement("a");
    a1.appendChild(document.createTextNode(""));
    td2.appendChild(a1);

    const td3 = document.createElement("td");
    td3.className = "col-md-1";
    const a2 = document.createElement("a");
    const span = document.createElement("span");
    span.className = "remove-icon";
    span.setAttribute("aria-hidden", "true");
    span.appendChild(document.createTextNode("x"));
    a2.appendChild(span);
    td3.appendChild(a2);

    const td4 = document.createElement("td");
    td4.className = "col-md-6";

    tr.append(td1, td2, td3, td4);
    return tr;
  })();

  // --- Mount root ---
  const appEl = document.getElementById("app");
  const benchRoot = document.createElement("div");
  benchRoot.id = "bench-root";
  const emptyView = document.createElement("div");
  emptyView.setAttribute("data-view", "empty");
  benchRoot.appendChild(emptyView);
  appEl.appendChild(benchRoot);

  const statusEl = document.getElementById("bench-status");
  if (statusEl) statusEl.textContent = "Ready (Vanilla JS)";

  // --- Direct DOM builders & references ---

  let primState = null;
  let coreState = null;
  let deepState = null;
  let contentState = null;
  let entState = null;
  let krauseState = null;

  function mountEmpty() {
    primState = null;
    coreState = null;
    deepState = null;
    contentState = null;
    entState = null;
    krauseState = null;
    const div = document.createElement("div");
    div.setAttribute("data-view", "empty");
    benchRoot.replaceChildren(div);
  }

  function createPrimitiveRow(item) {
    const el = primRowProto.cloneNode(true);
    el.className = item.active ? "prim-row is-active" : "prim-row";
    el.setAttribute("data-id", String(item.id));
    el.setAttribute("data-state", item.active ? "on" : "off");
    const labelText = el.firstChild.firstChild;
    const valText = el.lastChild.firstChild;
    labelText.nodeValue = item.label;
    valText.nodeValue = item.val;
    return { id: item.id, el, valText, active: item.active };
  }

  function mountPrimitive(items) {
    const listEl = document.createElement("div");
    listEl.className = "prim-list";
    listEl.setAttribute("data-view", "primitive");
    const rows = new Array(items.length);
    const frag = document.createDocumentFragment();
    for (let i = 0; i < items.length; i++) {
      const row = createPrimitiveRow(items[i]);
      rows[i] = row;
      frag.appendChild(row.el);
    }
    listEl.appendChild(frag);
    benchRoot.replaceChildren(listEl);
    primState = { listEl, rows };
  }

  function createCoreRow(item) {
    const el = coreRowProto.cloneNode(true);
    el.setAttribute("data-id", String(item.id));
    const textNode = el.firstChild.firstChild;
    const badgeText = el.lastChild.firstChild;
    textNode.nodeValue = item.text;
    badgeText.nodeValue = item.badge;
    return { id: item.id, el, textNode, baseText: item.text };
  }

  function mountCore(items, refreshToken) {
    const listEl = document.createElement("div");
    listEl.className = "core-list";
    listEl.setAttribute("data-view", "core");
    listEl.setAttribute("data-refresh", String(refreshToken));
    const rows = new Array(items.length);
    const frag = document.createDocumentFragment();
    for (let i = 0; i < items.length; i++) {
      const row = createCoreRow(items[i]);
      rows[i] = row;
      frag.appendChild(row.el);
    }
    listEl.appendChild(frag);
    benchRoot.replaceChildren(listEl);
    coreState = { listEl, rows };
  }

  function createDeepNodeEl(node, byId) {
    const el = deepNodeProto.cloneNode(true);
    el.setAttribute("data-node-id", node.id);
    const labelText = el.firstChild.firstChild;
    labelText.nodeValue = node.label;
    byId.set(node.id, { el, labelText });
    for (let i = 0; i < node.children.length; i++) {
      el.appendChild(createDeepNodeEl(node.children[i], byId));
    }
    return el;
  }

  function mountDeep(tree) {
    const rootEl = document.createElement("div");
    rootEl.className = "deep-root";
    rootEl.setAttribute("data-view", "deep");
    const byId = new Map();
    rootEl.appendChild(createDeepNodeEl(tree, byId));
    benchRoot.replaceChildren(rootEl);
    deepState = { rootEl, byId };
  }

  function createContentCard(card) {
    const el = contentCardProto.cloneNode(true);
    el.setAttribute("data-card-id", String(card.id));
    const header = el.childNodes[0];
    const titleText = header.childNodes[0].firstChild;
    const statusEl = header.childNodes[1];
    const statusText = statusEl.firstChild;
    const summaryText = el.childNodes[1].firstChild;
    const metaText = el.childNodes[2].firstChild;
    const tagsEl = el.childNodes[3];

    titleText.nodeValue = card.title;
    statusEl.setAttribute("data-status", card.status);
    statusText.nodeValue = card.status;
    summaryText.nodeValue = card.summary;
    metaText.nodeValue = card.meta;
    for (let t = 0; t < card.tags.length; t++) {
      tagsEl.childNodes[t].firstChild.nodeValue = card.tags[t];
    }
    return { el, statusEl, statusText, summaryText };
  }

  function mountContent(cards) {
    const gridEl = document.createElement("div");
    gridEl.className = "content-grid";
    gridEl.setAttribute("data-view", "content");
    const cardRefs = new Array(cards.length);
    const frag = document.createDocumentFragment();
    for (let i = 0; i < cards.length; i++) {
      const ref = createContentCard(cards[i]);
      cardRefs[i] = ref;
      frag.appendChild(ref.el);
    }
    gridEl.appendChild(frag);
    benchRoot.replaceChildren(gridEl);
    contentState = { gridEl, cardRefs };
  }

  function mountEnterprise(sections) {
    const dashEl = document.createElement("div");
    dashEl.className = "ent-dashboard";
    dashEl.setAttribute("data-view", "enterprise");
    let targetMetricText = null;
    const frag = document.createDocumentFragment();

    for (let s = 0; s < sections.length; s++) {
      const sec = sections[s];
      const secEl = document.createElement("section");
      secEl.className = "ent-section";
      secEl.setAttribute("data-section-id", sec.id);

      const h4 = document.createElement("h4");
      h4.className = "ent-title";
      h4.appendChild(document.createTextNode(sec.title));
      secEl.appendChild(h4);

      for (let r = 0; r < sec.records.length; r++) {
        const rec = sec.records[r];
        const recEl = document.createElement("div");
        recEl.className = "ent-record";
        recEl.setAttribute("data-record-id", rec.id);

        const nameEl = document.createElement("span");
        nameEl.className = "ent-rec-name";
        nameEl.appendChild(document.createTextNode(rec.name));

        const metricsEl = document.createElement("div");
        metricsEl.className = "ent-metrics";

        for (let m = 0; m < rec.metrics.length; m++) {
          const met = rec.metrics[m];
          const metEl = entMetricProto.cloneNode(true);
          metEl.setAttribute("data-metric-id", met.id);
          const metText = metEl.firstChild;
          metText.nodeValue = met.label;
          if (met.id === "m-3-2-1") {
            targetMetricText = metText;
          }
          metricsEl.appendChild(metEl);
        }

        recEl.append(nameEl, metricsEl);
        secEl.appendChild(recEl);
      }
      frag.appendChild(secEl);
    }

    dashEl.appendChild(frag);
    benchRoot.replaceChildren(dashEl);
    entState = { dashEl, targetMetricText };
  }

  function createKrauseRow(row) {
    const tr = krauseRowProto.cloneNode(true);
    tr.setAttribute("data-row-id", String(row.id));
    tr.childNodes[0].firstChild.nodeValue = String(row.id);
    const labelText = tr.childNodes[1].firstChild.firstChild;
    labelText.nodeValue = row.label;
    return { id: row.id, label: row.label, tr, labelText };
  }

  function mountKrause(rowsData) {
    const table = document.createElement("table");
    table.className = "krause-table";
    table.setAttribute("data-view", "krause");
    const tbody = document.createElement("tbody");
    const rows = new Array(rowsData.length);
    if (rowsData.length > 0) {
      const frag = document.createDocumentFragment();
      for (let i = 0; i < rowsData.length; i++) {
        const ref = createKrauseRow(rowsData[i]);
        rows[i] = ref;
        frag.appendChild(ref.tr);
      }
      tbody.appendChild(frag);
    }
    table.appendChild(tbody);
    benchRoot.replaceChildren(table);
    krauseState = { table, tbody, rows, selectedRow: null };
  }

  // --- Checksum & Frame helpers (identical to react/app.js & fw/index.html) ---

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

  // --- Scenarios ---

  const SCENARIOS = {
    "primitive-text-update": () => {
      const initial = buildPrimitiveItems(200, 1, "");
      const nextVals = new Array(200);
      for (let i = 0; i < 200; i++) nextVals[i] = `v-${i + 1}-u1`;
      return {
        setup: () => mountPrimitive(initial),
        run: () => {
          const rows = primState.rows;
          for (let i = 0; i < rows.length; i++) {
            rows[i].valText.nodeValue = nextVals[i];
          }
        },
        verify: (el) => el.querySelectorAll(".prim-row").length === 200
      };
    },
    "primitive-attribute-update": () => {
      const initial = buildPrimitiveItems(200, 1, "");
      return {
        setup: () => mountPrimitive(initial),
        run: () => {
          const rows = primState.rows;
          for (let i = 0; i < rows.length; i++) {
            const r = rows[i];
            const nextActive = !r.active;
            r.active = nextActive;
            r.el.className = nextActive ? "prim-row is-active" : "prim-row";
            r.el.setAttribute("data-state", nextActive ? "on" : "off");
          }
        },
        verify: (el) => el.querySelectorAll(".prim-row.is-active").length === 100
      };
    },
    "primitive-append": () => {
      const initial = buildPrimitiveItems(200, 1, "");
      const extra = buildPrimitiveItems(50, 201, "");
      return {
        setup: () => mountPrimitive(initial),
        run: () => {
          const frag = document.createDocumentFragment();
          for (let i = 0; i < extra.length; i++) {
            const row = createPrimitiveRow(extra[i]);
            primState.rows.push(row);
            frag.appendChild(row.el);
          }
          primState.listEl.appendChild(frag);
        },
        verify: (el) => el.querySelectorAll(".prim-row").length === 250
      };
    },
    "primitive-remove": () => {
      const initial = buildPrimitiveItems(200, 1, "");
      return {
        setup: () => mountPrimitive(initial),
        run: () => {
          const rows = primState.rows;
          for (let i = rows.length - 1; i >= 150; i--) {
            rows[i].el.remove();
          }
          rows.length = 150;
        },
        verify: (el) => el.querySelectorAll(".prim-row").length === 150
      };
    },
    "core-list-render": () => {
      const items = buildCoreItems(200, 1);
      return {
        setup: () => mountEmpty(),
        run: () => mountCore(items, 1),
        verify: (el) => el.querySelectorAll(".core-row").length === 200
      };
    },
    "core-update": () => {
      const initial = buildCoreItems(200, 1);
      const updatedTexts = new Array(50);
      for (let i = 0; i < 50; i++) updatedTexts[i] = `${initial[i].text} (updated)`;
      return {
        setup: () => mountCore(initial, 1),
        run: () => {
          coreState.listEl.setAttribute("data-refresh", "2");
          const rows = coreState.rows;
          for (let i = 0; i < 50; i++) {
            rows[i].el.className = "core-row is-updated";
            rows[i].textNode.nodeValue = updatedTexts[i];
          }
        },
        verify: (el) => el.querySelectorAll(".core-row.is-updated").length === 50
      };
    },
    "core-append": () => {
      const initial = buildCoreItems(200, 1);
      const extra = buildCoreItems(100, 201);
      return {
        setup: () => mountCore(initial, 1),
        run: () => {
          coreState.listEl.setAttribute("data-refresh", "2");
          const frag = document.createDocumentFragment();
          for (let i = 0; i < extra.length; i++) {
            const row = createCoreRow(extra[i]);
            coreState.rows.push(row);
            frag.appendChild(row.el);
          }
          coreState.listEl.appendChild(frag);
        },
        verify: (el) => el.querySelectorAll(".core-row").length === 300
      };
    },
    "core-filter": () => {
      const initial = buildCoreItems(200, 1);
      return {
        setup: () => mountCore(initial, 1),
        run: () => {
          coreState.listEl.setAttribute("data-refresh", "2");
          const rows = coreState.rows;
          const kept = [];
          for (let i = 0; i < rows.length; i++) {
            if (rows[i].id % 3 === 0) {
              kept.push(rows[i]);
            } else {
              rows[i].el.remove();
            }
          }
          coreState.rows = kept;
        },
        verify: (el) => el.querySelectorAll(".core-row").length === 66
      };
    },
    "core-refresh": () => {
      const items = buildCoreItems(200, 1);
      return {
        setup: () => mountCore(items, 1),
        run: () => {
          coreState.listEl.setAttribute("data-refresh", "2");
        },
        verify: (el) => el.querySelectorAll(".core-row").length === 200
      };
    },
    "core-stress-update": () => {
      const initial = buildCoreItems(200, 1);
      const stressedTexts = new Array(200);
      for (let i = 0; i < 200; i += 2) stressedTexts[i] = `${initial[i].text} [stress]`;
      return {
        setup: () => mountCore(initial, 1),
        run: () => {
          coreState.listEl.setAttribute("data-refresh", "2");
          const rows = coreState.rows;
          for (let i = 0; i < 200; i += 2) {
            rows[i].el.className = "core-row is-updated";
            rows[i].textNode.nodeValue = stressedTexts[i];
          }
        },
        verify: (el) => el.querySelectorAll(".core-row.is-updated").length === 100
      };
    },
    "deep-render": () => {
      const tree = buildDeepTreeData(0, 7, "0", 1);
      return {
        setup: () => mountEmpty(),
        run: () => mountDeep(tree),
        verify: (el) => el.querySelectorAll(".deep-node").length === 255
      };
    },
    "deep-update": () => {
      const tree = buildDeepTreeData(0, 7, "0", 1);
      return {
        setup: () => mountDeep(tree),
        run: () => {
          deepState.byId.get("0.1.0").labelText.nodeValue = "Node 0.1.0 r2 updated";
          deepState.byId.get("0.1.0.1.1.0.1").labelText.nodeValue = "Node 0.1.0.1.1.0.1 r2 updated";
        },
        verify: (el) => el.querySelectorAll(".deep-node").length === 255
      };
    },
    "deep-refresh": () => {
      const tree = buildDeepTreeData(0, 7, "0", 1);
      return {
        setup: () => mountDeep(tree),
        run: () => {
          deepState.byId.get("0").labelText.nodeValue = "Node 0 r1";
        },
        verify: (el) => el.querySelectorAll(".deep-node").length === 255
      };
    },
    "content-render": () => {
      const cards = buildContentCards(60, false);
      return {
        setup: () => mountEmpty(),
        run: () => mountContent(cards),
        verify: (el) => el.querySelectorAll(".content-card").length === 60
      };
    },
    "content-update": () => {
      const initial = buildContentCards(60, false);
      const updated = buildContentCards(60, true);
      return {
        setup: () => mountContent(initial),
        run: () => {
          const refs = contentState.cardRefs;
          for (let i = 0; i < refs.length; i++) {
            const ref = refs[i];
            const u = updated[i];
            ref.statusEl.setAttribute("data-status", u.status);
            ref.statusText.nodeValue = u.status;
            ref.summaryText.nodeValue = u.summary;
          }
        },
        verify: (el) => el.querySelectorAll('.card-status[data-status="published"]').length === 60
      };
    },
    "enterprise-subtree-update": () => {
      const sections = buildEnterpriseDashboard();
      return {
        setup: () => mountEnterprise(sections),
        run: () => {
          entState.targetMetricText.nodeValue = "M1:999";
        },
        verify: (el) => {
          const target = el.querySelector('[data-metric-id="m-3-2-1"]');
          return target && target.textContent === "M1:999";
        }
      };
    },
    "krause-create-1k": () => {
      const rows = buildKrauseRows(1000, 1);
      return {
        setup: () => mountKrause([]),
        run: () => {
          const frag = document.createDocumentFragment();
          for (let i = 0; i < rows.length; i++) {
            const ref = createKrauseRow(rows[i]);
            krauseState.rows.push(ref);
            frag.appendChild(ref.tr);
          }
          krauseState.tbody.appendChild(frag);
        },
        verify: (el) => el.querySelectorAll("tbody tr").length === 1000
      };
    },
    "krause-replace-1k": () => {
      const initial = buildKrauseRows(1000, 1);
      const next = buildKrauseRows(1000, 1001);
      return {
        setup: () => mountKrause(initial),
        run: () => {
          const frag = document.createDocumentFragment();
          const newRefs = new Array(next.length);
          for (let i = 0; i < next.length; i++) {
            const ref = createKrauseRow(next[i]);
            newRefs[i] = ref;
            frag.appendChild(ref.tr);
          }
          krauseState.tbody.replaceChildren(frag);
          krauseState.rows = newRefs;
          krauseState.selectedRow = null;
        },
        verify: (el) => {
          const first = el.querySelector("tbody tr td");
          return el.querySelectorAll("tbody tr").length === 1000 && first && first.textContent === "1001";
        }
      };
    },
    "krause-update-10th": () => {
      const initial = buildKrauseRows(1000, 1);
      const updatedLabels = new Array(1000);
      for (let i = 0; i < 1000; i += 10) updatedLabels[i] = `${initial[i].label} !!!`;
      return {
        setup: () => mountKrause(initial),
        run: () => {
          const rows = krauseState.rows;
          for (let i = 0; i < rows.length; i += 10) {
            rows[i].labelText.nodeValue = updatedLabels[i];
          }
        },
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
        setup: () => mountKrause(initial),
        run: () => {
          if (krauseState.selectedRow) {
            krauseState.selectedRow.tr.className = "";
          }
          const target = krauseState.rows[500];
          target.tr.className = "danger";
          krauseState.selectedRow = target;
        },
        verify: (el) => {
          const sel = el.querySelector("tbody tr.danger");
          return sel && sel.getAttribute("data-row-id") === String(targetId);
        }
      };
    },
    "krause-swap-rows": () => {
      const initial = buildKrauseRows(1000, 1);
      return {
        setup: () => mountKrause(initial),
        run: () => {
          const rows = krauseState.rows;
          const r1 = rows[1];
          const r998 = rows[998];
          const after998 = r998.tr.nextSibling;
          krauseState.tbody.insertBefore(r998.tr, r1.tr);
          krauseState.tbody.insertBefore(r1.tr, after998);
          rows[1] = r998;
          rows[998] = r1;
        },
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
      return {
        setup: () => mountKrause(initial),
        run: () => {
          const rows = krauseState.rows;
          rows[500].tr.remove();
          rows.splice(500, 1);
        },
        verify: (el) => el.querySelectorAll("tbody tr").length === 999
      };
    },
    "krause-clear-1k": () => {
      const initial = buildKrauseRows(1000, 1);
      return {
        setup: () => mountKrause(initial),
        run: () => {
          krauseState.tbody.textContent = "";
          krauseState.rows = [];
          krauseState.selectedRow = null;
        },
        verify: (el) => el.querySelectorAll("tbody tr").length === 0
      };
    }
  };

  window.__BENCH__ = {
    framework: "vanilla",
    version: "es2022",
    scenarios: Object.keys(SCENARIOS),
    async runScenario(name) {
      const factory = SCENARIOS[name];
      if (!factory) throw new Error(`Unknown scenario: ${name}`);
      const sc = factory();

      // Unmeasured setup + frame settle + pre-run layout flush so setup layout never leaks into t0
      sc.setup();
      await nextFrame();
      void benchRoot.offsetHeight;

      const t0 = performance.now();
      sc.run();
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
