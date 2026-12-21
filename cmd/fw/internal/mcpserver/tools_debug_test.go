package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

var debugScript = delvetest.Script{
	ExitStatus: 1,
	Stops: []delvetest.Stop{
		{Function: "app.(*Cart).Add", File: "/p/cart.go", Line: 12, Breakpoint: 1,
			Args:   []delve.Variable{{Name: "qty", Type: "int", Kind: 2, Value: "3"}},
			Locals: []delve.Variable{{Name: "total", Type: "int", Kind: 2, Value: "-5"}}},
		{Function: "app.(*Cart).Add", File: "/p/cart.go", Line: 13},
	},
	Evals: map[string]delve.Variable{"total": {Name: "total", Type: "int", Kind: 2, Value: "-5"}},
}

func newDelveTestServer(t *testing.T, fake string, script delvetest.Script) (*Server, http.Handler) {
	t.Helper()
	srv := New(Options{
		ProjectDir: t.TempDir(),
		Config:     config.Default(),
		MCPToken:   "obs-test-token",
		Debug:      delve.ManagerOptions{Dlv: fake, Env: delvetest.Env(t, script, "")},
	})
	t.Cleanup(func() { srv.Close(context.Background()) })
	return srv, srv.HTTPHandler()
}

func envData(t *testing.T, env map[string]any) map[string]any {
	t.Helper()
	if env["ok"] != true {
		t.Fatalf("tool failed: %v", env)
	}
	d, _ := env["data"].(map[string]any)
	return d
}

func waitPIDGone(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for delve.ProcessAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s (pid %d) is still running", what, pid)
		}
		<-time.After(20 * time.Millisecond) // an OS process exit has no channel to wait on
	}
}

