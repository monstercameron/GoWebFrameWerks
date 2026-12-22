package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoaderJSPreReadyStrictCSP(t *testing.T) {
	loader := LoaderJS()
	forbidden := []string{
		"eval(",
		"new Function",
		"<script",
		"onsubmit=",
		"onclick=",
	}
	for _, tok := range forbidden {
		if strings.Contains(loader, tok) {
			t.Errorf("LoaderJS contains Strict-CSP-forbidden token %q", tok)
		}
	}
	required := []string{
		"__FW_WASM_READY__",
		`"fw:ready"`,
		"__fwOnPreReadySubmit",
		"__fwOnPreReadyClick",
		"__fwDetachPreReady",
	}
	for _, tok := range required {
		if !strings.Contains(loader, tok) {
			t.Errorf("LoaderJS missing required pre-ready hand-off symbol %q", tok)
		}
	}
}

func TestLoaderJSPreReadyFormGuardInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available for LoaderJS pre-ready test")
	}

	dir := t.TempDir()
	loaderPath := filepath.Join(dir, "loader.js")
	if err := os.WriteFile(loaderPath, []byte(LoaderJS()), 0o644); err != nil {
		t.Fatal(err)
	}

	harness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const loaderCode = fs.readFileSync(process.argv[2], "utf8");

class FakeEvent {
  constructor(type, init = {}) {
    this.type = type;
    this.bubbles = !!init.bubbles;
    this.cancelable = !!init.cancelable;
    this.submitter = init.submitter || null;
    this.defaultPrevented = false;
    this.target = null;
    this.button = typeof init.button === "number" ? init.button : 0;
    this.metaKey = !!init.metaKey;
    this.ctrlKey = !!init.ctrlKey;
    this.shiftKey = !!init.shiftKey;
    this.altKey = !!init.altKey;
  }
  preventDefault() {
    if (this.cancelable) this.defaultPrevented = true;
  }
}

function matchesSingle(el, part) {
  const s = part.trim();
  if (!s) return false;
  let rest = s;
  const tagMatch = /^([a-zA-Z0-9_-]+)/.exec(rest);
  if (tagMatch) {
    if (el.tagName !== tagMatch[1].toUpperCase()) return false;
    rest = rest.slice(tagMatch[1].length);
  }
  const attrRe = /\[([a-zA-Z0-9_-]+)(?:="([^"]*)")?\]/g;
  let m;
  while ((m = attrRe.exec(rest)) !== null) {
    const k = m[1];
    const v = m[2];
    if (v === undefined) {
      if (!el.hasAttribute(k)) return false;
    } else {
      if (el.getAttribute(k) !== v) return false;
    }
  }
  return true;
}

function matchesSelector(el, sel) {
  return sel.split(",").some((part) => matchesSingle(el, part));
}

class FakeEl {
  constructor(tag, attrs = {}) {
    this.nodeType = 1;
    this.tagName = tag.toUpperCase();
    this.attrs = Object.assign({}, attrs);
    this.id = attrs.id || "";
    this.parentElement = null;
    this.children = [];
    this.isConnected = true;
    this.replayed = [];
    this._doc = null;
  }
  append(child) {
    child.parentElement = this;
    child._doc = this._doc;
    this.children.push(child);
    const walk = (n) => {
      n._doc = this._doc;
      for (const c of n.children) walk(c);
    };
    walk(child);
    return child;
  }
  getAttribute(k) {
    return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
  }
  hasAttribute(k) {
    return Object.prototype.hasOwnProperty.call(this.attrs, k);
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
    if (k === "id") this.id = String(v);
  }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (matchesSelector(cur, sel)) return cur;
      cur = cur.parentElement;
    }
    return null;
  }
  contains(node) {
    let cur = node;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentElement;
    }
    return false;
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = (n) => {
      for (const c of n.children) {
        if (matchesSelector(c, sel)) out.push(c);
        walk(c);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) {
    const list = this.querySelectorAll(sel);
    return list.length ? list[0] : null;
  }
  dispatchEvent(ev) {
    ev.target = this;
    if (this._doc) {
      this._doc._dispatchCapture(ev);
    }
    this.replayed.push(ev);
    return !ev.defaultPrevented;
  }
}

