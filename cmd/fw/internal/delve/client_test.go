package delve_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

func dialFake(t *testing.T, script delvetest.Script) (*delve.Client, *delvetest.Server) {
	t.Helper()
	srv := delvetest.New(script)
	addr, err := srv.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(srv.Close)
	c, err := delve.Dial(context.Background(), addr)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, srv
}

var cartScript = delvetest.Script{
	DebuggeePID: 4242,
	ExitStatus:  1,
	Stops: []delvetest.Stop{
		{Function: "app.(*Cart).Add", File: "/p/cart.go", Line: 12, Breakpoint: 1,
			Args:   []delve.Variable{{Name: "qty", Type: "int", Kind: 2, Value: "3"}},
			Locals: []delve.Variable{{Name: "total", Type: "int", Kind: 2, Value: "-5"}}},
		{Function: "app.(*Cart).Add", File: "/p/cart.go", Line: 13},
	},
	Evals: map[string]delve.Variable{"total": {Name: "total", Type: "int", Kind: 2, Value: "-5"}},
}

func TestClientBreakContinueStepAndInspect(t *testing.T) {
	ctx := context.Background()
	c, srv := dialFake(t, cartScript)

	pid, err := c.ProcessPid(ctx)
	if err != nil || pid != 4242 {
		t.Fatalf("ProcessPid = %d, %v; want 4242", pid, err)
	}
	bp, err := c.CreateBreakpoint(ctx, "/p/cart.go:12", "qty > 1")
	if err != nil {
		t.Fatalf("CreateBreakpoint: %v", err)
	}
	if bp.ID != 1 || bp.File != "/p/cart.go" || bp.Line != 12 || bp.Cond != "qty > 1" {
		t.Errorf("breakpoint = %+v, want id 1 at /p/cart.go:12 with the condition", bp)
	}

	st, err := c.Command(ctx, "continue")
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	if st.CurrentThread == nil || st.CurrentThread.Breakpoint == nil || st.CurrentThread.Breakpoint.ID != 1 || st.CurrentThread.Line != 12 {
		t.Fatalf("continue stopped at %+v, want breakpoint 1 at line 12", st.CurrentThread)
	}

	frames, err := c.Stacktrace(ctx, -1, 10)
	if err != nil || len(frames) != 2 || frames[0].Line != 12 || frames[0].FunctionName() != "app.(*Cart).Add" || frames[1].FunctionName() != "main.main" {
		t.Fatalf("Stacktrace = %+v, %v; want Add at line 12 above main.main", frames, err)
	}
	scope := delve.EvalScope{GoroutineID: -1}
	locals, err := c.Locals(ctx, scope, delve.DefaultLoad())
	if err != nil || len(locals) != 1 || locals[0].Name != "total" || locals[0].Value != "-5" {
		t.Fatalf("Locals = %+v, %v; want total=-5", locals, err)
	}
	args, err := c.Args(ctx, scope, delve.DefaultLoad())
	if err != nil || len(args) != 1 || args[0].Value != "3" {
		t.Fatalf("Args = %+v, %v; want qty=3", args, err)
	}
	v, err := c.Eval(ctx, scope, "total", delve.DefaultLoad())
	if err != nil || v.Value != "-5" {
		t.Fatalf("Eval(total) = %+v, %v; want -5", v, err)
	}
	gs, err := c.Goroutines(ctx, 10)
	if err != nil || len(gs) != 2 || gs[0].ID != 1 {
		t.Fatalf("Goroutines = %+v, %v; want 2", gs, err)
	}

	st, err = c.Command(ctx, "next")
	if err != nil || st.CurrentThread == nil || st.CurrentThread.Line != 13 || st.CurrentThread.Breakpoint != nil {
		t.Fatalf("next = %+v, %v; want line 13 without a breakpoint", st.CurrentThread, err)
	}
	st, err = c.Command(ctx, "continue")
	if err != nil || !st.Exited || st.ExitStatus != 1 {
		t.Fatalf("final continue = %+v, %v; want exited with status 1", st, err)
	}
	if got, want := srv.Commands(), []string{"continue", "next", "continue"}; len(got) != 3 || got[1] != want[1] {
		t.Errorf("commands = %v, want %v", got, want)
	}

	if err := c.ClearBreakpoint(ctx, bp.ID); err != nil {
		t.Fatalf("ClearBreakpoint: %v", err)
	}
	err = c.ClearBreakpoint(ctx, bp.ID)
	var coded *delve.Error
	if !errors.As(err, &coded) || coded.Code != delve.CodeRPC {
		t.Errorf("clearing twice = %v, want %s", err, delve.CodeRPC)
	}
}

func TestClientDialRefusesNonLoopback(t *testing.T) {
	for _, addr := range []string{"10.0.0.5:1234", "example.com:80", "not-an-address", "[2001:db8::1]:9"} {
		t.Run(addr, func(t *testing.T) {
			_, err := delve.Dial(context.Background(), addr)
			var coded *delve.Error
			if !errors.As(err, &coded) || coded.Code != delve.CodeStart {
				t.Fatalf("Dial(%q) = %v, want %s", addr, err, delve.CodeStart)
			}
		})
	}
}

func TestClientReportsClosedConnection(t *testing.T) {
	c, srv := dialFake(t, cartScript)
	if _, err := c.State(context.Background()); err != nil { // the server has registered the connection
		t.Fatalf("State: %v", err)
	}
	srv.Close()
	_, err := c.State(context.Background())
	if !errors.Is(err, delve.ErrClosed) {
		t.Fatalf("State after the server closed = %v, want ErrClosed", err)
	}
}

func TestClientCancelledContext(t *testing.T) {
	c, _ := dialFake(t, delvetest.Script{HangOn: 1, Stops: cartScript.Stops})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Command(ctx, "continue"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Command with a cancelled context = %v, want context.Canceled", err)
	}
}

func TestConvertVarMarksTruncation(t *testing.T) {
	tests := []struct {
		name string
		in   delve.Variable
		want bool
	}{
		{name: "complete string", in: delve.Variable{Kind: 24, Value: "abc", Len: 3}},
		{name: "cut string", in: delve.Variable{Kind: 24, Value: "ab", Len: 9}, want: true},
		{name: "complete slice", in: delve.Variable{Kind: 23, Len: 2, Children: make([]delve.Variable, 2)}},
		{name: "cut slice", in: delve.Variable{Kind: 23, Len: 100, Children: make([]delve.Variable, 32)}, want: true},
		{name: "cut map", in: delve.Variable{Kind: 21, Len: 10, Children: make([]delve.Variable, 8)}, want: true},
		{name: "complete map", in: delve.Variable{Kind: 21, Len: 4, Children: make([]delve.Variable, 8)}},
		{name: "not loaded at depth", in: delve.Variable{Kind: 25, OnlyAddr: true}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := delve.ConvertVar(tc.in).Truncated; got != tc.want {
				t.Errorf("Truncated = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClampLoad(t *testing.T) {
	got := delve.ClampLoad(delve.LoadConfig{MaxVariableRecurse: 99, MaxStringLen: 1 << 20, MaxArrayValues: -1})
	if got.MaxVariableRecurse != 8 || got.MaxStringLen != 4096 || got.MaxArrayValues != 32 || got.MaxStructFields != 32 {
		t.Errorf("ClampLoad = %+v, want recurse 8, string 4096, array 32, fields 32", got)
	}
}
