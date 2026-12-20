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

func TestAgentHubDebugRPCRoundTrip(t *testing.T) {
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	conn, br := dialAgentWS(t, ts.Listener.Addr().String(), srv.BrowserSessionToken(), "tab-dbg")
	defer conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for len(srv.Hub().Sessions()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for WS session registration")
		}
		time.Sleep(5 * time.Millisecond)
	}

	gotParams := make(chan map[string]any, 8)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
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
			req.Params["method"] = req.Method
			gotParams <- req.Params
			resp := map[string]any{"type": "rpc:response", "id": req.ID, "ok": true}
			switch req.Method {
			case "breaks":
				resp["result"] = map[string]any{
					"route": "/",
					"breaks": []map[string]any{{
						"seq": 3, "label": "cart.add", "atMs": 12.5, "mode": "record", "hit": 3,
						"fields":     []map[string]any{{"key": "qty", "kind": "int", "value": "2"}},
						"stack":      []map[string]any{{"function": "main.add", "file": "/src/main.go", "line": 42}},
						"ownerChain": []map[string]any{{"id": 2, "label": "child"}, {"id": 1, "label": "root"}},
						"causal":     []map[string]any{{"kind": "signal.set", "target": "cart.count", "detail": "1 -> 2"}},
					}},
					"breakPoints": []map[string]any{{"label": "cart.add", "mode": "record", "hits": 3, "recorded": 3}},
				}
			case "breakConfig":
				if req.Params["label"] == "bad" {
					resp = map[string]any{"type": "rpc:response", "id": req.ID, "ok": false, "error": "[FW-DEVTOOLS-BREAK-CONDITION] condition has no value after =="}
					break
				}
				resp["result"] = map[string]any{
					"breakPoint":  map[string]any{"label": req.Params["label"], "mode": req.Params["mode"], "hits": 0, "recorded": 0},
					"breakPoints": []map[string]any{},
				}
			case "probes":
				resp["result"] = map[string]any{
					"patterns": []string{"cart.*"},
					"records":  []map[string]any{{"seq": 5, "label": "cart.add", "atMs": 1.5, "fields": []map[string]any{{"key": "qty", "kind": "int", "value": "1"}}}},
					"lastSeq":  5,
				}
			case "stack":
				resp["result"] = map[string]any{
					"text":       "goroutine 1 [running]:\nmain.main()\n\t/src/main.go:5 +0x1\n",
					"goroutines": []map[string]any{{"id": 1, "state": "running", "frames": []map[string]any{{"function": "main.main", "file": "/src/main.go", "line": 5}}}},
				}
			}
			b, _ := json.Marshal(resp)
			_ = writeMaskedClientFrame(conn, 0x1, b)
		}
	}()

	hub := srv.Hub()
	ctx := context.Background()

	br1, err := hub.Breaks(ctx, "tab-dbg", mcpserver.BreaksRequest{Label: "cart.add", Since: 1, Limit: 5})
	if err != nil || br1.SessionID != "tab-dbg" || len(br1.Breaks) != 1 {
		t.Fatalf("Breaks = %+v, err=%v", br1, err)
	}
	b := br1.Breaks[0]
	if b.Label != "cart.add" || b.Fields[0].Value != "2" || b.Stack[0].Line != 42 || len(b.OwnerChain) != 2 || b.Causal[0].Target != "cart.count" {
		t.Errorf("snapshot decoded as %+v, want label, field, stack line, owner chain and causal event", b)
	}
	if p := <-gotParams; p["method"] != "breaks" || p["label"] != "cart.add" || p["since"] != float64(1) || p["limit"] != float64(5) {
		t.Errorf("breaks params = %v, want label, since and limit forwarded", p)
	}

	cfgRes, err := hub.ConfigureBreak(ctx, "tab-dbg", mcpserver.BreakConfigRequest{Label: "cart.add", Mode: "pause", Condition: "qty > 1", HitLimit: 2})
	if err != nil || cfgRes.BreakPoint.Mode != "pause" || cfgRes.BreakPoints == nil {
		t.Fatalf("ConfigureBreak = %+v, err=%v", cfgRes, err)
	}
	if p := <-gotParams; p["method"] != "breakConfig" || p["condition"] != "qty > 1" || p["hitLimit"] != float64(2) {
		t.Errorf("breakConfig params = %v, want condition and hitLimit forwarded", p)
	}
	if _, err := hub.ConfigureBreak(ctx, "tab-dbg", mcpserver.BreakConfigRequest{Label: "bad", Mode: "off"}); err == nil || !strings.HasPrefix(err.Error(), "[FW-DEVTOOLS-BREAK-CONDITION] ") || !strings.Contains(err.Error(), "condition has no value") {
		t.Errorf("ConfigureBreak bad error = %v, want the browser's message", err)
	}
	<-gotParams

	pr, err := hub.Probes(ctx, "tab-dbg", mcpserver.ProbesRequest{Enable: []string{"cart.*"}, Since: 2})
	if err != nil || pr.LastSeq != 5 || len(pr.Records) != 1 || pr.Patterns[0] != "cart.*" {
		t.Fatalf("Probes = %+v, err=%v", pr, err)
	}
	if p := <-gotParams; p["method"] != "probes" || p["since"] != float64(2) {
		t.Errorf("probes params = %v, want since forwarded", p)
	} else if en, _ := p["enable"].([]any); len(en) != 1 || en[0] != "cart.*" {
		t.Errorf("probes enable = %v, want [cart.*]", p["enable"])
	}

	st, err := hub.Stack(ctx, "tab-dbg")
	if err != nil || len(st.Goroutines) != 1 || st.Goroutines[0].Frames[0].Function != "main.main" || !strings.Contains(st.Text, "goroutine 1") {
		t.Fatalf("Stack = %+v, err=%v", st, err)
	}
}

