//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestRenderModeString(t *testing.T) {
	cases := []struct {
		mode RenderMode
		want string
	}{
		{ModeStaticServer, "static"},
		{ModeInteractiveServer, "server"},
		{ModeInteractiveWasm, "wasm"},
		{ModeAuto, "auto"},
		{RenderMode(255), "static"},
	}
	for _, tc := range cases {
		if got := tc.mode.String(); got != tc.want {
			t.Errorf("RenderMode(%d).String() = %q, want %q", tc.mode, got, tc.want)
		}
	}
}

func TestRenderAttributesAndContext(t *testing.T) {
	type ctxKey struct{}
	baseCtx := context.WithValue(context.Background(), ctxKey{}, "from-ctx")
	ctx, owner := rx.NewRootContext(baseCtx)
	defer owner.Dispose()

	var cleaned bool
	outStatic := RenderNodeSSR(ctx, Render(ModeStaticServer, "hero", func(c context.Context) h.Node {
		if v, _ := c.Value(ctxKey{}).(string); v != "from-ctx" {
			t.Errorf("expected context value from-ctx, got %q", v)
		}
		rx.OnCleanup(c, func() { cleaned = true })
		return h.P(h.T("static-body"))
	}), nil, nil, nil)

	for _, want := range []string{
		`data-fw-mode="static"`,
		`data-fw-component="hero"`,
		`data-fw-static="1"`,
		`<p>static-body</p>`,
	} {
		if !strings.Contains(outStatic, want) {
			t.Errorf("static HTML %q missing %q", outStatic, want)
		}
	}

	outAuto := RenderNodeSSR(ctx, Render(ModeAuto, "counter", func(_ context.Context) h.Node {
		return h.Span(h.T("auto-body"))
	}), nil, nil, nil)
	if !strings.Contains(outAuto, `data-fw-mode="auto"`) || !strings.Contains(outAuto, `data-fw-component="counter"`) {
		t.Errorf("auto HTML missing expected attrs: %s", outAuto)
	}
	if strings.Contains(outAuto, `data-fw-static`) {
		t.Errorf("auto HTML must not include data-fw-static: %s", outAuto)
	}

	outServer := RenderNodeSSR(ctx, Render(ModeInteractiveServer, "srv", nil), nil, nil, nil)
	if !strings.Contains(outServer, `data-fw-mode="server"`) || strings.Contains(outServer, `data-fw-static`) {
		t.Errorf("server HTML unexpected: %s", outServer)
	}

	outWasm := RenderNodeSSR(ctx, Render(ModeInteractiveWasm, "cli", func(_ context.Context) h.Node {
		return h.T("wasm-body")
	}), nil, nil, nil)
	if !strings.Contains(outWasm, `data-fw-mode="wasm"`) || strings.Contains(outWasm, `data-fw-static`) {
		t.Errorf("wasm HTML unexpected: %s", outWasm)
	}

	owner.Dispose()
	if !cleaned {
		t.Error("expected owner cleanup registered inside Render callback to run on dispose")
	}
}

func TestAutoBridgeScriptConstraints(t *testing.T) {
	if len(AutoBridgeScript) == 0 {
		t.Fatal("AutoBridgeScript is empty")
	}
	if len(AutoBridgeScript) >= 2048 {
		t.Fatalf("AutoBridgeScript must be < 2048 bytes, got %d", len(AutoBridgeScript))
	}
	lower := strings.ToLower(AutoBridgeScript)
	forbidden := []string{
		"eval(",
		"new function",
		"innerhtml",
		"javascript:",
		"</script",
	}
	for _, needle := range forbidden {
		if strings.Contains(lower, needle) {
			t.Fatalf("AutoBridgeScript contains forbidden sequence %q", needle)
		}
	}
	required := []string{
		"__FW_WASM_READY__",
		"/_fw/auto",
		"data-fw-mode",
		"data-fw-component",
		"trustedTypes",
		`"fw"`,
		"DOMParser",
		"click",
		"submit",
	}
	for _, needle := range required {
		if !strings.Contains(AutoBridgeScript, needle) {
			t.Fatalf("AutoBridgeScript missing required token %q", needle)
		}
	}
}

