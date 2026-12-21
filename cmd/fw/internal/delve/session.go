package delve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Timeouts of Session operations.
const (
	// DefaultCommandTimeout bounds how long continue and step wait for a stop.
	DefaultCommandTimeout = 60 * time.Second
	// MaxCommandTimeout is the largest timeout a caller may ask for.
	MaxCommandTimeout = 10 * time.Minute

	rpcTimeout    = 20 * time.Second
	detachTimeout = 3 * time.Second
	haltTimeout   = 5 * time.Second
	exitWait      = 3 * time.Second
)

// Session is one debugged program: one dlv process, one RPC connection and the
// breakpoints set through it. Its methods are safe for concurrent use, but only
// one command (continue, step, state, eval, break) runs at a time; a second
// caller gets FW-DEBUG-RUNNING instead of queueing behind a long continue.
type Session struct {
	id     string
	target string
	dir    string
	proc   *Process
	client *Client

	life       context.Context
	lifeCancel context.CancelFunc

	cleanup []func()

	mu          sync.Mutex
	busy        bool
	finished    bool // the debuggee exited
	exitStatus  int
	dead        bool // dlv is gone
	stopped     bool // Stop was called
	debuggeePID int
	breakpoints map[int]Breakpoint
	idle        *time.Timer
	idleAfter   time.Duration

	stopOnce sync.Once
	stopRes  StopResult
}

// StopResult reports what Stop ended, so a caller can show the PIDs.
type StopResult struct {
	ID          string `json:"id"`
	DlvPID      int    `json:"dlvPid"`
	DebuggeePID int    `json:"debuggeePid,omitempty"`
	// Killed is true when dlv had to be force-stopped after a clean detach failed.
	Killed bool `json:"killed,omitempty"`
}

// newSession wraps a started dlv. It reads the debuggee PID and watches dlv, so
// an unexpected exit marks the session dead and runs its cleanups.
func newSession(ctx context.Context, id, target, dir string, proc *Process, client *Client, idle time.Duration, cleanup []func()) *Session {
	life, cancel := context.WithCancel(context.Background())
	s := &Session{
		id: id, target: target, dir: dir, proc: proc, client: client,
		life: life, lifeCancel: cancel, cleanup: cleanup,
		breakpoints: make(map[int]Breakpoint),
		idleAfter:   idle,
	}
	if pid, err := client.ProcessPid(ctx); err == nil {
		s.debuggeePID = pid
	}
	go func() {
		select {
		case <-proc.Done():
			s.mu.Lock()
			s.dead = true
			s.mu.Unlock()
			cancel()
			s.runCleanup()
		case <-life.Done():
		}
	}()
	s.touch()
	return s
}

// ID returns the session id.
func (s *Session) ID() string { return s.id }

// Target describes what is being debugged, for listings.
func (s *Session) Target() string { return s.target }

// DlvPID returns the PID of the dlv process the session owns.
func (s *Session) DlvPID() int { return s.proc.PID() }

// DebuggeePID returns the PID of the debugged program, or 0 when unknown.
func (s *Session) DebuggeePID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.debuggeePID
}

// Alive reports whether the session still has a running dlv and was not stopped.
func (s *Session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.dead && !s.stopped
}

// Output returns the tail of dlv's and the program's output.
func (s *Session) Output() string { return s.proc.Output() }

func (s *Session) touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idleAfter <= 0 || s.stopped {
		return
	}
	if s.idle == nil {
		s.idle = time.AfterFunc(s.idleAfter, func() { _, _ = s.Stop(context.Background()) })
		return
	}
	s.idle.Reset(s.idleAfter)
}

func (s *Session) runCleanup() {
	s.mu.Lock()
	fns := s.cleanup
	s.cleanup = nil
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// begin claims the session for one command. It fails when the session is
// stopped, dlv died, or another command is running.
func (s *Session) begin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.stopped:
		return errorf(CodeUnknown, nil, "debug session %s was stopped", s.id)
	case s.dead:
		return s.deadErrLocked("")
	case s.busy:
		return errorf(CodeRunning, nil, "debug session %s is busy with another command; wait for it to return or call fw_debug_stop", s.id)
	}
	s.busy = true
	return nil
}

func (s *Session) end() {
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
	s.touch()
}

