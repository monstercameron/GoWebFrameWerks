package devserver

// The scripts below run through Runtime.evaluate and Runtime.callFunctionOn in
// managed browsers, so the dev client needs only the ref hook for them.

// jsElementInfo defines fwInfo(el, components, want, scope): what fw_snapshot
// and fw_a11y_audit report about an element. It gives the element a ref, the
// same one the page-built snapshot would, when want is set or it has an id.
const jsElementInfo = jsDescribe + `
function fwComponents(){
  var m = {};
  try {
    var dt = window.__FW_DEVTOOLS__;
    (dt && dt.components ? dt.components() || [] : []).forEach(function(c){ m[c.ownerId] = c; });
  } catch (_) {}
  return m;
}
function fwRef(e){ return window.__FW_ASSIGN_REFS__ ? window.__FW_ASSIGN_REFS__([e])[0] : ""; }
function fwInfo(e, comps, want, scope){
  if (!e || e.nodeType !== 1) return { skip: true };
  var info = {
    tag: e.tagName.toLowerCase(), element: describe(e),
    overlay: !!e.closest("#fw-dev-error-overlay"),
    inScope: !scope || scope === e || scope.contains(e)
  };
  var host = e.closest("[data-fw-owner]");
  if (host) {
    info.ownerId = Number(host.getAttribute("data-fw-owner")) || 0;
    var c = comps[info.ownerId];
    if (c) {
      info.component = c.name || "";
      if (c.file) info.source = c.file + (c.line ? ":" + c.line : "");
    }
  }
  if ((want || e.id) && !info.overlay) info.ref = fwRef(e);
  return info;
}
function fwScope(ref){
  if (!ref) return null;
  var refs = window.__FW_REFS__;
  var el = refs && refs.get(ref);
  return el && el.isConnected ? el : null;
}`

// annotateFn is called on the document with a list of want flags, the scope ref
// and then the elements to describe.
const annotateFn = `function(want, scopeRef){
  ` + jsElementInfo + `
  var comps = fwComponents(), scope = fwScope(scopeRef);
  return Array.prototype.slice.call(arguments, 2).map(function(e, i){ return fwInfo(e, comps, want[i], scope); });
}`

// jsContrast defines fwContrast(elements, report): WCAG AA text contrast from
// computed colours. Chrome no longer checks contrast over the protocol. Text on
// a background image is skipped, as its background is unknown, and so is text
// whose colours forced-colours mode picks.
const jsContrast = `
function fwContrast(elements, report){
  var canvas = document.createElement("canvas");
  canvas.width = canvas.height = 1;
  var ctx = canvas.getContext("2d", { willReadFrequently: true });
  function rgba(css){
    ctx.clearRect(0, 0, 1, 1);
    ctx.fillStyle = css;
    ctx.fillRect(0, 0, 1, 1);
    var d = ctx.getImageData(0, 0, 1, 1).data;
    return [d[0], d[1], d[2], d[3] / 255];
  }
  function over(top, under){
    return [0, 1, 2].map(function(i){ return top[i] * top[3] + under[i] * (1 - top[3]); }).concat(1);
  }
  function luminance(c){
    var v = [0, 1, 2].map(function(i){ var x = c[i] / 255; return x <= 0.04045 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); });
    return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2];
  }
  var probe = document.createElement("span");
  probe.style.color = "Canvas";
  document.body.appendChild(probe);
  var base = rgba(getComputedStyle(probe).color);
  probe.remove();
  var forced = matchMedia("(forced-colors: active)").matches;
  elements.forEach(function(e){
    var hasText = Array.prototype.some.call(e.childNodes, function(n){ return n.nodeType === 3 && n.textContent.trim(); });
    if (!hasText || e.closest("option,:disabled,[aria-disabled=true],[inert]")) return;
    if (e.checkVisibility && !e.checkVisibility({ visibilityProperty: true, opacityProperty: true })) return;
    var box = e.getBoundingClientRect();
    if (box.width <= 1 || box.height <= 1) return;
    var style = getComputedStyle(e);
    if (forced && style.forcedColorAdjust !== "none") return;
    var layers = [], opacity = 1;
    for (var n = e; n; n = n.parentElement) {
      var s = getComputedStyle(n);
      opacity *= Number(s.opacity);
      if (layers.length && layers[layers.length - 1][3] === 1) continue;
      if (s.backgroundImage !== "none") return;
      var c = rgba(s.backgroundColor);
      if (c[3] > 0) layers.push(c);
    }
    var background = layers.reduceRight(function(under, top){ return over(top, under); }, base);
    var color = rgba(style.color);
    color[3] *= opacity;
    var a = luminance(over(color, background)), b = luminance(background);
    var ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    var size = parseFloat(style.fontSize), weight = Number(style.fontWeight);
    var threshold = size >= 24 || (size >= 18.66 && weight >= 700) ? 3 : 4.5;
    if (ratio >= threshold) return;
    report(e, "text contrast is " + ratio.toFixed(2) + ":1, below the " + threshold + ":1 of WCAG AA",
      { contrastRatio: Math.round(ratio * 100) / 100, thresholdAA: threshold, fontSize: style.fontSize, fontWeight: style.fontWeight });
  });
}`