func TestDebugToolsLifecycle(t *testing.T) {
	fake := delvetest.BuildFakeDlv(t)
	_, h := newDelveTestServer(t, fake, debugScript)

	if resp, _, _ := callObserveTool(t, h, 1, "fw_debug_start", map[string]any{"target": map[string]any{"test": map[string]any{"pkg": "./cart"}}}); resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("start without a lease = %+v, want CodeLeaseRequired", resp.Error)
	}
	lease := acquireObserveTestLease(t, h)

	call := func(id int, name string, args map[string]any) map[string]any {
		t.Helper()
		resp, _, env := callObserveTool(t, h, id, name, args)
		if resp.Error != nil {
			t.Fatalf("%s rpc error: %+v", name, resp.Error)
		}
		return env
	}

	env := call(2, "fw_debug_start", map[string]any{
		"leaseId":     lease,
		"target":      map[string]any{"test": map[string]any{"pkg": "./cart", "run": "^TestAdd$"}},
		"breakpoints": []any{map[string]any{"file": "cart.go", "line": 12}},
	})
	data := envData(t, env)
	id, _ := data["debugSessionId"].(string)
	dlvPID, prog := int(data["dlvPid"].(float64)), int(data["debuggeePid"].(float64))
	if id == "" || dlvPID == 0 || prog == 0 {
		t.Fatalf("start data = %v, want a session id and both PIDs", data)
	}
	if bps, _ := data["breakpoints"].([]any); len(bps) != 1 {
		t.Fatalf("start breakpoints = %v, want 1", data["breakpoints"])
	}

	list := envData(t, call(3, "fw_debug_list", map[string]any{}))
	if sessions, _ := list["sessions"].([]any); len(sessions) != 1 {
		t.Fatalf("list = %v, want 1 session", list)
	}

	// Break and clear a second breakpoint.
	brk := envData(t, call(4, "fw_debug_break", map[string]any{"id": id, "file": "cart.go", "line": 13, "condition": "qty > 1"}))
	bpID := int(brk["breakpoint"].(map[string]any)["id"].(float64))
	cleared := envData(t, call(5, "fw_debug_clear", map[string]any{"id": id, "breakpointId": bpID}))
	if cleared["cleared"] != float64(bpID) {
		t.Fatalf("clear = %v, want breakpoint %d cleared", cleared, bpID)
	}

	stop := envData(t, call(6, "fw_debug_continue", map[string]any{"id": id}))["stop"].(map[string]any)
	if stop["reason"] != "breakpoint" || stop["location"].(map[string]any)["line"] != float64(12) {
		t.Fatalf("continue stop = %v, want the breakpoint at line 12", stop)
	}

	state := envData(t, call(7, "fw_debug_state", map[string]any{"id": id, "depth": 2}))
	frame0 := state["stack"].([]any)[0].(map[string]any)
	locals := frame0["locals"].([]any)
	if state["status"] != "stopped" || len(locals) != 1 || locals[0].(map[string]any)["value"] != "-5" {
		t.Fatalf("state = %v, want stopped with total=-5", state)
	}
	if args := frame0["args"].([]any); args[0].(map[string]any)["name"] != "qty" {
		t.Fatalf("args = %v, want qty", args)
	}

	val := envData(t, call(8, "fw_debug_eval", map[string]any{"id": id, "expr": "total"}))["value"].(map[string]any)
	if val["value"] != "-5" {
		t.Fatalf("eval total = %v, want -5", val)
	}
	for _, expr := range []string{"cart.Total()", "f()", "total = 3"} {
		_, res, refused := callObserveTool(t, h, 9, "fw_debug_eval", map[string]any{"id": id, "expr": expr})
		if !res.IsError || refused["code"] != "FW-DEBUG-EVAL-REFUSED" {
			t.Fatalf("eval %q = %v, want FW-DEBUG-EVAL-REFUSED", expr, refused)
		}
	}

	step := envData(t, call(10, "fw_debug_step", map[string]any{"id": id, "kind": "over"}))["stop"].(map[string]any)
	if step["reason"] != "step" || step["location"].(map[string]any)["line"] != float64(13) {
		t.Fatalf("step stop = %v, want a step to line 13", step)
	}
	if _, res, bad := callObserveTool(t, h, 11, "fw_debug_step", map[string]any{"id": id, "kind": "sideways"}); !res.IsError || bad["code"] != "FW-MCP-INVALID-PARAMS" {
		t.Fatalf("step sideways = %v, want FW-MCP-INVALID-PARAMS", bad)
	}

	end := envData(t, call(12, "fw_debug_continue", map[string]any{"id": id}))["stop"].(map[string]any)
	if end["exited"] != true || end["exitStatus"] != float64(1) {
		t.Fatalf("final continue = %v, want exited with status 1", end)
	}
	after := envData(t, call(13, "fw_debug_state", map[string]any{"id": id}))
	if after["status"] != "exited" {
		t.Fatalf("state after the exit = %v, want status exited", after)
	}

	stopped := envData(t, call(14, "fw_debug_stop", map[string]any{"id": id, "leaseId": lease}))
	if stopped["stopped"] != true {
		t.Fatalf("stop = %v", stopped)
	}
	waitPIDGone(t, "dlv", dlvPID)
	waitPIDGone(t, "debuggee", prog)
	if _, res, gone := callObserveTool(t, h, 15, "fw_debug_state", map[string]any{"id": id}); !res.IsError || gone["code"] != "FW-DEBUG-UNKNOWN" {
		t.Fatalf("state of a stopped session = %v, want FW-DEBUG-UNKNOWN", gone)
	}
}