function createHarness(opts = {}) {
  const docListeners = { submit: [], click: [], keydown: [] };
  const winListeners = {};
  const body = new FakeEl("body");
  const doc = {
    body,
    currentScript: { src: "https://example.test/_fw/assets/loader.abc.js", getAttribute() { return ""; } },
    addEventListener(type, fn, capture) {
      if (!docListeners[type]) docListeners[type] = [];
      docListeners[type].push({ fn, capture: typeof capture === "object" ? !!capture.capture : !!capture });
    },
    removeEventListener(type, fn, capture) {
      const cap = typeof capture === "object" ? !!capture.capture : !!capture;
      if (!docListeners[type]) return;
      docListeners[type] = docListeners[type].filter((l) => !(l.fn === fn && l.capture === cap));
    },
    _dispatchCapture(ev) {
      const list = (docListeners[ev.type] || []).slice();
      for (const l of list) {
        if (l.capture) l.fn(ev);
      }
    },
    querySelector(sel) {
      if (sel === 'meta[name="fw-wasm"]') {
        return opts.wasmURL ? { content: opts.wasmURL } : null;
      }
      if (sel.startsWith("meta[") || sel.startsWith("link[")) return null;
      return body.querySelector(sel);
    },
    querySelectorAll(sel) {
      return body.querySelectorAll(sel);
    },
    getElementById(id) {
      return body.querySelector('[id="' + id + '"]');
    },
    createElement(tag) {
      const el = new FakeEl(tag);
      el.style = {};
      el.addEventListener = () => {};
      el.appendChild = (c) => el.append(c);
      return el;
    }
  };
  body._doc = doc;
  body.appendChild = (c) => body.append(c);

  let rejectRun = null;
  const sandbox = {
    console: { error() {}, warn() {}, log() {} },
    document: doc,
    Event: FakeEvent,
    MouseEvent: FakeEvent,
    SubmitEvent: FakeEvent,
    CustomEvent: FakeEvent,
    WebAssembly: {
      validate: () => false,
      compile: async () => ({}),
      instantiate: async () => ({}),
      instantiateStreaming: async () => ({ module: {}, instance: {} })
    },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new ArrayBuffer(0) }),
    Go: class Go {
      constructor() { this.importObject = {}; }
      exit() {}
      run() {
        return new Promise((_, reject) => { rejectRun = reject; });
      }
    },
    URL,
    Blob,
    Promise,
    setTimeout,
    clearTimeout,
    addEventListener(type, fn, opt) {
      if (!winListeners[type]) winListeners[type] = [];
      winListeners[type].push({ fn, once: !!(opt && opt.once) });
    },
    removeEventListener(type, fn) {
      if (!winListeners[type]) return;
      winListeners[type] = winListeners[type].filter((l) => l.fn !== fn);
    },
    dispatchEvent(ev) {
      const list = (winListeners[ev.type] || []).slice();
      for (const l of list) {
        if (l.once) sandbox.removeEventListener(ev.type, l.fn);
        l.fn(ev);
      }
      return !ev.defaultPrevented;
    }
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  if (opts.bootDrain) sandbox.__FW_BOOT_DRAIN__ = () => [];
  if (opts.alreadyReady) sandbox.__FW_WASM_READY__ = true;

  vm.runInNewContext(loaderCode, sandbox);
  return {
    sandbox,
    doc,
    body,
    docListeners,
    fireReady() {
      sandbox.__FW_WASM_READY__ = true;
      sandbox.dispatchEvent(new FakeEvent("fw:ready"));
    },
    async failWasm() {
      await new Promise((r) => setTimeout(r, 15));
      if (rejectRun) rejectRun(new Error("boom"));
      await new Promise((r) => setTimeout(r, 15));
    }
  };
}

