package devserver

// jsAccessibleName defines fwAccessibleName(el, fromContent): the accessible
// name the page's own snapshot and the focus walk give an element. fromContent
// says whether the element's content may name it. Hidden text is left out, except
// under a hidden element that aria-labelledby names (accname 1.2, step 2A).
// Chrome's accessibility tree, which fw_snapshot uses in a managed browser, needs
// none of this. testkit/accname.go computes the same names for tests.
const jsAccessibleName = `
  function fwAttr(e, name) {
    const v = e && typeof e.getAttribute === "function" ? e.getAttribute(name) : "";
    return typeof v === "string" ? v.trim() : "";
  }

  function fwStyleOf(e) {
    try { return typeof window.getComputedStyle === "function" ? window.getComputedStyle(e) : null; } catch (_) { return null; }
  }

  // fwHides reports whether e hides everything inside it.
  function fwHides(e) {
    if (e.hidden || e.inert || fwAttr(e, "aria-hidden").toLowerCase() === "true") return true;
    const st = fwStyleOf(e);
    return Boolean(st) && st.display === "none";
  }

  // fwHiddenFrom reports whether e is hidden while the element it names is not.
  function fwHiddenFrom(e, subject) {
    const st = fwStyleOf(e);
    if (st && (st.visibility === "hidden" || st.visibility === "collapse")) return true;
    for (let n = e; n && !n.contains(subject); n = n.parentElement) {
      if (fwHides(n)) return true;
    }
    return false;
  }

  // fwNameText returns the text e adds to a name. opts.skip is the control being
  // named, inside its own label. opts.labelledBy stops a second aria-labelledby.
  // opts.readHidden reads hidden text as well.
  function fwNameText(e, opts) {
    const own = (opts.labelledBy ? "" : fwLabelledBy(e)) || fwAttr(e, "aria-label");
    if (own) return " " + own + " ";
    const kids = e.childNodes;
    if (!kids || typeof kids.length !== "number") return typeof e.textContent === "string" ? e.textContent : "";
    const st = opts.readHidden ? null : fwStyleOf(e);
    const shown = !st || (st.visibility !== "hidden" && st.visibility !== "collapse");
    let out = "";
    for (let i = 0; i < kids.length; i++) {
      const c = kids[i];
      if (c.nodeType === 3) {
        if (shown) out += c.textContent;
      } else if (c.nodeType === 1 && c !== opts.skip && !/^(script|style|template|noscript)$/i.test(c.tagName) && (opts.readHidden || !fwHides(c))) {
        out += fwNameText(c, opts);
      }
    }
    return out;
  }

  function fwCollapse(s) { return s.replace(/\s+/g, " ").trim(); }

  // fwRoot is the document or shadow root whose ids e can refer to.
  function fwRoot(e) {
    const root = typeof e.getRootNode === "function" ? e.getRootNode() : null;
    return root && typeof root.getElementById === "function" ? root : document;
  }

  function fwLabelledBy(e) {
    const ids = fwAttr(e, "aria-labelledby");
    if (!ids) return "";
    const root = fwRoot(e);
    return ids.split(/\s+/).map((id) => {
      const target = root.getElementById(id);
      return target ? fwCollapse(fwNameText(target, { labelledBy: true, readHidden: fwHiddenFrom(target, e) })) : "";
    }).filter(Boolean).join(" ");
  }

  // fwHiddenLabel reports whether label names nothing because it is hidden. As in
  // Chrome, aria-hidden and inert count only on the label itself.
  function fwHiddenLabel(label, e) {
    if (label.contains(e)) return false;
    if (fwHides(label)) return true;
    const st = fwStyleOf(label);
    if (st && st.visibility === "hidden") return true;
    for (let n = label.parentElement; n && !n.contains(e); n = n.parentElement) {
      const ps = fwStyleOf(n);
      if (n.hidden || (ps && ps.display === "none")) return true;
    }
    return false;
  }

  // fwLabelText returns null for an element without a label. One whose labels are
  // all hidden or empty has the name "", and Chrome looks no further.
  function fwLabelText(e) {
    const labels = [], id = fwAttr(e, "id"), root = fwRoot(e);
    if (id && typeof root.querySelectorAll === "function") {
      labels.push(...root.querySelectorAll('label[for="' + id.replace(/["\\]/g, "\\$&") + '"]'));
    }
    if (e.labels) labels.push(...e.labels);
    for (const label of labels) {
      const text = fwHiddenLabel(label, e) ? "" : fwCollapse(fwNameText(label, { skip: e }));
      if (text) return text;
    }
    return labels.length ? "" : null;
  }

  function fwAccessibleName(e, fromContent) {
    const own = fwLabelledBy(e) || fwAttr(e, "aria-label");
    if (own) return own;
    const label = fwLabelText(e);
    if (label !== null) return label;
    return (fromContent ? fwCollapse(fwNameText(e, {})).slice(0, 120) : "") ||
      fwAttr(e, "placeholder") || fwAttr(e, "alt") || fwAttr(e, "title");
  }
`
