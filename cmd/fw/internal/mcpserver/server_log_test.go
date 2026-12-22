package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

// serverLogStub is a hub that supervises an app server with fixed output. It
// embeds RuntimeHub, so only the methods the server-log tools reach are set.
type serverLogStub struct {
	RuntimeHub
	lines   []ServerLogLine
	failure string
}

func (h serverLogStub) ServerLog(n int) []ServerLogLine {
	if n > 0 && len(h.lines) > n {
		return h.lines[len(h.lines)-n:]
	}
	return h.lines
}

func (h serverLogStub) ServerStartupFailure() string { return h.failure }

func (h serverLogStub) CrashReport(string) (*CrashReport, error) { return nil, nil }

// serverPanicOutput is the output of an app server whose goroutine panicked
// after it was up, as the dev server captures it.
var serverPanicOutput = []ServerLogLine{
	{Seq: 1, Stream: "stdout", Text: "listening on 127.0.0.1:9"},
	{Seq: 2, Stream: "stderr", Text: "panic: FW-SEC-TEST: boom after start"},
	{Seq: 3, Stream: "stderr", Text: ""},
	{Seq: 4, Stream: "stderr", Text: "goroutine 19 [running]:"},
	{Seq: 5, Stream: "stderr", Text: "main.main.func2.1()"},
}

func TestServerLogToolReturnsLinesPanicAndStartupFailure(t *testing.T) {
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: "rec-test-token",
		Runtime: serverLogStub{lines: serverPanicOutput, failure: "upstream server exited during startup: exit status 2"}})

	_, env := callToolJSONRPC(t, srv.HTTPHandler(), 1, "fw_server_log", map[string]any{"lines": 3})
	data := envelopeData(t, env)
	if got := len(data.Lines); got != 3 {
		t.Errorf("lines = %d, want the last 3", got)
	}
	if data.Lines[0].Seq != 3 {
		t.Errorf("first line seq = %d, want 3 (oldest of the newest 3)", data.Lines[0].Seq)
	}
	wantPanic := "panic: FW-SEC-TEST: boom after start\n\ngoroutine 19 [running]:\nmain.main.func2.1()"
	if data.Panic != wantPanic {
		t.Errorf("panic = %q, want %q", data.Panic, wantPanic)
	}
	if !strings.Contains(data.StartupFailure, "exited during startup") {
		t.Errorf("startupFailure = %q", data.StartupFailure)
	}
}

func TestCrashReportCarriesServerOutput(t *testing.T) {
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: "rec-test-token",
		Runtime: serverLogStub{lines: serverPanicOutput}})

	_, env := callToolJSONRPC(t, srv.HTTPHandler(), 1, "fw_crash_report", map[string]any{})
	data, _ := env["data"].(map[string]any)
	server, ok := data["server"].(map[string]any)
	if !ok {
		t.Fatalf("fw_crash_report has no server section: %v", env)
	}
	if panicText, _ := server["panic"].(string); !strings.Contains(panicText, "boom after start") {
		t.Errorf("server.panic = %q, want the server panic", panicText)
	}
}

func TestBuildFailureCarriesServerOutput(t *testing.T) {
	// A project with no client package fails the build at once, so the error
	// path is the one that must still carry the server output.
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: "rec-test-token",
		Runtime: serverLogStub{lines: serverPanicOutput}})

	rpc, _ := callToolJSONRPC(t, srv.HTTPHandler(), 1, "fw_build", map[string]any{"profile": "dev"})
	raw, err := json.Marshal(rpc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "boom after start") {
		t.Errorf("fw_build failure does not carry the server output: %s", raw)
	}
}

// envelopeData decodes the data of a successful tool envelope.
func envelopeData(t *testing.T, env map[string]any) ServerLogData {
	t.Helper()
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Data ServerLogData `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode envelope %s: %v", raw, err)
	}
	return out.Data
}