func TestAutoBridgeScriptBehaviorInNode(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS VM syntax and runtime verification")
	}

	const harness = `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(0, "utf8");
const script = new vm.Script(src, { filename: "auto_bridge.js" });

const listeners = new Map();
const requests = [];
let policyCalls = 0;
let createHTMLCalls = 0;

function makeNode(tag, attrs, parent) {
	const children = [];
	return {
		nodeType: 1,
		tagName: tag.toUpperCase(),
		type: attrs.type || "",
		attrs: Object.assign({}, attrs),
		parentElement: parent || null,
		children,
		get firstChild() { return children[0] || null; },
		getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
		appendChild(c) { c.parentElement = this; children.push(c); return c; },
		removeChild(c) { const i = children.indexOf(c); if (i >= 0) children.splice(i, 1); },
		replaceChildren(frag) { children.length = 0; if (frag && frag.children) { while (frag.children.length) children.push(frag.children.shift()); } },
		contains(other) {
			let cur = other;
			while (cur) { if (cur === this) return true; cur = cur.parentElement; }
			return false;
		},
		closest(sel) {
			let cur = this;
			while (cur) {
				if (sel === "[data-fw-mode]" && cur.getAttribute("data-fw-mode") !== null) return cur;
				if (sel === "[data-fw-action]" && cur.getAttribute("data-fw-action") !== null) return cur;
				cur = cur.parentElement;
			}
			return null;
		},
	};
}

class FakeFormData {
	constructor(form) { this.entries = form._fd || []; }
	forEach(cb) { for (const [k, v] of this.entries) cb(v, k); }
}

class FakeDOMParser {
	parseFromString(v) {
		const raw = typeof v === "object" && v && v.__trusted ? v.value : v;
		const body = makeNode("body", {});
		body.appendChild(makeNode("span", { "data-parsed": raw }));
		return { body };
	}
}

const doc = {
	addEventListener(type, fn, capture) {
		const arr = listeners.get(type) || [];
		arr.push({ fn, capture });
		listeners.set(type, arr);
	},
	createDocumentFragment() {
		const children = [];
		return {
			children,
			appendChild(c) {
				if (c.parentElement && c.parentElement.removeChild) c.parentElement.removeChild(c);
				c.parentElement = this;
				children.push(c);
				return c;
			},
		};
	},
};

let nextResponseHTML = "<b>ok</b>";
const sandbox = {
	document: doc,
	FormData: FakeFormData,
	DOMParser: FakeDOMParser,
	trustedTypes: {
		createPolicy(name, rules) {
			assert.strictEqual(name, "fw");
			policyCalls++;
			return {
				createHTML(s) {
					createHTMLCalls++;
					return { __trusted: true, value: rules.createHTML(s) };
				},
			};
		},
	},
	fetch(url, opts) {
		requests.push({ url, opts });
		const html = nextResponseHTML;
		return Promise.resolve({ ok: true, text: () => Promise.resolve(html) });
	},
};
sandbox.window = sandbox;
vm.createContext(sandbox);

// Run twice to verify idempotency.
script.runInContext(sandbox);
script.runInContext(sandbox);
assert.strictEqual((listeners.get("click") || []).length, 1);
assert.strictEqual((listeners.get("submit") || []).length, 1);

function fire(type, ev) {
	for (const l of (listeners.get(type) || [])) l.fn(ev);
}

// 1. Static and wasm modes are ignored.
const staticRoot = makeNode("div", { "data-fw-mode": "static", "data-fw-component": "hero" });
const staticBtn = makeNode("button", { "data-fw-action": "noop" }, staticRoot);
let prevented = false;
fire("click", { type: "click", target: staticBtn, preventDefault() { prevented = true; } });
assert.strictEqual(prevented, false);
assert.strictEqual(requests.length, 0);

const wasmRoot = makeNode("div", { "data-fw-mode": "wasm", "data-fw-component": "cli" });
const wasmBtn = makeNode("button", { "data-fw-action": "noop" }, wasmRoot);
fire("click", { type: "click", target: wasmBtn, preventDefault() { prevented = true; } });
assert.strictEqual(prevented, false);
assert.strictEqual(requests.length, 0);

// 2. Auto mode intercepts click before __FW_WASM_READY__ and posts JSON.
const autoRoot = makeNode("div", { "data-fw-mode": "auto", "data-fw-component": "counter", "data-fw-state": "n=1" });
const autoBtn = makeNode("button", { "data-fw-action": "inc" }, autoRoot);
fire("click", { type: "click", target: autoBtn, preventDefault() { prevented = true; } });
assert.strictEqual(prevented, true);
assert.strictEqual(requests.length, 1);
assert.strictEqual(requests[0].url, "/_fw/auto");
const body1 = JSON.parse(requests[0].opts.body);
assert.deepStrictEqual(body1, { component: "counter", action: "inc", formData: {}, state: "n=1" });

// 3. Submit button click inside a form does not double-POST; submit handles it with FormData.
const srvRoot = makeNode("div", { "data-fw-mode": "server", "data-fw-component": "profile", "data-fw-state": "v=2" });
const form = makeNode("form", { "data-fw-action": "save" }, srvRoot);
form._fd = [["name", "Ada"]];
const subBtn = makeNode("button", { type: "submit", "data-fw-action": "save" }, form);
subBtn.form = form;
prevented = false;
fire("click", { type: "click", target: subBtn, preventDefault() { prevented = true; } });
assert.strictEqual(prevented, false);
assert.strictEqual(requests.length, 1);

fire("submit", { type: "submit", target: form, submitter: subBtn, preventDefault() { prevented = true; } });
assert.strictEqual(prevented, true);
assert.strictEqual(requests.length, 2);
const body2 = JSON.parse(requests[1].opts.body);
assert.deepStrictEqual(body2, { component: "profile", action: "save", formData: { name: "Ada" }, state: "v=2" });

// 4. Await the pre-ready auto/server swaps before Wasm becomes ready.
setImmediate(() => {
	assert.strictEqual(policyCalls, 1, "expected fw policy created once");
	assert.ok(createHTMLCalls >= 1, "expected createHTML called for swap");
	assert.strictEqual(autoRoot.children.length, 1);
	assert.strictEqual(autoRoot.children[0].getAttribute("data-parsed"), "<b>ok</b>");

	// 5. An in-flight auto response that resolves after __FW_WASM_READY__ must NOT swap DOM.
	nextResponseHTML = "<b>stale</b>";
	prevented = false;
	fire("click", { type: "click", target: autoBtn, preventDefault() { prevented = true; } });
	assert.strictEqual(prevented, true);
	assert.strictEqual(requests.length, 3);
	sandbox.__FW_WASM_READY__ = true;

	// 6. After __FW_WASM_READY__ is set, auto yields to Wasm while server keeps posting.
	prevented = false;
	fire("click", { type: "click", target: autoBtn, preventDefault() { prevented = true; } });
	assert.strictEqual(prevented, false);
	assert.strictEqual(requests.length, 3);

	nextResponseHTML = "<b>srv-ok</b>";
	const srvBtn = makeNode("button", { "data-fw-action": "refresh" }, srvRoot);
	fire("click", { type: "click", target: srvBtn, preventDefault() { prevented = true; } });
	assert.strictEqual(prevented, true);
	assert.strictEqual(requests.length, 4);

	setImmediate(() => {
		assert.strictEqual(autoRoot.children.length, 1);
		assert.strictEqual(autoRoot.children[0].getAttribute("data-parsed"), "<b>ok</b>", "in-flight auto response must not clobber DOM after __FW_WASM_READY__");
		assert.strictEqual(srvRoot.children.length, 1);
		assert.strictEqual(srvRoot.children[0].getAttribute("data-parsed"), "<b>srv-ok</b>");
	});
});
`

	cmd := exec.Command(nodePath, "-e", harness)
	cmd.Stdin = strings.NewReader(AutoBridgeScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node harness failed: %v\noutput:\n%s", err, string(out))
	}
}

