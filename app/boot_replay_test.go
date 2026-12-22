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
		"setTimeout",
		"15000",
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

const timers = [];
const clearedTimers = [];
let nextTimerID = 1;

const sandbox = {
	document: doc,
	setTimeout(fn, delay) {
		const id = nextTimerID++;
		timers.push({ id, fn, delay });
		return id;
	},
	clearTimeout(id) {
		clearedTimers.push(id);
	},
};
sandbox.window = sandbox;
vm.createContext(sandbox);

// Run twice to verify idempotency.
script.runInContext(sandbox);
script.runInContext(sandbox);

assert.strictEqual(added.length, 7, "expected 7 capture listeners");
assert.strictEqual(timers.length, 1, "expected 1 auto-detach fallback timer");
assert.strictEqual(timers[0].delay, 15000, "expected 15000ms auto-detach fallback timer");
const expectedTypes = ["click", "input", "change", "keydown", "submit", "load", "error"];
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

// Native non-FW form (no [data-fw] ancestor) must NOT have preventDefault() called or be buffered.
let nativeSubmitPrevented = false;
const nativeForm = { nodeType: 1, id: "native-f", closest() { return null; } };
dispatch({ type: "submit", target: nativeForm, preventDefault() { nativeSubmitPrevented = true; }, timeStamp: 32 });
assert.strictEqual(nativeSubmitPrevented, false, "native non-FW form submit must NOT call preventDefault()");

// Framework-managed form (has or inside [data-fw]) MUST call preventDefault() and be buffered.
let submitPrevented = false;
const fwForm = {
	nodeType: 1,
	id: "f1",
	closest(sel) {
		return sel === "[data-fw]" ? { getAttribute(k) { return k === "data-fw" ? "form-1" : null; } } : null;
	},
};
dispatch({ type: "submit", target: fwForm, preventDefault() { submitPrevented = true; }, timeStamp: 35 });
assert.strictEqual(submitPrevented, true, "FW form submit must call preventDefault()");

// Fill buffer up to 64 and verify 65th is capped while FW submit still calls preventDefault.
for (let i = 0; i < 70; i++) {
	dispatch({ type: "click", target: btn, timeStamp: 40 + i });
}
assert.strictEqual(sandbox.__FW_BOOT_EVENTS__.length, 64, "buffer must cap at 64 events");

let overflowSubmitPrevented = false;
dispatch({ type: "submit", target: fwForm, preventDefault() { overflowSubmitPrevented = true; }, timeStamp: 200 });
assert.strictEqual(overflowSubmitPrevented, true, "FW submit must still call preventDefault() when buffer is full");

const drained = sandbox.__FW_BOOT_DRAIN__();
assert.strictEqual(drained.length, 64, "drain must return all 64 buffered events");
assert.strictEqual(sandbox.__FW_BOOT_EVENTS__.length, 0, "drain must atomically clear __FW_BOOT_EVENTS__");
assert.strictEqual(removed.length, 7, "drain must remove all 7 capture listeners");
assert.deepStrictEqual(clearedTimers, [timers[0].id], "drain must clear auto-detach timer");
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
assert.strictEqual(drained[4].fw, "form-1");

// Draining again returns empty array.
assert.strictEqual(sandbox.__FW_BOOT_DRAIN__().length, 0);

const listeners3 = new Map();
const sandbox3 = {
	document: {
		addEventListener(type, fn) { listeners3.set(type, fn); },
		removeEventListener() {},
	},
	setTimeout() { return 1; },
	clearTimeout() {},
};
sandbox3.window = sandbox3;
vm.createContext(sandbox3);
script.runInContext(sandbox3);
function dispatch3(type, target) { listeners3.get(type)({ type, target }); }

// load and error are buffered only for a framework-managed target itself, and
// stop at 32 queued events so they cannot push out user input.
const frame = { nodeType: 1, id: "f", getAttribute(k) { return k === "data-fw" ? "2" : null; }, closest() { return this; } };
const plain = { nodeType: 1, id: "p", closest() { return null; } };
const child = { nodeType: 1, id: "c", closest() { return frame; } };
dispatch3("load", plain);
dispatch3("load", child);
dispatch3("load", frame);
dispatch3("error", frame);
assert.deepStrictEqual(Array.from(sandbox3.__FW_BOOT_EVENTS__, (e) => e.type + ":" + e.id + ":" + e.fw), ["load:f:2", "error:f:2"]);
for (let i = 0; i < 70; i++) dispatch3("load", frame);
assert.strictEqual(sandbox3.__FW_BOOT_EVENTS__.length, 32, "load events must stop at 32");
for (let i = 0; i < 70; i++) dispatch3("click", btn);
assert.strictEqual(sandbox3.__FW_BOOT_EVENTS__.length, 64);

