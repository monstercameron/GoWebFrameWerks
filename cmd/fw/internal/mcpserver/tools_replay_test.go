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

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func newReplayTestServer(t *testing.T) (*Server, string, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}
	srv := New(Options{
		ProjectDir: dir,
		MCPToken:   "replay-test-token",
	})
	srv.registerReplayTools()
	return srv, dir, srv.HTTPHandler()
}

func callReplayTool(t *testing.T, h http.Handler, id int, tool string, args map[string]any) (rpcResponse, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer replay-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP status for %s got %d, want %d (body=%s)", tool, rec.Code, http.StatusOK, rec.Body.String())
	}
	return decodeToolEnvelope(t, rec)
}

func sampleReplayJSON() string {
	return `{
		"formatVersion": 1,
		"appVersion": "2.0.0",
		"initialURL": "/checkout",
		"initialLocale": "en-US",
		"seed": 7,
		"steps": [
			{"seq": 1, "offsetMs": 0, "kind": "input", "selector": "label:Email", "value": "ada@example.com"},
			{"seq": 2, "offsetMs": 15, "kind": "click", "selector": "role:button:Increment"},
			{"seq": 3, "offsetMs": 30, "kind": "submit", "selector": "testid:checkout-form"},
			{"seq": 4, "offsetMs": 45, "kind": "timer_advance", "value": "250"},
			{"seq": 5, "offsetMs": 60, "kind": "online", "value": "false"},
			{"seq": 6, "offsetMs": 75, "kind": "reduced_motion", "value": "true"},
			{"seq": 7, "offsetMs": 90, "kind": "navigate", "target": "/done"}
		],
		"expectedError": "none",
		"expectedDOMHash": "fnv1a64:0123456789abcdef"
	}`
}

