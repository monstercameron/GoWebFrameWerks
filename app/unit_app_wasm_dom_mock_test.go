//go:build js && wasm

package app

import (
	"context"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func errCodeOf(err error) errcode.Code {
	c, _ := errcode.CodeOf(err)
	return c
}

// fakeDOM installs a self-contained, strict in-memory browser DOM on js.Global()
// for testing app/*_wasm.go inside Node.js gowasmexec. All js.Func handles are
// released and previous global values are restored by t.Cleanup.
type fakeDOM struct {
	t *testing.T

	jsFuncs []js.Func
	saved   map[string]savedGlobal

	doc  js.Value
	win  js.Value
	head js.Value
	body js.Value

	// Metrics for observable assertions.
	createElementCalls int
	createTextCalls    int
	createCommentCalls int
	templateHTMLCalls  int
	insertRuleCalls    int
	addListenerCalls   int
	remListenerCalls   int
	flushOpsCalls      int
	swapRowsCalls      int
	removeRowCalls     int
	clearParentCalls   int
	freeBatchCalls     int
	mountHTMLCalls     int

	// Behavior knobs for error-path tests.
	throwOnTemplateHTML bool
	throwOnInsertRule   bool

	hooks js.Value

	// Deterministic scheduler & observer queues (zero time.Sleep).
	nextTimerID    int
	timers         map[int]js.Value
	idleCallbacks  map[int]js.Value
	nextIdleID     int
	interObservers []js.Value
	mutObservers   []js.Value
	sessionStore   map[string]string
	sessionThrow   bool

	// Recorded bridge operations.
	bridgeOps []decodedBridgeOp

	// Internal JS helper object.
	bootstrap js.Value
}

type savedGlobal struct {
	val js.Value
	ex  bool
}

type decodedBridgeOp struct {
	op      int32
	batchID int32
	elemIdx int32
	str     string
}

const fakeDOMJS = `
(function() {
  function isVoid(tag) {
    switch (tag.toLowerCase()) {
      case "area": case "base": case "br": case "col": case "embed":
      case "hr": case "img": case "input": case "link": case "meta":
      case "param": case "source": case "track": case "wbr":
        return true;
    }
    return false;
  }

  function decodeEntities(s) {
    if (s.indexOf("&") < 0) return s;
    return s.replace(/&(#x[0-9a-fA-F]+|#[0-9]+|amp|lt|gt|quot|apos|nbsp);/g, function(m, ent) {
      if (ent === "amp") return "&";
      if (ent === "lt") return "<";
      if (ent === "gt") return ">";
      if (ent === "quot") return '"';
      if (ent === "apos") return "'";
      if (ent === "nbsp") return "\u00a0";
      if (ent[0] === "#") {
        var code = ent[1] === "x" || ent[1] === "X" ? parseInt(ent.slice(2), 16) : parseInt(ent.slice(1), 10);
        if (code > 0 && code <= 0x10FFFF) return String.fromCodePoint(code);
      }
      return m;
    });
  }

  function escapeText(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }

  function escapeAttr(s) {
    return String(s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }

  function FakeClassList(el) {
    this._el = el;
  }
  FakeClassList.prototype._list = function() {
    var s = this._el._attrs.get("class") || "";
    return s.trim() ? s.trim().split(/\s+/) : [];
  };
  FakeClassList.prototype._save = function(arr) {
    if (arr.length === 0) this._el._attrs.delete("class");
    else this._el._attrs.set("class", arr.join(" "));
  };
  FakeClassList.prototype.contains = function(cls) {
    return this._list().indexOf(cls) >= 0;
  };
  FakeClassList.prototype.add = function() {
    var arr = this._list();
    for (var i = 0; i < arguments.length; i++) {
      var c = arguments[i];
      if (c && arr.indexOf(c) < 0) arr.push(c);
    }
    this._save(arr);
  };
  FakeClassList.prototype.remove = function() {
    var arr = this._list();
    for (var i = 0; i < arguments.length; i++) {
      var idx = arr.indexOf(arguments[i]);
      if (idx >= 0) arr.splice(idx, 1);
    }
    this._save(arr);
  };
  FakeClassList.prototype.toggle = function(cls, force) {
    var arr = this._list();
    var idx = arr.indexOf(cls);
    var want = (force === undefined) ? (idx < 0) : !!force;
    if (want && idx < 0) arr.push(cls);
    if (!want && idx >= 0) arr.splice(idx, 1);
    this._save(arr);
    return want;
  };

  function FakeStyle() {
    this._props = new Map();
  }
  FakeStyle.prototype.setProperty = function(k, v) {
    if (v === "" || v === null || v === undefined) this._props.delete(k);
    else this._props.set(k, String(v));
  };
  FakeStyle.prototype.getPropertyValue = function(k) {
    return this._props.get(k) || "";
  };
  FakeStyle.prototype.removeProperty = function(k) {
    this._props.delete(k);
  };

  function FakeSheet(hooks) {
    this.cssRules = [];
    this._hooks = hooks;
  }
  FakeSheet.prototype.insertRule = function(rule, idx) {
    this._hooks.insertRuleCalls++;
    if (this._hooks.throwOnInsertRule) {
      throw new Error("SyntaxError: blocked insertRule");
    }
    if (idx === undefined || idx < 0 || idx > this.cssRules.length) idx = this.cssRules.length;
    this.cssRules.splice(idx, 0, { cssText: String(rule) });
    return idx;
  };

  function FakeNode(nodeType, doc) {
    this.nodeType = nodeType;
    this.ownerDocument = doc;
    this.parentNode = null;
    this.childNodes = [];
    this._listeners = [];
  }
  Object.defineProperty(FakeNode.prototype, "firstChild", {
    get: function() { return this.childNodes.length ? this.childNodes[0] : null; }
  });
  Object.defineProperty(FakeNode.prototype, "lastChild", {
    get: function() { return this.childNodes.length ? this.childNodes[this.childNodes.length - 1] : null; }
  });
  Object.defineProperty(FakeNode.prototype, "nextSibling", {
    get: function() {
      if (!this.parentNode) return null;
      var arr = this.parentNode.childNodes;
      var i = arr.indexOf(this);
      return (i >= 0 && i + 1 < arr.length) ? arr[i + 1] : null;
    }
  });
  Object.defineProperty(FakeNode.prototype, "previousSibling", {
    get: function() {
      if (!this.parentNode) return null;
      var arr = this.parentNode.childNodes;
      var i = arr.indexOf(this);
      return i > 0 ? arr[i - 1] : null;
    }
  });
  Object.defineProperty(FakeNode.prototype, "parentElement", {
    get: function() {
      return (this.parentNode && this.parentNode.nodeType === 1) ? this.parentNode : null;
    }
  });
  FakeNode.prototype.appendChild = function(child) {
    if (!child) return child;
    if (child.nodeType === 11) {
      var moved = child.childNodes.slice();
      for (var i = 0; i < moved.length; i++) this.appendChild(moved[i]);
      return child;
    }
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  };
  FakeNode.prototype.insertBefore = function(child, ref) {
    if (!ref) return this.appendChild(child);
    if (child.nodeType === 11) {
      var moved = child.childNodes.slice();
      for (var i = 0; i < moved.length; i++) this.insertBefore(moved[i], ref);
      return child;
    }
    if (child.parentNode) child.parentNode.removeChild(child);
    var idx = this.childNodes.indexOf(ref);
    if (idx < 0) return this.appendChild(child);
    child.parentNode = this;
    this.childNodes.splice(idx, 0, child);
    return child;
  };
  FakeNode.prototype.removeChild = function(child) {
    var idx = this.childNodes.indexOf(child);
    if (idx < 0) throw new Error("NotFoundError: child not found");
    this.childNodes.splice(idx, 1);
    child.parentNode = null;
    return child;
  };
  FakeNode.prototype.replaceWith = function(node) {
    if (!this.parentNode) return;
    var p = this.parentNode;
    p.insertBefore(node, this);
    p.removeChild(this);
  };
  FakeNode.prototype.addEventListener = function(type, fn, opts) {
    var capture = false;
    var passive = false;
    if (typeof opts === "boolean") capture = opts;
    else if (opts && typeof opts === "object") { capture = !!opts.capture; passive = !!opts.passive; }
    this._listeners.push({ type: type, fn: fn, capture: capture, passive: passive });
    this.ownerDocument._hooks.addListenerCalls++;
  };
  FakeNode.prototype.removeEventListener = function(type, fn, opts) {
    var capture = false;
    if (typeof opts === "boolean") capture = opts;
    else if (opts && typeof opts === "object") capture = !!opts.capture;
    for (var i = 0; i < this._listeners.length; i++) {
      var l = this._listeners[i];
      if (l.type === type && l.fn === fn && l.capture === capture) {
        this._listeners.splice(i, 1);
        this.ownerDocument._hooks.remListenerCalls++;
        return;
      }
    }
  };
  FakeNode.prototype.dispatchEvent = function(ev) {
    if (!ev) return true;
    ev.target = this;
    ev.defaultPrevented = false;
    ev._stopped = false;
    ev.preventDefault = function() { ev.defaultPrevented = true; };
    ev.stopPropagation = function() { ev._stopped = true; };
    var path = [];
    for (var cur = this; cur; cur = cur.parentNode) path.push(cur);
    // Capture phase: root -> target
    for (var i = path.length - 1; i >= 0 && !ev._stopped; i--) {
      var node = path[i];
      var ls = node._listeners.slice();
      for (var j = 0; j < ls.length; j++) {
        if (ls[j].type === ev.type && ls[j].capture) {
          ev.currentTarget = node;
          ls[j].fn(ev);
        }
      }
    }
    // Bubble phase: target -> root (unless non-bubbling)
    var bubbles = ev.bubbles !== false;
    for (var i = 0; i < path.length && !ev._stopped; i++) {
      if (i > 0 && !bubbles) break;
      var node = path[i];
      var ls = node._listeners.slice();
      for (var j = 0; j < ls.length; j++) {
        if (ls[j].type === ev.type && !ls[j].capture) {
          ev.currentTarget = node;
          ls[j].fn(ev);
        }
      }
    }
    return !ev.defaultPrevented;
  };
  FakeNode.prototype.listenerCount = function(type, capture) {
    var n = 0;
    for (var i = 0; i < this._listeners.length; i++) {
      var l = this._listeners[i];
      if ((type === undefined || l.type === type) && (capture === undefined || l.capture === capture)) n++;
    }
    return n;
  };

  function FakeText(data, doc) {
    FakeNode.call(this, 3, doc);
    this._data = String(data === undefined ? "" : data);
  }
  FakeText.prototype = Object.create(FakeNode.prototype);
  Object.defineProperty(FakeText.prototype, "nodeValue", {
    get: function() { return this._data; },
    set: function(v) { this._data = String(v === undefined || v === null ? "" : v); }
  });
  Object.defineProperty(FakeText.prototype, "data", {
    get: function() { return this._data; },
    set: function(v) { this._data = String(v === undefined || v === null ? "" : v); }
  });
  Object.defineProperty(FakeText.prototype, "textContent", {
    get: function() { return this._data; },
    set: function(v) { this._data = String(v === undefined || v === null ? "" : v); }
  });

  function FakeComment(data, doc) {
    FakeNode.call(this, 8, doc);
    this._data = String(data === undefined ? "" : data);
  }
  FakeComment.prototype = Object.create(FakeNode.prototype);
  Object.defineProperty(FakeComment.prototype, "nodeValue", {
    get: function() { return this._data; },
    set: function(v) { this._data = String(v === undefined || v === null ? "" : v); }
  });
  Object.defineProperty(FakeComment.prototype, "data", {
    get: function() { return this._data; },
    set: function(v) { this._data = String(v === undefined || v === null ? "" : v); }
  });

  function FakeFragment(doc) {
    FakeNode.call(this, 11, doc);
  }
  FakeFragment.prototype = Object.create(FakeNode.prototype);
  FakeFragment.prototype.querySelectorAll = function(sel) {
    return queryAll(this, sel, false);
  };
  FakeFragment.prototype.querySelector = function(sel) {
    var r = queryAll(this, sel, false);
    return r.length ? r[0] : null;
  };
  Object.defineProperty(FakeFragment.prototype, "children", {
    get: function() {
      var out = [];
      for (var i = 0; i < this.childNodes.length; i++) {
        if (this.childNodes[i].nodeType === 1) out.push(this.childNodes[i]);
      }
      return out;
    }
  });

  function serializeChildren(node) {
    var out = "";
    for (var i = 0; i < node.childNodes.length; i++) {
      out += serializeNode(node.childNodes[i]);
    }
    return out;
  }

  function serializeNode(n) {
    if (n.nodeType === 3) return escapeText(n._data);
    if (n.nodeType === 8) return "<!--" + n._data + "-->";
    if (n.nodeType === 11) return serializeChildren(n);
    if (n.nodeType !== 1) return "";
    var tag = n.localName;
    var s = "<" + tag;
    n._attrs.forEach(function(v, k) {
      if (v === "") s += ' ' + k + '=""';
      else s += ' ' + k + '="' + escapeAttr(v) + '"';
    });
    s += ">";
    if (isVoid(tag)) return s;
    if (tag === "template" && n.content) s += serializeChildren(n.content);
    else s += serializeChildren(n);
    s += "</" + tag + ">";
    return s;
  }

  function parseHTMLInto(parent, html, doc) {
    var stack = [parent];
    var i = 0;
    var n = html.length;
    while (i < n) {
      var lt = html.indexOf("<", i);
      if (lt < 0) {
        if (i < n) stack[stack.length - 1].appendChild(new FakeText(decodeEntities(html.slice(i)), doc));
        break;
      }
      if (lt > i) {
        stack[stack.length - 1].appendChild(new FakeText(decodeEntities(html.slice(i, lt)), doc));
      }
      if (html.substr(lt, 4) === "<!--") {
        var endC = html.indexOf("-->", lt + 4);
        if (endC < 0) break;
        stack[stack.length - 1].appendChild(new FakeComment(html.slice(lt + 4, endC), doc));
        i = endC + 3;
        continue;
      }
      if (html[lt + 1] === "/") {
        var gt = html.indexOf(">", lt + 2);
        if (gt < 0) break;
        var closeTag = html.slice(lt + 2, gt).trim().toLowerCase();
        for (var k = stack.length - 1; k >= 1; k--) {
          if (stack[k].localName && stack[k].localName.toLowerCase() === closeTag) {
            stack.length = k;
            break;
          }
        }
        i = gt + 1;
        continue;
      }
      // Opening tag
      var j = lt + 1;
      while (j < n && html[j] !== ">" && html[j] !== " " && html[j] !== "\t" && html[j] !== "\n" && html[j] !== "\r" && html[j] !== "/") j++;
      var tag = html.slice(lt + 1, j);
      if (!tag) { i = lt + 1; continue; }
      var el = doc._makeElement(tag, null);
      var selfClose = false;
      while (j < n) {
        while (j < n && (html[j] === " " || html[j] === "\t" || html[j] === "\n" || html[j] === "\r")) j++;
        if (j >= n) break;
        if (html[j] === ">") { j++; break; }
        if (html[j] === "/") {
          selfClose = true;
          j++;
          if (j < n && html[j] === ">") j++;
          break;
        }
        var ns = j;
        while (j < n && html[j] !== "=" && html[j] !== ">" && html[j] !== " " && html[j] !== "\t" && html[j] !== "\n" && html[j] !== "\r") j++;
        var name = html.slice(ns, j).toLowerCase();
        while (j < n && (html[j] === " " || html[j] === "\t" || html[j] === "\n" || html[j] === "\r")) j++;
        var val = "";
        if (j < n && html[j] === "=") {
          j++;
          while (j < n && (html[j] === " " || html[j] === "\t" || html[j] === "\n" || html[j] === "\r")) j++;
          if (j < n && (html[j] === '"' || html[j] === "'")) {
            var q = html[j++];
            var vs = j;
            while (j < n && html[j] !== q) j++;
            val = decodeEntities(html.slice(vs, j));
            if (j < n) j++;
          } else {
            var vs2 = j;
            while (j < n && html[j] !== " " && html[j] !== ">" && html[j] !== "\t" && html[j] !== "\n" && html[j] !== "\r") j++;
            val = decodeEntities(html.slice(vs2, j));
          }
        }
        if (name) {
          el._attrs.set(name, val);
          if (name === "value") el.defaultValue = val;
          if (name === "checked") el.defaultChecked = true;
        }
      }
      var curParent = stack[stack.length - 1];
      curParent.appendChild(el);
      i = j;
      if (!selfClose && !isVoid(tag)) {
        if (tag.toLowerCase() === "script" || tag.toLowerCase() === "style" || tag.toLowerCase() === "textarea" || tag.toLowerCase() === "title") {
          var endRe = new RegExp("</" + tag + "\\s*>", "i");
          var m = endRe.exec(html.slice(i));
          if (m) {
            var rawBody = html.slice(i, i + m.index);
            if (rawBody) {
              if (tag.toLowerCase() === "textarea" || tag.toLowerCase() === "title") rawBody = decodeEntities(rawBody);
              el.appendChild(new FakeText(rawBody, doc));
            }
            i += m.index + m[0].length;
          }
        } else if (tag.toLowerCase() === "template") {
          stack.push(el.content);
        } else {
          stack.push(el);
        }
      }
    }
  }

  function FakeElement(tag, ns, doc) {
    FakeNode.call(this, 1, doc);
    this.localName = String(tag);
    this.tagName = ns ? String(tag) : String(tag).toUpperCase();
    this.namespaceURI = ns || "http://www.w3.org/1999/xhtml";
    this._attrs = new Map();
    this.classList = new FakeClassList(this);
    this.style = new FakeStyle();
    this.defaultValue = "";
    this._value = null;
    this.defaultChecked = false;
    this._checked = null;
    this.defaultSelected = false;
    this._selected = null;
    this.focused = false;
    if (this.localName.toLowerCase() === "template") {
      this.content = new FakeFragment(doc);
    }
    if (this.localName.toLowerCase() === "style") {
      this.sheet = new FakeSheet(doc._hooks);
    }
  }
  FakeElement.prototype = Object.create(FakeNode.prototype);
  FakeElement.prototype.getAttribute = function(k) {
    var key = String(k).toLowerCase();
    return this._attrs.has(key) ? this._attrs.get(key) : null;
  };
  FakeElement.prototype.setAttribute = function(k, v) {
    var key = String(k).toLowerCase();
    this._attrs.set(key, String(v));
  };
  FakeElement.prototype.hasAttribute = function(k) {
    return this._attrs.has(String(k).toLowerCase());
  };
  FakeElement.prototype.removeAttribute = function(k) {
    this._attrs.delete(String(k).toLowerCase());
  };
  FakeElement.prototype.focus = function() {
    this.focused = true;
    this.ownerDocument.activeElement = this;
  };
  Object.defineProperty(FakeElement.prototype, "id", {
    get: function() { return this._attrs.get("id") || ""; },
    set: function(v) { this._attrs.set("id", String(v)); }
  });
  Object.defineProperty(FakeElement.prototype, "nonce", {
    get: function() { return this._attrs.get("nonce") || ""; },
    set: function(v) { this._attrs.set("nonce", String(v)); }
  });
  Object.defineProperty(FakeElement.prototype, "className", {
    get: function() { return this._attrs.get("class") || ""; },
    set: function(v) {
      var s = String(v);
      if (s === "") this._attrs.delete("class");
      else this._attrs.set("class", s);
    }
  });
  Object.defineProperty(FakeElement.prototype, "value", {
    get: function() {
      if (this._value !== null) return this._value;
      if (this.localName.toLowerCase() === "select") {
        var opts = this.options;
        for (var i = 0; i < opts.length; i++) {
          if (opts[i].selected) return opts[i].value;
        }
        return opts.length ? opts[0].value : "";
      }
      if (this._attrs.has("value")) return this._attrs.get("value");
      return this.textContent;
    },
    set: function(v) {
      var s = String(v);
      this._value = s;
      if (this.localName.toLowerCase() === "select") {
        var opts = this.options;
        for (var i = 0; i < opts.length; i++) {
          opts[i]._selected = (opts[i].value === s);
        }
      }
    }
  });
  Object.defineProperty(FakeElement.prototype, "checked", {
    get: function() { return this._checked !== null ? this._checked : this._attrs.has("checked"); },
    set: function(v) { this._checked = !!v; }
  });
  Object.defineProperty(FakeElement.prototype, "selected", {
    get: function() { return this._selected !== null ? this._selected : this._attrs.has("selected"); },
    set: function(v) { this._selected = !!v; }
  });
  Object.defineProperty(FakeElement.prototype, "options", {
    get: function() { return queryAll(this, "option", false); }
  });
  Object.defineProperty(FakeElement.prototype, "disabled", {
    get: function() { return this._attrs.has("disabled"); },
    set: function(v) { if (v) this._attrs.set("disabled", ""); else this._attrs.delete("disabled"); }
  });
  Object.defineProperty(FakeElement.prototype, "hidden", {
    get: function() { return this._attrs.has("hidden"); },
    set: function(v) { if (v) this._attrs.set("hidden", ""); else this._attrs.delete("hidden"); }
  });
  Object.defineProperty(FakeElement.prototype, "open", {
    get: function() { return this._attrs.has("open"); },
    set: function(v) { if (v) this._attrs.set("open", ""); else this._attrs.delete("open"); }
  });
  Object.defineProperty(FakeElement.prototype, "readOnly", {
    get: function() { return this._attrs.has("readonly"); },
    set: function(v) { if (v) this._attrs.set("readonly", ""); else this._attrs.delete("readonly"); }
  });
  Object.defineProperty(FakeElement.prototype, "multiple", {
    get: function() { return this._attrs.has("multiple"); },
    set: function(v) { if (v) this._attrs.set("multiple", ""); else this._attrs.delete("multiple"); }
  });
  Object.defineProperty(FakeElement.prototype, "required", {
    get: function() { return this._attrs.has("required"); },
    set: function(v) { if (v) this._attrs.set("required", ""); else this._attrs.delete("required"); }
  });
  Object.defineProperty(FakeElement.prototype, "children", {
    get: function() {
      var out = [];
      for (var i = 0; i < this.childNodes.length; i++) {
        if (this.childNodes[i].nodeType === 1) out.push(this.childNodes[i]);
      }
      return out;
    }
  });
  Object.defineProperty(FakeElement.prototype, "textContent", {
    get: function() {
      var out = "";
      for (var i = 0; i < this.childNodes.length; i++) {
        var c = this.childNodes[i];
        if (c.nodeType === 3) out += c._data;
        else if (c.nodeType === 1) out += c.textContent;
      }
      return out;
    },
    set: function(v) {
      for (var i = 0; i < this.childNodes.length; i++) this.childNodes[i].parentNode = null;
      this.childNodes = [];
      var s = String(v === undefined || v === null ? "" : v);
      if (s !== "") this.appendChild(new FakeText(s, this.ownerDocument));
    }
  });
  Object.defineProperty(FakeElement.prototype, "innerHTML", {
    get: function() {
      if (this.localName.toLowerCase() === "template" && this.content) return serializeChildren(this.content);
      return serializeChildren(this);
    },
    set: function(html) {
      if (this.localName.toLowerCase() === "template") {
        this.ownerDocument._hooks.templateHTMLCalls++;
        if (this.ownerDocument._hooks.throwOnTemplateHTML) {
          throw new Error("TypeError: Trusted Types blocked innerHTML");
        }
        this.content.childNodes = [];
        parseHTMLInto(this.content, String(html), this.ownerDocument);
        return;
      }
      for (var i = 0; i < this.childNodes.length; i++) this.childNodes[i].parentNode = null;
      this.childNodes = [];
      parseHTMLInto(this, String(html), this.ownerDocument);
    }
  });
  Object.defineProperty(FakeElement.prototype, "outerHTML", {
    get: function() { return serializeNode(this); }
  });

  function splitSelectors(sel) {
    var parts = [];
    var start = 0;
    var bracket = 0;
    var quote = "";
    for (var i = 0; i < sel.length; i++) {
      var c = sel[i];
      if (quote) { if (c === quote) quote = ""; continue; }
      if (c === '"' || c === "'") { quote = c; continue; }
      if (c === "[") bracket++;
      else if (c === "]") bracket--;
      else if (c === "," && bracket === 0) {
        parts.push(sel.slice(start, i).trim());
        start = i + 1;
      }
    }
    var tail = sel.slice(start).trim();
    if (tail) parts.push(tail);
    return parts;
  }

  function matchesSimple(el, sel) {
    if (!el || el.nodeType !== 1) return false;
    sel = sel.trim();
    if (!sel) return false;
    if (sel === "*") return true;
    var i = 0;
    var tag = "";
    if (sel[0] !== "#" && sel[0] !== "." && sel[0] !== "[") {
      while (i < sel.length && sel[i] !== "#" && sel[i] !== "." && sel[i] !== "[") i++;
      tag = sel.slice(0, i);
      if (tag !== "*" && el.localName.toLowerCase() !== tag.toLowerCase()) return false;
    }
    while (i < sel.length) {
      var c = sel[i];
      if (c === "#") {
        i++;
        var s = i;
        while (i < sel.length && sel[i] !== "#" && sel[i] !== "." && sel[i] !== "[") i++;
        if (el.id !== sel.slice(s, i)) return false;
      } else if (c === ".") {
        i++;
        var s2 = i;
        while (i < sel.length && sel[i] !== "#" && sel[i] !== "." && sel[i] !== "[") i++;
        if (!el.classList.contains(sel.slice(s2, i))) return false;
      } else if (c === "[") {
        i++;
        var end = i;
        var q = "";
        while (end < sel.length) {
          var ch = sel[end];
          if (q) { if (ch === "\\") end++; else if (ch === q) q = ""; }
          else if (ch === '"' || ch === "'") q = ch;
          else if (ch === "]") break;
          end++;
        }
        var expr = sel.slice(i, end);
        i = end + 1;
        var eq = expr.indexOf("=");
        if (eq < 0) {
          if (!el.hasAttribute(expr.trim())) return false;
        } else {
          var op = "=";
          var nameEnd = eq;
          if (eq > 0 && expr[eq - 1] === "*") { op = "*="; nameEnd = eq - 1; }
          var attr = expr.slice(0, nameEnd).trim();
          var val = expr.slice(eq + 1).trim();
          if ((val[0] === '"' && val[val.length - 1] === '"') || (val[0] === "'" && val[val.length - 1] === "'")) {
            val = val.slice(1, -1).replace(/\\(.)/g, "$1");
          }
          if (!el.hasAttribute(attr)) return false;
          var actual = el.getAttribute(attr);
          if (op === "*=") { if (actual.indexOf(val) < 0) return false; }
          else if (actual !== val) return false;
        }
      } else {
        return false;
      }
    }
    return true;
  }

  function matchesChain(el, chain) {
    var parts = chain.trim().split(/\s+/);
    if (!matchesSimple(el, parts[parts.length - 1])) return false;
    var cur = el.parentNode;
    for (var i = parts.length - 2; i >= 0; i--) {
      var found = false;
      while (cur && cur.nodeType === 1) {
        if (matchesSimple(cur, parts[i])) {
          found = true;
          cur = cur.parentNode;
          break;
        }
        cur = cur.parentNode;
      }
      if (!found) return false;
    }
    return true;
  }

  function queryAll(root, selector, includeSelf) {
    var chains = splitSelectors(selector);
    var out = [];
    function walk(node) {
      if (node.nodeType === 1 && (includeSelf || node !== root)) {
        for (var c = 0; c < chains.length; c++) {
          if (matchesChain(node, chains[c])) { out.push(node); break; }
        }
      }
      for (var i = 0; i < node.childNodes.length; i++) {
        walk(node.childNodes[i]);
      }
    }
    walk(root);
    return out;
  }

  FakeElement.prototype.querySelectorAll = function(sel) { return queryAll(this, sel, false); };
  FakeElement.prototype.querySelector = function(sel) {
    var r = queryAll(this, sel, false);
    return r.length ? r[0] : null;
  };

  function FakeDocument(hooks) {
    FakeNode.call(this, 9, null);
    this.ownerDocument = this;
    this._hooks = hooks;
    this.title = "";
    this.readyState = "complete";
    this.activeElement = null;
    this.documentElement = this._makeElement("html", null);
    this.head = this._makeElement("head", null);
    this.body = this._makeElement("body", null);
    this.documentElement.appendChild(this.head);
    this.documentElement.appendChild(this.body);
    this.appendChild(this.documentElement);
  }
  FakeDocument.prototype = Object.create(FakeNode.prototype);
  FakeDocument.prototype._makeElement = function(tag, ns) {
    return new FakeElement(tag, ns, this);
  };
  FakeDocument.prototype.createElement = function(tag) {
    this._hooks.createElementCalls++;
    return this._makeElement(tag, null);
  };
  FakeDocument.prototype.createElementNS = function(ns, tag) {
    this._hooks.createElementCalls++;
    return this._makeElement(tag, ns);
  };
  FakeDocument.prototype.createTextNode = function(text) {
    this._hooks.createTextCalls++;
    return new FakeText(text, this);
  };
  FakeDocument.prototype.createComment = function(text) {
    this._hooks.createCommentCalls++;
    return new FakeComment(text, this);
  };
  FakeDocument.prototype.createDocumentFragment = function() {
    return new FakeFragment(this);
  };
  FakeDocument.prototype.querySelectorAll = function(sel) {
    return queryAll(this.documentElement, sel, true);
  };
  FakeDocument.prototype.querySelector = function(sel) {
    var r = queryAll(this.documentElement, sel, true);
    return r.length ? r[0] : null;
  };
  FakeDocument.prototype.getElementById = function(id) {
    var r = queryAll(this.documentElement, "#" + id, true);
    return r.length ? r[0] : null;
  };
  FakeDocument.prototype.createTreeWalker = function(root, whatToShow) {
    var nodes = [];
    function walk(n) {
      for (var i = 0; i < n.childNodes.length; i++) {
        var c = n.childNodes[i];
        if (whatToShow === 128 && c.nodeType === 8) nodes.push(c);
        else if (whatToShow === 1 && c.nodeType === 1) nodes.push(c);
        else if (whatToShow === -1 || whatToShow === 0xFFFFFFFF) nodes.push(c);
        walk(c);
      }
    }
    if (root) walk(root);
    var idx = -1;
    return {
      nextNode: function() {
        idx++;
        return idx < nodes.length ? nodes[idx] : null;
      }
    };
  };

  return {
    createDocument: function(hooks) { return new FakeDocument(hooks); },
    createEvent: function(type, init) {
      var ev = { type: type, bubbles: true, cancelable: true };
      if (init && typeof init === "object") {
        for (var k in init) ev[k] = init[k];
      }
      return ev;
    }
  };
})()
`

func newFakeDOM(t *testing.T) *fakeDOM {
	t.Helper()
	d := &fakeDOM{
		t:             t,
		saved:         make(map[string]savedGlobal),
		timers:        make(map[int]js.Value),
		idleCallbacks: make(map[int]js.Value),
		sessionStore:  make(map[string]string),
	}
	d.bootstrap = js.Global().Call("eval", fakeDOMJS)

	g := js.Global()
	saveKey := func(k string) {
		v := g.Get(k)
		d.saved[k] = savedGlobal{val: v, ex: !v.IsUndefined()}
	}
	for _, k := range []string{
		"document", "window", "location", "history", "sessionStorage",
		"MutationObserver", "IntersectionObserver",
		"requestIdleCallback", "cancelIdleCallback",
		"setTimeout", "clearTimeout",
		"__FW_DOM__", "__FW_HOTSWAP__", "__FW_LOADER__", "__FW_DISCONNECT_STREAM_SWAP__",
	} {
		saveKey(k)
	}

	t.Cleanup(func() {
		for k, sg := range d.saved {
			if sg.ex {
				g.Set(k, sg.val)
			} else {
				g.Delete(k)
			}
		}
		for _, fn := range d.jsFuncs {
			fn.Release()
		}
	})

	track := func(fn func(js.Value, []js.Value) any) js.Func {
		f := js.FuncOf(fn)
		d.jsFuncs = append(d.jsFuncs, f)
		return f
	}

	objCtor := g.Get("Object")
	hooks := objCtor.New()
	hooks.Set("createElementCalls", 0)
	hooks.Set("createTextCalls", 0)
	hooks.Set("createCommentCalls", 0)
	hooks.Set("templateHTMLCalls", 0)
	hooks.Set("insertRuleCalls", 0)
	hooks.Set("addListenerCalls", 0)
	hooks.Set("remListenerCalls", 0)
	hooks.Set("throwOnTemplateHTML", false)
	hooks.Set("throwOnInsertRule", false)
	d.hooks = hooks

	d.doc = d.bootstrap.Call("createDocument", hooks)
	d.head = d.doc.Get("head")
	d.body = d.doc.Get("body")

	win := objCtor.New()
	loc := objCtor.New()
	loc.Set("pathname", "/")
	loc.Set("search", "")
	loc.Set("hash", "")
	loc.Set("replace", track(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			loc.Set("pathname", args[0].String())
		}
		return nil
	}))
	hist := objCtor.New()
	hist.Set("state", js.Null())
	hist.Set("pushState", track(func(_ js.Value, args []js.Value) any {
		if len(args) >= 3 {
			loc.Set("pathname", args[2].String())
		}
		return nil
	}))
	hist.Set("replaceState", track(func(_ js.Value, args []js.Value) any {
		if len(args) >= 3 {
			loc.Set("pathname", args[2].String())
		}
		return nil
	}))

	winListeners := objCtor.New()
	winAdd := track(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			winListeners.Set(args[0].String(), args[1])
			d.addListenerCalls++
		}
		return nil
	})
	winRem := track(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			winListeners.Delete(args[0].String())
			d.remListenerCalls++
		}
		return nil
	})

	ssFactory := js.Global().Call("eval", `
		(function() {
			var data = new Map();
			return {
				throwOnAccess: false,
				setItem: function(k, v) {
					if (this.throwOnAccess) throw new Error("SecurityError: storage denied");
					data.set(String(k), String(v));
				},
				getItem: function(k) {
					if (this.throwOnAccess) throw new Error("SecurityError: storage denied");
					var key = String(k);
					return data.has(key) ? data.get(key) : null;
				},
				removeItem: function(k) {
					if (this.throwOnAccess) throw new Error("SecurityError: storage denied");
					data.delete(String(k));
				}
			};
		})
	`)
	ss := ssFactory.Invoke()
	d.bootstrap.Set("_ss", ss)

	setTimeoutFn := track(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return 0
		}
		d.nextTimerID++
		id := d.nextTimerID
		d.timers[id] = args[0]
		return id
	})
	clearTimeoutFn := track(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Type() == js.TypeNumber {
			delete(d.timers, args[0].Int())
		}
		return nil
	})

	win.Set("document", d.doc)
	win.Set("location", loc)
	win.Set("history", hist)
	win.Set("sessionStorage", ss)
	win.Set("addEventListener", winAdd)
	win.Set("removeEventListener", winRem)
	win.Set("setTimeout", setTimeoutFn)
	win.Set("clearTimeout", clearTimeoutFn)
	win.Set("__listeners", winListeners)

	d.win = win
	g.Set("document", d.doc)
	g.Set("window", d.win)
	g.Set("location", loc)
	g.Set("history", hist)
	g.Set("sessionStorage", ss)
	// Do NOT overwrite globalThis.setTimeout/clearTimeout: Go's js/wasm runtime
	// scheduler calls globalThis.setTimeout inside runtime.beforeIdle().
	// Production code resolves window.setTimeout first via resolveJSMethodScope.
	g.Delete("MutationObserver")
	g.Delete("IntersectionObserver")
	g.Delete("requestIdleCallback")
	g.Delete("cancelIdleCallback")
	g.Delete("__FW_DOM__")
	g.Delete("__FW_HOTSWAP__")
	g.Delete("__FW_LOADER__")
	g.Delete("__FW_DISCONNECT_STREAM_SWAP__")
	return d
}

