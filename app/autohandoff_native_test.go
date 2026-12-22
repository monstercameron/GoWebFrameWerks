//go:build !js || !wasm

package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestAutoHandoffHasHydrationBoundaryMarker(t *testing.T) {
	t.Parallel()

	sig := rx.New("x")
	cases := []struct {
		name string
		el   *view.ElementNode
		want bool
	}{
		{
			name: "nil_element",
			el:   nil,
			want: false,
		},
		{
			name: "static_wrapper",
			el:   h.Static(h.Div(h.Button(h.Click(func() {}), h.T("x")))).(*view.ElementNode),
			want: true,
		},
		{
			name: "static_attr_false_value",
			el:   h.Div(h.Attr("data-fw-static", "0"), h.T("x")).(*view.ElementNode),
			want: false,
		},
		{
			name: "island_wrapper",
			el:   Island("counter", IslandLoad, "n=1", h.Button(h.Click(func() {}), h.T("+"))).(*view.ElementNode),
			want: true,
		},
		{
			name: "island_empty_name",
			el:   h.Div(h.Attr(IslandAttrName, ""), h.T("x")).(*view.ElementNode),
			want: false,
		},
		{
			name: "island_invalid_name",
			el:   h.Div(h.Attr(IslandAttrName, "bad name"), h.T("x")).(*view.ElementNode),
			want: false,
		},
		{
			name: "static_with_direct_event_handler",
			el:   h.Div(h.StaticAttr(), h.Click(func() {}), h.T("x")).(*view.ElementNode),
			want: false,
		},
		{
			name: "island_with_direct_bind_attr",
			el:   h.Div(h.Attr(IslandAttrName, "counter"), h.BindAttr("title", sig.Get), h.T("x")).(*view.ElementNode),
			want: false,
		},
		{
			name: "render_mode_static_server",
			el:   Render(ModeStaticServer, "hero", func(context.Context) h.Node { return h.P(h.T("hi")) }).(*view.ElementNode),
			want: true,
		},
		{
			name: "render_mode_auto_not_boundary",
			el:   Render(ModeAuto, "counter", func(context.Context) h.Node { return h.P(h.T("hi")) }).(*view.ElementNode),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := hasHydrationBoundaryMarker(tc.el); got != tc.want {
				t.Errorf("hasHydrationBoundaryMarker(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestAutoHandoffCountSkippedScopesMatchesSSR(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	txt := rx.New("v")
	num := rx.New(1)
	flag := rx.New(true)
	list := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })

	cases := []struct {
		name     string
		boundary h.Node
	}{
		{
			name:     "pure_static",
			boundary: h.Static(h.Div(h.P(h.T("hello")))),
		},
		{
			name: "island_with_binds_and_click",
			boundary: Island("counter", IslandLoad, "n=1",
				h.Div(
					h.Span(h.TextInt(num.Get)),
					h.Span(h.Text(txt.Get)),
					h.Button(h.Click(func() {}), h.T("+")),
				),
			),
		},
		{
			name: "render_mode_static_server",
			boundary: Render(ModeStaticServer, "hero", func(_ context.Context) h.Node {
				return h.Div(h.Span(h.Text(txt.Get)), h.Button(h.Click(func() {}), h.T("x")))
			}),
		},
		{
			name: "nested_static_inside_island",
			boundary: Island("card", IslandVisible, "",
				h.Div(
					h.Static(h.Div(h.Span(h.Text(txt.Get)), h.Button(h.Click(func() {}), h.T("s")))),
					h.Button(h.Click(func() {}), h.T("i")),
				),
			),
		},
		{
			name: "nested_island_inside_static",
			boundary: h.Static(
				h.Section(
					Island("inner", IslandIdle, "",
						h.Div(h.Span(h.TextInt(num.Get)), h.Button(h.Click(func() {}), h.T("w"))),
					),
					h.Span(h.Text(txt.Get)),
				),
			),
		},
		{
			name: "island_with_control_flow_and_textarea",
			boundary: Island("complex", IslandLoad, "",
				h.Div(
					h.If(flag.Get, func(context.Context) h.Node { return h.Button(h.Click(func() {}), h.T("branch")) }),
					h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
						return h.Li(h.Text(item.Get))
					}),
					h.Textarea(h.Text(txt.Get)),
					h.Portal("#modal", func(context.Context) h.Node { return h.Div(h.T("p")) }),
				),
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Place a dynamic sentinel button right after the boundary and verify
			// SSR assigns it data-fw="<childScopes>" matching countSkippedScopes.
			tree := h.Main(
				tc.boundary,
				h.Button(h.TestID("sentinel"), h.Click(func() {}), h.T("after")),
			)
			htmlOut := RenderNodeSSR(ctx, tree, nil, nil, nil)
			childScopes, _, _ := countSkippedScopes(tc.boundary, false)
			wantAttr := `data-testid="sentinel" data-fw="` + strconv.Itoa(childScopes) + `"`
			if !strings.Contains(htmlOut, wantAttr) {
				t.Errorf("SSR HTML missing %q (countSkippedScopes=%d):\n%s", wantAttr, childScopes, htmlOut)
			}
		})
	}
}

