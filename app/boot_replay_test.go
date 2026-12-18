//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestBootReplayScriptConstraints(t *testing.T) {
	if len(BootReplayScript) == 0 {
		t.Fatal("BootReplayScript is empty")
	}
	if len(BootReplayScript) > 1536 {
		t.Fatalf("BootReplayScript exceeds 1536 bytes: got %d bytes", len(BootReplayScript))
	}

	lower := strings.ToLower(BootReplayScript)
	forbidden := []string{
		"eval(",
		"new function",
		"javascript:",
		"</script",
	}
	for _, needle := range forbidden {
		if strings.Contains(lower, needle) {
			t.Fatalf("BootReplayScript contains forbidden Strict-CSP sequence %q", needle)
		}
	}

	required := []string{
		"__FW_BOOT_EVENTS__",
		"__FW_BOOT_DRAIN__",
		"click",
		"input",
		"change",
		"keydown",
		"submit",
		"preventDefault",
		"data-fw",
		"removeEventListener",
	}
	for _, needle := range required {
		if !strings.Contains(BootReplayScript, needle) {
			t.Fatalf("BootReplayScript missing required token %q", needle)
		}
	}
}

func TestBootReplayScriptSyntaxAndBehaviorInNode(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS VM syntax and runtime verification")
	}

	// Pass BootReplayScript via stdin so escaping never alters the tested script.
	const harness = `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const src = fs.readFileSync(0, "utf8");
const script = new vm.Script(src, { filename: "boot_replay.js" });

const added = [];
const removed = [];
const listeners = new Map();

const doc = {
	addEventListener(type, fn, capture) {
		added.push({ type, fn, capture });
		const arr = listeners.get(type) || [];
		arr.push({ fn, capture });
		listeners.set(type, arr);
	},
	removeEventListener(type, fn, capture) {
		removed.push({ type, fn, capture });
		const arr = listeners.get(type) || [];
		listeners.set(type, arr.filter(x => !(x.fn === fn && x.capture === capture)));
	},
};

const sandbox = { document: doc };
sandbox.window = sandbox;
vm.createContext(sandbox);

// Run twice to verify idempotency.
script.runInContext(sandbox);
script.runInContext(sandbox);

assert.strictEqual(added.length, 5, "expected 5 capture listeners");
const expectedTypes = ["click", "input", "change", "keydown", "submit"];
for (const ty of expectedTypes) {
	assert.ok(added.some(a => a.type === ty && a.capture === true), "missing capture listener for " + ty);
}
assert.ok(Array.isArray(sandbox.__FW_BOOT_EVENTS__), "expected __FW_BOOT_EVENTS__ array");
assert.strictEqual(typeof sandbox.__FW_BOOT_DRAIN__, "function", "expected __FW_BOOT_DRAIN__ function");

function dispatch(ev) {
	const arr = listeners.get(ev.type) || [];
	for (const item of arr) item.fn(ev);
}

const btn = {
	nodeType: 1,
	id: "btn-save",
	closest(sel) {
		return sel === "[data-fw]" ? { getAttribute(k) { return k === "data-fw" ? "scope-1" : null; } } : null;
	},
};
dispatch({ type: "click", target: btn, ctrlKey: true, shiftKey: false, altKey: true, metaKey: false, timeStamp: 12.5 });

const inp = { nodeType: 1, id: "name", value: "ada", checked: false, closest() { return null; } };
dispatch({ type: "input", target: inp, timeStamp: 20 });

const cb = { nodeType: 1, id: "agree", value: "on", checked: true, closest() { return null; } };
dispatch({ type: "change", target: cb, timeStamp: 25 });

dispatch({ type: "keydown", target: inp, key: "Enter", metaKey: true, timeStamp: 30 });

let submitPrevented = false;
const form = { nodeType: 1, id: "f1", closest() { return null; } };
dispatch({ type: "submit", target: form, preventDefault() { submitPrevented = true; }, timeStamp: 35 });
assert.strictEqual(submitPrevented, true, "submit must call preventDefault()");

// Fill buffer up to 64 and verify 65th is capped while submit still calls preventDefault.
for (let i = 0; i < 70; i++) {
	dispatch({ type: "click", target: btn, timeStamp: 40 + i });
}
assert.strictEqual(sandbox.__FW_BOOT_EVENTS__.length, 64, "buffer must cap at 64 events");

let overflowSubmitPrevented = false;
dispatch({ type: "submit", target: form, preventDefault() { overflowSubmitPrevented = true; }, timeStamp: 200 });
assert.strictEqual(overflowSubmitPrevented, true, "submit must still call preventDefault() when buffer is full");

const drained = sandbox.__FW_BOOT_DRAIN__();
assert.strictEqual(drained.length, 64, "drain must return all 64 buffered events");
assert.strictEqual(sandbox.__FW_BOOT_EVENTS__.length, 0, "drain must atomically clear __FW_BOOT_EVENTS__");
assert.strictEqual(removed.length, 5, "drain must remove all 5 capture listeners");
for (const ty of expectedTypes) {
	assert.ok(removed.some(r => r.type === ty && r.capture === true), "missing removeEventListener for " + ty);
}

// Verify field contents on the first 5 events.
assert.strictEqual(drained[0].type, "click");
assert.strictEqual(drained[0].target, btn);
assert.strictEqual(drained[0].fw, "scope-1");
assert.strictEqual(drained[0].id, "btn-save");
assert.strictEqual(drained[0].ctrlKey, true);
assert.strictEqual(drained[0].altKey, true);
assert.strictEqual(drained[0].ts, 12.5);

assert.strictEqual(drained[1].type, "input");
assert.strictEqual(drained[1].value, "ada");

assert.strictEqual(drained[2].type, "change");
assert.strictEqual(drained[2].checked, true);

assert.strictEqual(drained[3].type, "keydown");
assert.strictEqual(drained[3].key, "Enter");
assert.strictEqual(drained[3].metaKey, true);

assert.strictEqual(drained[4].type, "submit");
assert.strictEqual(drained[4].id, "f1");

// Draining again returns empty array.
assert.strictEqual(sandbox.__FW_BOOT_DRAIN__().length, 0);
`
	cmd := exec.Command(nodePath, "-e", harness)
	cmd.Stdin = strings.NewReader(BootReplayScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node verification failed: %v\noutput:\n%s", err, string(out))
	}
}

