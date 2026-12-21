package delve_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

// waitGone fails the test unless the process with pid has exited by deadline.
func waitGone(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for delve.ProcessAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s (pid %d) is still running after Stop", what, pid)
		}
		runtimeYield()
	}
}

// runtimeYield pauses briefly between polls. An OS process exit has no channel
// to wait on, so waitGone polls; the deadline above bounds it.
func runtimeYield() { <-time.After(20 * time.Millisecond) }

func codeOf(err error) string {
	var coded *delve.Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

func startFake(t *testing.T, fake string, script delvetest.Script, opts delve.ManagerOptions, req delve.StartRequest) (*delve.Manager, *delve.Session, string) {
	t.Helper()
	argsFile := filepath.Join(t.TempDir(), "args.json")
	opts.Dlv = fake
	opts.Env = delvetest.Env(t, script, argsFile)
	if opts.ProjectDir == "" {
		opts.ProjectDir = t.TempDir()
	}
	m := delve.NewManager(opts)
	t.Cleanup(func() { m.Close(context.Background()) })
	s, err := m.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return m, s, argsFile
}

func testReq(bps ...delve.BreakpointSpec) delve.StartRequest {
	return delve.StartRequest{
		Target:      delve.Target{Test: &delve.TestTarget{Pkg: "./cart", Run: "^TestAdd$"}},
		Breakpoints: bps,
	}
}

// TestFakeDlvSessions drives whole sessions against the fakedlv process. The
// fake is compiled once and shared by the subtests.
func TestFakeDlvSessions(t *testing.T) {
	fake := delvetest.BuildFakeDlv(t)
	ctx := context.Background()

	t.Run("a launch failure after the listening line reports dlv's reason", func(t *testing.T) {
		const reason = "could not launch process: not an executable file"
		m := delve.NewManager(delve.ManagerOptions{
			ProjectDir: t.TempDir(), Dlv: fake,
			Env: delvetest.Env(t, delvetest.Script{LaunchError: reason}, filepath.Join(t.TempDir(), "args.json")),
		})
		t.Cleanup(func() { m.Close(context.Background()) })
		_, err := m.Start(ctx, testReq())
		if codeOf(err) != delve.CodeStart || !strings.Contains(err.Error(), reason) {
			t.Fatalf("Start = %v, want %s quoting %q", err, delve.CodeStart, reason)
		}
		if got := m.List(); len(got) != 0 {
			t.Errorf("sessions = %+v, want none", got)
		}
	})

	t.Run("break, continue, step, inspect, stop", func(t *testing.T) {
		_, s, argsFile := startFake(t, fake, cartScript, delve.ManagerOptions{}, testReq(delve.BreakpointSpec{File: "cart.go", Line: 12, Condition: "qty > 1"}))

		args := delvetest.ReadArgs(t, argsFile)
		for _, want := range []string{"test", "./cart", "--headless", "--api-version=2", "--accept-multiclient=false", "--listen=127.0.0.1:0", "--", "-test.run=^TestAdd$"} {
			if !slices.Contains(args, want) {
				t.Errorf("dlv args %v lack %q", args, want)
			}
		}
		var hasOutput bool
		for _, a := range args {
			hasOutput = hasOutput || strings.HasPrefix(a, "--output=")
		}
		if !hasOutput {
			t.Errorf("dlv args %v lack --output=, so the test binary would land in the project", args)
		}
		if got := s.Breakpoints(); len(got) != 1 || got[0].Cond != "qty > 1" {
			t.Fatalf("breakpoints = %+v, want one with the condition", got)
		}
		dlvPID, prog := s.DlvPID(), s.DebuggeePID()
		if !delve.ProcessAlive(dlvPID) || !delve.ProcessAlive(prog) {
			t.Fatalf("dlv %d and debuggee %d should both be running", dlvPID, prog)
		}

		stop, err := s.Command(ctx, "continue", 0)
		if err != nil {
			t.Fatalf("continue: %v", err)
		}
		if stop.Reason != "breakpoint" || stop.BreakpointID != 1 || stop.Location == nil || stop.Location.Line != 12 || stop.Location.Function != "app.(*Cart).Add" {
			t.Fatalf("continue stopped with %+v, want breakpoint 1 at line 12 in app.(*Cart).Add", stop)
		}

		snap, err := s.Snapshot(ctx, delve.SnapshotRequest{})
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		if snap.Status != "stopped" || len(snap.Stack) != 2 || snap.Stack[0].Place.Line != 12 {
			t.Fatalf("snapshot = %+v, want a stopped 2-frame stack at line 12", snap)
		}
		if got := snap.Stack[0].Locals; len(got) != 1 || got[0].Name != "total" || got[0].Value != "-5" {
			t.Errorf("locals = %+v, want total=-5", got)
		}
		if got := snap.Stack[0].Args; len(got) != 1 || got[0].Name != "qty" || got[0].Value != "3" {
			t.Errorf("args = %+v, want qty=3", got)
		}
		if len(snap.Stack[1].Locals) != 0 {
			t.Errorf("frame 1 locals = %+v, want none (only the selected frame loads variables)", snap.Stack[1].Locals)
		}
		if len(snap.Goroutines) != 2 || !snap.Goroutines[0].Current {
			t.Errorf("goroutines = %+v, want 2 with goroutine 1 current", snap.Goroutines)
		}

		v, err := s.Eval(ctx, "total", 0, delve.LoadConfig{})
		if err != nil || v.Value != "-5" {
			t.Fatalf("Eval(total) = %+v, %v; want -5", v, err)
		}
		if _, err := s.Eval(ctx, "cart.Total()", 0, delve.LoadConfig{}); codeOf(err) != delve.CodeEvalRefused {
			t.Fatalf("Eval(cart.Total()) = %v, want %s", err, delve.CodeEvalRefused)
		}

		step, err := s.Command(ctx, "next", 0)
		if err != nil || step.Reason != "step" || step.Location == nil || step.Location.Line != 13 {
			t.Fatalf("next = %+v, %v; want a step to line 13", step, err)
		}
		end, err := s.Command(ctx, "continue", 0)
		if err != nil || !end.Exited || exitOf(end.ExitStatus) != 1 {
			t.Fatalf("final continue = %+v, %v; want exited with status 1", end, err)
		}
		if _, err := s.Command(ctx, "continue", 0); codeOf(err) != delve.CodeExited {
			t.Fatalf("continue after exit = %v, want %s", err, delve.CodeExited)
		}
		snap, err = s.Snapshot(ctx, delve.SnapshotRequest{})
		if err != nil || snap.Status != "exited" || exitOf(snap.ExitStatus) != 1 {
			t.Fatalf("snapshot after exit = %+v, %v; want status exited with 1", snap, err)
		}

		res, err := s.Stop(ctx)
		if err != nil || res.DlvPID != dlvPID || res.DebuggeePID != prog {
			t.Fatalf("Stop = %+v, %v; want dlv %d and debuggee %d", res, err, dlvPID, prog)
		}
		waitGone(t, "dlv", dlvPID)
		waitGone(t, "debuggee", prog)
		if _, err := s.Command(ctx, "continue", 0); codeOf(err) != delve.CodeUnknown {
			t.Errorf("continue on a stopped session = %v, want %s", err, delve.CodeUnknown)
		}
		if _, err := s.Stop(ctx); err != nil {
			t.Errorf("second Stop = %v, want nil", err)
		}
	})

	t.Run("break and clear after start", func(t *testing.T) {
		_, s, _ := startFake(t, fake, cartScript, delve.ManagerOptions{}, testReq())
		bp, err := s.Break(ctx, "other.go", 7, "")
		if err != nil || bp.ID != 1 || bp.Line != 7 {
			t.Fatalf("Break = %+v, %v; want id 1 at line 7", bp, err)
		}
		if _, err := s.Break(ctx, "nosuchfile.go", 3, ""); codeOf(err) != delve.CodeBreakpoint {
			t.Fatalf("Break on a missing file = %v, want %s", err, delve.CodeBreakpoint)
		}
		if _, err := s.Break(ctx, "other.go", 8, "reset() == nil"); codeOf(err) != delve.CodeEvalRefused {
			t.Fatalf("a condition that calls = %v, want %s", err, delve.CodeEvalRefused)
		}
		if _, err := s.Break(ctx, "other.go", 0, ""); codeOf(err) != delve.CodeBreakpoint {
			t.Fatalf("Break at line 0 = %v, want %s", err, delve.CodeBreakpoint)
		}
		if err := s.Clear(ctx, bp.ID); err != nil {
			t.Fatalf("Clear: %v", err)
		}
		if err := s.Clear(ctx, bp.ID); codeOf(err) != delve.CodeBreakpoint {
			t.Fatalf("Clear twice = %v, want %s", err, delve.CodeBreakpoint)
		}
		if got := s.Breakpoints(); len(got) != 0 {
			t.Errorf("breakpoints = %+v, want none", got)
		}
	})

	t.Run("a bad initial breakpoint fails the start and leaves nothing", func(t *testing.T) {
		m := delve.NewManager(delve.ManagerOptions{ProjectDir: t.TempDir(), Dlv: fake, Env: delvetest.Env(t, cartScript, "")})
		t.Cleanup(func() { m.Close(ctx) })
		_, err := m.Start(ctx, testReq(delve.BreakpointSpec{File: "nosuchfile.go", Line: 1}))
		if codeOf(err) != delve.CodeBreakpoint {
			t.Fatalf("Start = %v, want %s", err, delve.CodeBreakpoint)
		}
		if got := m.List(); len(got) != 0 {
			t.Errorf("sessions after a failed start = %+v, want none", got)
		}
	})

	t.Run("timeout halts the program and keeps the session", func(t *testing.T) {
		_, s, _ := startFake(t, fake, delvetest.Script{HangOn: 1, Stops: cartScript.Stops}, delve.ManagerOptions{}, testReq())
		stop, err := s.Command(ctx, "continue", 100*time.Millisecond)
		if codeOf(err) != delve.CodeTimeout {
			t.Fatalf("continue = %v, want %s", err, delve.CodeTimeout)
		}
		if !strings.Contains(err.Error(), "halted") || stop.Reason != "halt" {
			t.Errorf("timeout answer = %q with %+v, want the halt reported", err, stop)
		}
		snap, err := s.Snapshot(ctx, delve.SnapshotRequest{})
		if err != nil || snap.Status != "stopped" {
			t.Fatalf("Snapshot after a timeout = %+v, %v; the session should still work", snap, err)
		}
	})

	t.Run("a cancelled request halts the program too", func(t *testing.T) {
		_, s, _ := startFake(t, fake, delvetest.Script{HangOn: 1, Stops: cartScript.Stops}, delve.ManagerOptions{}, testReq())
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := s.Command(cctx, "continue", time.Minute); !errors.Is(err, context.Canceled) {
			t.Fatalf("continue = %v, want context.Canceled", err)
		}
		if _, err := s.Snapshot(ctx, delve.SnapshotRequest{}); err != nil {
			t.Fatalf("Snapshot after the cancel = %v, want the session usable", err)
		}
	})

	t.Run("dlv exiting mid-session is reported and cleaned up", func(t *testing.T) {
		_, s, _ := startFake(t, fake, delvetest.Script{DieAt: 1, Stops: cartScript.Stops}, delve.ManagerOptions{}, testReq())
		dlvPID, prog := s.DlvPID(), s.DebuggeePID()
		_, err := s.Command(ctx, "continue", 0)
		if codeOf(err) != delve.CodeExited || !strings.Contains(err.Error(), "dlv exited") {
			t.Fatalf("continue = %v, want %s saying dlv exited", err, delve.CodeExited)
		}
		if _, err := s.Snapshot(ctx, delve.SnapshotRequest{}); codeOf(err) != delve.CodeExited {
			t.Fatalf("Snapshot after dlv died = %v, want %s", err, delve.CodeExited)
		}
		if s.Alive() {
			t.Error("Alive() = true after dlv exited")
		}
		if _, err := s.Stop(ctx); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		waitGone(t, "dlv", dlvPID)
		waitGone(t, "orphaned debuggee", prog) // the fake exits without killing its child; Stop does it by PID
	})

	t.Run("a dlv that ignores detach is stopped by PID", func(t *testing.T) {
		_, s, _ := startFake(t, fake, delvetest.Script{IgnoreDetach: true, Stops: cartScript.Stops}, delve.ManagerOptions{}, testReq())
		dlvPID, prog := s.DlvPID(), s.DebuggeePID()
		res, err := s.Stop(ctx)
		if err != nil || !res.Killed {
			t.Fatalf("Stop = %+v, %v; want Killed set", res, err)
		}
		waitGone(t, "dlv", dlvPID)
		waitGone(t, "debuggee", prog)
	})

	t.Run("the session cap", func(t *testing.T) {
		m, first, _ := startFake(t, fake, cartScript, delve.ManagerOptions{MaxSessions: 1}, testReq())
		if _, err := m.Start(ctx, testReq()); codeOf(err) != delve.CodeLimit {
			t.Fatalf("second Start = %v, want %s", err, delve.CodeLimit)
		}
		if _, err := m.Stop(ctx, first.ID()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		again, err := m.Start(ctx, testReq())
		if err != nil {
			t.Fatalf("Start after a stop = %v, want a free slot", err)
		}
		if again.ID() == first.ID() {
			t.Errorf("session id %q was reused", again.ID())
		}
		if _, err := m.Get(first.ID()); codeOf(err) != delve.CodeUnknown {
			t.Errorf("Get of a stopped session = %v, want %s", err, delve.CodeUnknown)
		}
	})

	t.Run("Close stops every session", func(t *testing.T) {
		m, a, _ := startFake(t, fake, cartScript, delve.ManagerOptions{MaxSessions: 2}, testReq())
		b, err := m.Start(ctx, testReq())
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		pids := []int{a.DlvPID(), a.DebuggeePID(), b.DlvPID(), b.DebuggeePID()}
		m.Close(ctx)
		for _, pid := range pids {
			waitGone(t, "process", pid)
		}
		if _, err := m.Start(ctx, testReq()); codeOf(err) != delve.CodeLimit {
			t.Errorf("Start after Close = %v, want %s", err, delve.CodeLimit)
		}
	})

	t.Run("idle sessions are stopped", func(t *testing.T) {
		_, s, _ := startFake(t, fake, cartScript, delve.ManagerOptions{IdleTimeout: 150 * time.Millisecond}, testReq())
		pids := []int{s.DlvPID(), s.DebuggeePID()}
		select {
		case <-s.Done():
		case <-time.After(20 * time.Second):
			t.Fatal("the idle session was not stopped")
		}
		for _, pid := range pids {
			waitGone(t, "process", pid)
		}
	})

	t.Run("a second command while one runs is refused", func(t *testing.T) {
		_, s, _ := startFake(t, fake, delvetest.Script{HangOn: 1, Stops: cartScript.Stops}, delve.ManagerOptions{}, testReq())
		done := make(chan error, 1)
		go func() {
			_, err := s.Command(ctx, "continue", 30*time.Second)
			done <- err
		}()
		deadline := time.Now().Add(15 * time.Second)
		for !s.Busy() {
			if time.Now().After(deadline) {
				t.Fatal("the continue never started")
			}
			runtimeYield()
		}
		if _, err := s.Snapshot(ctx, delve.SnapshotRequest{}); codeOf(err) != delve.CodeRunning {
			t.Fatalf("Snapshot while continuing = %v, want %s", err, delve.CodeRunning)
		}
		if _, err := s.Stop(ctx); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if err := <-done; err == nil {
			t.Error("the interrupted continue returned nil, want an error")
		}
	})
}

func TestStartWithoutDlv(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	m := delve.NewManager(delve.ManagerOptions{ProjectDir: dir, Dlv: filepath.Join(dir, "no-such-dlv")})
	t.Cleanup(func() { m.Close(ctx) })
	_, err := m.Start(ctx, testReq())
	if codeOf(err) != delve.CodeDlvMissing || !strings.Contains(err.Error(), delve.InstallHint) {
		t.Fatalf("Start with a missing dlv = %v, want %s with the install command", err, delve.CodeDlvMissing)
	}
	if got := m.List(); len(got) != 0 {
		t.Errorf("sessions = %+v, want none", got)
	}
}

func TestFindDlv(t *testing.T) {
	t.Run("FW_DLV wins", func(t *testing.T) {
		exe := filepath.Join(t.TempDir(), "mydlv")
		if err := os.WriteFile(exe, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FW_DLV", exe)
		got, err := delve.FindDlv()
		if err != nil || got != exe {
			t.Fatalf("FindDlv = %q, %v; want %q", got, err, exe)
		}
	})
	t.Run("FW_DLV pointing nowhere", func(t *testing.T) {
		t.Setenv("FW_DLV", filepath.Join(t.TempDir(), "missing"))
		if _, err := delve.FindDlv(); codeOf(err) != delve.CodeDlvMissing {
			t.Fatalf("FindDlv = %v, want %s", err, delve.CodeDlvMissing)
		}
	})
	t.Run("not installed", func(t *testing.T) {
		empty := t.TempDir()
		t.Setenv("FW_DLV", "")
		t.Setenv("PATH", empty)
		t.Setenv("GOBIN", empty)
		t.Setenv("GOPATH", empty)
		t.Setenv("HOME", empty)
		t.Setenv("USERPROFILE", empty)
		_, err := delve.FindDlv()
		if codeOf(err) != delve.CodeDlvMissing || !strings.Contains(err.Error(), "go install github.com/go-delve/delve/cmd/dlv@latest") {
			t.Fatalf("FindDlv = %v, want %s naming the install command", err, delve.CodeDlvMissing)
		}
	})
}

// exitOf reads an exit status that must have been reported (-1 when it was not).
func exitOf(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}
