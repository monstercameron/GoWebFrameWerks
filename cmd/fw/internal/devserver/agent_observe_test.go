package devserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

func TestAgentHubObserveRPCRoundTripAndError(t *testing.T) {
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	conn, br := dialAgentWS(t, ts.Listener.Addr().String(), srv.BrowserSessionToken(), "tab-obs")
	defer conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for len(srv.Hub().Sessions()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for WS session registration")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Mock browser responder echoing correlated rpc:response frames.
	stopCh := make(chan struct{})
	defer close(stopCh)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			op, data, err := readWSFrame(br)
			if err != nil || op != 0x1 {
				return
			}
			var req struct {
				Type   string          `json:"type"`
				ID     string          `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil || req.Type != "rpc:request" {
				continue
			}
			var resp map[string]any
			switch req.Method {
			case "inspect":
				resp = map[string]any{
					"type": "rpc:response", "id": req.ID, "ok": true,
					"result": map[string]any{
						"route":      "/items",
						"ownerCount": 3,
						"signals":    []map[string]any{{"key": "count", "typeTag": "int", "value": 7}},
						"scaleProfile": map[string]any{
							"listCopies": []map[string]any{{"key": "items", "copies": 2, "totalRows": 20, "maxRows": 10}},
							"recomputes": []map[string]any{{"name": "calc", "runs": 3, "totalMs": 4.2, "maxMs": 2.1}},
						},
					},
				}
			case "snapshot":
				resp = map[string]any{
					"type": "rpc:response", "id": req.ID, "ok": true,
					"result": map[string]any{
						"route":    "/items",
						"refCount": 1,
						"nodes":    []map[string]any{{"ref": "e1", "role": "button", "tag": "button", "name": "Add"}},
					},
				}
			case "why":
				var p struct {
					Ref      string `json:"ref"`
					Selector string `json:"selector"`
				}
				_ = json.Unmarshal(req.Params, &p)
				if p.Selector == "#missing" {
					resp = map[string]any{"type": "rpc:response", "id": req.ID, "ok": false, "error": "boom"}
				} else {
					resp = map[string]any{
						"type": "rpc:response", "id": req.ID, "ok": true,
						"result": map[string]any{
							"target":      p.Selector,
							"found":       true,
							"explanation": "Owned by App (#1)",
						},
					}
				}
			case "drive":
				resp = map[string]any{
					"type": "rpc:response", "id": req.ID, "ok": true,
					"result": map[string]any{
						"passed":     true,
						"durationMs": 12,
						"route":      "/items",
						"steps":      []map[string]any{{"index": 0, "type": "click", "target": "ref:e1", "passed": true, "durationMs": 12}},
					},
				}
			case "profile":
				resp = map[string]any{
					"type": "rpc:response", "id": req.ID, "ok": true,
					"result": map[string]any{
						"route":         "/items",
						"topWatchers":   []map[string]any{{"name": "calc", "runs": 3, "totalMs": 4.2, "maxMs": 2.1}},
						"topListCopies": []map[string]any{{"key": "items", "copies": 2, "totalRows": 20, "maxRows": 10, "hint": "memoize"}},
						"summary":       "Scale Profile @ /items",
					},
				}
			}
			b, _ := json.Marshal(resp)
			_ = writeMaskedClientFrame(conn, 0x1, b)
		}
	}()

	hub := srv.Hub()
	ctx := context.Background()

	insp, err := hub.Inspect(ctx, "tab-obs")
	if err != nil || insp.Route != "/items" || insp.OwnerCount != 3 || insp.SessionID != "tab-obs" {
		t.Fatalf("Inspect = %+v, err=%v", insp, err)
	}
	snap, err := hub.Snapshot(ctx, "tab-obs", false)
	if err != nil || snap.RefCount != 1 || len(snap.Nodes) != 1 || snap.Nodes[0].Ref != "e1" {
		t.Fatalf("Snapshot = %+v, err=%v", snap, err)
	}
	why, err := hub.Why(ctx, "tab-obs", "ref:e1")
	if err != nil || !why.Found || why.Explanation == "" {
		t.Fatalf("Why = %+v, err=%v", why, err)
	}
	if _, err := hub.Why(ctx, "tab-obs", "#missing"); err == nil || err.Error() != "boom" {
		t.Fatalf("Why error = %v, want boom", err)
	}
	drv, err := hub.Drive(ctx, "tab-obs", []mcpserver.DriveAction{{Type: "click", Ref: "e1"}})
	if err != nil || !drv.Passed || len(drv.Steps) != 1 {
		t.Fatalf("Drive = %+v, err=%v", drv, err)
	}
	prof, err := hub.Profile(ctx, "tab-obs", mcpserver.ProfileRequest{Reset: true, TopN: 5})
	if err != nil || len(prof.TopWatchers) != 1 || len(prof.TopListCopies) != 1 || prof.Summary == "" {
		t.Fatalf("Profile = %+v, err=%v", prof, err)
	}
}

func writeMaskedClientFrame(conn interface{ Write([]byte) (int, error) }, opcode byte, payload []byte) error {
	var hdr []byte
	hdr = append(hdr, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 65535:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127, byte(n>>56), byte(n>>48), byte(n>>40), byte(n>>32), byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	mask := [4]byte{1, 2, 3, 4}
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, n)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	if _, err := conn.Write(hdr); err != nil {
		return err
	}
	_, err := conn.Write(masked)
	return err
}

func TestAgentObserveClientJSBehaviorInNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available in PATH")
	}

	dir := t.TempDir()
	clientPath := filepath.Join(dir, "client.js")
	if err := os.WriteFile(clientPath, []byte(ClientJS), 0o644); err != nil {
		t.Fatal(err)
	}

	harness := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const clientCode = fs.readFileSync(process.argv[2], "utf8");

const storageMap = new Map();
const sentFrames = [];
const wsListeners = {};
let clicked = 0;
let resetCalled = 0;
const dispatchedEvents = [];

function makeEl(tag, attrs, text, children) {
  const el = {
    tagName: tag.toUpperCase(),
    id: (attrs && attrs.id) || "",
    type: (attrs && attrs.type) || "",
    value: (attrs && attrs.value) || "",
    disabled: Boolean(attrs && attrs.disabled),
    checked: attrs && typeof attrs.checked === "boolean" ? attrs.checked : undefined,
    hidden: false,
    isConnected: true,
    textContent: text || "",
    children: children || [],
    childNodes: text ? [{ nodeType: 3, textContent: text }] : [],
    getAttribute(k) { return attrs && Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null; },
    focus() {},
    click() { clicked++; },
    dispatchEvent(ev) { dispatchedEvents.push(ev.type); },
    scrollIntoView() {}
  };
  return el;
}

const searchInput = makeEl("input", { id: "search", type: "text", placeholder: "Search items" }, "", []);
const saveBtn = makeEl("button", { id: "save" }, "Save Changes", []);
const statusDiv = makeEl("div", { id: "status", role: "status" }, "Ready", []);
const bodyEl = makeEl("body", {}, "", [searchInput, saveBtn, statusDiv]);

const doc = {
  readyState: "complete",
  body: bodyEl,
  documentElement: {},
  head: { appendChild() {} },
  activeElement: searchInput,
  querySelector(sel) {
    if (sel === 'meta[name="fw-dev-session"]') return { getAttribute: () => "tok-123" };
    if (sel === 'meta[name="fw-dev-state-snapshot"]') return { getAttribute: () => "1" };
    if (sel === "#save") return saveBtn;
    if (sel === "#status") return statusDiv;
    if (sel === "#search") return searchInput;
    return null;
  },
  getElementById(id) {
    if (id === "search") return searchInput;
    if (id === "save") return saveBtn;
    if (id === "status") return statusDiv;
    return null;
  },
  getElementsByName() { return []; },
  createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; },
  addEventListener() {}
};

const sandbox = {
  console,
  setTimeout,
  clearTimeout,
  requestAnimationFrame(fn) { setTimeout(fn, 0); },
  Event: function(type, opts) { this.type = type; this.opts = opts; },
  KeyboardEvent: function(type, opts) { this.type = type; this.key = opts && opts.key; },
  crypto: { randomUUID: () => "uuid-obs" },
  sessionStorage: {
    getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; },
    setItem(k, v) { storageMap.set(k, String(v)); },
    removeItem(k) { storageMap.delete(k); }
  },
  document: doc,
  location: {
    protocol: "http:",
    host: "127.0.0.1:3000",
    href: "http://127.0.0.1:3000/items?sort=asc#top",
    pathname: "/items",
    search: "?sort=asc",
    hash: "#top",
    reload() {},
    assign() {}
  },
  EventSource: function() { return { addEventListener() {} }; },
  WebSocket: Object.assign(function() {
    return {
      readyState: 1,
      send(raw) { sentFrames.push(JSON.parse(raw)); },
      close() {},
      addEventListener(name, fn) { wsListeners[name] = fn; }
    };
  }, { OPEN: 1 }),
  __FW_CHECK_INVARIANTS__() { return { ok: true, checked: 3 }; },
  __FW_DEVTOOLS__: {
    owners() { return 5; },
    signals() { return [{ __fwType: "fw.signal", key: "query", typeTag: "string", value: "abc" }]; },
    scaleProfile() {
      return {
        listCopies: [
          { key: "small", copies: 2, totalRows: 10, maxRows: 5 },
          { key: "items", copies: 10, totalRows: 1500, maxRows: 150 }
        ],
        recomputes: [
          { name: "fast", runs: 5, totalMs: 2.0, maxMs: 0.5 },
          { name: "slow", runs: 2, totalMs: 25.0, maxMs: 14.5 }
        ]
      };
    },
    resetScaleProfile() { resetCalled++; },
    memory() { return { heapAllocBytes: 2048, heapSysBytes: 4096, heapObjects: 10, wasmLinearBytes: 65536, numGC: 1, lastGCPauseUs: 20, goroutines: 2 }; },
    inspect(el) {
      if (el === saveBtn) return { id: 9, name: "SavePanel", parentId: 1, bindCount: 2, signals: ["query"] };
      return null;
    },
    causalTrace() {
      return [
        { kind: "signal.set", target: "query", detail: "'' -> 'abc'" },
        { kind: "dom.update", target: "#save", detail: "text updated" }
      ];
    },
    lastError() { return null; }
  }
};
sandbox.window = sandbox;
sandbox.self = sandbox;

vm.runInNewContext(clientCode, sandbox);

async function sendRPC(id, method, params) {
  const before = sentFrames.length;
  wsListeners.message({ data: JSON.stringify({ type: "rpc:request", id, method, params }) });
  for (let i = 0; i < 40; i++) {
    await new Promise((r) => setTimeout(r, 5));
    if (sentFrames.length > before) {
      return sentFrames[sentFrames.length - 1];
    }
  }
  throw new Error("timed out waiting for RPC response to " + method);
}

(async () => {
  const insp = await sendRPC("r1", "inspect", {});
  assert.strictEqual(insp.ok, true);
  assert.strictEqual(insp.result.route, "/items?sort=asc#top");
  assert.strictEqual(insp.result.ownerCount, 5);
  assert.deepStrictEqual(insp.result.invariants, { ok: true, checked: 3 });

  const snap = await sendRPC("r2", "snapshot", {});
  assert.strictEqual(snap.ok, true);
  assert.ok(snap.result.refCount >= 2);
  assert.ok(sandbox.__FW_REFS__ && typeof sandbox.__FW_REFS__.get === "function" && sandbox.__FW_REFS__.size >= 2);
  const saveRef = snap.result.nodes.find((n) => n.name === "Save Changes").ref;
  const searchRef = snap.result.nodes.find((n) => n.name === "Search items").ref;
  assert.ok(saveRef && searchRef);

  const why = await sendRPC("r3", "why", { ref: saveRef });
  assert.strictEqual(why.ok, true);
  assert.strictEqual(why.result.found, true);
  assert.strictEqual(why.result.owner.name, "SavePanel");
  assert.ok(why.result.explanation.includes("SavePanel"));
  assert.ok(why.result.explanation.includes("signal.set"));

  const drv = await sendRPC("r4", "drive", {
    actions: [
      { type: "type", ref: searchRef, text: "widget" },
      { type: "click", ref: saveRef },
      { type: "key", ref: searchRef, key: "Enter" },
      { type: "assertText", selector: "#status", text: "Ready" },
      { type: "assertVisible", ref: saveRef },
      { type: "assertNoErrors" }
    ]
  });
  assert.strictEqual(drv.ok, true);
  assert.strictEqual(drv.result.passed, true);
  assert.strictEqual(clicked, 1);
  assert.strictEqual(searchInput.value, "widget");
  assert.ok(dispatchedEvents.includes("input"));
  assert.ok(dispatchedEvents.includes("keydown"));

  const prof = await sendRPC("r5", "profile", { reset: true, topN: 1 });
  assert.strictEqual(prof.ok, true);
  assert.strictEqual(resetCalled, 1);
  assert.strictEqual(prof.result.topWatchers[0].name, "slow");
  assert.strictEqual(prof.result.topListCopies[0].key, "items");
  assert.ok(prof.result.topListCopies[0].hint.length > 0);
  assert.ok(prof.result.summary.includes("slow"));
  assert.ok(prof.result.summary.includes("items"));
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(nodeBin, harnessPath, clientPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node observe ClientJS harness failed: %v\noutput:\n%s", err, string(out))
	}
}