(async () => {
  // 1. Managed form with data-fw inside [data-fw-root] prevents reload and replays on fw:ready.
  {
    const h = createHarness();
    const root = h.body.append(new FakeEl("div", { id: "app", "data-fw-root": "1" }));
    const form = root.append(new FakeEl("form", { "data-fw": "0", "data-testid": "note-form" }));
    const submitBtn = form.append(new FakeEl("button", { type: "submit", "data-testid": "save-note" }));

    // Clicking the submit button itself is NOT prevented (lets browser validation -> submit fire).
    const clickEv = new FakeEvent("click", { bubbles: true, cancelable: true });
    submitBtn.dispatchEvent(clickEv);
    assert.strictEqual(clickEv.defaultPrevented, false, "submit button click should flow to submit event");

    // Browser fires submit on form -> loader prevents default and queues once.
    const subEv = new FakeEvent("submit", { bubbles: true, cancelable: true, submitter: submitBtn });
    form.dispatchEvent(subEv);
    assert.strictEqual(subEv.defaultPrevented, true, "managed form submit must be prevented before ready");

    form.replayed.length = 0;
    h.fireReady();
    assert.strictEqual(form.replayed.length, 1, "queued submit must replay once on fw:ready");
    assert.strictEqual(form.replayed[0].type, "submit");
    assert.strictEqual(form.replayed[0].submitter, submitBtn);

    // After ready, loader capture listeners are detached so submits pass through un-prevented.
    const afterEv = new FakeEvent("submit", { bubbles: true, cancelable: true });
    form.dispatchEvent(afterEv);
    assert.strictEqual(afterEv.defaultPrevented, false, "post-ready submit must not be intercepted by loader");
  }

  // 2. Managed form without data-fw or action inside [data-fw-root]; CSR replacement resolved by formIdx.
  {
    const h = createHarness();
    const root = h.body.append(new FakeEl("div", { id: "app", "data-fw-root": "1" }));
    const oldForm = root.append(new FakeEl("form", {}));
    const ev = new FakeEvent("submit", { bubbles: true, cancelable: true });
    oldForm.dispatchEvent(ev);
    assert.strictEqual(ev.defaultPrevented, true, "actionless form inside [data-fw-root] must be prevented");

    // Simulate CSR fallback replacing the old form node.
    oldForm.isConnected = false;
    root.children.length = 0;
    const newForm = root.append(new FakeEl("form", {}));

    h.fireReady();
    assert.strictEqual(newForm.replayed.length, 1, "replayed submit must resolve replacement form by index");
    assert.strictEqual(newForm.replayed[0].type, "submit");
  }

  // 3. Non-submit [data-fw] button inside managed form is prevented & replayed; text input click is never prevented.
  {
    const h = createHarness();
    const root = h.body.append(new FakeEl("div", { "data-fw-root": "1" }));
    const form = root.append(new FakeEl("form", { "data-fw": "1" }));
    const input = form.append(new FakeEl("input", { type: "text", "data-fw": "2" }));
    const resetBtn = form.append(new FakeEl("button", { type: "button", "data-fw": "3" }));

    const inputClick = new FakeEvent("click", { bubbles: true, cancelable: true });
    input.dispatchEvent(inputClick);
    assert.strictEqual(inputClick.defaultPrevented, false, "text input click must not be prevented");

    const btnClick = new FakeEvent("click", { bubbles: true, cancelable: true });
    resetBtn.dispatchEvent(btnClick);
    assert.strictEqual(btnClick.defaultPrevented, true, "non-submit [data-fw] button click must be prevented");

    resetBtn.replayed.length = 0;
    h.fireReady();
    assert.strictEqual(resetBtn.replayed.length, 1, "non-submit [data-fw] button click must replay on fw:ready");
    assert.strictEqual(resetBtn.replayed[0].type, "click");
  }

  // 4. ModeAuto, ModeInteractiveServer, Boost, static, and native-action/outside-root forms are untouched.
  {
    const h = createHarness();
    const root = h.body.append(new FakeEl("div", { "data-fw-root": "1" }));

    const autoWrap = root.append(new FakeEl("div", { "data-fw-mode": "auto" }));
    const autoForm = autoWrap.append(new FakeEl("form", { "data-fw": "10", "data-fw-action": "filter" }));

    const serverWrap = root.append(new FakeEl("div", { "data-fw-mode": "server" }));
    const serverForm = serverWrap.append(new FakeEl("form", { "data-fw": "11" }));

    const boostForm = root.append(new FakeEl("form", { "data-fw-boost": "1", action: "/save" }));

    const staticWrap = root.append(new FakeEl("div", { "data-fw-static": "1" }));
    const staticForm = staticWrap.append(new FakeEl("form", { "data-fw": "12" }));

    const nativeActionForm = root.append(new FakeEl("form", { action: "/login", method: "POST" }));
    const outsideForm = h.body.append(new FakeEl("form", {}));

    for (const [label, f] of [
      ["auto", autoForm],
      ["server", serverForm],
      ["boost", boostForm],
      ["static", staticForm],
      ["nativeAction", nativeActionForm],
      ["outside", outsideForm]
    ]) {
      const ev = new FakeEvent("submit", { bubbles: true, cancelable: true });
      f.dispatchEvent(ev);
      assert.strictEqual(ev.defaultPrevented, false, label + " form must NOT be intercepted by loader");
    }
    h.fireReady();
  }

  // 5. Defers to BootReplayScript when window.__FW_BOOT_DRAIN__ is present.
  {
    const h = createHarness({ bootDrain: true });
    const root = h.body.append(new FakeEl("div", { "data-fw-root": "1" }));
    const form = root.append(new FakeEl("form", { "data-fw": "0" }));
    const ev = new FakeEvent("submit", { bubbles: true, cancelable: true });
    form.dispatchEvent(ev);
    assert.strictEqual(ev.defaultPrevented, false, "loader must defer when BootReplayScript is active");
    h.fireReady();
  }

  // 6. Wasm exit/failure before ready detaches capture listeners so forms are not stuck swallowed.
  {
    const h = createHarness({ wasmURL: "/_fw/assets/app.deadbeef.wasm" });
    const root = h.body.append(new FakeEl("div", { "data-fw-root": "1" }));
    const form = root.append(new FakeEl("form", { "data-fw": "0" }));

    const beforeExit = new FakeEvent("submit", { bubbles: true, cancelable: true });
    form.dispatchEvent(beforeExit);
    assert.strictEqual(beforeExit.defaultPrevented, true, "submit prevented while Wasm is still booting");

    await h.failWasm();

    const afterExit = new FakeEvent("submit", { bubbles: true, cancelable: true });
    form.dispatchEvent(afterExit);
    assert.strictEqual(afterExit.defaultPrevented, false, "capture listener must detach on Wasm exit");
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	harnessPath := filepath.Join(dir, "test_preready.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(nodeBin, harnessPath, loaderPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node LoaderJS pre-ready test failed: %v\n%s", err, string(out))
	}
}
