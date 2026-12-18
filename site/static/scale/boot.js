"use strict";
(function () {
  const __fwBatches = new Map();
  let __fwNextBatchId = 1;
  const __fwDOMParser = typeof DOMParser === "function" ? new DOMParser() : null;
  function __fwParseHTML(html, parent) {
    const frag = document.createDocumentFragment();
    if (!html) return frag;
    if (!__fwDOMParser) {
      frag.appendChild(document.createTextNode(html));
      return frag;
    }
    const isSVG = parent && parent.namespaceURI === "http://www.w3.org/2000/svg";
    let tag = parent && parent.tagName ? parent.tagName.toLowerCase() : "";
    if (!tag) {
      const m = /^\s*<([a-zA-Z]+)/.exec(html);
      const first = m ? m[1].toLowerCase() : "";
      if (first === "tr") tag = "tbody";
      else if (first === "td" || first === "th") tag = "tr";
      else if (
        first === "thead" ||
        first === "tbody" ||
        first === "tfoot" ||
        first === "colgroup" ||
        first === "caption"
      ) {
        tag = "table";
      } else if (first === "col") tag = "colgroup";
      else if (first === "option" || first === "optgroup") tag = "select";
    }
    let doc;
    let container;
    if (isSVG) {
      doc = __fwDOMParser.parseFromString(
        '<svg xmlns="http://www.w3.org/2000/svg">' + html + "</svg>",
        "image/svg+xml"
      );
      if (doc.getElementsByTagName("parsererror").length > 0) {
        throw new Error("SVG fragment parse failed");
      }
      container = doc.documentElement;
    } else if (tag === "tbody" || tag === "thead" || tag === "tfoot") {
      doc = __fwDOMParser.parseFromString("<table><" + tag + ">" + html + "</" + tag + "></table>", "text/html");
      container = doc.querySelector(tag);
    } else if (tag === "tr") {
      doc = __fwDOMParser.parseFromString("<table><tbody><tr>" + html + "</tr></tbody></table>", "text/html");
      container = doc.querySelector("tr");
    } else if (tag === "table") {
      doc = __fwDOMParser.parseFromString("<table>" + html + "</table>", "text/html");
      container = doc.querySelector("table");
    } else if (tag === "colgroup") {
      doc = __fwDOMParser.parseFromString("<table><colgroup>" + html + "</colgroup></table>", "text/html");
      container = doc.querySelector("colgroup");
    } else if (tag === "select") {
      doc = __fwDOMParser.parseFromString("<select>" + html + "</select>", "text/html");
      container = doc.querySelector("select");
    } else {
      doc = __fwDOMParser.parseFromString(html, "text/html");
      container = doc.body;
    }
    if (container) {
      while (container.firstChild) {
        frag.appendChild(document.adoptNode(container.firstChild));
      }
    }
    return frag;
  }
  window.__FW_DOM__ = {
    mountHTML(parent, before, html, needEls, captureChildren) {
      const frag = __fwParseHTML(html, parent);
      let id = 0;
      if (needEls || captureChildren) {
        const arr = needEls ? Array.from(frag.querySelectorAll("*")) : Array.from(frag.children);
        id = __fwNextBatchId++;
        __fwBatches.set(id, arr);
      }
      if (parent) {
        if (before) parent.insertBefore(frag, before);
        else parent.appendChild(frag);
      }
      return id;
    },
    getEl(batchId, idx) {
      const arr = __fwBatches.get(batchId);
      return arr ? arr[idx] : undefined;
    },
    clearParent(parent, batchId) {
      parent.textContent = "";
      if (batchId) __fwBatches.delete(batchId);
    },
    freeBatch(batchId) {
      if (batchId) __fwBatches.delete(batchId);
    },
    removeRow(batchId, idx, count) {
      const arr = __fwBatches.get(batchId);
      if (!arr) return;
      const el = arr[idx];
      if (el && el.parentNode) el.parentNode.removeChild(el);
      const end = idx + (count || 1);
      for (let i = idx; i < end && i < arr.length; i++) arr[i] = null;
    },
    swapRows(batchIdA, idxA, batchIdB, idxB) {
      const arrA = __fwBatches.get(batchIdA);
      const arrB = __fwBatches.get(batchIdB);
      if (!arrA || !arrB) return;
      const a = arrA[idxA];
      const b = arrB[idxB];
      if (!a || !b || a === b) return;
      const p = a.parentNode;
      if (!p || b.parentNode !== p) return;
      const aNext = a.nextSibling;
      if (aNext === b) p.insertBefore(b, a);
      else if (b.nextSibling === a) p.insertBefore(a, b);
      else {
        p.insertBefore(a, b.nextSibling);
        p.insertBefore(b, aNext);
      }
    },
    flushOps(opBytes, opCount, strData) {
      if (!opCount) return;
      const ops = new Int32Array(opBytes.buffer, opBytes.byteOffset, opCount * 5);
      for (let i = 0, p = 0; i < opCount; i++, p += 5) {
        const op = ops[p];
        const bid = ops[p + 1];
        if (op === 9) {
          __fwBatches.delete(bid);
          continue;
        }
        const arr = __fwBatches.get(bid);
        if (!arr) continue;
        const el = arr[ops[p + 2]];
        if (!el) continue;
        const off = ops[p + 3];
        const len = ops[p + 4];
        const s = len > 0 ? strData.slice(off, off + len) : "";
        switch (op) {
          case 1: {
            const fc = el.firstChild;
            if (fc && fc.nodeType === 3) fc.nodeValue = s;
            else el.textContent = s;
            break;
          }
          case 2:
            if (typeof el.className === "string") el.className = s;
            else el.setAttribute("class", s);
            break;
          case 3: {
            const sep = s.indexOf("\0");
            if (sep > 0) el.setAttribute(s.slice(0, sep), s.slice(sep + 1));
            break;
          }
          case 4:
            el.removeAttribute(s);
            break;
          case 5:
            el.classList.add(s);
            break;
          case 6:
            el.classList.remove(s);
            break;
          case 7: {
            const sep = s.indexOf("\0");
            if (sep > 0) el.style.setProperty(s.slice(0, sep), s.slice(sep + 1));
            break;
          }
          case 8:
            if (el.parentNode) el.parentNode.removeChild(el);
            arr[ops[p + 2]] = null;
            break;
        }
      }
    }
  };

  const wasmURL = new URL("./scale.wasm", window.location.href).href;
  const wasmExecURL = new URL("./wasm_exec.js", window.location.href).href;
  const workerURL = new URL("./worker.js", window.location.href).href;
  const buildHash = "1.0.0-scale";

  async function compileWasmModule(url) {
    if (typeof WebAssembly.compileStreaming === "function") {
      try {
        return await WebAssembly.compileStreaming(fetch(url));
      } catch (_) {
        // Fall back when the static host omits application/wasm MIME type or streaming fails.
      }
    }
    const resp = await fetch(url);
    if (!resp.ok) throw new Error("HTTP " + resp.status + " fetching " + url);
    const bytes = await resp.arrayBuffer();
    return await WebAssembly.compile(bytes);
  }

  (async function boot() {
    try {
      const wasmModule = await compileWasmModule(wasmURL);
      window.__FW_LOADER__ = {
        loaderURL: workerURL,
        workerURL: workerURL,
        module: wasmModule,
        wasmModule: wasmModule,
        wasmURL: wasmURL,
        wasmExecURL: wasmExecURL,
        buildHash: buildHash,
        spawnWorker() {
          if (typeof Worker !== "function") throw new Error("Web Workers unavailable");
          const worker = new Worker(workerURL);
          worker.postMessage({
            type: "fw-init",
            module: wasmModule,
            wasmExecURL: wasmExecURL
          });
          return worker;
        }
      };
      window.__FW_WASM_MODULE__ = wasmModule;

      const go = new Go();
      const instance = await WebAssembly.instantiate(wasmModule, go.importObject);
      if (instance && instance.exports && instance.exports.mem) {
        window.__FW_WASM_MEMORY__ = instance.exports.mem;
      }
      go.run(instance);
    } catch (err) {
      const el = document.getElementById("fw-boot-status");
      if (el) {
        el.textContent =
          "Failed to load scale.wasm: " + (err && err.message ? err.message : String(err));
      }
    }
  })();
})();
