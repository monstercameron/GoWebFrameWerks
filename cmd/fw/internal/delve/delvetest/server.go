// Package delvetest is a scripted fake of Delve's headless JSON-RPC API, so
// the delve client, the session logic and the MCP tools are tested without a
// real dlv. It speaks the same wire protocol (net/rpc JSON codec, methods named
// RPCServer.*) for the calls fw makes, and nothing else.
package delvetest

import (
	"errors"
	"net"
	"net/rpc"
	"net/rpc/jsonrpc"
	"strconv"
	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// Stop is one place the simulated program stops at.
type Stop struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	// Breakpoint is the id of the breakpoint hit, 0 for a step.
	Breakpoint int              `json:"breakpoint,omitempty"`
	Locals     []delve.Variable `json:"locals,omitempty"`
	Args       []delve.Variable `json:"args,omitempty"`
}

// Script describes the program the fake simulates. Each continue, next, step or
// stepOut moves to the next Stop; after the last one the program exits.
type Script struct {
	Stops      []Stop                    `json:"stops"`
	ExitStatus int                       `json:"exitStatus,omitempty"`
	Evals      map[string]delve.Variable `json:"evals,omitempty"`
	// HangOn makes the Nth command (1-based) block until a halt arrives.
	HangOn int `json:"hangOn,omitempty"`
	// DieAt makes the process variant exit abruptly at the Nth command, and the
	// in-process variant drop the connection.
	DieAt int `json:"dieAt,omitempty"`
	// IgnoreDetach keeps the process variant alive after Detach, so tests can
	// prove it is stopped by PID.
	IgnoreDetach bool `json:"ignoreDetach,omitempty"`
	// DebuggeePID is reported by ProcessPid.
	DebuggeePID int `json:"debuggeePid,omitempty"`
	// LaunchError makes the process variant print the listening line, then
	// this message, and exit without serving, as dlv does when it cannot launch
	// the program.
	LaunchError string `json:"launchError,omitempty"`
}

// Server is a running fake.
type Server struct {
	script Script

	mu       sync.Mutex
	pos      int
	nextBP   int
	commands []string
	evals    []string
	bps      map[int]delve.Breakpoint
	halt     chan struct{}
	conns    []net.Conn
	ln       net.Listener
	// OnDetach, when set, runs after Detach replied (the process variant exits there).
	OnDetach func(kill bool)
	// OnDie, when set, runs instead of dropping connections at DieAt.
	OnDie func()
}

// New returns a fake for script. The program starts at its entry, before the
// first Stop.
func New(script Script) *Server {
	return &Server{script: script, pos: -1, nextBP: 1, bps: make(map[int]delve.Breakpoint), halt: make(chan struct{}, 4)}
}

// Listen accepts connections on a free loopback port and returns its address.
func (s *Server) Listen() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s.ln = ln
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			srv := rpc.NewServer()
			if err := srv.RegisterName("RPCServer", &service{s: s}); err != nil {
				_ = conn.Close()
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			go srv.ServeCodec(jsonrpc.NewServerCodec(conn))
		}
	}()
	return ln.Addr().String(), nil
}

// Close stops listening and drops every connection.
func (s *Server) Close() {
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.dropConns()
}

func (s *Server) dropConns() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// Commands returns the command names received so far (continue, next, halt ...).
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

// Evals returns the expressions that reached the fake's Eval.
func (s *Server) Evals() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.evals...)
}

// Breakpoints returns the breakpoints currently set.
func (s *Server) Breakpoints() []delve.Breakpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]delve.Breakpoint, 0, len(s.bps))
	for i := 1; i < s.nextBP; i++ {
		if bp, ok := s.bps[i]; ok {
			out = append(out, bp)
		}
	}
	return out
}

