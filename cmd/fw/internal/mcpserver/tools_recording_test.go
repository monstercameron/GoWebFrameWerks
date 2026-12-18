package mcpserver

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

type stubRecordingRuntime struct {
	sessions []SessionInfo
	signals  []SignalSnapshot
	causal   []CausalEvent
}

func (r *stubRecordingRuntime) Status() RuntimeStatus   { return RuntimeStatus{Running: true} }
func (r *stubRecordingRuntime) Sessions() []SessionInfo { return r.sessions }
func (r *stubRecordingRuntime) Signals(string) ([]SignalSnapshot, error) {
	return r.signals, nil
}
func (r *stubRecordingRuntime) GetSignal(_, key string) (SignalSnapshot, error) {
	for _, s := range r.signals {
		if s.Key == key {
			return s, nil
		}
	}
	return SignalSnapshot{}, nil
}
func (r *stubRecordingRuntime) SetSignal(_ context.Context, _, key string, val any) (SignalSnapshot, error) {
	return SignalSnapshot{Key: key, Value: val}, nil
}
func (r *stubRecordingRuntime) OwnerTree(string) (OwnerNode, error) { return OwnerNode{}, nil }
func (r *stubRecordingRuntime) Navigate(context.Context, string, string) error {
	return nil
}
func (r *stubRecordingRuntime) Reload(context.Context, string, bool) error { return nil }
func (r *stubRecordingRuntime) CausalTrace(string) ([]CausalEvent, error)  { return r.causal, nil }
func (r *stubRecordingRuntime) CrashReport(string) (*CrashReport, error)   { return nil, nil }

func newRecordingTestServer(t *testing.T, rt RuntimeHub) (*Server, string, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}
	srv := New(Options{
		ProjectDir: dir,
		MCPToken:   "rec-test-token",
		Runtime:    rt,
	})
	srv.registerRecordingTools()
	return srv, dir, srv.HTTPHandler()
}

