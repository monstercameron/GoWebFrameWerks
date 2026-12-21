package devserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestComponentRPCsInNode runs the real ClientJS against a fake DOM and a fake
// __FW_DEVTOOLS__ registry. It pins the RPC contract (tree shape, filters, name
// matching tiers, ambiguity, redaction, highlight overlay); the real-browser
// behaviour is exercised by the component proof in the commit message.
func TestComponentRPCsInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}
	if strings.Contains(componentRPCJS, "`") {
		t.Fatalf("componentRPCJS contains a backtick, which would end the Go string it is spliced into")
	}

	dir := t.TempDir()
	clientPath := filepath.Join(dir, "client.js")
	if err := os.WriteFile(clientPath, []byte(ClientJS), 0o644); err != nil {
		t.Fatal(err)
	}
	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(componentHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, clientPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node component ClientJS harness failed: %v\noutput:\n%s", err, string(out))
	}
}

const componentHarness = `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const clientCode = fs.readFileSync(process.argv[2], "utf8");
const sentFrames = [];
const wsListeners = {};

// ---- fake DOM -------------------------------------------------------------
function makeEl(tag, attrs, rect, kids) {
  const a = Object.assign({}, attrs || {});
  const el = {
    tagName: tag.toUpperCase(),
    nodeType: 1,
    parentNode: null,
    children: kids || [],
    textContent: "",
    style: { props: {}, setProperty(k, v) { this.props[k] = v; } },
    get attributes() { return Object.keys(a).map((k) => ({ name: k, value: a[k] })); },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(a, k) ? a[k] : null; },
    setAttribute(k, v) { a[k] = String(v); },
    getBoundingClientRect() { return rect || { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    scrollIntoView() { scrolled.push(el); },
    cloneNode() { return makeEl(tag, a, rect, (kids || []).map((k) => k.cloneNode())); },
    querySelectorAll(sel) {
      if (sel !== "*") return [];
      const out = [];
      (function walk(list) { list.forEach((k) => { out.push(k); walk(k.children || []); }); })(kids || []);
      return out;
    },
    closest(sel) {
      for (let cur = el; cur; cur = cur.parentNode) {
        if (sel === "[data-fw-owner]" && cur.getAttribute("data-fw-owner") !== null) return cur;
      }
      return null;
    },
    get childNodes() {
      return (el.textContent ? [{ nodeType: 3, textContent: el.textContent }] : []).concat(kids || []);
    }
  };
  (kids || []).forEach((k) => { k.parentNode = el; });
  return el;
}
const scrolled = [];
function rect(l, t, w, h) { return { left: l, top: t, right: l + w, bottom: t + h, width: w, height: h }; }

const secret = makeEl("input", { type: "hidden", name: "csrf", value: "s3cr3t", "data-token": "abc" }, rect(0, 0, 0, 0));
const row42 = makeEl("li", { "data-id": "42", "data-fw-owner": "11" }, rect(8, 40, 300, 20), [secret]);
row42.textContent = "item 42";
const row7 = makeEl("li", { "data-id": "7", "data-fw-owner": "12" }, rect(8, 60, 300, 20));
const home = makeEl("main", { "data-fw-owner": "10" }, rect(0, 0, 400, 200), []);
const body = makeEl("body", {}, rect(0, 0, 400, 200), [home]);
const tagged = [home, row42, row7];
secret.parentNode = row42;

const doc = {
  readyState: "complete",
  body,
  documentElement: {},
  head: { appendChild() {} },
  querySelector(sel) {
    if (sel === 'meta[name="fw-dev-session"]') return { getAttribute: () => "tok-123" };
    if (sel === 'meta[name="fw-dev-state-snapshot"]') return { getAttribute: () => "1" };
    if (sel === "#row42") return row42;
    return null;
  },
  querySelectorAll(sel) {
    if (sel === "[data-fw-owner]") return tagged.slice();
    const m = /^\[data-fw-owner="(\d+)"\]$/.exec(sel);
    if (m) return tagged.filter((e) => e.getAttribute("data-fw-owner") === m[1]);
    if (sel === "[data-fw-component-highlight]") return overlays.slice();
    return [];
  },
  getElementById() { return null; },
  getElementsByName() { return []; },
  createElement(tag) {
    const e = makeEl(tag, {}, null);
    return e;
  },
  addEventListener() {}
};
const overlays = [];
body.appendChild = function(e) { e.parentNode = body; overlays.push(e); };
body.removeChild = function(e) { const i = overlays.indexOf(e); if (i >= 0) overlays.splice(i, 1); };
overlays.forEach = overlays.forEach.bind(overlays);

// ---- fake component registry ---------------------------------------------
const comps = [
  { ownerId: 10, parentId: 0, name: "ui.HomePage", kind: "page", file: "ui/app.go", line: 22, route: "/{$}", childCount: 4 },
  { ownerId: 11, parentId: 10, name: "CartRow", kind: "for-row", file: "ui/app.go", line: 63, key: "42", hasKey: true, childCount: 0 },
  { ownerId: 12, parentId: 10, name: "CartRow", kind: "for-row", file: "ui/app.go", line: 63, key: "7", hasKey: true, childCount: 0 },
  { ownerId: 13, parentId: 10, name: "ui.HomePage.func5", kind: "if", file: "ui/app.go", line: 40, childCount: 0 },
  { ownerId: 14, parentId: 10, name: "Totals", kind: "if", file: "ui/app.go", line: 46, childCount: 0 }
];
const details = {
  11: Object.assign({}, comps[1], {
    nowMs: 1000,
    reads: [{ key: "cart.selected", ref: "signal@0x1", kind: "signal", value: 0, hasValue: true }],
    effects: [{ name: "comp#3", kind: "effect", runs: 3, lastRunMs: 900, lastDurationMs: 0.5 }]
  })
};

const sandbox = {
  console, setTimeout, clearTimeout,
  requestAnimationFrame(fn) { setTimeout(fn, 0); },
  Event: function(type) { this.type = type; },
  KeyboardEvent: function(type) { this.type = type; },
  crypto: { randomUUID: () => "uuid-comp" },
  sessionStorage: { getItem() { return null; }, setItem() {}, removeItem() {} },
  document: doc,
  location: { protocol: "http:", host: "127.0.0.1:3000", href: "http://127.0.0.1:3000/", pathname: "/", search: "", hash: "", reload() {}, assign() {} },
  EventSource: function() { return { addEventListener() {} }; },
  WebSocket: Object.assign(function() {
    return { readyState: 1, send(raw) { sentFrames.push(JSON.parse(raw)); }, close() {}, addEventListener(name, fn) { wsListeners[name] = fn; } };
  }, { OPEN: 1 }),
  innerWidth: 970, innerHeight: 705, scrollX: 0, scrollY: 0,
  __FW_DEVTOOLS__: {
    components() { return comps.map((c) => Object.assign({}, c)); },
    component(id) { return details[id] || null; },
    causalTrace() {
      return [
        { kind: "signal.set", target: "cart.selected", detail: "0 -> 42" },
        { kind: "signal.set", target: "other", detail: "1 -> 2" }
      ];
    }
  }
};
sandbox.window = sandbox;
sandbox.self = sandbox;
vm.runInNewContext(clientCode, sandbox);

async function rpc(id, method, params) {
  const before = sentFrames.length;
  wsListeners.message({ data: JSON.stringify({ type: "rpc:request", id, method, params }) });
  for (let i = 0; i < 60; i++) {
    await new Promise((r) => setTimeout(r, 5));
    if (sentFrames.length > before) return sentFrames[sentFrames.length - 1];
  }
  throw new Error("timed out waiting for RPC response to " + method);
}

(async () => {
  // Tree: nesting, source, key, element counts.
  const tree = await rpc("t1", "componentTree", {});
  assert.strictEqual(tree.ok, true, JSON.stringify(tree));
  assert.strictEqual(tree.result.total, 5);
  assert.strictEqual(tree.result.components.length, 1);
  const homeNode = tree.result.components[0];
  assert.strictEqual(homeNode.name, "ui.HomePage");
  assert.strictEqual(homeNode.source, "ui/app.go:22");
  assert.strictEqual(homeNode.route, "/{$}");
  assert.strictEqual(homeNode.elements, 1);
  assert.deepStrictEqual(homeNode.children.map((c) => c.key), ["42", "7", undefined, undefined]);
  assert.strictEqual(homeNode.children[0].elements, 1);
  assert.strictEqual(homeNode.children[2].elements, 0);

  // Filter by name glob and key keeps the ancestor path with match=false.
  const filtered = await rpc("t2", "componentTree", { filter: { name: "cart*", key: 7 } });
  assert.strictEqual(filtered.result.matched, 1);
  assert.strictEqual(filtered.result.components[0].match, false);
  assert.strictEqual(filtered.result.components[0].children.length, 1);
  assert.strictEqual(filtered.result.components[0].children[0].ownerId, 12);
  assert.strictEqual(filtered.result.components[0].children[0].match, true);

  // Filter by route and kind.
  const byRoute = await rpc("t3", "componentTree", { filter: { route: "/{$}", kind: "if" } });
  assert.deepStrictEqual(byRoute.result.components[0].children.map((c) => c.ownerId), [13, 14]);
  const limited = await rpc("t4", "componentTree", { filter: { limit: 2 } });
  assert.strictEqual(limited.result.truncated, true);

  // Detail by name+key: reads, effects with age, redacted html, box, causal.
  const det = await rpc("c1", "component", { name: "CartRow", key: "42" });
  assert.strictEqual(det.ok, true, JSON.stringify(det));
  const d = det.result;
  assert.strictEqual(d.found, true);
  assert.strictEqual(d.ownerId, 11);
  assert.strictEqual(d.parentId, 10);
  assert.strictEqual(d.key, "42");
  assert.strictEqual(d.source.text, "ui/app.go:63");
  assert.strictEqual(d.reads[0].key, "cart.selected");
  assert.strictEqual(d.effects[0].runs, 3);
  assert.strictEqual(d.effects[0].lastRunAgoMs, 100);
  assert.strictEqual(d.rootElements, 1);
  assert.ok(d.html.includes('data-fw-owner="11"'), d.html);
  assert.ok(d.html.includes(">item 42<"), "text children are kept: " + d.html);
  assert.ok(d.html.startsWith("<li ") && d.html.endsWith("</li>"), d.html);
  assert.ok(!d.html.includes("s3cr3t") && !d.html.includes('"abc"'), "sensitive values must be redacted: " + d.html);
  assert.ok(d.html.includes("[redacted]"));
  assert.ok(d.redactions >= 2, "redactions = " + d.redactions);
  assert.strictEqual(d.boundingBox.x, 8);
  assert.strictEqual(d.boundingBox.width, 300);
  assert.strictEqual(d.boundingBox.inViewport, true);
  assert.deepStrictEqual(d.causal.map((c) => c.target), ["cart.selected"]);
  assert.strictEqual(d.unavailable.screenshot, "requires managed session");
  assert.strictEqual(d.unavailable.accessibility, "requires managed session");

  // Name tiers: exact beats suffix beats closure; the last two are not ambiguous with it.
  const page = await rpc("c2", "component", { name: "HomePage" });
  assert.strictEqual(page.result.ownerId, 10, JSON.stringify(page.result));

  // Ambiguity and misses report candidates / an error, not a guess.
  const amb = await rpc("c3", "component", { name: "CartRow" });
  assert.strictEqual(amb.result.found, false);
  assert.strictEqual(amb.result.candidates.length, 2);
  const miss = await rpc("c4", "component", { name: "Nope" });
  assert.strictEqual(miss.result.found, false);
  assert.ok(miss.result.error.includes("Nope"));
  const gone = await rpc("c5", "component", { ownerId: 999 });
  assert.strictEqual(gone.result.found, false);

  // Selector resolves through the nearest data-fw-owner ancestor.
  const bySel = await rpc("c6", "component", { selector: "#row42" });
  assert.strictEqual(bySel.result.ownerId, 11);

  // Highlight draws boxes with CSSOM styles only, then clears.
  const hl = await rpc("h1", "highlight", { name: "CartRow", key: "42", durationMs: 0 });
  assert.strictEqual(hl.result.highlighted, true, JSON.stringify(hl.result));
  assert.strictEqual(hl.result.rects.length, 1);
  assert.strictEqual(overlays.length, 2, "one outline and one label");
  assert.strictEqual(scrolled[0], row42);
  assert.strictEqual(overlays[0].style.props.position, "fixed");
  assert.strictEqual(overlays[0].style.props["pointer-events"], "none");
  assert.ok(overlays[1].textContent.includes("CartRow"));
  assert.strictEqual(overlays[0].getAttribute("style"), null, "no inline style attribute under a strict CSP");
  const hl2 = await rpc("h2", "highlight", { ownerId: 12, durationMs: 0, label: "mine", scroll: false });
  assert.strictEqual(hl2.result.highlighted, true);
  assert.strictEqual(overlays.length, 2, "a new highlight replaces the old one");
  assert.strictEqual(overlays[1].textContent, "mine");
  assert.strictEqual(scrolled.length, 1, "scroll:false must not scroll");
  const clr = await rpc("h3", "highlight", { clear: true });
  assert.strictEqual(clr.result.cleared, true);
  assert.strictEqual(overlays.length, 0);
  const noEl = await rpc("h4", "highlight", { ownerId: 13 });
  assert.strictEqual(noEl.result.highlighted, false);
  assert.ok(noEl.result.error.includes("no tagged root"));

  // Without the registry (not a fwdev build) the error names the fix.
  sandbox.__FW_DEVTOOLS__ = {};
  const none = await rpc("e1", "componentTree", {});
  assert.strictEqual(none.ok, false);
  assert.ok(JSON.stringify(none).includes("-tags fwdev"));
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

func TestAgentHubComponentRPCRoundTrip(t *testing.T) {
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	conn, br := dialAgentWS(t, ts.Listener.Addr().String(), srv.BrowserSessionToken(), "tab-comp")
	defer conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for len(srv.Hub().Sessions()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for WS session registration")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// The fake browser records the params it was sent so the test can check the
	// hub forwards the selectors and filters under the names ClientJS reads.
	gotParams := make(chan map[string]any, 8)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			op, data, err := readWSFrame(br)
			if err != nil || op != 0x1 {
				return
			}
			var req struct {
				Type   string         `json:"type"`
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil || req.Type != "rpc:request" {
				continue
			}
			gotParams <- req.Params
			var result map[string]any
			switch req.Method {
			case "componentTree":
				result = map[string]any{"route": "/", "total": 1, "matched": 1, "components": []map[string]any{
					{"ownerId": 10, "name": "ui.HomePage", "kind": "page", "source": "ui/app.go:22", "elements": 1},
				}}
			case "component":
				result = map[string]any{"found": true, "ownerId": 11, "name": "CartRow", "kind": "for-row", "key": "42",
					"source": map[string]any{"file": "ui/app.go", "line": 63}, "rootElements": 1, "html": "<li></li>",
					"unavailable": map[string]any{"screenshot": "requires managed session"}}
			case "highlight":
				result = map[string]any{"highlighted": true, "ownerId": 11, "name": "CartRow", "rootElements": 1}
			default:
				continue
			}
			b, _ := json.Marshal(map[string]any{"type": "rpc:response", "id": req.ID, "ok": true, "result": result})
			_ = writeMaskedClientFrame(conn, 0x1, b)
		}
	}()

	var hub mcpserver.AgentComponentHub = srv.Hub()
	ctx := context.Background()

	tree, err := hub.ComponentTree(ctx, "tab-comp", mcpserver.ComponentFilter{Name: "Cart*", Key: "42", Limit: 5})
	if err != nil || tree.SessionID != "tab-comp" || len(tree.Components) != 1 || tree.Components[0].Source != "ui/app.go:22" {
		t.Fatalf("ComponentTree = %+v, err=%v", tree, err)
	}
	p := <-gotParams
	filter, _ := p["filter"].(map[string]any)
	if filter["name"] != "Cart*" || filter["key"] != "42" || filter["limit"] != float64(5) {
		t.Errorf("componentTree params = %+v, want the filter forwarded", p)
	}

	det, err := hub.Component(ctx, "tab-comp", mcpserver.ComponentRef{Name: "CartRow", Key: "42", MaxHTMLBytes: 300})
	if err != nil || !det.Found || det.OwnerID != 11 || det.Key == nil || *det.Key != "42" || det.Unavailable["screenshot"] == "" {
		t.Fatalf("Component = %+v, err=%v", det, err)
	}
	p = <-gotParams
	if p["name"] != "CartRow" || p["key"] != "42" || p["maxHtmlBytes"] != float64(300) {
		t.Errorf("component params = %+v, want name, key and maxHtmlBytes", p)
	}

	dur := 0
	res, err := hub.Highlight(ctx, "tab-comp", mcpserver.HighlightRequest{ComponentRef: mcpserver.ComponentRef{OwnerID: 11}, DurationMs: &dur, Label: "x"})
	if err != nil || !res.Highlighted || res.OwnerID != 11 {
		t.Fatalf("Highlight = %+v, err=%v", res, err)
	}
	p = <-gotParams
	if p["ownerId"] != float64(11) || p["durationMs"] != float64(0) || p["label"] != "x" {
		t.Errorf("highlight params = %+v, want ownerId, durationMs 0 and label", p)
	}
}
