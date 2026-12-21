package mcpserver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

// bugReplayTarget is the fw_debug_start target of the bugapp replay.
func bugReplayTarget() map[string]any {
	return map[string]any{"replay": map[string]any{
		"file":       "bug.fwreplay.json",
		"appFactory": "bugapp.NewApp()",
		"imports":    []any{"example.com/bugapp"},
	}}
}

// TestReplayDebugTestRunsWithoutADebugger proves the test fw generates for a
// replay compiles against the framework and passes natively, so a failure
// under dlv is the debugger's, not the generator's.
func TestReplayDebugTestRunsWithoutADebugger(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the framework")
	}
	bug := delvetest.WriteBugApp(t)
	plan, err := delve.Target{Replay: &delve.ReplayTarget{File: bug.Replay, AppFactory: "bugapp.NewApp()", Imports: []string{"example.com/bugapp"}}}.Prepare(bug.Dir, RenderReplayTest, false)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	defer func() {
		for _, fn := range plan.Cleanup {
			fn()
		}
	}()
	cmd := exec.Command("go", "test", "-count=1", "-run", plan.Run, "./"+plan.Pkg)
	cmd.Dir = bug.Dir
	if out, err := cmd.CombinedOutput(); err != nil {
		src, _ := os.ReadFile(plan.Generated)
		t.Fatalf("go test of the generated replay test failed: %v\n%s\n--- generated ---\n%s", err, out, src)
	}
}

// TestDebugReplayShowsTheWrongValue is the issue's scenario: an agent takes a
// recorded .fwreplay.json, starts it under Delve, breaks in the component's
// click handler, reads the locals and sees the wrong value.
func TestDebugReplayShowsTheWrongValue(t *testing.T) {
	if _, err := delve.FindDlv(); err != nil {
		t.Skipf("dlv is not available: %v", err)
	}
	bug := delvetest.WriteBugApp(t)
	srv := New(Options{ProjectDir: bug.Dir, Config: config.Default(), MCPToken: "obs-test-token"})
	t.Cleanup(func() { srv.Close(context.Background()) })
	h := srv.HTTPHandler()
	lease := acquireObserveTestLease(t, h)
	call := func(id int, name string, args map[string]any) map[string]any {
		t.Helper()
		resp, _, env := callObserveTool(t, h, id, name, args)
		if resp.Error != nil {
			t.Fatalf("%s rpc error: %+v", name, resp.Error)
		}
		return env
	}

	start := call(1, "fw_debug_start", map[string]any{
		"leaseId":     lease,
		"target":      bugReplayTarget(),
		"breakpoints": []any{map[string]any{"file": "bugapp.go", "line": bug.BreakLine}},
		"timeoutMs":   300000,
	})
	data := envData(t, start)
	id := data["debugSessionId"].(string)
	dlvPID, prog := int(data["dlvPid"].(float64)), int(data["debuggeePid"].(float64))
	if _, err := os.Stat(filepath.Join(bug.Dir, ".fw", "debug")); err != nil {
		t.Errorf("the generated replay package should exist while the session runs: %v", err)
	}

	stop := envData(t, call(2, "fw_debug_continue", map[string]any{"id": id, "timeoutMs": 120000}))["stop"].(map[string]any)
	loc, _ := stop["location"].(map[string]any)
	if stop["reason"] != "breakpoint" || loc == nil || loc["line"] != float64(bug.BreakLine) || !strings.HasSuffix(loc["file"].(string), "bugapp.go") {
		t.Fatalf("continue stopped with %v, want the breakpoint at bugapp.go:%d in the click handler", stop, bug.BreakLine)
	}

	state := envData(t, call(3, "fw_debug_state", map[string]any{"id": id}))
	frame := state["stack"].([]any)[0].(map[string]any)
	values := map[string]string{}
	for _, v := range frame["locals"].([]any) {
		m := v.(map[string]any)
		values[m["name"].(string)], _ = m["value"].(string)
	}
	if values["before"] != "0" || values["next"] != "2" {
		t.Fatalf("handler locals = %v, want before=0 and the wrong next=2 (the +1 button added 2)", values)
	}
	if fn, _ := frame["location"].(map[string]any)["function"].(string); !strings.Contains(fn, "bugapp.NewApp") {
		t.Errorf("top frame is %q, want the click handler closure inside bugapp.NewApp", fn)
	}

	if val := envData(t, call(4, "fw_debug_eval", map[string]any{"id": id, "expr": "next"}))["value"].(map[string]any); val["value"] != "2" {
		t.Errorf("eval next = %v, want 2", val)
	}
	if _, res, env := callObserveTool(t, h, 5, "fw_debug_eval", map[string]any{"id": id, "expr": "bump(before)"}); !res.IsError || env["code"] != "FW-DEBUG-EVAL-REFUSED" {
		t.Errorf("eval of a call = %v, want FW-DEBUG-EVAL-REFUSED", env)
	}

	end := envData(t, call(6, "fw_debug_continue", map[string]any{"id": id, "timeoutMs": 120000}))["stop"].(map[string]any)
	if end["exited"] != true || end["exitStatus"] != float64(0) {
		t.Errorf("final continue = %v, want the replay test to finish with status 0", end)
	}

	call(7, "fw_debug_stop", map[string]any{"id": id, "leaseId": lease})
	waitPIDGone(t, "dlv", dlvPID)
	waitPIDGone(t, "test process", prog)
	// .fw itself may exist (the write lease keeps its lock there); the generated
	// package and the debugger's test binary must not.
	if _, err := os.Stat(filepath.Join(bug.Dir, ".fw", "debug")); !os.IsNotExist(err) {
		t.Errorf("stopping the session left the generated package behind (stat err %v)", err)
	}
	if left, _ := filepath.Glob(filepath.Join(bug.Dir, "*.test*")); len(left) != 0 {
		t.Errorf("a test binary was left in the project: %v", left)
	}
}
