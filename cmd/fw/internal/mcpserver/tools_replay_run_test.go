package mcpserver

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const replayFixtureImport = "github.com/monstercameron/GoWebFrameWerks/internal/replayfixture"

// frameworkRoot returns the framework checkout this test runs in. The testkit
// target compiles a generated test inside the project, so it needs the root
// module (which has internal/replayfixture); the test skips elsewhere.
func frameworkRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.HasPrefix(string(mod), "module github.com/monstercameron/GoWebFrameWerks\n") {
		t.Skip("the testkit target needs the framework checkout (go.mod and internal/replayfixture)")
	}
	if _, err := os.Stat(filepath.Join(root, "internal", "replayfixture", "replayfixture.go")); err != nil {
		t.Skip("internal/replayfixture is missing")
	}
	return root
}

func replayRunServer(t *testing.T, projectDir string) http.Handler {
	t.Helper()
	srv := New(Options{ProjectDir: projectDir, MCPToken: "replay-run-token"})
	srv.registerReplayTools()
	return srv.HTTPHandler()
}

func callReplayRun(t *testing.T, h http.Handler, args map[string]any) map[string]any {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer replay-run-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "fw_replay_run", "arguments": args},
	})
	_, env := decodeToolEnvelope(t, rec)
	if env == nil {
		t.Fatalf("fw_replay_run returned no envelope: %s", rec.Body.String())
	}
	if env["ok"] != true {
		t.Fatalf("fw_replay_run failed: %v", env)
	}
	data, _ := env["data"].(map[string]any)
	return data
}

func TestReplayRunRejectsBadRequests(t *testing.T) {
	h := replayRunServer(t, t.TempDir())
	sess := `{"formatVersion":1,"initialURL":"/","steps":[{"seq":1,"offsetMs":0,"kind":"click","selector":"testid:inc"}]}`
	cases := []struct {
		name string
		args map[string]any
		code string
	}{
		{"unknown target", map[string]any{"target": "wasm", "sessionJson": sess}, "FW-MCP-INVALID-PARAMS"},
		{"browser and headless", map[string]any{"target": "browser", "headless": true, "sessionJson": sess}, "FW-MCP-INVALID-PARAMS"},
		{"no session", map[string]any{"target": "testkit", "appFactory": "x.New()"}, "FW-MCP-REPLAY-INVALID"},
		{"bad hash", map[string]any{"target": "testkit", "appFactory": "x.New()",
			"sessionJson": `{"formatVersion":1,"initialURL":"/","steps":[{"seq":1,"offsetMs":0,"kind":"click","selector":"testid:inc","meta":{"domHash":"md5:1"}}]}`}, "FW-MCP-REPLAY-INVALID"},
		{"testkit without appFactory", map[string]any{"target": "testkit", "sessionJson": sess}, "FW-MCP-INVALID-PARAMS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer replay-run-token", "/_fw/mcp", map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": "fw_replay_run", "arguments": tc.args},
			})
			_, env := decodeToolEnvelope(t, rec)
			if env["ok"] == true || env["code"] != tc.code {
				t.Fatalf("got %v, want failure code %s", env, tc.code)
			}
		})
	}
}

func TestReplayRunRendersParsableTestkitRunner(t *testing.T) {
	code, err := renderReplayRunTest([]byte(`{"formatVersion":1,"steps":[]}`), "pkg.NewApp()", []string{"example.com/pkg"}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "replay_run_test.go", code, parser.AllErrors); err != nil {
		t.Fatalf("generated runner does not parse: %v\n%s", err, code)
	}
	for _, want := range []string{"replay.Run(t, pkg.NewApp(), sess)", "replay.Stamp(sess, res, true)", `"example.com/pkg"`} {
		if !strings.Contains(code, want) {
			t.Errorf("runner missing %q", want)
		}
	}
	// The session is data: it must travel as a quoted string, never as code.
	if strings.Contains(code, "formatVersion\": 1, \"steps\": []") && !strings.Contains(code, `replaySessionJSON = "{`) {
		t.Error("session is not a quoted string")
	}
	if _, err := renderReplayRunTest(nil, "x.New()\nos.Exit(1)", nil, false, false); err == nil {
		t.Error("multi-line appFactory must be refused")
	}
	if _, err := renderReplayRunTest(nil, "x.New()", []string{`a"b`}, false, false); err == nil {
		t.Error("import path with a quote must be refused")
	}
}