func TestAutoBridgeHandler(t *testing.T) {
	handler := AutoBridgeHandler()

	// POST rejected with 405.
	recMethod := httptest.NewRecorder()
	handler.ServeHTTP(recMethod, httptest.NewRequest(http.MethodPost, AutoBridgePath, nil))
	if recMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", recMethod.Code)
	}
	if allow := recMethod.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", allow)
	}

	// GET returns script + ETag.
	recGet := httptest.NewRecorder()
	handler.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, AutoBridgePath, nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", recGet.Code)
	}
	if ct := recGet.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	etag := recGet.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}
	if recGet.Body.String() != AutoBridgeScript {
		t.Fatal("served body does not match AutoBridgeScript")
	}

	// Conditional GET returns 304.
	req304 := httptest.NewRequest(http.MethodGet, AutoBridgePath, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Errorf("304 body length = %d, want 0", rec304.Body.Len())
	}
}

func TestNewAutoServerHandler(t *testing.T) {
	handlers := map[string]AutoHandlerFunc{
		"counter": func(_ context.Context, req AutoActionRequest) (h.Node, error) {
			return h.Div(
				h.Data("action", req.Action),
				h.Data("name", req.Values["name"]),
				h.Data("state", req.State),
				h.T("updated"),
			), nil
		},
		"boom": func(_ context.Context, _ AutoActionRequest) (h.Node, error) {
			return nil, errors.New("secret internal failure")
		},
	}
	srv := NewAutoServerHandler(handlers)
	// Mutate caller map to verify defensive copy.
	delete(handlers, "counter")

	// Method check -> 405.
	recGet := httptest.NewRecorder()
	srv.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "http://app.example/_fw/auto", nil))
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", recGet.Code)
	}

	// CSRF cross-site -> 403.
	reqCS := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(`{"component":"counter"}`))
	reqCS.Host = "app.example"
	reqCS.Header.Set("Sec-Fetch-Site", "cross-site")
	recCS := httptest.NewRecorder()
	srv.ServeHTTP(recCS, reqCS)
	if recCS.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST status = %d, want 403", recCS.Code)
	}

	// CSRF mismatched Origin -> 403.
	reqOrigin := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(`{"component":"counter"}`))
	reqOrigin.Host = "app.example"
	reqOrigin.Header.Set("Origin", "https://evil.example")
	recOrigin := httptest.NewRecorder()
	srv.ServeHTTP(recOrigin, reqOrigin)
	if recOrigin.Code != http.StatusForbidden {
		t.Fatalf("bad Origin POST status = %d, want 403", recOrigin.Code)
	}

	// Same-origin with formData -> 200 HTML.
	reqOK := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto",
		strings.NewReader(`{"component":"counter","action":"inc","formData":{"name":"Ada"},"state":"n=1"}`))
	reqOK.Host = "app.example"
	reqOK.Header.Set("Origin", "http://app.example")
	reqOK.Header.Set("Sec-Fetch-Site", "same-origin")
	reqOK.Header.Set("Content-Type", "application/json")
	recOK := httptest.NewRecorder()
	srv.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("same-origin POST status = %d, want 200 (body=%s)", recOK.Code, recOK.Body.String())
	}
	if ct := recOK.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	body := recOK.Body.String()
	for _, want := range []string{`data-action="inc"`, `data-name="Ada"`, `data-state="n=1"`, `updated`} {
		if !strings.Contains(body, want) {
			t.Errorf("response HTML %q missing %q", body, want)
		}
	}

	// Same-origin with values field -> 200 HTML.
	reqVals := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto",
		strings.NewReader(`{"component":"counter","action":"set","values":{"name":"Grace"}}`))
	reqVals.Host = "app.example"
	reqVals.Header.Set("Origin", "http://app.example")
	recVals := httptest.NewRecorder()
	srv.ServeHTTP(recVals, reqVals)
	if recVals.Code != http.StatusOK || !strings.Contains(recVals.Body.String(), `data-name="Grace"`) {
		t.Fatalf("values POST failed: status=%d body=%s", recVals.Code, recVals.Body.String())
	}

	// Oversized body (> 64 KiB) -> 413.
	big := `{"component":"counter","action":"` + strings.Repeat("x", MaxAutoRequestBytes+100) + `"}`
	reqBig := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(big))
	reqBig.Host = "app.example"
	recBig := httptest.NewRecorder()
	srv.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST status = %d, want 413", recBig.Code)
	}

	// Bad JSON -> 400.
	reqBad := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(`{bad`))
	reqBad.Host = "app.example"
	recBad := httptest.NewRecorder()
	srv.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want 400", recBad.Code)
	}

	// Trailing garbage -> 400.
	reqTrail := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(`{"component":"counter"}{}`))
	reqTrail.Host = "app.example"
	recTrail := httptest.NewRecorder()
	srv.ServeHTTP(recTrail, reqTrail)
	if recTrail.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON status = %d, want 400", recTrail.Code)
	}

	// Unknown component -> 404.
	req404 := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(`{"component":"missing"}`))
	req404.Host = "app.example"
	rec404 := httptest.NewRecorder()
	srv.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("unknown component status = %d, want 404", rec404.Code)
	}

	// Handler error -> 500 without leaking error text.
	req500 := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/auto", strings.NewReader(`{"component":"boom"}`))
	req500.Host = "app.example"
	rec500 := httptest.NewRecorder()
	srv.ServeHTTP(rec500, req500)
	if rec500.Code != http.StatusInternalServerError {
		t.Fatalf("handler error status = %d, want 500", rec500.Code)
	}
	if strings.Contains(rec500.Body.String(), "secret internal failure") {
		t.Errorf("500 response leaked internal error: %q", rec500.Body.String())
	}
}
