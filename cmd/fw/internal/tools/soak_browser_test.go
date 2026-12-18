package tools

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestBrowserHarnessJSSyntaxAndBehavior(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	tmpDir := t.TempDir()
	harnessPath := filepath.Join(tmpDir, "fw-harness.mjs")
	if err := os.WriteFile(harnessPath, []byte(BrowserHarnessJS()), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}

	// 1. Syntax check with `node --check`.
	if out, err := exec.Command(nodeBin, "--check", harnessPath).CombinedOutput(); err != nil {
		t.Fatalf("node --check BrowserHarnessJS failed: %v\n%s", err, string(out))
	}

	// 2. Behavioral verification in Node for seed, waitForStable, createErrorCollector, collectMetrics.
	harnessURL := pathToFileURL(harnessPath)
	driverSrc := `import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { seed, waitForStable, createErrorCollector, collectMetrics } from "` + harnessURL + `";

// Mock browser globals inside Node so page.evaluate(fn, arg) runs fn directly.
globalThis.window = globalThis;
globalThis.window.__FW_EXPOSED__ = {
  async seedTodos(payload) {
    return { seeded: payload.count, ok: true };
  },
  throwHook() {
    throw new Error("boom-from-go");
  }
};
globalThis.window.directHook = (msg) => "echo:" + msg;
globalThis.window.__FW_SOAK_MEM__ = () => ({
  heapAllocBytes: 654321,
  heapSysBytes: 1048576,
  numGC: 4
});
globalThis.window.__FW_DEVTOOLS__ = {
  memory: () => ({
    heapAllocBytes: 654321,
    heapSysBytes: 1048576,
    goroutines: 7,
    wasmLinearBytes: 4194304,
    numGC: 4
  })
};
globalThis.document = {
  documentElement: {},
  querySelectorAll: (sel) => (sel === "*" ? new Array(19) : [])
};
Object.defineProperty(globalThis, "performance", {
  configurable: true,
  value: {
    memory: {
      usedJSHeapSize: 1234567,
      totalJSHeapSize: 2345678,
      jsHeapSizeLimit: 9876543
    }
  }
});

// Controlled MutationObserver mock for waitForStable tests.
const activeObservers = [];
globalThis.MutationObserver = class MockMutationObserver {
  constructor(cb) {
    this.cb = cb;
    this.connected = false;
  }
  observe() {
    this.connected = true;
    activeObservers.push(this);
  }
  disconnect() {
    this.connected = false;
  }
};
let rafCount = 0;
globalThis.requestAnimationFrame = (cb) => {
  rafCount++;
  return setTimeout(() => cb(Date.now()), 5);
};
globalThis.cancelAnimationFrame = (id) => clearTimeout(id);

class MockPage extends EventEmitter {
  async evaluate(fn, arg) {
    return await fn(arg);
  }
}

const page = new MockPage();

// --- seed() ---
const seeded = await seed(page, "seedTodos", { count: 3 });
assert.deepEqual(seeded, { seeded: 3, ok: true });

const direct = await seed(page, "directHook", "hi");
assert.equal(direct, "echo:hi");

await assert.rejects(() => seed(page, "missingHook", {}), /not found/i);
await assert.rejects(() => seed(page, "throwHook", {}), /boom-from-go/);
await assert.rejects(() => seed(page, "__proto__", {}), /disallowed/i);

// Also verify CDP-style evalAsync adapter works.
const cdpPage = {
  async evalAsync(expr) {
    return await (0, eval)(expr);
  }
};
const cdpSeeded = await seed(cdpPage, "directHook", "cdp");
assert.equal(cdpSeeded, "echo:cdp");

// --- waitForStable() ---
rafCount = 0;
const stablePromise = waitForStable(page, { frames: 2, idleMs: 25, timeoutMs: 2000 });
setTimeout(() => {
  for (const obs of activeObservers) {
    if (obs.connected) obs.cb([{ type: "childList" }]);
  }
}, 10);
const stableRes = await stablePromise;
assert.equal(stableRes.stable, true);
assert.equal(stableRes.frames, 2);
assert.ok(stableRes.mutations >= 1, "expected at least 1 observed mutation");
assert.ok(rafCount >= 2, "expected at least 2 requestAnimationFrame ticks");

// Timeout path when mutations never quiet down.
const spamTimer = setInterval(() => {
  for (const obs of activeObservers) {
    if (obs.connected) obs.cb([{ type: "childList" }]);
  }
}, 5);
try {
  await assert.rejects(
    () => waitForStable(page, { frames: 2, idleMs: 40, timeoutMs: 75 }),
    /timed out/i
  );
} finally {
  clearInterval(spamTimer);
}

// --- createErrorCollector() ---
const collector = createErrorCollector(page);
assert.equal(collector.errors.length, 0);
assert.equal(collector.assertNoErrors(), true);

// Non-error console message must be ignored.
page.emit("console", { type: () => "log", text: () => "info log" });
assert.equal(collector.errors.length, 0);

page.emit("pageerror", new Error("uncaught-boom"));
page.emit("console", { type: () => "error", text: () => "bad-console" });
page.emit("fw:exit", { detail: { code: 2, reason: "wasm panic" } });

assert.equal(collector.errors.length, 3);
assert.deepEqual(
  collector.errors.map((e) => e.source),
  ["pageerror", "console", "fw:exit"]
);
assert.throws(() => collector.assertNoErrors(), /uncaught-boom[\s\S]*bad-console[\s\S]*wasm panic/);

collector.dispose();
page.emit("pageerror", new Error("after-dispose"));
assert.equal(collector.errors.length, 3);

// --- collectMetrics() ---
const metrics = await collectMetrics(page);
assert.equal(metrics.jsHeapUsedBytes, 1234567);
assert.equal(metrics.jsHeapTotalBytes, 2345678);
assert.equal(metrics.jsHeapLimitBytes, 9876543);
assert.equal(metrics.domNodes, 19);
assert.equal(metrics.goHeapAllocBytes, 654321);
assert.equal(metrics.goHeapSysBytes, 1048576);
assert.equal(metrics.goroutines, 7);
assert.equal(metrics.numGC, 4);
assert.equal(metrics.wasmLinearBytes, 4194304);

console.log("HARNESS_BEHAVIOR_OK");
`
	driverPath := filepath.Join(tmpDir, "driver.mjs")
	if err := os.WriteFile(driverPath, []byte(driverSrc), 0o600); err != nil {
		t.Fatalf("write driver: %v", err)
	}
	out, err := exec.Command(nodeBin, driverPath).CombinedOutput()
	if err != nil {
		t.Fatalf("browser harness behavior test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "HARNESS_BEHAVIOR_OK") {
		t.Fatalf("missing HARNESS_BEHAVIOR_OK marker:\n%s", string(out))
	}
}

func TestRunBrowserTestsPreloadAndDiagnostics(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	t.Setenv("FW_BROWSER_ALLOW_NO_CHROMIUM", "1")

	projDir := t.TempDir()
	browserDir := filepath.Join(projDir, "tests", "browser")
	if err := os.MkdirAll(browserDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Default discovery with a passing test script checking FW_HARNESS_PATH + auto-import.
	passScript := filepath.Join(browserDir, "smoke.test.mjs")
	passSrc := `import assert from "node:assert/strict";
assert.ok(process.env.FW_HARNESS_PATH, "FW_HARNESS_PATH should be set");
assert.equal(process.env.FW_TEST_URL, "http://127.0.0.1:8080");
assert.equal(typeof globalThis.fwHarness?.seed, "function");
assert.equal(typeof globalThis.waitForStable, "function");
assert.equal(typeof globalThis.createErrorCollector, "function");
assert.equal(typeof globalThis.collectMetrics, "function");
`
	if err := os.WriteFile(passScript, []byte(passSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	res := RunTestsWithOptions(context.Background(), projDir, config.Default(), TestOptions{
		Lanes: []string{"browser"},
		Browser: BrowserTestOptions{
			URL:     "http://127.0.0.1:8080",
			Timeout: 15 * time.Second,
		},
	})
	if !res.OK || len(res.Lanes) != 1 || !res.Lanes[0].OK || res.Lanes[0].Summary.Passed != 1 {
		t.Fatalf("expected passing browser lane, got %+v", res)
	}

	// 2. Explicit failing --script produces structured FW-TEST-BROWSER diagnostic.
	failScript := filepath.Join(projDir, "fail.mjs")
	if err := os.WriteFile(failScript, []byte(`console.error("assertion failed: count mismatch"); process.exit(1);`), 0o644); err != nil {
		t.Fatal(err)
	}
	failRes := RunBrowserTests(context.Background(), projDir, config.Default(), BrowserTestOptions{
		Script:  "fail.mjs",
		Timeout: 15 * time.Second,
	})
	if failRes.OK || failRes.Summary.Failed != 1 || len(failRes.Diagnostics) != 1 {
		t.Fatalf("expected failing browser lane with 1 diagnostic, got %+v", failRes)
	}
	if failRes.Diagnostics[0].Code != "FW-TEST-BROWSER" || !strings.Contains(failRes.Diagnostics[0].Message, "count mismatch") {
		t.Fatalf("unexpected browser failure diagnostic: %+v", failRes.Diagnostics[0])
	}

	// 3. Missing explicit --script returns FW-TEST-BROWSER error.
	missRes := RunBrowserTests(context.Background(), projDir, config.Default(), BrowserTestOptions{
		Script: "does-not-exist.mjs",
	})
	if missRes.OK || len(missRes.Diagnostics) != 1 || missRes.Diagnostics[0].Code != "FW-TEST-BROWSER" {
		t.Fatalf("expected FW-TEST-BROWSER diagnostic for missing script, got %+v", missRes)
	}

	// 4. Empty project with no tests/browser/*.test.mjs skips cleanly.
	emptyDir := t.TempDir()
	skipRes := RunBrowserTests(context.Background(), emptyDir, config.Default(), BrowserTestOptions{})
	if !skipRes.OK || !skipRes.Skipped || !strings.Contains(skipRes.Note, "tests/browser") {
		t.Fatalf("expected clean skip on empty project, got %+v", skipRes)
	}
}

func TestSoakScriptJSSyntax(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	tmpDir := t.TempDir()
	soakPath := filepath.Join(tmpDir, "soak.mjs")
	if err := os.WriteFile(soakPath, []byte(SoakScriptJS()), 0o600); err != nil {
		t.Fatalf("write soak script: %v", err)
	}
	if out, err := exec.Command(nodeBin, "--check", soakPath).CombinedOutput(); err != nil {
		t.Fatalf("node --check SoakScriptJS failed: %v\n%s", err, string(out))
	}
}

func TestParseSoakResult(t *testing.T) {
	t.Run("passing summary", func(t *testing.T) {
		raw := []byte(`{"url":"http://127.0.0.1:8080","seed":42,"actions":120,"durationMs":3012,"errors":[],"jsHeapStartBytes":1000,"jsHeapEndBytes":1100,"goHeapStartBytes":2000,"goHeapEndBytes":2050,"goroutinesStart":3,"goroutinesEnd":3,"domNodesStart":25,"domNodesEnd":27,"ok":true}`)
		res, err := ParseSoakResult(raw)
		if err != nil {
			t.Fatalf("ParseSoakResult() err = %v", err)
		}
		if !res.OK || res.Actions != 120 || res.DurationMs != 3012 || len(res.Errors) != 0 || len(res.Diagnostics) != 0 {
			t.Fatalf("unexpected passing soak result: %+v", res)
		}
		if res.JSHeapStartBytes != 1000 || res.JSHeapEndBytes != 1100 || res.GoHeapStartBytes != 2000 || res.GoHeapEndBytes != 2050 || res.GoroutinesStart != 3 || res.GoroutinesEnd != 3 || res.DOMNodesEnd != 27 {
			t.Fatalf("unexpected metrics in soak result: %+v", res)
		}
	})

	t.Run("errors produce FW-SOAK-FAILED diagnostics", func(t *testing.T) {
		raw := []byte("some noisy log line\n" + `{"url":"http://127.0.0.1:8080","seed":1,"actions":15,"durationMs":400,"errors":["[pageerror] TypeError: null",{"source":"fw:exit","message":"panic: boom"}],"jsHeapStartBytes":100,"jsHeapEndBytes":120,"goHeapStartBytes":0,"goHeapEndBytes":0,"goroutinesStart":0,"goroutinesEnd":0,"domNodesEnd":10,"ok":true}`)
		res, err := ParseSoakResult(raw)
		if err != nil {
			t.Fatalf("ParseSoakResult() err = %v", err)
		}
		if res.OK {
			t.Fatalf("expected OK=false when errors are present: %+v", res)
		}
		if len(res.Errors) != 2 || len(res.Diagnostics) != 2 {
			t.Fatalf("expected 2 errors and 2 diagnostics, got %+v", res)
		}
		for _, d := range res.Diagnostics {
			if d.Code != "FW-SOAK-FAILED" || d.Severity != "error" {
				t.Fatalf("expected FW-SOAK-FAILED error diagnostic, got %+v", d)
			}
		}
		if !strings.Contains(res.Diagnostics[1].Message, "fw:exit") {
			t.Fatalf("expected second diagnostic to include fw:exit, got %+v", res.Diagnostics[1])
		}
	})

	t.Run("invariant failures generate replay session and valid Go test", func(t *testing.T) {
		raw := []byte(`{"url":"http://127.0.0.1:8080/items","seed":7,"actions":10,"durationMs":300,"errors":["[invariant:non-negative] count < 0"],"invariantFailures":[{"name":"non-negative","error":"count < 0"}],"replaySession":{"schemaVersion":1,"formatVersion":1,"initialURL":"/items","seed":7,"steps":[{"seq":1,"offsetMs":5,"kind":"click","selector":"#dec"},{"seq":2,"offsetMs":15,"kind":"input","selector":"#note","value":"hi"},{"seq":3,"offsetMs":25,"kind":"key","selector":"#note","value":"Escape"}]},"jsHeapStartBytes":100,"jsHeapEndBytes":120,"goHeapStartBytes":0,"goHeapEndBytes":0,"goroutinesStart":0,"goroutinesEnd":0,"domNodesEnd":10,"ok":false}`)
		res, err := ParseSoakResult(raw)
		if err != nil {
			t.Fatalf("ParseSoakResult() err = %v", err)
		}
		if res.OK {
			t.Fatalf("expected OK=false on invariant failure: %+v", res)
		}
		if len(res.InvariantFailures) != 1 || res.InvariantFailures[0].Name != "non-negative" || res.InvariantFailures[0].Error != "count < 0" {
			t.Fatalf("unexpected invariant failures: %+v", res.InvariantFailures)
		}
		if len(res.Diagnostics) != 1 || res.Diagnostics[0].Code != "FW-SOAK-INVARIANT" {
			t.Fatalf("expected single FW-SOAK-INVARIANT diagnostic, got %+v", res.Diagnostics)
		}
		if res.ReplaySessionJSON == "" {
			t.Fatal("expected ReplaySessionJSON to be populated")
		}
		var sess map[string]any
		if err := json.Unmarshal([]byte(res.ReplaySessionJSON), &sess); err != nil {
			t.Fatalf("ReplaySessionJSON is invalid JSON: %v", err)
		}
		if sess["schemaVersion"] != float64(1) || sess["formatVersion"] != float64(1) || sess["initialURL"] != "/items" {
			t.Fatalf("unexpected replay session header: %+v", sess)
		}
		if res.GeneratedTestCode == "" {
			t.Fatal("expected GeneratedTestCode to be populated")
		}
		fset := token.NewFileSet()
		if _, err := parser.ParseFile(fset, "soak_regression_test.go", res.GeneratedTestCode, parser.AllErrors); err != nil {
			t.Fatalf("GeneratedTestCode failed to parse: %v\n%s", err, res.GeneratedTestCode)
		}
		if !strings.Contains(res.GeneratedTestCode, `dom.QueryAll("#dec")[0].Click()`) || !strings.Contains(res.GeneratedTestCode, `dom.QueryAll("#note")[0].Input("hi")`) {
			t.Fatalf("GeneratedTestCode missing expected steps:\n%s", res.GeneratedTestCode)
		}
	})

	t.Run("empty or invalid output returns error", func(t *testing.T) {
		if _, err := ParseSoakResult(nil); err == nil {
			t.Fatal("expected error for empty output")
		}
		if _, err := ParseSoakResult([]byte("not json at all")); err == nil {
			t.Fatal("expected error for non-JSON output")
		}
	})
}

func TestValidateSoakOptions(t *testing.T) {
	if _, err := ValidateSoakOptions(SoakOptions{}); err == nil {
		t.Fatal("expected error for missing URL")
	}
	if _, err := ValidateSoakOptions(SoakOptions{URL: "ftp://example.com"}); err == nil {
		t.Fatal("expected error for non-http URL")
	}
	if _, err := ValidateSoakOptions(SoakOptions{URL: "http://127.0.0.1:8080", Duration: -1 * time.Second}); err == nil {
		t.Fatal("expected error for negative duration")
	}
	if _, err := ValidateSoakOptions(SoakOptions{URL: "http://127.0.0.1:8080", Actions: -5}); err == nil {
		t.Fatal("expected error for negative actions")
	}
	if _, err := ValidateSoakOptions(SoakOptions{URL: "http://127.0.0.1:8080", IntervalMs: -1}); err == nil {
		t.Fatal("expected error for negative interval-ms")
	}

	got, err := ValidateSoakOptions(SoakOptions{URL: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatalf("ValidateSoakOptions() unexpected err: %v", err)
	}
	if got.Duration != 30*time.Second || got.Seed != 1 {
		t.Fatalf("unexpected defaults: %+v", got)
	}
}

func TestRunSoakLiveHeadlessSmoke(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	if FindChromiumBinary() == "" {
		t.Skip("chromium not installed")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/crash" {
			_, _ = w.Write([]byte(`<!doctype html><html><body><button id="b">Crash</button><script>
window.addEventListener("load", () => {
  setTimeout(() => {
    window.dispatchEvent(new CustomEvent("fw:exit", { detail: { code: 2, reason: "simulated wasm panic" } }));
  }, 30);
});
</script></body></html>`))
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<h1>Soak Smoke</h1>
<button id="inc" onclick="document.getElementById('cnt').textContent = String(Number(document.getElementById('cnt').textContent)+1)">Inc</button>
<span id="cnt">0</span>
<input id="txt" type="text" value="" />
<input id="chk" type="checkbox" />
<div style="height:60px;overflow-y:auto"><div style="height:300px">Scrollable</div></div>
<script>
window.__FW_SOAK_MEM__ = () => ({ heapAllocBytes: 262144, heapSysBytes: 524288, numGC: 2 });
window.__FW_DEVTOOLS__ = { memory: () => ({ heapAllocBytes: 262144, goroutines: 5 }) };
</script>
</body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. Healthy soak run.
	res, err := RunSoak(ctx, SoakOptions{
		URL:        srv.URL + "/",
		Actions:    5,
		Seed:       7,
		IntervalMs: 10,
	})
	if err != nil || !res.OK {
		t.Fatalf("RunSoak(healthy) err=%v res=%+v", err, res)
	}
	if res.Actions != 5 || res.DOMNodesEnd == 0 || res.GoHeapEndBytes != 262144 || res.GoroutinesEnd != 5 || len(res.Samples) != 3 {
		t.Fatalf("unexpected healthy soak telemetry: %+v", res)
	}

	// 2. Crashing page dispatching fw:exit fails with FW-SOAK-FAILED.
	crashRes, crashErr := RunSoak(ctx, SoakOptions{
		URL:        srv.URL + "/crash",
		Actions:    3,
		Seed:       1,
		IntervalMs: 30,
	})
	if crashErr == nil || crashRes.OK {
		t.Fatalf("expected RunSoak(/crash) to fail, got err=%v res=%+v", crashErr, crashRes)
	}
	foundDiag := false
	for _, d := range crashRes.Diagnostics {
		if d.Code == "FW-SOAK-FAILED" && strings.Contains(d.Message, "simulated wasm panic") {
			foundDiag = true
			break
		}
	}
	if !foundDiag {
		t.Fatalf("expected FW-SOAK-FAILED diagnostic mentioning simulated wasm panic, got %+v", crashRes.Diagnostics)
	}
}

func TestRunSoakInvariantFailureAndReplayGen(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	if FindChromiumBinary() == "" {
		t.Skip("chromium not installed")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>
<h1>Invariant Soak Test</h1>
<button id="boom-btn" data-testid="boom-btn" onclick="window.__CLICKS__ = (window.__CLICKS__ || 0) + 1; document.getElementById('cnt').textContent = String(window.__CLICKS__);">Trigger</button>
<span id="cnt">0</span>
<script>
window.__CLICKS__ = 0;
window.__FW_CHECK_INVARIANTS__ = () => {
  if (window.__CLICKS__ >= 3) {
    return [{ name: "max-clicks", error: "clicks reached " + window.__CLICKS__ }];
  }
  return [];
};
</script>
</body></html>`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Run up to 30 actions; invariant breaks after 3 clicks and should be caught
	// at the periodic check (action 10) or end of soak, aborting early with replay + test.
	res, err := RunSoak(ctx, SoakOptions{
		URL:        srv.URL + "/",
		Actions:    30,
		Seed:       42,
		IntervalMs: 5,
	})
	if err == nil || res.OK {
		t.Fatalf("expected RunSoak to fail on broken invariant, got err=%v res=%+v", err, res)
	}
	if len(res.InvariantFailures) == 0 {
		t.Fatalf("expected non-empty InvariantFailures, got %+v", res)
	}
	if res.InvariantFailures[0].Name != "max-clicks" || !strings.Contains(res.InvariantFailures[0].Error, "clicks reached") {
		t.Fatalf("unexpected invariant failure: %+v", res.InvariantFailures[0])
	}
	if res.ReplaySessionJSON == "" {
		t.Fatalf("expected ReplaySessionJSON to be captured, got empty string")
	}
	var sess soakReplaySession
	if err := json.Unmarshal([]byte(res.ReplaySessionJSON), &sess); err != nil {
		t.Fatalf("invalid ReplaySessionJSON: %v\n%s", err, res.ReplaySessionJSON)
	}
	if sess.SchemaVersion != 1 || sess.FormatVersion != 1 || len(sess.Steps) == 0 {
		t.Fatalf("unexpected replay session: %+v", sess)
	}
	if res.GeneratedTestCode == "" {
		t.Fatal("expected GeneratedTestCode to be non-empty")
	}
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "soak_regression_test.go", res.GeneratedTestCode, parser.AllErrors); err != nil {
		t.Fatalf("GeneratedTestCode failed go/parser check: %v\n%s", err, res.GeneratedTestCode)
	}
	if !strings.Contains(res.GeneratedTestCode, `testkit.New`) || !strings.Contains(res.GeneratedTestCode, `max-clicks`) {
		t.Fatalf("GeneratedTestCode missing expected testkit/invariant content:\n%s", res.GeneratedTestCode)
	}
	foundInvDiag := false
	for _, d := range res.Diagnostics {
		if d.Code == "FW-SOAK-INVARIANT" && strings.Contains(d.Message, "max-clicks") {
			foundInvDiag = true
			break
		}
	}
	if !foundInvDiag {
		t.Fatalf("expected FW-SOAK-INVARIANT diagnostic, got %+v", res.Diagnostics)
	}
}