func callToolJSONRPC(t *testing.T, h http.Handler, id int, tool string, args map[string]any) (rpcResponse, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer rec-test-token", "/_fw/mcp", map[string]any{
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

func TestRecordingStartRecordStopExport(t *testing.T) {
	rt := &stubRecordingRuntime{
		sessions: []SessionInfo{{ID: "sess-1", URL: "/items/42"}},
		signals:  []SignalSnapshot{{Key: "count", TypeTag: "int", Value: 2}},
		causal: []CausalEvent{
			{Kind: "click", Target: "testid:save-btn"},
			{Kind: "effect", Target: "saveEffect", Detail: "ran"},
		},
	}
	srv, dir, h := newRecordingTestServer(t, rt)

	// 1. Start recording (auto-resolves single active sessionId).
	resp, env := callToolJSONRPC(t, h, 1, "fw_recording_start", map[string]any{
		"label": "checkout flow",
	})
	if resp.Error != nil {
		t.Fatalf("fw_recording_start error: %+v", resp.Error)
	}
	data := env["data"].(map[string]any)
	recID, _ := data["recordingId"].(string)
	if !strings.HasPrefix(recID, "rec-") {
		t.Fatalf("recordingId got %q, want rec- prefix", recID)
	}
	if got := data["sessionId"]; got != "sess-1" {
		t.Fatalf("sessionId got %v, want %q", got, "sess-1")
	}
	if got, _ := data["startedAt"].(string); got == "" {
		t.Fatal("startedAt should be non-empty")
	}

	// 2. Record user/runtime actions into the active recording.
	stepsToRecord := []recordingStep{
		{Kind: "navigate", Target: "/items/42"},
		{Kind: "input", Selector: "label:Email", Value: "a@b.com"},
		{Kind: "click", Selector: "role:button:Increment"},
		{Kind: "signal_set", Target: "count", Value: 2},
	}
	for _, st := range stepsToRecord {
		if !srv.recordings().record("sess-1", st) {
			t.Fatalf("failed to record step %+v", st)
		}
	}

	// 3. Stop recording and verify captured steps + live runtime snapshots.
	resp, env = callToolJSONRPC(t, h, 2, "fw_recording_stop", map[string]any{
		"recordingId": recID,
	})
	if resp.Error != nil {
		t.Fatalf("fw_recording_stop error: %+v", resp.Error)
	}
	stopData := env["data"].(map[string]any)
	if got := int(stopData["stepCount"].(float64)); got != 5 {
		t.Fatalf("stepCount got %d, want 5", got)
	}
	if _, ok := stopData["signals"]; !ok {
		t.Fatal("expected live signals snapshot in stop response")
	}
	if _, ok := stopData["causalEvents"]; !ok {
		t.Fatal("expected causalEvents snapshot in stop response")
	}

	// Recording after stop must be rejected.
	if srv.recordings().record("sess-1", recordingStep{Kind: "click", Selector: "testid:late"}) {
		t.Fatal("expected record after stop to return false")
	}

	// 4. Dry-run export without lease.
	resp, env = callToolJSONRPC(t, h, 3, "fw_export_test", map[string]any{
		"recordingId": recID,
		"testName":    "TestCheckoutFlow",
		"packageName": "app_test",
		"outPath":     "tests/checkout_flow_test.go",
		"dryRun":      true,
	})
	if resp.Error != nil {
		t.Fatalf("fw_export_test dryRun error: %+v", resp.Error)
	}
	dryData := env["data"].(map[string]any)
	if dryData["written"] != false {
		t.Fatalf("dryRun written got %v, want false", dryData["written"])
	}
	code, _ := dryData["code"].(string)
	diff, _ := dryData["diff"].(string)
	if code == "" || diff == "" {
		t.Fatalf("expected non-empty code and diff in dryRun response")
	}

	// Verify generated code parses cleanly and uses expected testkit APIs.
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "checkout_flow_test.go", code, parser.AllErrors); err != nil {
		t.Fatalf("generated code failed go/parser: %v\n%s", err, code)
	}
	for _, want := range []string{
		"package app_test",
		"func TestCheckoutFlow(t *testing.T)",
		"testkit.New(",
		"env.HydrateSSR(",
		`dom.ByLabel("Email").Input("a@b.com")`,
		`dom.ByRole("button", "Increment").Click()`,
		`dom.ByTestID("save-btn").Click()`,
		"env.Flush()",
		"env.AssertNoLeaks()",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated code missing %q\n%s", want, code)
		}
	}

	// Ensure dryRun did not write to disk.
	outFile := filepath.Join(dir, "tests", "checkout_flow_test.go")
	if _, err := os.Stat(outFile); !os.IsNotExist(err) {
		t.Fatalf("dryRun should not write file %s", outFile)
	}

	// 5. Real write without lease must fail with CodeLeaseRequired.
	resp, _ = callToolJSONRPC(t, h, 4, "fw_export_test", map[string]any{
		"recordingId": recID,
		"testName":    "TestCheckoutFlow",
		"packageName": "app_test",
		"outPath":     "tests/checkout_flow_test.go",
		"dryRun":      false,
	})
	if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("expected CodeLeaseRequired (%d), got %+v", CodeLeaseRequired, resp.Error)
	}

	// 6. Acquire lease and write via os.Root.
	_, leaseEnv := callToolJSONRPC(t, h, 5, "fw_lease_acquire", map[string]any{
		"holder": "test-agent",
		"reason": "export recorded test",
		"ttlSec": 60,
	})
	leaseID := leaseEnv["data"].(map[string]any)["leaseId"].(string)

	resp, env = callToolJSONRPC(t, h, 6, "fw_export_test", map[string]any{
		"leaseId":     leaseID,
		"recordingId": recID,
		"testName":    "TestCheckoutFlow",
		"packageName": "app_test",
		"outPath":     "tests/checkout_flow_test.go",
		"dryRun":      false,
	})
	if resp.Error != nil {
		t.Fatalf("fw_export_test write error: %+v", resp.Error)
	}
	writeData := env["data"].(map[string]any)
	if writeData["written"] != true {
		t.Fatalf("written got %v, want true", writeData["written"])
	}
	diskBytes, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read exported file: %v", err)
	}
	if string(diskBytes) != code {
		t.Fatalf("written file content differs from returned code")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), outFile, diskBytes, parser.AllErrors); err != nil {
		t.Fatalf("written file failed go/parser: %v", err)
	}
}

