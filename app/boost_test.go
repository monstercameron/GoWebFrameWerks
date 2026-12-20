//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func TestBoostScriptConstraints(t *testing.T) {
	if len(BoostScript) == 0 {
		t.Fatal("BoostScript is empty")
	}
	// Size is reported, not enforced.
	t.Logf("BoostScript is %d bytes", len(BoostScript))

	lower := strings.ToLower(BoostScript)
	forbidden := []string{
		"eval(",
		"new function",
		"javascript:",
		"innerhtml",
		"</script",
	}
	for _, needle := range forbidden {
		if strings.Contains(lower, needle) {
			t.Fatalf("BoostScript contains forbidden Strict-CSP sequence %q", needle)
		}
	}

	required := []string{
		"trustedTypes",
		"createPolicy",
		`"fw"`,
		"__FW_WASM_READY__",
		HeaderBoost,
		HeaderBoostTarget,
		BoostFrameAttr,
		"data-fw-no-boost",
		"data-fw-boost",
		"pushState",
		"popstate",
		"replaceWith",
		"importNode",
	}
	for _, needle := range required {
		if !strings.Contains(BoostScript, needle) {
			t.Fatalf("BoostScript missing required token %q", needle)
		}
	}
}

func TestBoostScriptSyntaxAndBehaviorInNode(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS VM syntax and runtime verification")
	}

	const harness = `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(0, "utf8");
const script = new vm.Script(src, { filename: "boost.js" });

const docListeners = new Map();
const winListeners = new Map();
const fetches = [];
const pushed = [];
const replaced = [];
const trustedCalls = [];
const cssInserted = [];
const styleEl = { sheet: { cssRules: [], insertRule(r) { cssInserted.push(r); this.cssRules.push(r); } } };

function addL(map, type, fn) {
	const arr = map.get(type) || [];
	arr.push(fn);
	map.set(type, arr);
}
function fire(map, type, ev) {
	for (const fn of (map.get(type) || [])) fn(ev);
}

const mainDst = {
	tag: "main",
	replaceWith(node) { replaced.push({ dst: this, node }); },
};
const frameDst = {
	tag: "div",
	id: "sidebar",
	replaceWith(node) { replaced.push({ dst: this, node }); },
};

const doc = {
	title: "Initial",
	addEventListener(type, fn) { addL(docListeners, type, fn); },
	querySelector(sel) {
		if (sel === '[data-fw-frame="sidebar"]') return frameDst;
		if (sel === "main") return mainDst;
		if (sel === "style[data-fw-css]") return styleEl;
		return null;
	},
	importNode(node, deep) {
		assert.strictEqual(deep, true);
		return { imported: true, node };
	},
};

const loc = {
	href: "https://example.test/start",
	origin: "https://example.test",
	pathname: "/start",
	search: "",
	hash: "",
};

let nextResponseHTML = "<html><head><title>Next Page</title></head><body><main>NEXT</main></body></html>";
let nextResponseURL = "https://example.test/next";
let nextResponseOK = true;

const sandbox = {
	URL,
	URLSearchParams,
	document: doc,
	location: loc,
	FormData: class FakeFormData {
		constructor(form) { this.entries = form._entries || []; }
		*[Symbol.iterator]() { yield* this.entries; }
	},
	DOMParser: class FakeDOMParser {
		parseFromString(input, mime) {
			assert.strictEqual(mime, "text/html");
			const raw = input && input.__trusted ? input.val : input;
			const titleMatch = /<title>([^<]*)<\/title>/.exec(raw);
			const frameAttrMatch = /data-fw-title="([^"]*)"/.exec(raw);
			const frameNode = raw.includes('data-fw-frame="sidebar"') ? {
				kind: "frame",
				querySelectorAll(sel) {
					if (sel !== "script[data-fw-css-chunk]" || !raw.includes("data-fw-css-chunk")) return [];
					return [{ textContent: '[{"layer":"fw-base","rule":"@layer fw-base{.x{padding:1px}}"}]' }];
				},
				getAttribute(k) { return k === "data-fw-title" && frameAttrMatch ? frameAttrMatch[1] : null; },
			} : null;
			const mainNode = raw.includes("<main>") ? {
				kind: "main",
				querySelectorAll() { return []; },
				getAttribute() { return null; },
			} : null;
			return {
				title: titleMatch ? titleMatch[1] : "",
				querySelector(sel) {
					if (sel === '[data-fw-frame="sidebar"]') return frameNode;
					if (sel === "main") return mainNode;
					return null;
				},
			};
		}
	},
	trustedTypes: {
		createPolicy(name, rules) {
			assert.strictEqual(name, "fw");
			return {
				createHTML(s) {
					trustedCalls.push(s);
					return { __trusted: true, val: rules.createHTML(s) };
				},
			};
		},
	},
	history: {
		pushState(state, title, url) {
			pushed.push({ state, title, url });
			loc.href = url;
			const parsed = new URL(url);
			loc.pathname = parsed.pathname;
			loc.search = parsed.search;
		},
	},
	fetch(url, opts) {
		fetches.push({ url, opts });
		return Promise.resolve({
			ok: nextResponseOK,
			url: nextResponseURL,
			text: () => Promise.resolve(nextResponseHTML),
		});
	},
	addEventListener(type, fn) { addL(winListeners, type, fn); },
};
sandbox.window = sandbox;
vm.createContext(sandbox);

// Double execution must be idempotent.
script.runInContext(sandbox);
script.runInContext(sandbox);
assert.strictEqual((docListeners.get("click") || []).length, 1);
assert.strictEqual((docListeners.get("submit") || []).length, 1);
assert.strictEqual((winListeners.get("popstate") || []).length, 1);

function makeLink(href, attrs = {}, frameId = "") {
	return {
		href,
		hasAttribute(k) { return !!attrs[k]; },
		getAttribute(k) { return attrs[k] || null; },
		closest(sel) {
			if (sel === "a[href]") return this;
			if (sel === "[data-fw-frame]" && frameId) {
				return { getAttribute(k) { return k === "data-fw-frame" ? frameId : null; } };
			}
			return null;
		},
	};
}

function flush() {
	return new Promise(r => setImmediate(r)).then(() => new Promise(r => setImmediate(r)));
}

(async () => {
	// Skip modifier key, download, target, data-fw-no-boost, cross-origin, hash-only.
	const skipCases = [
		{ target: makeLink("https://example.test/a"), ctrlKey: true },
		{ target: makeLink("https://example.test/a"), metaKey: true },
		{ target: makeLink("https://example.test/a"), shiftKey: true },
		{ target: makeLink("https://example.test/a"), altKey: true },
		{ target: makeLink("https://example.test/a", { download: true }) },
		{ target: makeLink("https://example.test/a", { target: "_blank" }) },
		{ target: makeLink("https://example.test/a", { "data-fw-no-boost": true }) },
		{ target: makeLink("https://other.test/a") },
		{ target: makeLink("https://example.test/start#section") },
	];
	for (const sc of skipCases) {
		let prevented = false;
		fire(docListeners, "click", {
			target: sc.target,
			button: 0,
			ctrlKey: !!sc.ctrlKey,
			metaKey: !!sc.metaKey,
			shiftKey: !!sc.shiftKey,
			altKey: !!sc.altKey,
			defaultPrevented: false,
			preventDefault() { prevented = true; },
		});
		assert.strictEqual(prevented, false, "expected skip case not to preventDefault");
	}
	assert.strictEqual(fetches.length, 0);

	// Same-origin link inside [data-fw-frame="sidebar"] swaps frame and sets X-FW-Target.
	nextResponseHTML = '<div data-fw-frame="sidebar" data-fw-title="Sidebar Updated">NEW</div>';
	nextResponseURL = "https://example.test/docs";
	let prevented = false;
	fire(docListeners, "click", {
		target: makeLink("https://example.test/docs", {}, "sidebar"),
		button: 0,
		defaultPrevented: false,
		preventDefault() { prevented = true; },
	});
	assert.strictEqual(prevented, true);
	await flush();
	assert.strictEqual(fetches.length, 1);
	assert.strictEqual(fetches[0].opts.headers["X-FW-Boost"], "1");
	assert.strictEqual(fetches[0].opts.headers["X-FW-Target"], "sidebar");
	assert.strictEqual(trustedCalls.length, 1, "expected HTML to pass through Trusted Types policy");
	assert.strictEqual(replaced.length, 1);
	assert.strictEqual(replaced[0].dst, frameDst);
	assert.strictEqual(doc.title, "Sidebar Updated");
	assert.strictEqual(pushed.length, 1);
	assert.strictEqual(pushed[0].url, "https://example.test/docs");

	// Non-boosted form is ignored; boosted GET form is intercepted.
	let nonBoostPrevented = false;
	fire(docListeners, "submit", {
		target: { hasAttribute() { return false; } },
		defaultPrevented: false,
		preventDefault() { nonBoostPrevented = true; },
	});
	assert.strictEqual(nonBoostPrevented, false);

	nextResponseHTML = "<html><head><title>Search</title></head><body><main>RESULTS</main></body></html>";
	nextResponseURL = "https://example.test/search?q=go";
	let formPrevented = false;
	const form = {
		_entries: [["q", "go"]],
		hasAttribute(k) { return k === "data-fw-boost"; },
		getAttribute(k) { return k === "action" ? "/search" : k === "method" ? "GET" : null; },
		closest() { return null; },
	};
	fire(docListeners, "submit", {
		target: form,
		defaultPrevented: false,
		preventDefault() { formPrevented = true; },
	});
	assert.strictEqual(formPrevented, true);
	await flush();
	assert.strictEqual(fetches.length, 2);
	assert.strictEqual(fetches[1].url, "https://example.test/search?q=go");
	assert.strictEqual(fetches[1].opts.headers["X-FW-Boost"], "1");
	assert.strictEqual(replaced[1].dst, mainDst);
	assert.strictEqual(doc.title, "Search");

	// popstate triggers GET without pushState.
	const pushedBefore = pushed.length;
	fire(winListeners, "popstate", { state: { t: "sidebar" } });
	await flush();
	assert.strictEqual(fetches.length, 3);
	assert.strictEqual(fetches[2].opts.headers["X-FW-Target"], "sidebar");
	assert.strictEqual(pushed.length, pushedBefore);

	// Partial CSS in a swapped frame is inserted once through CSSOM before the swap.
	nextResponseHTML = '<div data-fw-frame="sidebar" data-fw-title="Styled"><script type="application/json" data-fw-css-chunk="partial">[{"layer":"fw-base","rule":"@layer fw-base{.x{padding:1px}}"}]</script></div>';
	for (let i = 0; i < 2; i++) {
		fire(docListeners, "click", {
			target: makeLink("https://example.test/docs", {}, "sidebar"),
			button: 0,
			defaultPrevented: false,
			preventDefault() {},
		});
		await flush();
	}
	assert.deepStrictEqual(cssInserted, ["@layer fw-base{.x{padding:1px}}"]);

	// Once __FW_WASM_READY__ is truthy, BoostScript yields completely.
	sandbox.__FW_WASM_READY__ = true;
	let afterReadyPrevented = false;
	fire(docListeners, "click", {
		target: makeLink("https://example.test/after"),
		button: 0,
		defaultPrevented: false,
		preventDefault() { afterReadyPrevented = true; },
	});
	fire(winListeners, "popstate", { state: {} });
	await flush();
	assert.strictEqual(afterReadyPrevented, false);
	assert.strictEqual(fetches.length, 5);
})().catch(err => {
	console.error(err);
	process.exit(1);
});
`
	cmd := exec.Command(nodePath, "-e", harness)
	cmd.Stdin = strings.NewReader(BoostScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node boost verification failed: %v\noutput:\n%s", err, string(out))
	}
}