// Wire types: the same JSON as Delve's, with exported names net/rpc accepts.
type (
	// Empty is an argument or reply with no fields.
	Empty struct{}
	// PidOut is the ProcessPid reply.
	PidOut struct{ Pid int }
	// StateIn is the State argument.
	StateIn struct{ NonBlocking bool }
	// StateOut is the State reply.
	StateOut struct{ State *delve.State }
	// CommandIn is the Command argument.
	CommandIn struct {
		Name string `json:"name"`
	}
	// CommandOut is the Command reply.
	CommandOut struct{ State delve.State }
	// CreateBreakpointIn is the CreateBreakpoint argument.
	CreateBreakpointIn struct {
		Breakpoint delve.Breakpoint
		LocExpr    string
	}
	// CreateBreakpointOut is the CreateBreakpoint reply.
	CreateBreakpointOut struct{ Breakpoint delve.Breakpoint }
	// ClearBreakpointIn is the ClearBreakpoint argument.
	ClearBreakpointIn struct{ Id int }
	// ClearBreakpointOut is the ClearBreakpoint reply.
	ClearBreakpointOut struct{ Breakpoint *delve.Breakpoint }
	// StacktraceIn is the Stacktrace argument.
	StacktraceIn struct {
		Id    int64
		Depth int
		Full  bool
	}
	// StacktraceOut is the Stacktrace reply.
	StacktraceOut struct{ Locations []delve.Frame }
	// ListVarsIn is the ListLocalVars and ListFunctionArgs argument.
	ListVarsIn struct {
		Scope delve.EvalScope
		Cfg   delve.LoadConfig
	}
	// ListLocalVarsOut is the ListLocalVars reply.
	ListLocalVarsOut struct{ Variables []delve.Variable }
	// ListFunctionArgsOut is the ListFunctionArgs reply.
	ListFunctionArgsOut struct{ Args []delve.Variable }
	// EvalIn is the Eval argument.
	EvalIn struct {
		Scope delve.EvalScope
		Expr  string
		Cfg   *delve.LoadConfig
	}
	// EvalOut is the Eval reply.
	EvalOut struct{ Variable *delve.Variable }
	// ListGoroutinesIn is the ListGoroutines argument.
	ListGoroutinesIn struct{ Start, Count int }
	// ListGoroutinesOut is the ListGoroutines reply.
	ListGoroutinesOut struct {
		Goroutines []*delve.Goroutine
		Nextg      int
	}
	// DetachIn is the Detach argument.
	DetachIn struct{ Kill bool }
)

type service struct{ s *Server }

func (v *service) ProcessPid(_ Empty, out *PidOut) error {
	out.Pid = v.s.script.DebuggeePID
	return nil
}

func (v *service) state() delve.State {
	s := v.s
	st := delve.State{Pid: s.script.DebuggeePID}
	switch {
	case s.pos >= len(s.script.Stops):
		st.Exited, st.ExitStatus = true, s.script.ExitStatus
	case s.pos >= 0:
		stop := s.script.Stops[s.pos]
		th := &delve.Thread{ID: 1, File: stop.File, Line: stop.Line, GoroutineID: 1, Function: &delve.Function{Name: stop.Function}}
		if stop.Breakpoint > 0 {
			th.Breakpoint = &delve.Breakpoint{ID: stop.Breakpoint, File: stop.File, Line: stop.Line}
		}
		st.CurrentThread = th
		st.SelectedGoroutine = &delve.Goroutine{ID: 1}
	}
	return st
}

func (v *service) State(_ StateIn, out *StateOut) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	st := v.state()
	out.State = &st
	return nil
}

func (v *service) Command(in CommandIn, out *CommandOut) error {
	s := v.s
	s.mu.Lock()
	s.commands = append(s.commands, in.Name)
	if in.Name == "halt" {
		st := v.state()
		s.mu.Unlock()
		select {
		case s.halt <- struct{}{}:
		default:
		}
		out.State = st
		return nil
	}
	n := 0
	for _, c := range s.commands {
		if c != "halt" {
			n++
		}
	}
	if n == s.script.DieAt && s.script.DieAt > 0 {
		die := s.OnDie
		s.mu.Unlock()
		if die != nil {
			die()
		} else {
			s.dropConns()
		}
		return errors.New("connection dropped")
	}
	if n == s.script.HangOn && s.script.HangOn > 0 {
		s.mu.Unlock()
		<-s.halt
		s.mu.Lock()
		if s.pos < 0 {
			s.pos = 0 // a halted program is somewhere; the first stop will do
		}
		out.State = v.state()
		out.State.StopReason = "manual stop"
		s.mu.Unlock()
		return nil
	}
	if s.pos < len(s.script.Stops) {
		s.pos++
	}
	out.State = v.state()
	s.mu.Unlock()
	return nil
}