func TestDebugToolsErrors(t *testing.T) {
	fake := delvetest.BuildFakeDlv(t)
	_, h := newDelveTestServer(t, fake, debugScript)
	lease := acquireObserveTestLease(t, h)
	start := func(target map[string]any) map[string]any {
		t.Helper()
		_, res, env := callObserveTool(t, h, 1, "fw_debug_start", map[string]any{"leaseId": lease, "target": target})
		if !res.IsError {
			t.Fatalf("start(%v) succeeded: %v", target, env)
		}
		return env
	}
	test := func(pkg string) map[string]any { return map[string]any{"test": map[string]any{"pkg": pkg}} }

	for _, tc := range []struct {
		name   string
		target map[string]any
		want   string
	}{
		{"flag as package", test("-gcflags=x"), "FW-DEBUG-TARGET"},
		{"no package", map[string]any{"test": map[string]any{}}, "FW-DEBUG-TARGET"},
		{"empty target", map[string]any{}, "FW-DEBUG-TARGET"},
		{"replay without a factory", map[string]any{"replay": map[string]any{"file": "a.fwreplay.json"}}, "FW-DEBUG-TARGET"},
		{"replay outside the project", map[string]any{"replay": map[string]any{"file": "../x.fwreplay.json", "appFactory": "a()"}}, "FW-DEBUG-TARGET"},
		{"replay with the wrong suffix", map[string]any{"replay": map[string]any{"file": "a.json", "appFactory": "a()"}}, "FW-DEBUG-TARGET"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := start(tc.target)["code"]; got != tc.want {
				t.Errorf("code = %v, want %s", got, tc.want)
			}
		})
	}

	for _, name := range []string{"fw_debug_break", "fw_debug_clear", "fw_debug_continue", "fw_debug_step", "fw_debug_state", "fw_debug_eval"} {
		t.Run(name+" without an id", func(t *testing.T) {
			_, res, env := callObserveTool(t, h, 2, name, map[string]any{"kind": "over", "expr": "x", "file": "a.go", "line": 1})
			if !res.IsError || env["code"] != "FW-MCP-INVALID-PARAMS" {
				t.Errorf("%s = %v, want FW-MCP-INVALID-PARAMS", name, env)
			}
		})
		t.Run(name+" with an unknown id", func(t *testing.T) {
			_, res, env := callObserveTool(t, h, 3, name, map[string]any{"id": "dbg-99", "kind": "over", "expr": "x", "file": "a.go", "line": 1})
			if !res.IsError || env["code"] != "FW-DEBUG-UNKNOWN" {
				t.Errorf("%s = %v, want FW-DEBUG-UNKNOWN", name, env)
			}
		})
	}
	if _, res, env := callObserveTool(t, h, 4, "fw_debug_stop", map[string]any{"leaseId": lease, "id": "dbg-99"}); !res.IsError || env["code"] != "FW-DEBUG-UNKNOWN" {
		t.Errorf("stop of an unknown id = %v, want FW-DEBUG-UNKNOWN", env)
	}
}

func TestDebugStartReportsMissingDlv(t *testing.T) {
	srv := New(Options{ProjectDir: t.TempDir(), Config: config.Default(), MCPToken: "obs-test-token",
		Debug: delve.ManagerOptions{Dlv: filepath.Join(t.TempDir(), "no-such-dlv")}})
	h := srv.HTTPHandler()
	lease := acquireObserveTestLease(t, h)
	_, res, env := callObserveTool(t, h, 1, "fw_debug_start", map[string]any{"leaseId": lease, "target": map[string]any{"test": map[string]any{"pkg": "."}}})
	if !res.IsError || env["code"] != "FW-DEBUG-DLV-MISSING" {
		t.Fatalf("start = %v, want FW-DEBUG-DLV-MISSING", env)
	}
	if hint, _ := env["hint"].(string); !strings.Contains(hint, "go install github.com/go-delve/delve/cmd/dlv@latest") {
		t.Errorf("hint = %q, want the install command", hint)
	}
}