// Verify 15s fallback timer auto-detaches capture listeners if Wasm never boots.
const added2 = [];
const removed2 = [];
const timers2 = [];
const doc2 = {
	addEventListener(type, fn, capture) { added2.push({ type, fn, capture }); },
	removeEventListener(type, fn, capture) { removed2.push({ type, fn, capture }); },
};
const sandbox2 = {
	document: doc2,
	setTimeout(fn, delay) { timers2.push({ fn, delay }); return 99; },
	clearTimeout() {},
};
sandbox2.window = sandbox2;
vm.createContext(sandbox2);
script.runInContext(sandbox2);
assert.strictEqual(added2.length, 7);
assert.strictEqual(timers2.length, 1);
assert.strictEqual(timers2[0].delay, 15000);
timers2[0].fn();
assert.strictEqual(removed2.length, 7, "15s fallback timer must detach all 7 capture listeners");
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
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=0, must-revalidate" {
		t.Fatalf("Cache-Control = %q, want %q", cc, "public, max-age=0, must-revalidate")
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q, want quoted deterministic ETag", etag)
	}
	if rec.Body.String() != BootReplayScript {
		t.Fatalf("response body does not match BootReplayScript")
	}

	// Deterministic ETag across handler instances.
	req2 := httptest.NewRequest(http.MethodGet, "/_fw/boot_replay.js", nil)
	rec2 := httptest.NewRecorder()
	BootReplayHandler().ServeHTTP(rec2, req2)
	if rec2.Header().Get("ETag") != etag {
		t.Fatalf("ETag not deterministic: %q != %q", rec2.Header().Get("ETag"), etag)
	}

	// Conditional GET with matching ETag, weak ETag, list, and wildcard -> 304 Not Modified.
	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		condReq := httptest.NewRequest(http.MethodGet, "/_fw/boot_replay.js", nil)
		condReq.Header.Set("If-None-Match", inm)
		condRec := httptest.NewRecorder()
		h.ServeHTTP(condRec, condReq)
		if condRec.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match %q status = %d, want 304", inm, condRec.Code)
		}
		if condRec.Body.Len() != 0 {
			t.Fatalf("If-None-Match %q body len = %d, want 0", inm, condRec.Body.Len())
		}
		if condRec.Header().Get("ETag") != etag {
			t.Fatalf("304 response missing ETag %q", etag)
		}
	}

	// Non-matching ETag -> 200 OK with full script.
	missReq := httptest.NewRequest(http.MethodGet, "/_fw/boot_replay.js", nil)
	missReq.Header.Set("If-None-Match", `"stale-etag"`)
	missRec := httptest.NewRecorder()
	h.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusOK || missRec.Body.String() != BootReplayScript {
		t.Fatalf("non-matching If-None-Match got status=%d bodyLen=%d", missRec.Code, missRec.Body.Len())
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

func TestBootReplayDeduplicationPlan(t *testing.T) {
	t.Run("submit_button_click_followed_by_submit_is_skipped", func(t *testing.T) {
		plan := []bootReplayPlanItem{
			{Type: "click", TargetTag: "BUTTON", InputType: "submit", IsSubmitCtrl: true, SubmitFormID: 1},
			{Type: "submit", TargetTag: "FORM", FormGroupID: 1},
		}
		if !shouldSkipBootReplayItem(plan, 0) {
			t.Fatal("expected submit button click to be skipped when followed by form submit")
		}
		if shouldSkipBootReplayItem(plan, 1) {
			t.Fatal("expected form submit itself to be replayed")
		}
	})

	t.Run("submit_button_click_for_different_form_is_preserved", func(t *testing.T) {
		plan := []bootReplayPlanItem{
			{Type: "click", TargetTag: "INPUT", InputType: "submit", IsSubmitCtrl: true, SubmitFormID: 1},
			{Type: "submit", TargetTag: "FORM", FormGroupID: 2},
		}
		if shouldSkipBootReplayItem(plan, 0) {
			t.Fatal("submit click for form 1 must not be skipped because of form 2 submit")
		}
	})

	t.Run("non_submit_button_click_is_preserved", func(t *testing.T) {
		plan := []bootReplayPlanItem{
			{Type: "click", TargetTag: "BUTTON", InputType: "button", IsSubmitCtrl: false, SubmitFormID: 0},
			{Type: "submit", TargetTag: "FORM", FormGroupID: 1},
		}
		if shouldSkipBootReplayItem(plan, 0) {
			t.Fatal("type=button click must not be skipped")
		}
	})

	t.Run("checkbox_radio_and_label_clicks_skipped_while_change_replayed", func(t *testing.T) {
		plan := []bootReplayPlanItem{
			{Type: "click", TargetTag: "INPUT", InputType: "checkbox"},
			{Type: "input", TargetTag: "INPUT", InputType: "checkbox"},
			{Type: "change", TargetTag: "INPUT", InputType: "checkbox"},
			{Type: "click", TargetTag: "INPUT", InputType: "radio"},
			{Type: "change", TargetTag: "INPUT", InputType: "radio"},
			{Type: "click", TargetTag: "LABEL", LabelCtrlTag: "INPUT", LabelCtrlType: "checkbox"},
			{Type: "click", TargetTag: "LABEL", LabelCtrlTag: "INPUT", LabelCtrlType: "text"},
		}
		if !shouldSkipBootReplayItem(plan, 0) {
			t.Fatal("checkbox click must be skipped to prevent double-toggle")
		}
		if shouldSkipBootReplayItem(plan, 1) || shouldSkipBootReplayItem(plan, 2) {
			t.Fatal("checkbox input/change must be replayed")
		}
		if !shouldSkipBootReplayItem(plan, 3) {
			t.Fatal("radio click must be skipped to prevent double-toggle")
		}
		if shouldSkipBootReplayItem(plan, 4) {
			t.Fatal("radio change must be replayed")
		}
		if !shouldSkipBootReplayItem(plan, 5) {
			t.Fatal("label-for-checkbox click must be skipped to prevent double-toggle")
		}
		if shouldSkipBootReplayItem(plan, 6) {
			t.Fatal("label-for-text click must be preserved")
		}
	})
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