// auditScanFn checks what the DOM and computed styles show: broken ARIA and
// label references, focusable elements under aria-hidden, widgets with no tab stop,
// duplicate IDs and text contrast. It also lists the tab stops in document order.
const auditScanFn = `function(scopeRef){
  ` + jsElementInfo + jsContrast + `
  var scope = fwScope(scopeRef);
  if (scopeRef && !scope) return { unknownRef: true };
  var comps = fwComponents(), findings = [];
  function add(el, kind, message, details){
    var info = fwInfo(el, comps, true, scope);
    if (info.overlay) return;
    findings.push({ kind: kind, message: message, details: details, info: info });
  }
  function visible(e){
    return e.checkVisibility ? e.checkVisibility({ visibilityProperty: true }) : e.getClientRects().length > 0;
  }
  var all = Array.prototype.slice.call(document.querySelectorAll("*")).filter(function(e){ return !e.closest("#fw-dev-error-overlay"); });
  var native = "a[href],area[href],button,input:not([type=hidden]),select,textarea,summary,iframe,audio[controls],video[controls],[contenteditable]:not([contenteditable=false])";
  var widgets = ["button","link","checkbox","radio","switch","textbox","searchbox","combobox","slider","spinbutton","menuitem","menuitemcheckbox","menuitemradio","option","tab","treeitem"];
  var composite = ["menuitem","menuitemcheckbox","menuitemradio","option","tab","treeitem"];
  var tabbable = [], ids = new Map();
  all.forEach(function(e){
    if (e.id) { if (!ids.has(e.id)) ids.set(e.id, []); ids.get(e.id).push(e); }
    if (!visible(e)) return;
    ["aria-labelledby", "aria-describedby"].forEach(function(attr){
      var v = (e.getAttribute(attr) || "").trim();
      if (!v) return;
      var root = e.getRootNode();
      var missing = v.split(/\s+/).filter(function(id){ return !(root.getElementById || document.getElementById).call(root.getElementById ? root : document, id); });
      if (missing.length) add(e, "broken-aria-reference", attr + " names " + missing.map(function(m){ return JSON.stringify(m); }).join(", ") + ", and no element has that id", { attribute: attr, missing: missing });
    });
    if (e.tagName === "LABEL" && e.htmlFor) {
      var scoped = e.getRootNode();
      if (!(scoped.getElementById ? scoped.getElementById(e.htmlFor) : document.getElementById(e.htmlFor))) add(e, "form-label", "label for=" + JSON.stringify(e.htmlFor) + " names no element", { attribute: "for", missing: [e.htmlFor] });
    }
    var focusable = e.matches(native) || e.hasAttribute("tabindex");
    var disabled = e.matches(":disabled") || e.getAttribute("aria-disabled") === "true";
    var hidden = e.closest('[aria-hidden="true"]');
    if (focusable && e.tabIndex >= 0 && !e.matches(":disabled") && !e.closest("[inert]")) {
      tabbable.push(e);
      if (hidden) add(e, "hidden-focusable", "the element takes keyboard focus but aria-hidden removes it from the accessibility tree", { hiddenBy: describe(hidden) });
    }
    var role = (e.getAttribute("role") || "").trim().split(/\s+/)[0];
    if (!focusable && !disabled && !hidden && widgets.indexOf(role) >= 0 &&
        !(composite.indexOf(role) >= 0 && e.closest("[aria-activedescendant]")) &&
        !(e.parentElement && e.parentElement.closest(native)) && !e.querySelector(native + ",[tabindex]")) {
      add(e, "not-focusable", "role=" + role + " has no tabindex, so the keyboard cannot reach it", { role: role });
    }
  });
  fwContrast(all, function(e, message, details){ add(e, "low-contrast", message, details); });
  ids.forEach(function(els, id){
    if (els.length > 1) add(els[1], "duplicate-id", "id " + JSON.stringify(id) + " is on " + els.length + " elements", { id: id, elements: els.map(describe) });
  });
  // A radio group is one tab stop.
  var groups = new Set();
  tabbable = tabbable.filter(function(e){
    if (e.type !== "radio" || !e.name) return true;
    var checked = tabbable.some(function(o){ return o.type === "radio" && o.name === e.name && o.form === e.form && o.checked; });
    if (checked) return e.checked;
    var key = (e.form ? e.form.id : "") + "/" + e.name;
    if (groups.has(key)) return false;
    groups.add(key);
    return true;
  });
  return {
    findings: findings,
    tabStops: tabbable.map(fwRef),
    route: location.pathname + location.search + location.hash,
    colorScheme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light",
    forcedColors: matchMedia("(forced-colors: active)").matches,
    reducedMotion: matchMedia("(prefers-reduced-motion: reduce)").matches
  };
}`