func TestReplayInspectAndPathSecurity(t *testing.T) {
	_, dir, h := newReplayTestServer(t)

	replayDir := filepath.Join(dir, "replays")
	if err := os.MkdirAll(replayDir, 0o755); err != nil {
		t.Fatal(err)
	}
	relFile := "replays/checkout.fwreplay.json"
	if err := os.WriteFile(filepath.Join(dir, relFile), []byte(sampleReplayJSON()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Write a decoy file outside the project root to verify traversal rejection.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "escape.fwreplay.json")
	if err := os.WriteFile(outsideFile, []byte(sampleReplayJSON()), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Valid project-scoped .fwreplay.json inspection.
	resp, env := callReplayTool(t, h, 1, "fw_replay_inspect", map[string]any{
		"path": relFile,
	})
	if resp.Error != nil {
		t.Fatalf("fw_replay_inspect rpc error: %+v", resp.Error)
	}
	if env["ok"] != true {
		b, _ := json.Marshal(env)
		t.Fatalf("fw_replay_inspect expected ok=true, got %s", b)
	}
	data := env["data"].(map[string]any)
	if got := int(data["formatVersion"].(float64)); got != 1 {
		t.Fatalf("formatVersion got %d, want 1", got)
	}
	if got := data["initialURL"]; got != "/checkout" {
		t.Fatalf("initialURL got %v, want /checkout", got)
	}
	if got := int(data["stepCount"].(float64)); got != 7 {
		t.Fatalf("stepCount got %d, want 7", got)
	}
	if got := data["expectedError"]; got != "none" {
		t.Fatalf("expectedError got %v, want none", got)
	}
	if got := data["expectedDOMHash"]; got != "fnv1a64:0123456789abcdef" {
		t.Fatalf("expectedDOMHash got %v, want fnv1a64:0123456789abcdef", got)
	}
	steps, ok := data["steps"].([]any)
	if !ok || len(steps) != 7 {
		t.Fatalf("steps len got %d, want 7", len(steps))
	}

	// 2. Reject path traversal, outside absolute path, wrong extension, and malformed JSON.
	badFile := filepath.Join(replayDir, "bad.fwreplay.json")
	if err := os.WriteFile(badFile, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(replayDir, "notes.txt")
	if err := os.WriteFile(otherFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	errCases := []struct {
		name     string
		path     string
		wantCode string
	}{
		{name: "parent traversal", path: "../escape.fwreplay.json", wantCode: "FW-MCP-REPLAY-PATH"},
		{name: "absolute outside", path: outsideFile, wantCode: "FW-MCP-REPLAY-PATH"},
		{name: "wrong extension", path: "replays/notes.txt", wantCode: "FW-MCP-REPLAY-PATH"},
		{name: "missing file", path: "replays/missing.fwreplay.json", wantCode: "FW-MCP-REPLAY-READ"},
		{name: "malformed json", path: "replays/bad.fwreplay.json", wantCode: "FW-MCP-REPLAY-DECODE"},
	}

	for i, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, env := callReplayTool(t, h, 10+i, "fw_replay_inspect", map[string]any{
				"path": tc.path,
			})
			if resp.Error != nil {
				t.Fatalf("unexpected rpc error: %+v", resp.Error)
			}
			if env["ok"] != false {
				t.Fatalf("expected ok=false, got %+v", env)
			}
			if got := env["code"]; got != tc.wantCode {
				t.Fatalf("code got %v, want %q", got, tc.wantCode)
			}
		})
	}
}

func TestReplayToTestFromPathAndInline(t *testing.T) {
	_, dir, h := newReplayTestServer(t)

	relFile := "bug.fwreplay.json"
	if err := os.WriteFile(filepath.Join(dir, relFile), []byte(sampleReplayJSON()), 0o644); err != nil {
		t.Fatal(err)
	}

	for i, tc := range []struct {
		name string
		args map[string]any
	}{
		{
			name: "from project path",
			args: map[string]any{
				"path":        relFile,
				"packageName": "checkout_test",
				"testName":    "TestCheckoutBug",
			},
		},
		{
			name: "from inline sessionJson",
			args: map[string]any{
				"sessionJson": sampleReplayJSON(),
				"packageName": "checkout_test",
				"testName":    "TestCheckoutBug",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, env := callReplayTool(t, h, 20+i, "fw_replay_to_test", tc.args)
			if resp.Error != nil {
				t.Fatalf("fw_replay_to_test rpc error: %+v", resp.Error)
			}
			if env["ok"] != true {
				t.Fatalf("fw_replay_to_test expected ok=true, got %+v", env)
			}
			data := env["data"].(map[string]any)
			if got := int(data["stepCount"].(float64)); got != 7 {
				t.Fatalf("stepCount got %d, want 7", got)
			}
			code, _ := data["goTestCode"].(string)
			if code == "" {
				t.Fatal("expected non-empty goTestCode")
			}

			if _, err := parser.ParseFile(token.NewFileSet(), "checkout_bug_test.go", code, parser.AllErrors); err != nil {
				t.Fatalf("generated goTestCode failed go/parser: %v\n%s", err, code)
			}
			for _, want := range []string{
				"package checkout_test",
				"func TestCheckoutBug(t *testing.T)",
				`testkit.New(t, testkit.InitialURL("/checkout"), testkit.WithLocale("en-US"))`,
				`dom.ByLabel("Email").Input("ada@example.com")`,
				`dom.ByRole("button", "Increment").Click()`,
				`dom.ByTestID("checkout-form").Submit()`,
				`env.Clock().Advance(250 * time.Millisecond)`,
				`env.SetOnline(false)`,
				`env.SetReducedMotion(true)`,
				`dom = env.HydrateSSR("/done")`,
				"env.AssertNoLeaks()",
			} {
				if !strings.Contains(code, want) {
					t.Errorf("goTestCode missing %q\n%s", want, code)
				}
			}
		})
	}

	// Reject path traversal on fw_replay_to_test as well.
	resp, env := callReplayTool(t, h, 30, "fw_replay_to_test", map[string]any{
		"path": "../../secret.fwreplay.json",
	})
	if resp.Error != nil {
		t.Fatalf("unexpected rpc error: %+v", resp.Error)
	}
	if env["ok"] != false || env["code"] != "FW-MCP-REPLAY-PATH" {
		t.Fatalf("expected FW-MCP-REPLAY-PATH rejection, got %+v", env)
	}
}