func TestDebugSessionCap(t *testing.T) {
	fake := delvetest.BuildFakeDlv(t)
	srv, h := newDelveTestServer(t, fake, debugScript)
	lease := acquireObserveTestLease(t, h)
	target := map[string]any{"test": map[string]any{"pkg": "./cart"}}
	for i := 0; i < delve.DefaultMaxSessions; i++ {
		_, res, env := callObserveTool(t, h, i+1, "fw_debug_start", map[string]any{"leaseId": lease, "target": target})
		if res.IsError {
			t.Fatalf("start %d failed: %v", i, env)
		}
	}
	_, res, env := callObserveTool(t, h, 9, "fw_debug_start", map[string]any{"leaseId": lease, "target": target})
	if !res.IsError || env["code"] != "FW-DEBUG-LIMIT" {
		t.Fatalf("third start = %v, want FW-DEBUG-LIMIT", env)
	}

	// Closing the server stops every session by PID.
	var pids []int
	for _, s := range srv.DebugManager().List() {
		pids = append(pids, s.DlvPID, s.DebuggeePID)
	}
	srv.Close(context.Background())
	for _, pid := range pids {
		waitPIDGone(t, "process", pid)
	}
}

// TestDebugSessionsStopWhenStdioEnds proves the sessions die with the MCP
// server's context, which is how `fw mcp` ends.
func TestDebugSessionsStopWhenStdioEnds(t *testing.T) {
	fake := delvetest.BuildFakeDlv(t)
	pr, pw := io.Pipe()
	srv := New(Options{ProjectDir: t.TempDir(), Config: config.Default(), In: pr, Out: io.Discard,
		Debug: delve.ManagerOptions{Dlv: fake, Env: delvetest.Env(t, debugScript, "")}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ServeStdio(ctx) }()

	params, _ := json.Marshal(map[string]any{
		"name":      "fw_debug_start",
		"arguments": map[string]any{"target": map[string]any{"test": map[string]any{"pkg": "./cart"}}},
	})
	// ServeStdio acquires its lease asynchronously; retry until the call is accepted.
	var started bool
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline) && !started; {
		res, rpcErr := srv.dispatch(ctx, "tools/call", params)
		if rpcErr == nil {
			if r, ok := res.(mcpToolCallResult); ok && !r.IsError {
				started = true
			}
		}
		if !started {
			<-time.After(10 * time.Millisecond)
		}
	}
	if !started {
		cancel()
		t.Fatal("fw_debug_start never succeeded over stdio")
	}
	infos := srv.DebugManager().List()
	if len(infos) != 1 {
		cancel()
		t.Fatalf("sessions = %+v, want 1", infos)
	}
	dlvPID, prog := infos[0].DlvPID, infos[0].DebuggeePID

	_ = pw.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	waitPIDGone(t, "dlv", dlvPID)
	waitPIDGone(t, "debuggee", prog)
}

func TestRenderReplayTestAddsImportsAndFactory(t *testing.T) {
	raw := []byte(`{"formatVersion":1,"initialURL":"/","steps":[{"seq":1,"kind":"click","selector":"role:button:Add"}],"expectedError":"boom"}`)
	src, err := RenderReplayTest(raw, delve.ReplayOptions{PackageName: "replay", TestName: "TestFWDebugReplayAB12", AppFactory: "myapp.New()", Imports: []string{"example.com/m/myapp"}})
	if err != nil {
		t.Fatalf("RenderReplayTest: %v", err)
	}
	for _, want := range []string{"package replay", "func TestFWDebugReplayAB12(t *testing.T)", `"example.com/m/myapp"`, "testkit.WithApp(myapp.New())", `dom.ByRole("button", "Add").Click()`} {
		if !strings.Contains(src, want) {
			t.Errorf("generated test lacks %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, "t.Skip") {
		t.Errorf("a test with an appFactory must not skip:\n%s", src)
	}
	// The exported test and the debugged test come from one generator.
	exported, err := renderReplayRegressionTest("replay", "TestFWDebugReplayAB12", mustDecode(t, raw), "myapp.New()")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(src, "\t\"example.com/m/myapp\"\n", "") != exported {
		t.Errorf("RenderReplayTest differs from renderReplayRegressionTest beyond the import:\n%s\nvs\n%s", src, exported)
	}
}

func mustDecode(t *testing.T, raw []byte) replaySession {
	t.Helper()
	s, err := decodeReplaySession(raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