// walkStartExpr remembers the focused element and puts the start of sequential
// focus navigation at the top of the document.
const walkStartExpr = `(function(){
  window.__fwA11yFocus = document.activeElement;
  var s = document.createElement("span");
  s.tabIndex = -1;
  document.body.prepend(s);
  s.focus();
  s.remove();
})()`

// walkEndExpr gives focus back to the element that had it before the walk.
const walkEndExpr = `(function(){
  var e = window.__fwA11yFocus;
  delete window.__fwA11yFocus;
  if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
  if (e && e !== document.body && e.isConnected && e.focus) e.focus();
})()`

// focusStopExpr describes the focused element, looking through shadow roots.
const focusStopExpr = `(function(){
  ` + jsElementInfo + jsAccessibleName + `
  var e = document.activeElement;
  while (e && e.shadowRoot && e.shadowRoot.activeElement) e = e.shadowRoot.activeElement;
  if (!e || e === document.body || e === document.documentElement) return { body: true };
  var info = fwInfo(e, fwComponents(), true, null);
  info.name = (fwAccessibleName(e, !e.matches("input,select,textarea")) || fwCollapse(String(e.value || ""))).slice(0, 60);
  info.text = fwCollapse(e.textContent || "").slice(0, 60);
  info.role = e.getAttribute("role") || "";
  return info;
})()`

// trapContainerFn is called on the document with the scope ref and the refs of a
// focus loop. It returns the dialog holding them, or their closest common
// ancestor.
const trapContainerFn = `function(scopeRef, refs){
  ` + jsElementInfo + `
  var els = refs.map(function(r){ return window.__FW_REFS__.get(r); }).filter(Boolean);
  if (!els.length) return { skip: true };
  var box = els[0].closest("dialog,[role=dialog],[role=alertdialog]") || els[0].parentElement;
  while (box && !els.every(function(e){ return box.contains(e); })) box = box.parentElement;
  var scope = fwScope(scopeRef);
  var info = fwInfo(box || document.body, fwComponents(), true, scope);
  if (scope && box && box.contains(scope)) info.inScope = true;
  return info;
}`
