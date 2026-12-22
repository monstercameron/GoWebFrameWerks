package mcpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

func testFailuresServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	srv := New(Options{ProjectDir: dir, MCPToken: "test-failures-token"})
	srv.registerReplayTools()
	return srv.HTTPHandler(), dir
}

func callTestFailures(t *testing.T, h http.Handler, args map[string]any) (bool, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer test-failures-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "fw_test_failures", "arguments": args},
	})
	_, env := decodeToolEnvelope(t, rec)
	if env == nil {
		t.Fatalf("no envelope: %s", rec.Body.String())
	}
	data, _ := env["data"].(map[string]any)
	return env["ok"] == true, data
}

// TestTestFailuresReturnsStructuredFailures writes a run record and the artifacts
// a failing replay leaves, then checks fw_test_failures reports them, redacts the
// messages, and refuses run IDs that are not run directories.
func TestTestFailuresReturnsStructuredFailures(t *testing.T) {
	h, project := testFailuresServer(t)
	const id = "run-0123456789abcdef"
	runDir := filepath.Join(project, ".fw", "test-artifacts", id)
	testDir := filepath.Join(runDir, "TestCheckout", "run-1")
	if err := os.MkdirAll(testDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rep := tools.TestRunResult{OK: false, Lanes: []tools.LaneResult{
		{Lane: "unit", OK: true},
		{Lane: "race", OK: false, Diagnostics: []diag.Diagnostic{{Code: "FW-TEST-FAIL", Severity: "error", Message: "token sk_live_abc failed"}}},
	}}
	raw, _ := json.Marshal(rep)
	if err := os.WriteFile(filepath.Join(runDir, testRunRecordName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	failure := `{"test":"TestCheckout","error":"replay: final DOM hash mismatch for ada@example.com",
	  "divergence":{"seq":1,"kind":"click","expected":"fnv1a64:0000000000000001","got":"fnv1a64:0000000000000002"},
	  "finalDOMHash":"fnv1a64:0000000000000002","steps":[{"seq":1}]}`
	for name, body := range map[string]string{"failure.json": failure, "dom.html": "<p>x</p>", "session.fwreplay.json": `{"formatVersion":1}`} {
		if err := os.WriteFile(filepath.Join(testDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ok, data := callTestFailures(t, h, map[string]any{"runId": id})
	if !ok {
		t.Fatalf("fw_test_failures failed: %v", data)
	}
	if data["ok"] != false {
		t.Errorf("run ok = %v, want false", data["ok"])
	}
	lanes, _ := data["failedLanes"].([]any)
	if len(lanes) != 1 {
		t.Fatalf("failed lanes = %v, want only race", lanes)
	}
	if msg := lanes[0].(map[string]any)["diagnostics"].([]any)[0].(map[string]any)["message"].(string); strings.Contains(msg, "sk_live_abc") {
		t.Errorf("lane diagnostic not redacted: %q", msg)
	}
	failures, _ := data["failures"].([]any)
	if len(failures) != 1 {
		t.Fatalf("failures = %v, want one", failures)
	}
	f := failures[0].(map[string]any)
	if f["test"] != "TestCheckout" || f["stepCount"].(float64) != 1 {
		t.Errorf("failure = %v", f)
	}
	if strings.Contains(f["error"].(string), "ada@example.com") {
		t.Errorf("error not redacted: %v", f["error"])
	}
	arts, _ := f["artifacts"].(map[string]any)
	for _, key := range []string{"failure", "dom", "session"} {
		if _, ok := arts[key]; !ok {
			t.Errorf("artifacts lack %s: %v", key, arts)
		}
	}
	if d, _ := f["divergence"].(map[string]any); d["seq"] != float64(1) {
		t.Errorf("divergence = %v", f["divergence"])
	}

	for _, bad := range []string{"../etc", "run-zz", ""} {
		if ok, _ := callTestFailures(t, h, map[string]any{"runId": bad}); ok {
			t.Errorf("runId %q accepted", bad)
		}
	}
	if ok, _ := callTestFailures(t, h, map[string]any{"runId": "run-ffffffffffffffff"}); ok {
		t.Error("a run that never finished was reported")
	}
}