func (s *Session) deadErrLocked(during string) error {
	if during != "" {
		during = " during " + during
	}
	return errorf(CodeExited, s.proc.ExitErr(), "dlv exited%s (%v); the session is over, start a new one. Output tail:\n%s",
		during, s.proc.ExitErr(), tailString(s.proc.Output(), 4096))
}

// connErr maps a failed RPC to the error the caller sees: a vanished dlv
// becomes FW-DEBUG-EXITED with its output, anything else passes through.
func (s *Session) connErr(during string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrClosed) || errors.Is(err, context.Canceled) && s.life.Err() != nil {
		s.proc.waitDone(exitWait)
		s.mu.Lock()
		s.dead = true
		stopped := s.stopped
		out := s.deadErrLocked(during)
		s.mu.Unlock()
		if stopped {
			return errorf(CodeUnknown, nil, "debug session %s was stopped", s.id)
		}
		return out
	}
	return err
}

func (s *Session) rpcCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	stop := context.AfterFunc(s.life, cancel)
	return ctx, func() { stop(); cancel() }
}

// stopInfo builds a StopInfo from the state dlv reported after a command.
func (s *Session) stopInfo(st State, command string) StopInfo {
	if st.Exited {
		s.mu.Lock()
		s.finished = true
		s.exitStatus = st.ExitStatus
		s.mu.Unlock()
		status := st.ExitStatus
		return StopInfo{Reason: "exited", Exited: true, ExitStatus: &status, Output: tailString(s.proc.Output(), 8192)}
	}
	info := StopInfo{Reason: "halt", DlvReason: st.StopReason}
	switch command {
	case "next", "step", "stepOut":
		info.Reason = "step"
	}
	if th := st.CurrentThread; th != nil {
		pl := placeOf(th.File, th.Line, th.Function)
		info.Location = &pl
		info.GoroutineID = th.GoroutineID
		if th.Breakpoint != nil && th.Breakpoint.ID > 0 {
			info.Reason = "breakpoint"
			info.BreakpointID = th.Breakpoint.ID
		}
	}
	if info.GoroutineID == 0 && st.SelectedGoroutine != nil {
		info.GoroutineID = st.SelectedGoroutine.ID
	}
	return info
}