func (d *fakeDOM) resetCounts() {
	d.hooks.Set("createElementCalls", 0)
	d.hooks.Set("createTextCalls", 0)
	d.hooks.Set("createCommentCalls", 0)
	d.hooks.Set("templateHTMLCalls", 0)
	d.hooks.Set("insertRuleCalls", 0)
	d.hooks.Set("addListenerCalls", 0)
	d.hooks.Set("remListenerCalls", 0)
	d.createElementCalls = 0
	d.createTextCalls = 0
	d.createCommentCalls = 0
	d.templateHTMLCalls = 0
	d.insertRuleCalls = 0
	d.addListenerCalls = 0
	d.remListenerCalls = 0
	d.flushOpsCalls = 0
	d.swapRowsCalls = 0
	d.removeRowCalls = 0
	d.clearParentCalls = 0
	d.freeBatchCalls = 0
	d.mountHTMLCalls = 0
}

func (d *fakeDOM) syncCounts() {
	d.createElementCalls = d.hooks.Get("createElementCalls").Int()
	d.createTextCalls = d.hooks.Get("createTextCalls").Int()
	d.createCommentCalls = d.hooks.Get("createCommentCalls").Int()
	d.templateHTMLCalls = d.hooks.Get("templateHTMLCalls").Int()
	d.insertRuleCalls = d.hooks.Get("insertRuleCalls").Int()
	d.addListenerCalls = d.hooks.Get("addListenerCalls").Int()
	d.remListenerCalls = d.hooks.Get("remListenerCalls").Int()
}