func TestDebugClientJSBehaviorInNode(t *testing.T) {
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
const same = (got, want) => assert.strictEqual(JSON.stringify(got), JSON.stringify(want));
const storageMap = new Map();
const sentFrames = [];
const wsListeners = {};
let patterns = [];
let configured = null;
const records = [
  { seq: 1, label: "cart.add", atMs: 1, fields: [] },
  { seq: 2, label: "cart.remove", atMs: 2, fields: [] },
  { seq: 3, label: "cart.add", atMs: 3, fields: [] }
];
const breaks = [
  { seq: 1, label: "a", fields: [] },
  { seq: 2, label: "b", fields: [] },
  { seq: 3, label: "a", fields: [] }
];
const doc = {
  readyState: "complete", body: { children: [], tagName: "BODY" }, documentElement: {}, head: { appendChild() {} },
  querySelector(sel) {
    if (sel === 'meta[name="fw-dev-session"]') return { getAttribute: () => "tok-123" };
    if (sel === 'meta[name="fw-dev-state-snapshot"]') return { getAttribute: () => "1" };
    return null;
  },
  getElementById() { return null; }, getElementsByName() { return []; },
  createElement() { return { setAttribute() {}, appendChild() {}, addEventListener() {} }; },
  addEventListener() {}
};
const sandbox = {
  console, setTimeout, clearTimeout,
  requestAnimationFrame(fn) { setTimeout(fn, 0); },
  crypto: { randomUUID: () => "uuid-dbg" },
  sessionStorage: { getItem(k) { return storageMap.has(k) ? storageMap.get(k) : null; }, setItem(k, v) { storageMap.set(k, String(v)); }, removeItem(k) { storageMap.delete(k); } },
  document: doc,
  location: { protocol: "http:", host: "127.0.0.1:3000", href: "http://127.0.0.1:3000/", pathname: "/", search: "", hash: "", reload() {}, assign() {} },
  EventSource: function() { return { addEventListener() {} }; },
  WebSocket: Object.assign(function() { return { readyState: 1, send(raw) { sentFrames.push(JSON.parse(raw)); }, close() {}, addEventListener(n, fn) { wsListeners[n] = fn; } }; }, { OPEN: 1 }),
  __FW_DEVTOOLS__: {
    breaks() { return breaks; },
    breakPoints() { return [{ label: "a", mode: "record", hits: 3, recorded: 3 }]; },
    configureBreak(cfg) {
      configured = cfg;
      if (cfg.condition === "bad") return { ok: false, error: "[FW-DEVTOOLS-BREAK-CONDITION] condition needs one of ==" };
      return { ok: true, breakPoint: { label: cfg.label, mode: cfg.mode } };
    },
    probes: {
      enable(p) { patterns.push(p); return patterns; },
      disable(p) { patterns = p ? patterns.filter((x) => x !== p) : []; return patterns; },
      patterns() { return patterns; },
      read(label, since) {
        return records.filter((r) => r.seq > since && (!label || r.label === label));
      },
      reset() { records.length = 0; }
    },
    stack() { return { text: "goroutine 1 [running]:\n", goroutines: [{ id: 1, state: "running" }], truncated: false }; }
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
    if (sentFrames.length > before) return sentFrames[sentFrames.length - 1];
  }
  throw new Error("timed out waiting for RPC response to " + method);
}

(async () => {
  assert.strictEqual(typeof sandbox.__FW_BREAK__, "function", "dev client must define the static debugger hook");
  assert.strictEqual(sandbox.__FW_BREAK__("x", [], []), "x");
  assert.ok(/debugger\s*;/.test(sandbox.__FW_BREAK__.toString()), "hook body contains the debugger statement");

  const all = await sendRPC("b1", "breaks", {});
  assert.strictEqual(all.ok, true);
  assert.strictEqual(all.result.breaks.length, 3);
  assert.strictEqual(all.result.breakPoints[0].label, "a");
  const filtered = await sendRPC("b2", "breaks", { label: "a", since: 1, limit: 1 });
  same(filtered.result.breaks.map((b) => b.seq), [3]);

  const cfg = await sendRPC("c1", "breakConfig", { label: "a", mode: "pause", condition: "qty > 1", hitLimit: 2.9 });
  assert.strictEqual(cfg.ok, true);
  same(configured, { label: "a", mode: "pause", condition: "qty > 1", hitLimit: 2 });
  const bad = await sendRPC("c2", "breakConfig", { label: "a", mode: "off", condition: "bad" });
  assert.strictEqual(bad.ok, false);
  assert.ok(bad.error.startsWith("[FW-DEVTOOLS-BREAK-CONDITION] "));

  const pr = await sendRPC("p1", "probes", { enable: ["cart.*", "x.*"], disable: "x.*", since: 1 });
  assert.strictEqual(pr.ok, true);
  same(pr.result.patterns, ["cart.*"]);
  same(pr.result.records.map((r) => r.seq), [2, 3]);
  assert.strictEqual(pr.result.lastSeq, 3);
  const only = await sendRPC("p2", "probes", { label: "cart.add", since: 0 });
  same(only.result.records.map((r) => r.seq), [1, 3]);

  const st = await sendRPC("s1", "stack", {});
  assert.strictEqual(st.ok, true);
  assert.strictEqual(st.result.goroutines[0].state, "running");
  assert.strictEqual(st.result.truncated, false);

  delete sandbox.__FW_DEVTOOLS__.stack;
  const missing = await sendRPC("s2", "stack", {});
  assert.strictEqual(missing.ok, false);
  assert.ok(missing.error.startsWith("[FW-DEVTOOLS-UNAVAILABLE] "));
  assert.ok(missing.error.includes("-tags fwdev"));
  delete sandbox.__FW_DEVTOOLS__.probes;
  const noProbes = await sendRPC("s3", "probes", {});
  assert.strictEqual(noProbes.ok, false);
  assert.ok(noProbes.error.startsWith("[FW-DEVTOOLS-UNAVAILABLE] "));
})().catch((err) => { console.error(err); process.exit(1); });
`
	harnessPath := filepath.Join(dir, "harness.js")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(nodeBin, harnessPath, clientPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node debug ClientJS harness failed: %v\noutput:\n%s", err, string(out))
	}
}