func TestBootReplayHandler(t *testing.T) {
	h := BootReplayHandler()

	req := httptest.NewRequest(http.MethodGet, "/_fw/boot_replay.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want %q", ct, "application/javascript; charset=utf-8")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want %q", cc, "public, max-age=31536000, immutable")
	}
	if rec.Body.String() != BootReplayScript {
		t.Fatalf("response body does not match BootReplayScript")
	}

	headReq := httptest.NewRequest(http.MethodHead, "/_fw/boot_replay.js", nil)
	headRec := httptest.NewRecorder()
	h.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", headRec.Code)
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD body len = %d, want 0", headRec.Body.Len())
	}

	postReq := httptest.NewRequest(http.MethodPost, "/_fw/boot_replay.js", nil)
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", postRec.Code)
	}
}

func TestBootReplayNativeNoOpsAndWithOnMount(t *testing.T) {
	stats := ReplayBootEvents()
	if stats.Replayed != 0 || stats.Dropped != 0 {
		t.Fatalf("native ReplayBootEvents() = %+v, want zero stats", stats)
	}

	OnMountReplayBootEvents(context.Background())

	a := New(nil, WithOnMount(OnMountReplayBootEvents))
	if a.onMount == nil {
		t.Fatal("WithOnMount(OnMountReplayBootEvents) did not attach onMount callback")
	}
	a.onMount(context.Background())
}

func TestEscapeCSSAttrValue(t *testing.T) {
	got := escapeCSSAttrValue(`a"b\c` + "\n\r\x00")
	want := `a\"b\\c\a \d \fffd `
	if got != want {
		t.Fatalf("escapeCSSAttrValue = %q, want %q", got, want)
	}
}