func (d *fakeDOM) setThrowOnInsertRule(v bool) {
	d.throwOnInsertRule = v
	d.hooks.Set("throwOnInsertRule", v)
}

func (d *fakeDOM) setThrowOnTemplateHTML(v bool) {
	d.throwOnTemplateHTML = v
	d.hooks.Set("throwOnTemplateHTML", v)
}

func (d *fakeDOM) installIdleCallback() {
	d.t.Helper()
	track := func(fn func(js.Value, []js.Value) any) js.Func {
		f := js.FuncOf(fn)
		d.jsFuncs = append(d.jsFuncs, f)
		return f
	}
	ric := track(func(_ js.Value, args []js.Value) any {
		d.nextIdleID++
		id := d.nextIdleID
		d.idleCallbacks[id] = args[0]
		return id
	})
	cic := track(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Type() == js.TypeNumber {
			delete(d.idleCallbacks, args[0].Int())
		}
		return nil
	})
	d.win.Set("requestIdleCallback", ric)
	d.win.Set("cancelIdleCallback", cic)
	js.Global().Set("requestIdleCallback", ric)
	js.Global().Set("cancelIdleCallback", cic)
}

func (d *fakeDOM) installIntersectionObserver() {
	d.t.Helper()
	ctor := js.Global().Call("eval", `
		(function(records) {
			return function IntersectionObserver(cb) {
				this.cb = cb;
				this.targets = [];
				this.disconnected = false;
				records.push(this);
				this.observe = function(el) { this.targets.push(el); };
				this.disconnect = function() { this.disconnected = true; };
			};
		})
	`)
	arr := js.Global().Get("Array").New()
	ioCtor := ctor.Invoke(arr)
	d.win.Set("IntersectionObserver", ioCtor)
	js.Global().Set("IntersectionObserver", ioCtor)
	d.bootstrap.Set("_ioRecords", arr)
}