func TestAutoHandoffParseHydrationScopeKey(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw        string
		wantPrefix string
		wantIdx    int
		wantOK     bool
	}{
		{"0", "", 0, true},
		{"42", "", 42, true},
		{"0.3", "0", 3, true},
		{"1.2.5", "1.2", 5, true},
		{"eb:2.1", "2", 1, true},
		{"sus:4", "", 4, true},
		{"portal:1", "", 0, false},
		{"aw:0:0", "", 0, false},
		{"p:0", "", 0, false},
		{"0:K:row1", "", 0, false},
		{"", "", 0, false},
		{".1", "", 0, false},
		{"1.", "", 0, false},
		{"abc", "", 0, false},
		{"999999999999", "", 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()
			prefix, idx, ok := parseHydrationScopeKey(tc.raw)
			if ok != tc.wantOK || prefix != tc.wantPrefix || idx != tc.wantIdx {
				t.Errorf("parseHydrationScopeKey(%q) = (%q, %d, %v), want (%q, %d, %v)",
					tc.raw, prefix, idx, ok, tc.wantPrefix, tc.wantIdx, tc.wantOK)
			}
		})
	}
}

func TestAutoHandoffBoundaryHelpersZeroAllocs(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	num := rx.New(1)
	islandEl := Island("counter", IslandLoad, "n=1",
		h.Div(
			h.Span(h.TextInt(num.Get)),
			h.Button(h.Click(func() {}), h.T("+")),
		),
	).(*view.ElementNode)

	if allocs := testing.AllocsPerRun(100, func() {
		if !hasHydrationBoundaryMarker(islandEl) {
			t.Fatal("expected island boundary match")
		}
	}); allocs != 0 {
		t.Fatalf("hasHydrationBoundaryMarker allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		c, _, _ := countSkippedScopes(islandEl, false)
		if c != 2 {
			t.Fatalf("countSkippedScopes = %d, want 2", c)
		}
	}); allocs != 0 {
		t.Fatalf("countSkippedScopes allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		p, idx, ok := parseHydrationScopeKey("1.24")
		if !ok || p != "1" || idx != 24 {
			t.Fatalf("unexpected parse result: %q %d %v", p, idx, ok)
		}
	}); allocs != 0 {
		t.Fatalf("parseHydrationScopeKey allocated %.1f times, want 0", allocs)
	}
}