// Command resumes or steps the program ("continue", "next", "step",
// "stepOut") and waits for it to stop. After timeout, or when ctx ends, the
// program is halted where it is: the returned StopInfo says where, and the
// error is FW-DEBUG-TIMEOUT (or ctx's error) while the session stays usable.
func (s *Session) Command(ctx context.Context, name string, timeout time.Duration) (StopInfo, error) {
	if timeout <= 0 {
		timeout = DefaultCommandTimeout
	}
	if timeout > MaxCommandTimeout {
		timeout = MaxCommandTimeout
	}
	if err := s.begin(); err != nil {
		return StopInfo{}, err
	}
	defer s.end()
	s.mu.Lock()
	if s.finished {
		status := s.exitStatus
		s.mu.Unlock()
		return StopInfo{}, errorf(CodeExited, nil, "the program already exited with status %d; output tail:\n%s", status, tailString(s.proc.Output(), 4096))
	}
	s.mu.Unlock()

	type result struct {
		st  State
		err error
	}
	ch := make(chan result, 1)
	go func() {
		st, err := s.client.Command(s.life, name)
		ch <- result{st, err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var cause error
	select {
	case r := <-ch:
		if r.err != nil {
			return StopInfo{}, s.connErr(name, r.err)
		}
		return s.stopInfo(r.st, name), nil
	case <-timer.C:
		cause = errorf(CodeTimeout, nil, "%s did not stop within %s", name, timeout)
	case <-ctx.Done():
		cause = ctx.Err()
	}

	hctx, cancel := context.WithTimeout(s.life, haltTimeout)
	_, herr := s.client.Command(hctx, "halt")
	cancel()
	select {
	case r := <-ch:
		if r.err != nil {
			return StopInfo{}, s.connErr(name, r.err)
		}
		info := s.stopInfo(r.st, name)
		if !info.Exited {
			info.Reason = "halt"
		}
		var coded *Error
		if errors.As(cause, &coded) {
			coded.Message += fmt.Sprintf("; the program was halted%s and the session is still open", whereSuffix(info.Location))
		}
		return info, cause
	case <-time.After(haltTimeout * 2):
		return StopInfo{}, errorf(CodeTimeout, herr, "%s did not stop within %s and halt got no answer; stop the session with fw_debug_stop", name, timeout)
	}
}

func whereSuffix(p *Place) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf(" at %s:%d", p.File, p.Line)
}

// resolveFile makes a user's file argument match Delve's view: a file that
// exists relative to the project (or absolute) becomes an absolute slash path,
// anything else is passed through so dlv can match it as a path suffix.
func (s *Session) resolveFile(file string) string {
	f := filepath.FromSlash(file)
	if !filepath.IsAbs(f) {
		f = filepath.Join(s.dir, f)
	}
	if st, err := os.Stat(f); err == nil && !st.IsDir() {
		if abs, err := filepath.Abs(f); err == nil {
			return filepath.ToSlash(abs)
		}
	}
	return filepath.ToSlash(file)
}

// Break sets a breakpoint at file:line with an optional Go condition. A
// condition is evaluated on every hit, so it must pass CheckReadOnlyExpr too.
func (s *Session) Break(ctx context.Context, file string, line int, cond string) (Breakpoint, error) {
	if strings.TrimSpace(file) == "" || line <= 0 {
		return Breakpoint{}, errorf(CodeBreakpoint, nil, "a breakpoint needs a file and a line number greater than 0")
	}
	if cond != "" {
		if err := CheckReadOnlyExpr(cond); err != nil {
			return Breakpoint{}, err
		}
	}
	if err := s.begin(); err != nil {
		return Breakpoint{}, err
	}
	defer s.end()
	ctx, cancel := s.rpcCtx(ctx)
	defer cancel()
	bp, err := s.client.CreateBreakpoint(ctx, fmt.Sprintf("%s:%d", s.resolveFile(file), line), cond)
	if err != nil {
		var coded *Error
		if errors.As(err, &coded) {
			return Breakpoint{}, errorf(CodeBreakpoint, err, "set breakpoint %s:%d: %s", file, line, strings.TrimPrefix(coded.Message, "dlv CreateBreakpoint: "))
		}
		return Breakpoint{}, s.connErr("break", err)
	}
	s.mu.Lock()
	s.breakpoints[bp.ID] = bp
	s.mu.Unlock()
	return bp, nil
}

// Clear deletes a breakpoint by id.
func (s *Session) Clear(ctx context.Context, id int) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	ctx, cancel := s.rpcCtx(ctx)
	defer cancel()
	if err := s.client.ClearBreakpoint(ctx, id); err != nil {
		var coded *Error
		if errors.As(err, &coded) {
			return errorf(CodeBreakpoint, err, "clear breakpoint %d: %s", id, strings.TrimPrefix(coded.Message, "dlv ClearBreakpoint: "))
		}
		return s.connErr("clear", err)
	}
	s.mu.Lock()
	delete(s.breakpoints, id)
	s.mu.Unlock()
	return nil
}