func (d *fakeDOM) triggerIntersection(idx int, isIntersecting bool, ratio float64) {
	d.t.Helper()
	recs := d.bootstrap.Get("_ioRecords")
	obs := recs.Index(idx)
	entry := js.Global().Get("Object").New()
	entry.Set("isIntersecting", isIntersecting)
	entry.Set("intersectionRatio", ratio)
	entries := js.Global().Get("Array").New()
	entries.Call("push", entry)
	obs.Get("cb").Invoke(entries)
}

func (d *fakeDOM) installMutationObserver() {
	d.t.Helper()
	ctor := js.Global().Call("eval", `
		(function(records) {
			return function MutationObserver(cb) {
				this.cb = cb;
				this.target = null;
				this.opts = null;
				this.disconnected = false;
				records.push(this);
				this.observe = function(target, opts) { this.target = target; this.opts = opts; };
				this.disconnect = function() { this.disconnected = true; };
			};
		})
	`)
	arr := js.Global().Get("Array").New()
	moCtor := ctor.Invoke(arr)
	js.Global().Set("MutationObserver", moCtor)
	d.win.Set("MutationObserver", moCtor)
	d.bootstrap.Set("_moRecords", arr)
}

func (d *fakeDOM) fireMutation(idx int, added ...js.Value) {
	d.t.Helper()
	recs := d.bootstrap.Get("_moRecords")
	obs := recs.Index(idx)
	addedArr := js.Global().Get("Array").New()
	for _, n := range added {
		addedArr.Call("push", n)
	}
	mut := js.Global().Get("Object").New()
	mut.Set("addedNodes", addedArr)
	muts := js.Global().Get("Array").New()
	muts.Call("push", mut)
	obs.Get("cb").Invoke(muts)
}