func TestAutoHandoffWasmReadyAssignmentSourceGuard(t *testing.T) {
	t.Parallel()

	// Defense-in-depth source check: verify Wasm files assign __FW_WASM_READY__
	// without inline scripts or eval, and both MountContext and MountIslands call
	// acquireWasmReady.
	appWasm, err := os.ReadFile(filepath.Join(".", "app_runtime_wasm.go"))
	if err != nil {
		t.Fatalf("read app_runtime_wasm.go: %v", err)
	}
	islandWasm, err := os.ReadFile(filepath.Join(".", "island_wasm.go"))
	if err != nil {
		t.Fatalf("read island_wasm.go: %v", err)
	}
	appSrc := string(appWasm)
	islandSrc := string(islandWasm)

	if !strings.Contains(appSrc, `"__FW_WASM_READY__"`) || !strings.Contains(appSrc, "acquireWasmReady(") {
		t.Fatal("app_runtime_wasm.go does not assign __FW_WASM_READY__ via acquireWasmReady")
	}
	if !strings.Contains(islandSrc, "acquireWasmReady(") {
		t.Fatal("island_wasm.go does not call acquireWasmReady")
	}
	for _, forbidden := range []string{"eval(", "new Function", "<script"} {
		if strings.Contains(appSrc, forbidden) || strings.Contains(islandSrc, forbidden) {
			t.Errorf("Wasm ready handoff source contains Strict-CSP-forbidden token %q", forbidden)
		}
	}
}