// Breakpoints returns the breakpoints set so far, ordered by id.
func (s *Session) Breakpoints() []Breakpoint {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Breakpoint, 0, len(s.breakpoints))
	for _, bp := range s.breakpoints {
		out = append(out, bp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Snapshot reports where the program is stopped: location, stack, the locals
// and arguments of one frame, and the goroutines. Variable loading is bounded
// by req.Load so a large structure cannot flood the answer.
func (s *Session) Snapshot(ctx context.Context, req SnapshotRequest) (*Snapshot, error) {
	if err := s.begin(); err != nil {
		return nil, err
	}
	defer s.end()
	ctx, cancel := s.rpcCtx(ctx)
	defer cancel()

	snap := &Snapshot{Status: "stopped", Breakpoints: s.Breakpoints()}
	s.mu.Lock()
	finished, status := s.finished, s.exitStatus
	s.mu.Unlock()
	if finished {
		snap.Status, snap.ExitStatus = "exited", &status
		snap.Output = tailString(s.proc.Output(), 8192)
		return snap, nil
	}
	st, err := s.client.State(ctx)
	if err != nil {
		return nil, s.connErr("state", err)
	}
	if st.Exited {
		exit := st.ExitStatus
		snap.Status, snap.ExitStatus = "exited", &exit
		snap.Output = tailString(s.proc.Output(), 8192)
		return snap, nil
	}
	if st.Running {
		return nil, errorf(CodeRunning, nil, "the program is running; wait for fw_debug_continue to return")
	}

	gid := int64(-1)
	if st.SelectedGoroutine != nil {
		gid = st.SelectedGoroutine.ID
	}
	if th := st.CurrentThread; th != nil {
		pl := placeOf(th.File, th.Line, th.Function)
		snap.Location = &pl
	}
	load := ClampLoad(req.Load)
	depth := req.StackDepth
	if depth <= 0 {
		depth = 10
	}
	if depth > 100 {
		depth = 100
	}
	frames, err := s.client.Stacktrace(ctx, gid, depth)
	if err != nil {
		return nil, s.connErr("stacktrace", err)
	}
	snap.Stack = make([]StackFrame, 0, len(frames))
	for i, f := range frames {
		sf := StackFrame{Index: i, Place: placeOf(f.File, f.Line, f.Function), Err: f.Err}
		if i == req.Frame {
			scope := EvalScope{GoroutineID: gid, Frame: i}
			locals, err := s.client.Locals(ctx, scope, load)
			if err != nil {
				return nil, s.connErr("locals", err)
			}
			args, err := s.client.Args(ctx, scope, load)
			if err != nil {
				return nil, s.connErr("args", err)
			}
			sf.Locals, sf.Args = ConvertVars(locals), ConvertVars(args)
		}
		snap.Stack = append(snap.Stack, sf)
	}
	if req.Frame >= len(frames) && len(frames) > 0 {
		return nil, errorf(CodeRPC, nil, "frame %d is out of range: the stack has %d frames", req.Frame, len(frames))
	}
	count := req.MaxGoroutines
	if count <= 0 {
		count = 20
	}
	if count > 200 {
		count = 200
	}
	gs, err := s.client.Goroutines(ctx, count)
	if err != nil {
		return nil, s.connErr("goroutines", err)
	}
	for _, g := range gs {
		if g == nil {
			continue
		}
		loc := g.UserCurrentLoc
		if loc.File == "" {
			loc = g.CurrentLoc
		}
		snap.Goroutines = append(snap.Goroutines, GoroutineInfo{
			ID: g.ID, Current: g.ID == gid, Location: placeOf(loc.File, loc.Line, loc.Function), Err: g.Unreadable,
		})
	}
	return snap, nil
}

// Eval evaluates a read-only Go expression in a stack frame. Expressions that
// could call a function are refused before they reach dlv; see CheckReadOnlyExpr.
func (s *Session) Eval(ctx context.Context, expr string, frame int, load LoadConfig) (Var, error) {
	if err := CheckReadOnlyExpr(expr); err != nil {
		return Var{}, err
	}
	if err := s.begin(); err != nil {
		return Var{}, err
	}
	defer s.end()
	s.mu.Lock()
	finished := s.finished
	s.mu.Unlock()
	if finished {
		return Var{}, errorf(CodeExited, nil, "the program has exited; there is nothing to evaluate in")
	}
	ctx, cancel := s.rpcCtx(ctx)
	defer cancel()
	v, err := s.client.Eval(ctx, EvalScope{GoroutineID: -1, Frame: frame}, expr, ClampLoad(load))
	if err != nil {
		return Var{}, s.connErr("eval", err)
	}
	return ConvertVar(v), nil
}

// Stop ends the session: it detaches and kills the debuggee, closes the
// connection, force-stops dlv by PID when it does not exit, kills the debuggee
// by PID if it is somehow still alive, and removes generated files. It is
// idempotent and safe to call at any time, including while a command runs.
func (s *Session) Stop(ctx context.Context) (StopResult, error) {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopped = true
		dead := s.dead
		pid := s.debuggeePID
		if s.idle != nil {
			s.idle.Stop()
		}
		s.mu.Unlock()

		res := StopResult{ID: s.id, DlvPID: s.proc.PID(), DebuggeePID: pid}
		if !dead {
			dctx, cancel := context.WithTimeout(ctx, detachTimeout)
			_ = s.client.Detach(dctx, true)
			cancel()
		}
		s.lifeCancel()
		_ = s.client.Close()
		if !s.proc.waitDone(exitWait) {
			s.proc.Kill()
			res.Killed = true
		}
		if pid > 0 && ProcessAlive(pid) {
			killPID(pid)
		}
		s.runCleanup()
		s.stopRes = res
	})
	return s.stopRes, nil
}

// Done is closed once the session ended: stopped, or dlv exited.
func (s *Session) Done() <-chan struct{} { return s.life.Done() }

// Busy reports whether a command (continue, step, state ...) is running.
func (s *Session) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}