func TestReplayRunDiffHTMLIsCapped(t *testing.T) {
	d := replayRunDiffHTML("<ul><li>a</li><li>a</li></ul>", "<ul><li>b</li><li>c</li></ul>", 1)
	if d.Changed != 2 || len(d.Changes) != 1 || !d.Truncated {
		t.Fatalf("got %+v", d)
	}
	if d := replayRunDiffHTML(strings.Repeat("<i>", rrMaxDepth+2), "", 0); d.Error == "" {
		t.Fatal("deep input must be refused")
	}
}

// TestReplayRunTestkitTargetRoundTrip runs the generated testkit runner in the
// real framework checkout: it stamps a session with the good counter, replays
// the stamped session clean, then replays it against the broken counter and
// expects the first click to diverge with a DOM diff.
func TestReplayRunTestkitTargetRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the framework test runner")
	}
	root := frameworkRoot(t)
	h := replayRunServer(t, root)
	sess := `{"formatVersion":1,"initialURL":"/","steps":[` +
		`{"seq":1,"offsetMs":0,"kind":"click","selector":"testid:inc"},` +
		`{"seq":2,"offsetMs":1,"kind":"click","selector":"testid:inc"}]}`
	imports := []any{replayFixtureImport}

	stamped := callReplayRun(t, h, map[string]any{
		"target": "testkit", "sessionJson": sess, "appFactory": "replayfixture.Counter()",
		"imports": imports, "stampHashes": true, "withHTML": true,
	})
	if stamped["ok"] != true || stamped["target"] != "testkit" {
		t.Fatalf("stamp run: %v", stamped)
	}
	steps, _ := stamped["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("got %d steps, want 2", len(steps))
	}
	raw, err := json.Marshal(stamped["session"])
	if err != nil {
		t.Fatal(err)
	}
	stampedJSON := string(raw)
	if !strings.Contains(stampedJSON, `"domHash":"fnv1a64:`) || !strings.Contains(stampedJSON, `"domHTML"`) {
		t.Fatalf("stamped session lacks hashes or html: %s", stampedJSON)
	}

	clean := callReplayRun(t, h, map[string]any{
		"target": "testkit", "sessionJson": stampedJSON, "appFactory": "replayfixture.Counter()", "imports": imports,
	})
	if clean["ok"] != true || clean["divergence"] != nil {
		t.Fatalf("same app must match every step: %v", clean)
	}

	broken := callReplayRun(t, h, map[string]any{
		"target": "testkit", "sessionJson": stampedJSON, "appFactory": "replayfixture.BrokenCounter()", "imports": imports,
	})
	if broken["ok"] == true {
		t.Fatalf("broken handler passed: %v", broken)
	}
	dv, _ := broken["divergence"].(map[string]any)
	if dv == nil {
		t.Fatalf("no divergence reported: %v", broken)
	}
	if seq, _ := dv["seq"].(float64); seq != 1 {
		t.Fatalf("divergence at step %v, want 1", dv["seq"])
	}
	diff, _ := dv["diff"].(map[string]any)
	changes, _ := diff["changes"].([]any)
	if len(changes) == 0 {
		t.Fatalf("divergence has no DOM diff: %v", dv)
	}
	first, _ := changes[0].(map[string]any)
	if first["op"] != "changed" || first["want"] != "1" || first["got"] != "2" {
		t.Fatalf("first change %v, want changed 1 -> 2", first)
	}
	if why, _ := dv["why"].(string); !strings.Contains(why, "step 1") {
		t.Fatalf("why %q does not name the step", why)
	}
}

func TestReplayRunBrowserStepMapping(t *testing.T) {
	cases := []struct {
		name    string
		step    replayStep
		wantAct string
		reason  bool
	}{
		{"click by testid", replayStep{Kind: "click", Selector: "testid:inc"}, "click", false},
		{"input", replayStep{Kind: "input", Selector: "#name", Value: "ada"}, "type", false},
		{"submit", replayStep{Kind: "submit", Selector: "form#f"}, "click", false},
		{"navigate", replayStep{Kind: "navigate", Target: "/done"}, "navigate", false},
		{"timer has no browser form", replayStep{Kind: "timer_advance", Value: "5"}, "", true},
		{"click without target", replayStep{Kind: "click"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acts, reason := replayStepDriveActions(tc.step)
			if tc.reason != (reason != "") {
				t.Fatalf("reason %q, want reason=%v", reason, tc.reason)
			}
			if tc.wantAct != "" && (len(acts) != 1 || acts[0].Type != tc.wantAct) {
				t.Fatalf("actions %+v, want one %s", acts, tc.wantAct)
			}
		})
	}
	acts, _ := replayStepDriveActions(replayStep{Kind: "click", Selector: `testid:a"b`})
	if len(acts) != 1 || acts[0].Selector != `[data-testid="a\"b"]` {
		t.Fatalf("testid quoting: %+v", acts)
	}
}