func TestAutoHandoffBridgeClickFilteringFocusScrollAndInFlight(t *testing.T) {
	t.Parallel()

	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping AutoBridgeScript regression check")
	}

	const harness = `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(0, "utf8");
const script = new vm.Script(src, { filename: "auto_bridge.js" });

const listeners = new Map();
const requests = [];
const pendingResolvers = [];
const scrollToCalls = [];
let activeEl = null;

function makeNode(tag, attrs = {}, parent = null) {
	const children = [];
	const node = {
		nodeType: 1,
		tagName: tag.toUpperCase(),
		type: attrs.type || "",
		id: attrs.id || "",
		name: attrs.name || "",
		isContentEditable: !!attrs.contenteditable,
		attrs: Object.assign({}, attrs),
		parentElement: parent,
		children,
		scrollTop: 0,
		scrollLeft: 0,
		focused: false,
		focusOpts: null,
		selectionStart: null,
		selectionEnd: null,
		selectionDirection: "",
		selectionCalls: [],
		get firstChild() { return children[0] || null; },
		getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
		appendChild(c) {
			if (c.parentElement && c.parentElement.removeChild) c.parentElement.removeChild(c);
			c.parentElement = this;
			children.push(c);
			return c;
		},
		removeChild(c) { const i = children.indexOf(c); if (i >= 0) { children.splice(i, 1); c.parentElement = null; } },
		replaceChildren(frag) {
			for (const c of children) c.parentElement = null;
			children.length = 0;
			if (frag && frag.children) {
				while (frag.children.length) {
					const ch = frag.children.shift();
					ch.parentElement = this;
					children.push(ch);
				}
			}
		},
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
		querySelector(sel) {
			const m = /^\[(id|name)="([^"]*)"\]$/.exec(sel);
			if (!m) return null;
			const [, attr, val] = m;
			const unesc = val.replace(/\\(["\\])/g, "$1");
			const stack = [...children];
			while (stack.length) {
				const cur = stack.shift();
				if (cur[attr] === unesc || cur.getAttribute(attr) === unesc) return cur;
				stack.push(...cur.children);
			}
			return null;
		},
		focus(opts) {
			this.focused = true;
			this.focusOpts = opts || null;
			activeEl = this;
		},
		setSelectionRange(start, end, dir) {
			this.selectionStart = start;
			this.selectionEnd = end;
			this.selectionDirection = dir || "";
			this.selectionCalls.push([start, end, dir || ""]);
		},
	};
	if (parent) parent.appendChild(node);
	return node;
}

class FakeFormData {
	constructor(form) { this.entries = form._fd || []; }
	forEach(cb) { for (const [k, v] of this.entries) cb(v, k); }
}

class FakeDOMParser {
	parseFromString(v) {
		const raw = typeof v === "object" && v && v.__trusted ? v.value : v;
		const body = makeNode("body");
		if (raw === "SWAP_WITH_ID") {
			const inp = makeNode("input", { id: "catalog-search-input", name: "q", type: "search" }, body);
			inp.attrs["data-swapped"] = "id-ok";
		} else if (raw === "SWAP_WITH_NAME") {
			const inp = makeNode("input", { name: "onlyname", type: "text" }, body);
			inp.attrs["data-swapped"] = "name-ok";
		} else {
			makeNode("div", { "data-swapped": raw }, body);
		}
		return { body };
	}
}

const doc = {
	get activeElement() { return activeEl; },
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

const sandbox = {
	document: doc,
	scrollX: 10,
	scrollY: 240,
	scrollTo(x, y) { scrollToCalls.push([x, y]); sandbox.scrollX = x; sandbox.scrollY = y; },
	FormData: FakeFormData,
	DOMParser: FakeDOMParser,
	fetch(url, opts) {
		const rec = { url, opts, body: JSON.parse(opts.body) };
		requests.push(rec);
		return new Promise(resolve => {
			pendingResolvers.push(html => resolve({ ok: true, text: () => Promise.resolve(html) }));
		});
	},
};
sandbox.window = sandbox;
vm.createContext(sandbox);
script.runInContext(sandbox);

function fire(type, ev) {
	for (const l of (listeners.get(type) || [])) l.fn(ev);
}
function flush() {
	return new Promise(r => setImmediate(r)).then(() => new Promise(r => setImmediate(r)));
}

(async () => {
	// Build example-14-like form inside ModeAuto root.
	const autoRoot = makeNode("div", { "data-fw-mode": "auto", "data-fw-component": "catalogue" });
	const form = makeNode("form", { "data-fw-action": "filter" }, autoRoot);
	form._fd = [["q", "Lighting"], ["sort", "price_asc"]];
	const searchInput = makeNode("input", { id: "catalog-search-input", name: "q", type: "search" }, form);
	const label = makeNode("label", {}, form);
	const select = makeNode("select", { id: "catalog-sort-select", name: "sort" }, form);
	const option = makeNode("option", {}, select);
	const textarea = makeNode("textarea", { name: "notes" }, form);
	const editable = makeNode("div", { contenteditable: "true" }, form);
	const plainDiv = makeNode("div", {}, form);
	const applyBtn = makeNode("button", { type: "submit", "data-fw-action": "filter" }, form);
	applyBtn.form = form;
	const submitInput = makeNode("input", { type: "submit", "data-fw-action": "filter" }, form);
	submitInput.form = form;
	const resetBtn = makeNode("button", { type: "button", "data-fw-action": "reset" }, form);
	resetBtn.form = form;
	const actionLink = makeNode("a", { href: "/all", "data-fw-action": "all" }, autoRoot);
	const roleBtn = makeNode("div", { role: "button", "data-fw-action": "toggle" }, autoRoot);
	const roleBtnSpan = makeNode("span", {}, roleBtn);
	const nestedInputInRoleBtn = makeNode("input", { type: "text" }, roleBtn);
	const inputBtn = makeNode("input", { type: "button", "data-fw-action": "ping" }, autoRoot);

	// 1. Clicking search input, label, select, option, textarea, contenteditable, plain div,
	//    nested text input inside role=button, or submit controls inside form must NOT trigger click POST.
	for (const target of [searchInput, label, select, option, textarea, editable, plainDiv, nestedInputInRoleBtn, applyBtn, submitInput]) {
		let prevented = false;
		fire("click", { type: "click", target, preventDefault() { prevented = true; } });
		assert.strictEqual(prevented, false, "click on " + target.tagName + " should not preventDefault");
	}
	assert.strictEqual(requests.length, 0, "non-activatable clicks must not POST /_fw/auto");

	// 2. Clicking activatable controls triggers POST /_fw/auto.
	for (const [target, wantAct] of [[resetBtn, "reset"], [actionLink, "all"], [roleBtnSpan, "toggle"], [inputBtn, "ping"]]) {
		let prevented = false;
		fire("click", { type: "click", target, preventDefault() { prevented = true; } });
		assert.strictEqual(prevented, true, "click on activatable control should preventDefault");
		assert.strictEqual(requests[requests.length - 1].body.action, wantAct);
	}
	// Resolve those 4 requests as empty so they don't touch autoRoot.
	while (pendingResolvers.length) pendingResolvers.shift()("");
	await flush();

	// 3. Form submit posts real FormData and preserves focus, selection, and scroll across swap (by id).
	activeEl = searchInput;
	searchInput.selectionStart = 2;
	searchInput.selectionEnd = 6;
	searchInput.selectionDirection = "forward";
	searchInput.scrollTop = 12;
	searchInput.scrollLeft = 4;
	autoRoot.scrollTop = 180;
	autoRoot.scrollLeft = 20;

	let subPrevented = false;
	fire("submit", { type: "submit", target: form, submitter: applyBtn, preventDefault() { subPrevented = true; } });
	assert.strictEqual(subPrevented, true);
	assert.deepStrictEqual(requests[requests.length - 1].body, {
		component: "catalogue",
		action: "filter",
		formData: { q: "Lighting", sort: "price_asc" },
		state: "",
	});
	pendingResolvers.shift()("SWAP_WITH_ID");
	await flush();

	const newInput = autoRoot.querySelector('[id="catalog-search-input"]');
	assert.ok(newInput && newInput.getAttribute("data-swapped") === "id-ok", "expected swapped input");
	assert.strictEqual(newInput.focused, true, "expected focus preserved by id");
	assert.deepStrictEqual(newInput.selectionCalls, [[2, 6, "forward"]], "expected selection preserved");
	assert.strictEqual(newInput.scrollTop, 12);
	assert.strictEqual(newInput.scrollLeft, 4);
	assert.strictEqual(autoRoot.scrollTop, 180);
	assert.strictEqual(autoRoot.scrollLeft, 20);
	assert.deepStrictEqual(scrollToCalls[scrollToCalls.length - 1], [10, 240]);

	// 4. Focus preservation by name when id is absent.
	const srvRoot = makeNode("div", { "data-fw-mode": "server", "data-fw-component": "srv" });
	const namedInput = makeNode("input", { name: "onlyname", type: "text" }, srvRoot);
	const srvBtn = makeNode("button", { type: "button", "data-fw-action": "go" }, srvRoot);
	activeEl = namedInput;
	namedInput.selectionStart = 1;
	namedInput.selectionEnd = 3;
	fire("click", { type: "click", target: srvBtn, preventDefault() {} });
	pendingResolvers.shift()("SWAP_WITH_NAME");
	await flush();
	const newNamed = srvRoot.querySelector('[name="onlyname"]');
	assert.ok(newNamed && newNamed.focused === true, "expected focus preserved by name");
	assert.deepStrictEqual(newNamed.selectionCalls, [[1, 3, ""]]);

	// 5. In-flight ModeAuto response resolving AFTER __FW_WASM_READY__=true MUST NOT swap DOM,
	//    while in-flight ModeInteractiveServer response STILL swaps.
	const autoRoot2 = makeNode("div", { "data-fw-mode": "auto", "data-fw-component": "catalogue" });
	const hydratedChild = makeNode("span", { id: "hydrated-live" }, autoRoot2);
	const autoBtn2 = makeNode("button", { type: "button", "data-fw-action": "reset" }, autoRoot2);
	fire("click", { type: "click", target: autoBtn2, preventDefault() {} });
	const resolveAutoInFlight = pendingResolvers.shift();

	const srvBtn2 = makeNode("button", { type: "button", "data-fw-action": "go" }, srvRoot);
	fire("click", { type: "click", target: srvBtn2, preventDefault() {} });
	const resolveSrvInFlight = pendingResolvers.shift();

	// Hand off to Wasm while both requests are still in flight.
	sandbox.__FW_WASM_READY__ = true;
	resolveAutoInFlight("STALE_AUTO_HTML");
	resolveSrvInFlight("FRESH_SERVER_HTML");
	await flush();

	assert.strictEqual(autoRoot2.children[0], hydratedChild, "in-flight auto response clobbered hydrated DOM");
	assert.strictEqual(srvRoot.children[0].getAttribute("data-swapped"), "FRESH_SERVER_HTML", "server mode should still swap after Wasm ready");
})().catch(err => {
	console.error(err);
	process.exit(1);
});
`
	cmd := exec.Command(nodePath, "-e", harness)
	cmd.Stdin = strings.NewReader(AutoBridgeScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("AutoBridgeScript regression harness failed: %v\noutput:\n%s", err, string(out))
	}
}

