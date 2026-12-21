package delve

import (
	"context"
	"errors"
	"net"
	"net/rpc"
	"net/rpc/jsonrpc"
	"strconv"
	"strings"
)

// ErrClosed is returned by Client calls once the connection to dlv is gone,
// which usually means dlv exited.
var ErrClosed = errors.New("connection to dlv closed")

// Client is a Delve JSON-RPC 2 client (API version 2) over one loopback
// TCP connection. It is safe for concurrent use; Command blocks until the
// debuggee stops, so a second goroutine may send "halt" while it waits.
type Client struct {
	rpc *rpc.Client
}

// Dial connects to a headless dlv at addr. addr must be a loopback address:
// the debugger can run arbitrary code, so fw never talks to a remote one.
func Dial(ctx context.Context, addr string) (*Client, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, errorf(CodeStart, err, "invalid dlv address %q", addr)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, errorf(CodeStart, nil, "dlv reported non-loopback address %q; fw only talks to a debugger on 127.0.0.1", addr)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errorf(CodeStart, err, "connect to dlv at %s: %v", addr, err)
	}
	return &Client{rpc: jsonrpc.NewClient(conn)}, nil
}

// Close closes the connection without detaching from the debuggee.
func (c *Client) Close() error { return c.rpc.Close() }

// call runs one RPCServer method. The reply is only written by the RPC reader
// goroutine, so callers pass a freshly allocated out and must not read it when
// call returns an error: after a context cancel the reader may still fill it.
func (c *Client) call(ctx context.Context, method string, in, out any) error {
	done := make(chan *rpc.Call, 1)
	call := c.rpc.Go("RPCServer."+method, in, out, done)
	select {
	case <-call.Done:
		return mapRPCError(method, call.Error)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func mapRPCError(method string, err error) error {
	if err == nil {
		return nil
	}
	var server rpc.ServerError
	if errors.As(err, &server) {
		return &Error{Code: CodeRPC, Message: "dlv " + method + ": " + string(server), Cause: err}
	}
	return errors.Join(ErrClosed, err)
}

// exitedStatus reports whether msg is Delve's "Process N has exited with
// status S" answer and returns S.
func exitedStatus(msg string) (int, bool) {
	_, after, ok := strings.Cut(msg, "has exited with status ")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(after))
	if err != nil {
		return 0, true
	}
	return n, true
}

// ProcessPid returns the PID of the debuggee.
func (c *Client) ProcessPid(ctx context.Context) (int, error) {
	out := new(processPidOut)
	if err := c.call(ctx, "ProcessPid", processPidIn{}, out); err != nil {
		return 0, err
	}
	return out.Pid, nil
}

// State returns the debugger state without waiting for a running debuggee.
func (c *Client) State(ctx context.Context) (State, error) {
	out := new(stateOut)
	if err := c.call(ctx, "State", stateIn{NonBlocking: true}, out); err != nil {
		return State{}, err
	}
	if out.State == nil {
		return State{}, errorf(CodeRPC, nil, "dlv State returned no state")
	}
	return *out.State, nil
}

// Command resumes or steps the debuggee ("continue", "next", "step",
// "stepOut") or halts it ("halt"), and returns the state once it stops. A
// debuggee that exits during the command yields a State with Exited set.
func (c *Client) Command(ctx context.Context, name string) (State, error) {
	out := new(commandOut)
	err := c.call(ctx, "Command", commandIn{Name: name}, out)
	if err != nil {
		var coded *Error
		if errors.As(err, &coded) {
			if status, ok := exitedStatus(coded.Message); ok {
				return State{Exited: true, ExitStatus: status}, nil
			}
		}
		return State{}, err
	}
	return out.State, nil
}

// CreateBreakpoint sets a breakpoint at a Delve location expression such as
// "/abs/path/file.go:42" with an optional Go condition.
func (c *Client) CreateBreakpoint(ctx context.Context, locExpr, cond string) (Breakpoint, error) {
	out := new(createBreakpointOut)
	in := createBreakpointIn{Breakpoint: Breakpoint{Cond: cond}, LocExpr: locExpr}
	if err := c.call(ctx, "CreateBreakpoint", in, out); err != nil {
		return Breakpoint{}, err
	}
	return out.Breakpoint, nil
}

// ClearBreakpoint deletes the breakpoint with the given id.
func (c *Client) ClearBreakpoint(ctx context.Context, id int) error {
	return c.call(ctx, "ClearBreakpoint", clearBreakpointIn{Id: id}, new(clearBreakpointOut))
}

// Stacktrace returns up to depth frames of the goroutine (-1 selects the
// current one) without variables.
func (c *Client) Stacktrace(ctx context.Context, goroutine int64, depth int) ([]Frame, error) {
	out := new(stacktraceOut)
	if err := c.call(ctx, "Stacktrace", stacktraceIn{Id: goroutine, Depth: depth}, out); err != nil {
		return nil, err
	}
	return out.Locations, nil
}

// Locals returns the local variables of a frame.
func (c *Client) Locals(ctx context.Context, scope EvalScope, cfg LoadConfig) ([]Variable, error) {
	out := new(listLocalVarsOut)
	if err := c.call(ctx, "ListLocalVars", listVarsIn{Scope: scope, Cfg: cfg}, out); err != nil {
		return nil, err
	}
	return out.Variables, nil
}

// Args returns the function arguments of a frame.
func (c *Client) Args(ctx context.Context, scope EvalScope, cfg LoadConfig) ([]Variable, error) {
	out := new(listFunctionArgsOut)
	if err := c.call(ctx, "ListFunctionArgs", listVarsIn{Scope: scope, Cfg: cfg}, out); err != nil {
		return nil, err
	}
	return out.Args, nil
}

// Eval evaluates a Delve expression. It never injects a call: function calls
// need the separate "call" command, which Client does not expose. Session
// additionally refuses call expressions before they reach dlv.
func (c *Client) Eval(ctx context.Context, scope EvalScope, expr string, cfg LoadConfig) (Variable, error) {
	out := new(evalOut)
	if err := c.call(ctx, "Eval", evalIn{Scope: scope, Expr: expr, Cfg: &cfg}, out); err != nil {
		return Variable{}, err
	}
	if out.Variable == nil {
		return Variable{}, errorf(CodeRPC, nil, "dlv Eval returned no value")
	}
	return *out.Variable, nil
}

// Goroutines lists up to count goroutines.
func (c *Client) Goroutines(ctx context.Context, count int) ([]*Goroutine, error) {
	out := new(listGoroutinesOut)
	if err := c.call(ctx, "ListGoroutines", listGoroutinesIn{Count: count}, out); err != nil {
		return nil, err
	}
	return out.Goroutines, nil
}

// Detach ends the debugging session, killing the debuggee when kill is set.
func (c *Client) Detach(ctx context.Context, kill bool) error {
	return c.call(ctx, "Detach", detachIn{Kill: kill}, new(detachOut))
}