func (v *service) CreateBreakpoint(in CreateBreakpointIn, out *CreateBreakpointOut) error {
	s := v.s
	file, lineText, ok := cutLast(in.LocExpr, ":")
	line, err := strconv.Atoi(lineText)
	if !ok || err != nil {
		return errors.New("could not parse location " + in.LocExpr)
	}
	if strings.Contains(file, "nosuchfile") {
		return errors.New("could not find " + file)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	bp := delve.Breakpoint{ID: s.nextBP, File: file, Line: line, Cond: in.Breakpoint.Cond}
	s.nextBP++
	s.bps[bp.ID] = bp
	out.Breakpoint = bp
	return nil
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

func (v *service) ClearBreakpoint(in ClearBreakpointIn, out *ClearBreakpointOut) error {
	s := v.s
	s.mu.Lock()
	defer s.mu.Unlock()
	bp, ok := s.bps[in.Id]
	if !ok {
		return errors.New("no breakpoint with id " + strconv.Itoa(in.Id))
	}
	delete(s.bps, in.Id)
	out.Breakpoint = &bp
	return nil
}

func (v *service) current() (Stop, bool) {
	s := v.s
	if s.pos < 0 || s.pos >= len(s.script.Stops) {
		return Stop{}, false
	}
	return s.script.Stops[s.pos], true
}

func (v *service) Stacktrace(in StacktraceIn, out *StacktraceOut) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	stop, ok := v.current()
	if !ok {
		return errors.New("no goroutine selected")
	}
	out.Locations = []delve.Frame{
		{Location: delve.Location{File: stop.File, Line: stop.Line, Function: &delve.Function{Name: stop.Function}}},
		{Location: delve.Location{File: "/fake/main.go", Line: 10, Function: &delve.Function{Name: "main.main"}}},
	}
	if in.Depth > 0 && len(out.Locations) > in.Depth+1 {
		out.Locations = out.Locations[:in.Depth+1]
	}
	return nil
}

func (v *service) ListLocalVars(_ ListVarsIn, out *ListLocalVarsOut) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	stop, ok := v.current()
	if !ok {
		return errors.New("no goroutine selected")
	}
	out.Variables = stop.Locals
	return nil
}

func (v *service) ListFunctionArgs(_ ListVarsIn, out *ListFunctionArgsOut) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	stop, ok := v.current()
	if !ok {
		return errors.New("no goroutine selected")
	}
	out.Args = stop.Args
	return nil
}

func (v *service) Eval(in EvalIn, out *EvalOut) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.s.evals = append(v.s.evals, in.Expr)
	val, ok := v.s.script.Evals[in.Expr]
	if !ok {
		return errors.New("could not find symbol value for " + in.Expr)
	}
	out.Variable = &val
	return nil
}

func (v *service) ListGoroutines(_ ListGoroutinesIn, out *ListGoroutinesOut) error {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	stop, _ := v.current()
	out.Goroutines = []*delve.Goroutine{
		{ID: 1, UserCurrentLoc: delve.Location{File: stop.File, Line: stop.Line, Function: &delve.Function{Name: stop.Function}}},
		{ID: 2, UserCurrentLoc: delve.Location{File: "/fake/worker.go", Line: 5, Function: &delve.Function{Name: "main.worker"}}},
	}
	return nil
}

func (v *service) Detach(in DetachIn, _ *Empty) error {
	if h := v.s.OnDetach; h != nil {
		defer h(in.Kill)
	}
	return nil
}