func TestAutoHandoffBoostInFlightDiscard(t *testing.T) {
	t.Parallel()

	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping BoostScript in-flight regression check")
	}

	const harness = `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(0, "utf8");
const script = new vm.Script(src, { filename: "boost.js" });

const docListeners = new Map();
let replaced = 0;
let resolveFetch;

const mainDst = { replaceWith() { replaced++; } };
const doc = {
	title: "Init",
	addEventListener(type, fn) { docListeners.set(type, fn); },
	querySelector(sel) { return sel === "main" ? mainDst : null; },
	importNode(n) { return n; },
};
const loc = { href: "https://example.test/", origin: "https://example.test", pathname: "/", search: "", hash: "" };
const sandbox = {
	URL,
	URLSearchParams,
	document: doc,
	location: loc,
	DOMParser: class {
		parseFromString() {
			return { title: "Next", querySelector(sel) { return sel === "main" ? { getAttribute() { return null; } } : null; } };
		}
	},
	history: { pushState() {} },
	addEventListener() {},
	fetch() {
		return new Promise(r => { resolveFetch = r; });
	},
};
sandbox.window = sandbox;
vm.createContext(sandbox);
script.runInContext(sandbox);

const link = {
	href: "https://example.test/next",
	hasAttribute() { return false; },
	getAttribute() { return null; },
	closest(sel) { return sel === "a[href]" ? this : null; },
};
let prevented = false;
docListeners.get("click")({ target: link, button: 0, defaultPrevented: false, preventDefault() { prevented = true; } });
assert.strictEqual(prevented, true);

// Wasm becomes ready before in-flight fetch completes.
sandbox.__FW_WASM_READY__ = true;
resolveFetch({ ok: true, url: "https://example.test/next", text: () => Promise.resolve("<main>stale</main>") });
setImmediate(() => setImmediate(() => {
	assert.strictEqual(replaced, 0, "in-flight boost response must not replace hydrated main after __FW_WASM_READY__");
}));
`
	cmd := exec.Command(nodePath, "-e", harness)
	cmd.Stdin = strings.NewReader(BoostScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("BoostScript in-flight harness failed: %v\noutput:\n%s", err, string(out))
	}
}

