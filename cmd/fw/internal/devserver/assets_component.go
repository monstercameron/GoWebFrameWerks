package devserver

// componentRPCJS is the part of ClientJS that answers the component inspector
// RPCs (componentTree, component, highlight). It reads the component registry
// that a -tags fwdev app exposes as window.__FW_DEVTOOLS__.components() and
// .component(id), and the elements the framework tags with data-fw-owner. It
// uses only DOM reads and CSSOM style writes, so it needs no inline style or
// script under a strict CSP, and it must not contain a backtick.
const componentRPCJS = `
  const COMPONENT_HTML_DEFAULT = 4000;
  const COMPONENT_HTML_MAX = 20000;
  const COMPONENT_TREE_LIMIT = 500;
  const COMPONENT_HIGHLIGHT_ATTR = "data-fw-component-highlight";
  const COMPONENT_UNAVAILABLE = {
    screenshot: "requires managed session",
    accessibility: "requires managed session"
  };
  const SENSITIVE_ATTR = /token|secret|csrf|passw|authoriz|api[-_]?key|session/i;
  let componentHighlightTimer = 0;

  function componentAPI(method) {
    const dt = getDT();
    if (!dt || typeof dt[method] !== "function") {
      throw new Error("component inspector unavailable: build the app with -tags fwdev (fw dev does) so __FW_DEVTOOLS__." + method + " exists");
    }
    return dt;
  }

  function globToRegExp(pattern) {
    const esc = pattern.replace(/[.+^$(){}|[\]\\]/g, "\\$&").replace(/\*/g, ".*").replace(/\?/g, ".");
    return new RegExp("^" + esc + "$", "i");
  }

  function patternMatches(pattern, text) {
    if (!pattern) return true;
    if (pattern.indexOf("*") !== -1 || pattern.indexOf("?") !== -1) {
      return globToRegExp(pattern).test(text);
    }
    return text.toLowerCase().indexOf(pattern.toLowerCase()) !== -1;
  }

  function componentSource(c) {
    return c.file ? (c.file + (c.line ? ":" + c.line : "")) : "";
  }

  function ownerIdOf(value) {
    const n = typeof value === "string" ? Number(value) : value;
    return typeof n === "number" && isFinite(n) && n > 0 ? n : 0;
  }

  function ownerElements(id) {
    return Array.prototype.slice.call(document.querySelectorAll('[data-fw-owner="' + id + '"]'));
  }

  // componentNameTier ranks how well a component name matches a query:
  // 1 exact, 2 package-qualified suffix (ui.HomePage for HomePage), 3 a closure
  // inside it (ui.HomePage.func5), 0 no match.
  function componentNameTier(c, name) {
    const n = c.name || "";
    if (n === name) return 1;
    if (n.endsWith("." + name)) return 2;
    if (n.indexOf("." + name + ".") !== -1) return 3;
    return 0;
  }

  function componentRoute(c, byId) {
    for (let cur = c, hops = 0; cur && hops < 64; hops++) {
      if (cur.route) return cur.route;
      cur = byId.get(cur.parentId);
    }
    return "";
  }

  function handleComponentTreeRPC(params) {
    const dt = componentAPI("components");
    const all = dt.components() || [];
    const f = (params.filter && typeof params.filter === "object") ? params.filter : params;
    const namePat = typeof f.name === "string" ? f.name : "";
    const routePat = typeof f.route === "string" ? f.route : "";
    const kind = typeof f.kind === "string" ? f.kind : "";
    const hasKey = f.key !== undefined && f.key !== null && f.key !== "";
    const keyWant = hasKey ? String(f.key) : "";
    const limit = Math.max(1, Math.min(COMPONENT_TREE_LIMIT, Number(f.limit) || COMPONENT_TREE_LIMIT));

    const elementCounts = new Map();
    const tagged = document.querySelectorAll("[data-fw-owner]");
    for (let i = 0; i < tagged.length; i++) {
      const id = ownerIdOf(tagged[i].getAttribute("data-fw-owner"));
      elementCounts.set(id, (elementCounts.get(id) || 0) + 1);
    }

    const byId = new Map();
    for (let i = 0; i < all.length; i++) byId.set(all[i].ownerId, all[i]);
    const childrenOf = new Map();
    const roots = [];
    for (let i = 0; i < all.length; i++) {
      const c = all[i];
      if (c.parentId && byId.has(c.parentId)) {
        if (!childrenOf.has(c.parentId)) childrenOf.set(c.parentId, []);
        childrenOf.get(c.parentId).push(c);
      } else {
        roots.push(c);
      }
    }

    function matches(c) {
      if (namePat && !patternMatches(namePat, c.name || "")) return false;
      if (kind && c.kind !== kind) return false;
      if (hasKey && !(c.hasKey && String(c.key) === keyWant)) return false;
      if (routePat && !patternMatches(routePat, componentRoute(c, byId))) return false;
      return true;
    }

    const filtered = Boolean(namePat || kind || hasKey || routePat);
    let matched = 0;
    let emitted = 0;
    let truncated = false;

    function build(c) {
      const kids = childrenOf.get(c.ownerId) || [];
      const builtKids = [];
      for (let i = 0; i < kids.length; i++) {
        const b = build(kids[i]);
        if (b) builtKids.push(b);
      }
      const isMatch = !filtered || matches(c);
      if (!isMatch && builtKids.length === 0) return null;
      if (isMatch) matched++;
      if (emitted >= limit) { truncated = true; return null; }
      emitted++;
      const node = {
        ownerId: c.ownerId,
        name: c.name,
        kind: c.kind,
        source: componentSource(c),
        childCount: c.childCount,
        elements: elementCounts.get(c.ownerId) || 0
      };
      if (c.hasKey) node.key = c.key;
      if (c.route) node.route = c.route;
      if (filtered) node.match = isMatch;
      if (builtKids.length > 0) node.children = builtKids;
      return node;
    }

    const tree = [];
    for (let i = 0; i < roots.length; i++) {
      const b = build(roots[i]);
      if (b) tree.push(b);
    }
    return {
      route: getRoute(),
      total: all.length,
      matched: filtered ? matched : all.length,
      truncated: truncated,
      components: tree,
      timestamp: new Date().toISOString()
    };
  }

  // resolveComponent maps ownerId, ref, selector or name (+ key) to one component.
  function resolveComponent(params, all) {
    const direct = ownerIdOf(params.ownerId);
    if (direct) return { id: direct };
    const ref = typeof params.ref === "string" ? params.ref : "";
    const selector = typeof params.selector === "string" ? params.selector : "";
    if (ref || selector) {
      const el = resolveTarget(ref, selector);
      if (!el) return { error: "No element found for " + (ref ? "ref:" + ref : selector) };
      const owned = typeof el.closest === "function" ? el.closest("[data-fw-owner]") : null;
      if (!owned) return { error: "Element is not inside a component (no data-fw-owner ancestor); is the app built with -tags fwdev?" };
      return { id: ownerIdOf(owned.getAttribute("data-fw-owner")) };
    }
    const name = typeof params.name === "string" ? params.name : "";
    if (!name) return { error: "pass ownerId, ref, selector, or name (with key for list rows)" };
    const hasKey = params.key !== undefined && params.key !== null && params.key !== "";
    // The best non-empty tier wins, so "HomePage" resolves ui.HomePage and not
    // the closures declared inside it.
    const tiers = [[], [], [], []];
    for (let i = 0; i < all.length; i++) {
      const c = all[i];
      const tier = componentNameTier(c, name);
      if (tier === 0) continue;
      if (hasKey && !(c.hasKey && String(c.key) === String(params.key))) continue;
      tiers[tier].push(c);
    }
    let found = tiers[1];
    if (found.length === 0) found = tiers[2];
    if (found.length === 0) found = tiers[3];
    if (found.length === 0) return { error: "No component named " + name + (hasKey ? " with key " + params.key : "") };
    if (found.length > 1) {
      return {
        error: found.length + " components match " + name + "; pass key or ownerId",
        candidates: found.slice(0, 20).map((c) => ({ ownerId: c.ownerId, name: c.name, kind: c.kind, key: c.hasKey ? c.key : undefined, source: componentSource(c), elements: ownerElements(c.ownerId).length }))
      };
    }
    return { id: found[0].ownerId };
  }

  function roundBox(n) { return Math.round(n * 100) / 100; }

  function componentBox(els) {
    let left = Infinity, top = Infinity, right = -Infinity, bottom = -Infinity;
    const rects = [];
    for (let i = 0; i < els.length; i++) {
      if (typeof els[i].getBoundingClientRect !== "function") continue;
      const r = els[i].getBoundingClientRect();
      if (!r || (r.width === 0 && r.height === 0)) continue;
      rects.push({ x: roundBox(r.left), y: roundBox(r.top), width: roundBox(r.width), height: roundBox(r.height) });
      left = Math.min(left, r.left); top = Math.min(top, r.top);
      right = Math.max(right, r.right); bottom = Math.max(bottom, r.bottom);
    }
    if (rects.length === 0) return null;
    const vw = window.innerWidth || 0, vh = window.innerHeight || 0;
    return {
      x: roundBox(left), y: roundBox(top),
      width: roundBox(right - left), height: roundBox(bottom - top),
      pageX: roundBox(left + (window.scrollX || 0)), pageY: roundBox(top + (window.scrollY || 0)),
      viewport: { width: vw, height: vh },
      inViewport: right > 0 && bottom > 0 && left < vw && top < vh,
      rects: rects
    };
  }

  const VOID_TAGS = { AREA: 1, BASE: 1, BR: 1, COL: 1, EMBED: 1, HR: 1, IMG: 1, INPUT: 1, LINK: 1, META: 1, SOURCE: 1, TRACK: 1, WBR: 1 };

  function escapeText(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }

  function escapeAttr(s) {
    return String(s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }

  // serializeRedacted writes node as markup, replacing the values a person should
  // not see (credential-like attributes, password and hidden inputs, script and
  // style bodies) with [redacted]. It walks the live nodes and never sets markup
  // on the page, so it stays inside the strict CSP the dev client keeps.
  function serializeRedacted(node, state) {
    if (node.nodeType === 3) return escapeText(node.textContent || "");
    if (node.nodeType === 8) return "<!--" + (node.data || node.textContent || "") + "-->";
    if (node.nodeType !== 1) return "";
    const tag = (node.tagName || "").toUpperCase();
    const name = tag.toLowerCase();
    const typ = tag === "INPUT" ? (node.getAttribute("type") || "").toLowerCase() : "";
    let out = "<" + name;
    const attrs = node.attributes ? Array.prototype.slice.call(node.attributes) : [];
    for (let i = 0; i < attrs.length; i++) {
      let v = attrs[i].value;
      const sensitive = SENSITIVE_ATTR.test(attrs[i].name) ||
        (tag === "INPUT" && attrs[i].name === "value" && (typ === "password" || typ === "hidden"));
      if (sensitive && v !== "" && v !== "[redacted]") {
        v = "[redacted]";
        state.redactions++;
      }
      out += " " + attrs[i].name + '="' + escapeAttr(v) + '"';
    }
    out += ">";
    if (VOID_TAGS[tag]) return out;
    if (tag === "SCRIPT" || tag === "STYLE" || tag === "TEMPLATE") {
      if (node.textContent) {
        state.redactions++;
        out += "[redacted]";
      }
      return out + "</" + name + ">";
    }
    const kids = node.childNodes || [];
    for (let i = 0; i < kids.length; i++) out += serializeRedacted(kids[i], state);
    return out + "</" + name + ">";
  }

  function redactedHTML(els, cap) {
    const state = { redactions: 0 };
    const parts = [];
    for (let i = 0; i < els.length; i++) parts.push(serializeRedacted(els[i], state));
    const redactions = state.redactions;
    let html = parts.join("\n");
    let truncated = false;
    if (html.length > cap) {
      truncated = true;
      html = html.slice(0, cap) + "...[truncated " + (html.length - cap) + " chars]";
    }
    return { html: html, truncated: truncated, redactions: redactions };
  }

  function componentCausal(d) {
    const dt = getDT();
    const events = (dt && typeof dt.causalTrace === "function") ? (dt.causalTrace() || []) : [];
    const keys = new Set();
    (d.reads || []).forEach((r) => { if (r && r.key) keys.add(r.key); });
    const out = [];
    for (let i = 0; i < events.length; i++) {
      const ev = events[i];
      if (!ev || typeof ev !== "object") continue;
      const target = typeof ev.target === "string" ? ev.target : "";
      const detail = typeof ev.detail === "string" ? ev.detail : "";
      const mentions = d.name && (target.indexOf(d.name) !== -1 || detail.indexOf(d.name) !== -1);
      if (keys.has(target) || mentions) {
        out.push({ kind: typeof ev.kind === "string" ? ev.kind : "", target: target, detail: detail });
      }
    }
    return out.slice(-16);
  }

  function handleComponentRPC(params) {
    const dt = componentAPI("component");
    const all = (typeof dt.components === "function" ? dt.components() : []) || [];
    const res = resolveComponent(params, all);
    if (res.error) {
      const miss = { found: false, error: res.error, route: getRoute() };
      if (res.candidates) miss.candidates = res.candidates;
      return miss;
    }
    const d = dt.component(res.id);
    if (!d) {
      return { found: false, error: "component " + res.id + " is not registered (it may have been disposed)", ownerId: res.id, route: getRoute() };
    }
    const els = ownerElements(res.id);
    const rawCap = Number(params.maxHtmlBytes) || COMPONENT_HTML_DEFAULT;
    const cap = Math.max(200, Math.min(COMPONENT_HTML_MAX, rawCap));
    const html = redactedHTML(els, cap);
    const effects = (d.effects || []).map((e) => {
      const out = { name: e.name, kind: e.kind, runs: e.runs, lastDurationMs: e.lastDurationMs };
      if (e.runs > 0) out.lastRunAgoMs = Math.max(0, Math.round((d.nowMs - e.lastRunMs) * 100) / 100);
      return out;
    });
    const out = {
      found: true,
      ownerId: d.ownerId,
      parentId: d.parentId || undefined,
      name: d.name,
      kind: d.kind,
      source: { file: d.file || "", line: d.line || 0, text: componentSource(d) },
      childCount: d.childCount,
      reads: d.reads || [],
      effects: effects,
      rootElements: els.length,
      html: html.html,
      htmlTruncated: html.truncated,
      redactions: html.redactions,
      boundingBox: componentBox(els),
      causal: componentCausal(d),
      unavailable: COMPONENT_UNAVAILABLE,
      route: getRoute(),
      timestamp: new Date().toISOString()
    };
    if (d.hasKey) out.key = d.key;
    if (d.route) out.pageRoute = d.route;
    return out;
  }

  function clearComponentHighlight() {
    if (componentHighlightTimer) { clearTimeout(componentHighlightTimer); componentHighlightTimer = 0; }
    const old = document.querySelectorAll("[" + COMPONENT_HIGHLIGHT_ATTR + "]");
    for (let i = 0; i < old.length; i++) {
      if (old[i].parentNode) old[i].parentNode.removeChild(old[i]);
    }
  }

  function styleBox(el, left, top, width, height, border, fill) {
    const s = el.style;
    s.setProperty("position", "fixed");
    s.setProperty("left", left + "px");
    s.setProperty("top", top + "px");
    s.setProperty("width", width + "px");
    s.setProperty("height", height + "px");
    s.setProperty("box-sizing", "border-box");
    s.setProperty("pointer-events", "none");
    s.setProperty("z-index", "2147483647");
    s.setProperty("border", "2px solid " + border);
    s.setProperty("background", fill);
  }

  function handleHighlightRPC(params) {
    if (params.clear === true) {
      clearComponentHighlight();
      return { highlighted: false, cleared: true };
    }
    const dt = componentAPI("components");
    const all = dt.components() || [];
    const res = resolveComponent(params, all);
    if (res.error) {
      const miss = { highlighted: false, error: res.error };
      if (res.candidates) miss.candidates = res.candidates;
      return miss;
    }
    const comp = all.find((c) => c.ownerId === res.id);
    const els = ownerElements(res.id);
    if (els.length === 0) {
      return { highlighted: false, ownerId: res.id, name: comp ? comp.name : "", error: "component has no tagged root elements (it renders nothing, or the app is not a fwdev build)" };
    }
    clearComponentHighlight();
    if (params.scroll !== false && typeof els[0].scrollIntoView === "function") {
      els[0].scrollIntoView({ block: "center", inline: "nearest" });
    }
    // A managed agent session draws the outline with CDP Overlay from the dev
    // server (component_overlay.go), so its page gets no DOM nodes. A person's
    // tab keeps the DOM outline.
    const drawDOM = window.__FW_AGENT_SESSION__ !== true;
    const host = document.body || document.documentElement;
    const rects = [];
    for (let i = 0; i < els.length; i++) {
      const r = els[i].getBoundingClientRect();
      if (!r || (r.width === 0 && r.height === 0)) continue;
      rects.push({ x: roundBox(r.left), y: roundBox(r.top), width: roundBox(r.width), height: roundBox(r.height) });
      if (!drawDOM) continue;
      const box = document.createElement("div");
      box.setAttribute(COMPONENT_HIGHLIGHT_ATTR, "box");
      box.setAttribute("data-fw-devtools-overlay", "true");
      styleBox(box, r.left, r.top, r.width, r.height, "#f97316", "rgba(249, 115, 22, 0.14)");
      host.appendChild(box);
      if (rects.length === 1) {
        const label = document.createElement("div");
        label.setAttribute(COMPONENT_HIGHLIGHT_ATTR, "label");
        label.setAttribute("data-fw-devtools-overlay", "true");
        label.textContent = (typeof params.label === "string" && params.label) ? params.label : ((comp ? comp.name : "component") + " #" + res.id);
        const ls = label.style;
        ls.setProperty("position", "fixed");
        ls.setProperty("left", Math.max(0, r.left) + "px");
        ls.setProperty("top", Math.max(0, r.top - 20) + "px");
        ls.setProperty("pointer-events", "none");
        ls.setProperty("z-index", "2147483647");
        ls.setProperty("font", "12px/18px monospace");
        ls.setProperty("padding", "0 6px");
        ls.setProperty("color", "#fff");
        ls.setProperty("background", "#f97316");
        host.appendChild(label);
      }
    }
    if (rects.length === 0) {
      return { highlighted: false, ownerId: res.id, name: comp ? comp.name : "", error: "component root elements have no layout box" };
    }
    const rawDur = params.durationMs === undefined ? 3000 : Number(params.durationMs);
    const dur = isFinite(rawDur) ? Math.max(0, Math.min(60000, rawDur)) : 3000;
    if (dur > 0) {
      componentHighlightTimer = setTimeout(clearComponentHighlight, dur);
    }
    return { highlighted: true, ownerId: res.id, name: comp ? comp.name : "", rects: rects, durationMs: dur, rootElements: els.length };
  }
`