func (d *fakeDOM) runTimers() int {
	d.t.Helper()
	ran := 0
	for len(d.timers) > 0 {
		batch := make(map[int]js.Value, len(d.timers))
		for k, v := range d.timers {
			batch[k] = v
		}
		clear(d.timers)
		for _, fn := range batch {
			fn.Invoke()
			ran++
		}
	}
	return ran
}

func (d *fakeDOM) runIdleCallbacks() int {
	d.t.Helper()
	batch := make(map[int]js.Value, len(d.idleCallbacks))
	for k, v := range d.idleCallbacks {
		batch[k] = v
	}
	clear(d.idleCallbacks)
	for _, fn := range batch {
		fn.Invoke()
	}
	return len(batch)
}

func (d *fakeDOM) installDOMBridge() {
	d.t.Helper()
	factory := js.Global().Call("eval", `
		(function(doc) {
			var batches = new Map();
			var nextBatch = 1;
			var state = {
				mountHTMLCalls: 0,
				clearParentCalls: 0,
				freeBatchCalls: 0,
				removeRowCalls: 0,
				swapRowsCalls: 0,
				flushOpsCalls: 0,
				ops: []
			};
			function insertBeforeOrAppend(parent, child, before) {
				if (before !== null && before !== undefined) parent.insertBefore(child, before);
				else parent.appendChild(child);
			}
			function setElClass(el, cls) {
				if (el.namespaceURI === "http://www.w3.org/2000/svg") el.setAttribute("class", cls);
				else el.className = cls;
			}
			var bridge = {
				_state: state,
				mountHTML: function(parent, before, html, allDescendants, topLevelOnly) {
					state.mountHTMLCalls++;
					var tpl = doc.createElement("template");
					tpl.innerHTML = html;
					var frag = tpl.content;
					var list = allDescendants ? frag.querySelectorAll("*") : frag.children;
					var els = new Array(list.length);
					for (var i = 0; i < list.length; i++) els[i] = list[i];
					var id = nextBatch++;
					batches.set(id, els);
					if (parent !== null && parent !== undefined) insertBeforeOrAppend(parent, frag, before);
					return id;
				},
				getEl: function(id, idx) {
					var els = batches.get(id);
					if (!els || idx < 0 || idx >= els.length) return undefined;
					return els[idx];
				},
				clearParent: function(parent, firstBatchID) {
					state.clearParentCalls++;
					if (parent !== null && parent !== undefined) parent.textContent = "";
					if (firstBatchID) batches.delete(firstBatchID);
				},
				freeBatch: function(id) {
					state.freeBatchCalls++;
					batches.delete(id);
				},
				removeRow: function(id, start) {
					state.removeRowCalls++;
					var els = batches.get(id);
					if (!els || start < 0 || start >= els.length) return;
					var el = els[start];
					if (el && el.parentNode) el.parentNode.removeChild(el);
					els[start] = null;
				},
				swapRows: function(idA, idxA, idB, idxB) {
					state.swapRowsCalls++;
					var elA = batches.get(idA)[idxA];
					var elB = batches.get(idB)[idxB];
					var p = elA.parentNode;
					if (!p) return;
					var aNext = elA.nextSibling;
					var bNext = elB.nextSibling;
					if (aNext === elB) p.insertBefore(elB, elA);
					else if (bNext === elA) p.insertBefore(elA, elB);
					else { p.insertBefore(elB, aNext); p.insertBefore(elA, bNext); }
				},
				flushOps: function(buf, opCount, strData) {
					state.flushOpsCalls++;
					var dv = new DataView(buf.buffer, buf.byteOffset, opCount * 20);
					for (var i = 0; i < opCount; i++) {
						var off = i * 20;
						var op = dv.getInt32(off, true);
						var bid = dv.getInt32(off + 4, true);
						var eIdx = dv.getInt32(off + 8, true);
						var sOff = dv.getInt32(off + 12, true);
						var sLen = dv.getInt32(off + 16, true);
						var s = sLen > 0 ? strData.slice(sOff, sOff + sLen) : "";
						state.ops.push({ op: op, batchID: bid, elemIdx: eIdx, str: s });
						if (op === 9) { batches.delete(bid); continue; }
						var els = batches.get(bid);
						if (!els || eIdx < 0 || eIdx >= els.length || !els[eIdx]) continue;
						var el = els[eIdx];
						if (op === 1) el.textContent = s;
						else if (op === 2) setElClass(el, s);
						else if (op === 3) {
							var z = s.indexOf("\0");
							el.setAttribute(s.slice(0, z), s.slice(z + 1));
						} else if (op === 4) el.removeAttribute(s);
						else if (op === 5) el.classList.toggle(s, true);
						else if (op === 6) el.classList.toggle(s, false);
						else if (op === 7) {
							var z2 = s.indexOf("\0");
							el.style.setProperty(s.slice(0, z2), s.slice(z2 + 1));
						} else if (op === 8) {
							if (el.parentNode) el.parentNode.removeChild(el);
							els[eIdx] = null;
						}
					}
				}
			};
			return bridge;
		})
	`)
	bridge := factory.Invoke(d.doc)
	d.bootstrap.Set("_bridgeState", bridge.Get("_state"))
	js.Global().Set("__FW_DOM__", bridge)
}