func TestAutoHandoffRenderResolvedStaticBoundary(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		mode       RenderMode
		wantMode   string
		wantStatic bool
	}{
		{name: "static_server", mode: ModeStaticServer, wantMode: "static", wantStatic: true},
		{name: "interactive_server", mode: ModeInteractiveServer, wantMode: "server", wantStatic: false},
		{name: "interactive_wasm", mode: ModeInteractiveWasm, wantMode: "wasm", wantStatic: false},
		{name: "auto", mode: ModeAuto, wantMode: "auto", wantStatic: false},
		{name: "unknown_99_defaults_static", mode: RenderMode(99), wantMode: "static", wantStatic: true},
		{name: "unknown_255_defaults_static", mode: RenderMode(255), wantMode: "static", wantStatic: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := RenderNodeSSR(context.Background(), Render(tc.mode, "comp", func(context.Context) h.Node {
				return h.T("ok")
			}), nil, nil, nil)
			wantModeAttr := `data-fw-mode="` + tc.wantMode + `"`
			if !strings.Contains(out, wantModeAttr) {
				t.Errorf("got HTML %q, want substring %q", out, wantModeAttr)
			}
			gotStatic := strings.Contains(out, `data-fw-static="1"`)
			if gotStatic != tc.wantStatic {
				t.Errorf("data-fw-static present = %v, want %v (HTML: %q)", gotStatic, tc.wantStatic, out)
			}
		})
	}
}