func TestBoostHandlerAndServerHelpers(t *testing.T) {
	handler := BoostHandler()

	req := httptest.NewRequest(http.MethodGet, "/_fw/boost.js", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/javascript; charset=utf-8", ct)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q, want quoted deterministic ETag", etag)
	}
	if rec.Body.String() != BoostScript {
		t.Fatal("BoostHandler body does not match BoostScript")
	}

	condReq := httptest.NewRequest(http.MethodGet, "/_fw/boost.js", nil)
	condReq.Header.Set("If-None-Match", etag)
	condRec := httptest.NewRecorder()
	handler.ServeHTTP(condRec, condReq)
	if condRec.Code != http.StatusNotModified || condRec.Body.Len() != 0 {
		t.Fatalf("304 check got code=%d bodyLen=%d", condRec.Code, condRec.Body.Len())
	}

	headReq := httptest.NewRequest(http.MethodHead, "/_fw/boost.js", nil)
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD got code=%d bodyLen=%d", headRec.Code, headRec.Body.Len())
	}

	postReq := httptest.NewRequest(http.MethodPost, "/_fw/boost.js", nil)
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", postRec.Code)
	}

	// IsBoostRequest & BoostTarget.
	if IsBoostRequest(nil) || BoostTarget(nil) != "" {
		t.Fatal("nil request should not be treated as boost request")
	}
	plainReq := httptest.NewRequest(http.MethodGet, "/", nil)
	if IsBoostRequest(plainReq) || BoostTarget(plainReq) != "" {
		t.Fatal("plain request should not be treated as boost request")
	}
	boostReq := httptest.NewRequest(http.MethodGet, "/", nil)
	boostReq.Header.Set(HeaderBoost, "1")
	boostReq.Header.Set(HeaderBoostTarget, " sidebar ")
	if !IsBoostRequest(boostReq) || BoostTarget(boostReq) != "sidebar" {
		t.Fatalf("boost helpers failed: is=%v target=%q", IsBoostRequest(boostReq), BoostTarget(boostReq))
	}

	// WriteBoostFrame.
	if err := WriteBoostFrame(nil, "f", "", nil); err == nil {
		t.Fatal("WriteBoostFrame(nil) should return error")
	}
	frameRec := httptest.NewRecorder()
	frameRec.Header().Add("Vary", "Accept-Encoding")
	if err := WriteBoostFrame(frameRec, "main-feed", `A "Quoted" Title`, h.P(h.T("hello"))); err != nil {
		t.Fatalf("WriteBoostFrame failed: %v", err)
	}
	vary := frameRec.Header().Get("Vary")
	for _, tok := range []string{"Accept-Encoding", HeaderBoost, HeaderBoostTarget} {
		if !strings.Contains(vary, tok) {
			t.Fatalf("Vary %q missing %q", vary, tok)
		}
	}
	body := frameRec.Body.String()
	if !strings.Contains(body, `data-fw-frame="main-feed"`) {
		t.Fatalf("frame missing data-fw-frame: %s", body)
	}
	if !strings.Contains(body, `data-fw-title="A &quot;Quoted&quot; Title"`) && !strings.Contains(body, `data-fw-title="A &#34;Quoted&#34; Title"`) {
		t.Fatalf("frame title not escaped: %s", body)
	}
	if !strings.Contains(body, "<p>hello</p>") {
		t.Fatalf("frame missing rendered child: %s", body)
	}
	cases := []struct {
		name      string
		node      h.Node
		wantChunk bool
	}{
		{name: "plain text has no css chunk", node: h.P(h.T("plain")), wantChunk: false},
		{name: "styled node ships css chunk inside frame", node: h.Div(css.Style(css.Padding("12px")), h.T("styled")), wantChunk: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if err := WriteBoostFrameContext(context.Background(), rec, "styled", "", tc.node); err != nil {
				t.Fatal(err)
			}
			body := rec.Body.String()
			hasChunk := strings.Contains(body, `data-fw-css-chunk="partial"`)
			if hasChunk != tc.wantChunk {
				t.Fatalf("css chunk present=%v, want %v: %s", hasChunk, tc.wantChunk, body)
			}
			if tc.wantChunk && (!strings.Contains(body, `padding:12px`) || !strings.HasSuffix(body, `</script></div>`)) {
				t.Fatalf("css chunk must carry the rule and sit inside the frame: %s", body)
			}
		})
	}
}