func TestRecordingErrorsAndPathSafety(t *testing.T) {
	_, dir, h := newRecordingTestServer(t, nil)

	_, startEnv := callToolJSONRPC(t, h, 1, "fw_recording_start", map[string]any{
		"sessionId": "s1",
	})
	recID := startEnv["data"].(map[string]any)["recordingId"].(string)

	_, leaseEnv := callToolJSONRPC(t, h, 2, "fw_lease_acquire", map[string]any{
		"holder": "test-agent",
		"ttlSec": 60,
	})
	leaseID := leaseEnv["data"].(map[string]any)["leaseId"].(string)

	tests := []struct {
		name     string
		tool     string
		args     map[string]any
		wantCode string
	}{
		{
			name:     "stop unknown recording",
			tool:     "fw_recording_stop",
			args:     map[string]any{"recordingId": "rec-missing"},
			wantCode: "FW-MCP-RECORDING-NOT-FOUND",
		},
		{
			name:     "export unknown recording",
			tool:     "fw_export_test",
			args:     map[string]any{"recordingId": "rec-missing", "dryRun": true},
			wantCode: "FW-MCP-RECORDING-NOT-FOUND",
		},
		{
			name: "reject parent traversal outPath",
			tool: "fw_export_test",
			args: map[string]any{
				"leaseId":     leaseID,
				"recordingId": recID,
				"outPath":     "../outside_test.go",
				"dryRun":      false,
			},
			wantCode: "FW-MCP-EXPORT-PATH",
		},
		{
			name: "reject absolute outPath",
			tool: "fw_export_test",
			args: map[string]any{
				"leaseId":     leaseID,
				"recordingId": recID,
				"outPath":     filepath.Join(dir, "abs_test.go"),
				"dryRun":      false,
			},
			wantCode: "FW-MCP-EXPORT-PATH",
		},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, env := callToolJSONRPC(t, h, 10+i, tc.tool, tc.args)
			if resp.Error != nil {
				t.Fatalf("unexpected rpc error: %+v", resp.Error)
			}
			if env["ok"] != false {
				b, _ := json.Marshal(env)
				t.Fatalf("expected ok=false, got %s", b)
			}
			if got := env["code"]; got != tc.wantCode {
				t.Fatalf("error code got %v, want %q", got, tc.wantCode)
			}
		})
	}
}

func TestRecordingConcurrency(t *testing.T) {
	srv, _, h := newRecordingTestServer(t, nil)

	_, startEnv := callToolJSONRPC(t, h, 1, "fw_recording_start", map[string]any{
		"sessionId": "concurrent-sess",
	})
	recID := startEnv["data"].(map[string]any)["recordingId"].(string)

	const workers = 8
	const perWorker = 10
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				srv.recordings().record("concurrent-sess", recordingStep{
					Kind:     "click",
					Selector: "testid:btn",
				})
			}
		}()
	}
	wg.Wait()

	_, stopEnv := callToolJSONRPC(t, h, 2, "fw_recording_stop", map[string]any{
		"recordingId": recID,
	})
	got := int(stopEnv["data"].(map[string]any)["stepCount"].(float64))
	want := workers * perWorker
	if got != want {
		t.Fatalf("stepCount got %d, want %d", got, want)
	}
}

func TestRenderTestkitFileSanitizesNewlineCommentInjection(t *testing.T) {
	rec := recordingSession{
		ID:         "rec-1\npanic(\"id-injected\")",
		InitialURL: "/",
		Steps: []recordingStep{
			{
				Kind:   "signal_set",
				Target: "count\npanic(\"key-injected\")",
				Value:  "ok\r\npanic(\"val-injected\")",
			},
		},
		Signals: []SignalSnapshot{
			{
				Key:   "user\npanic(\"sigkey-injected\")",
				Value: "alice\r\npanic(\"sigval-injected\")",
			},
		},
	}

	code, err := renderTestkitFile(rec, "TestSanitizedComments", "app_test")
	if err != nil {
		t.Fatalf("renderTestkitFile() err = %v", err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sanitized_test.go", code, parser.AllErrors)
	if err != nil {
		t.Fatalf("generated code failed go/parser: %v\n%s", err, code)
	}
	// Ensure no non-comment line executes any injected panic(...).
	for _, line := range strings.Split(code, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "//") {
			continue
		}
		if strings.Contains(trim, "panic(") {
			t.Fatalf("comment newline injection escaped into Go code line %q:\n%s", line, code)
		}
	}
	_ = f
}