func (d *fakeDOM) syncBridge() {
	st := d.bootstrap.Get("_bridgeState")
	if jsNil(st) {
		return
	}
	d.mountHTMLCalls = st.Get("mountHTMLCalls").Int()
	d.clearParentCalls = st.Get("clearParentCalls").Int()
	d.freeBatchCalls = st.Get("freeBatchCalls").Int()
	d.removeRowCalls = st.Get("removeRowCalls").Int()
	d.swapRowsCalls = st.Get("swapRowsCalls").Int()
	d.flushOpsCalls = st.Get("flushOpsCalls").Int()
	ops := st.Get("ops")
	n := ops.Get("length").Int()
	d.bridgeOps = make([]decodedBridgeOp, n)
	for i := 0; i < n; i++ {
		o := ops.Index(i)
		d.bridgeOps[i] = decodedBridgeOp{
			op:      int32(o.Get("op").Int()),
			batchID: int32(o.Get("batchID").Int()),
			elemIdx: int32(o.Get("elemIdx").Int()),
			str:     o.Get("str").String(),
		}
	}
}

func (d *fakeDOM) makeDiv(id string) js.Value {
	el := d.doc.Call("createElement", "div")
	if id != "" {
		el.Call("setAttribute", "id", id)
	}
	d.body.Call("appendChild", el)
	return el
}

func (d *fakeDOM) dispatch(target js.Value, evType string, bubbles bool, props map[string]any) js.Value {
	init := js.Global().Get("Object").New()
	init.Set("bubbles", bubbles)
	for k, v := range props {
		init.Set(k, v)
	}
	ev := d.bootstrap.Call("createEvent", evType, init)
	target.Call("dispatchEvent", ev)
	return ev
}

func newTestWasmRuntime(t *testing.T, a *App) (context.Context, *rx.Owner, *wasmRuntime) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	rt := newWasmRuntime(a, owner)
	rt.events.install()
	return ctx, owner, rt
}

func childTexts(el js.Value) []string {
	ch := el.Get("children")
	n := ch.Get("length").Int()
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = ch.Index(i).Get("textContent").String()
	}
	return out
}

func childAttrValues(el js.Value, attr string) []string {
	ch := el.Get("children")
	n := ch.Get("length").Int()
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = jsString(ch.Index(i).Call("getAttribute", attr))
	}
	return out
}
