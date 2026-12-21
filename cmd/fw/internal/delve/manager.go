package delve

import (
	"context"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Default limits of a Manager.
const (
	// DefaultMaxSessions caps how many debug sessions one fw process runs.
	DefaultMaxSessions = 2
	// DefaultIdleTimeout stops a session nobody has used for this long, so a
	// forgotten breakpoint cannot keep a stopped program and dlv forever.
	DefaultIdleTimeout = 20 * time.Minute
	// DefaultStartTimeout bounds compiling the test under dlv and starting it.
	DefaultStartTimeout = 3 * time.Minute
)

// BreakpointSpec is a breakpoint requested at start or by fw_debug_break.
type BreakpointSpec struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Condition string `json:"condition,omitempty"`
}

// ManagerOptions configures a Manager.
type ManagerOptions struct {
	// ProjectDir is the project root: dlv's working directory and the base of
	// relative paths.
	ProjectDir string
	// MaxSessions caps concurrent sessions (default 2).
	MaxSessions int
	// IdleTimeout stops unused sessions (default 20 minutes, negative disables).
	IdleTimeout time.Duration
	// Dlv overrides the dlv executable (default: FindDlv).
	Dlv string
	// Replay renders replay targets (required to debug a replay).
	Replay ReplayRenderer
	// Env is extra environment for dlv and the debuggee.
	Env []string
}

// StartRequest starts one session.
type StartRequest struct {
	Target      Target
	Breakpoints []BreakpointSpec
	// StartTimeout bounds compile and start (default 3 minutes).
	StartTimeout time.Duration
}

// SessionInfo describes a session in listings and start answers.
type SessionInfo struct {
	ID          string       `json:"debugSessionId"`
	Target      string       `json:"target"`
	DlvPID      int          `json:"dlvPid"`
	DebuggeePID int          `json:"debuggeePid,omitempty"`
	Addr        string       `json:"addr"`
	Breakpoints []Breakpoint `json:"breakpoints"`
}

// Manager owns the debug sessions of one fw process. Close stops them all.
type Manager struct {
	opts ManagerOptions

	mu       sync.Mutex
	sessions map[string]*Session
	seq      int
	closed   bool
}

// NewManager returns an empty Manager.
func NewManager(opts ManagerOptions) *Manager {
	if opts.MaxSessions <= 0 {
		opts.MaxSessions = DefaultMaxSessions
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	return &Manager{opts: opts, sessions: make(map[string]*Session)}
}

// Start launches dlv for req, connects to it, sets the initial breakpoints and
// returns the session. The program is stopped at its entry point; call
// Command("continue") to run to the first breakpoint. A failed start leaves no
// process or generated file behind.
func (m *Manager) Start(ctx context.Context, req StartRequest) (*Session, error) {
	id, err := m.reserve()
	if err != nil {
		return nil, err
	}
	s, err := m.start(ctx, id, req)
	if err != nil {
		m.mu.Lock()
		delete(m.sessions, id)
		m.mu.Unlock()
		return nil, err
	}
	m.mu.Lock()
	m.sessions[id] = s
	closed := m.closed
	m.mu.Unlock()
	if closed {
		_, _ = s.Stop(context.Background())
		return nil, errorf(CodeLimit, nil, "the debug session manager is shutting down")
	}
	return s, nil
}

// reserve claims a session id, pruning dead sessions first so they do not
// count against the cap.
func (m *Manager) reserve() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return "", errorf(CodeLimit, nil, "the debug session manager is shutting down")
	}
	live := 0
	for id, s := range m.sessions {
		if s == nil {
			live++ // a start in flight holds its slot
			continue
		}
		if !s.Alive() {
			delete(m.sessions, id)
			continue
		}
		live++
	}
	if live >= m.opts.MaxSessions {
		return "", errorf(CodeLimit, nil, "%d debug sessions are already running (the cap); stop one with fw_debug_stop", live)
	}
	m.seq++
	id := "dbg-" + strconv.Itoa(m.seq)
	m.sessions[id] = nil
	return id, nil
}

func (m *Manager) start(ctx context.Context, id string, req StartRequest) (*Session, error) {
	plan, err := req.Target.Prepare(m.opts.ProjectDir, m.opts.Replay, false)
	if err != nil {
		return nil, err
	}
	// The test binary goes to a temp directory fw removes, never into the project.
	binDir, err := os.MkdirTemp("", "fw-debug-")
	if err != nil {
		for _, fn := range plan.Cleanup {
			fn()
		}
		return nil, errorf(CodeStart, err, "create a directory for the test binary: %v", err)
	}
	plan.Cleanup = append(plan.Cleanup, func() { _ = os.RemoveAll(binDir) })
	cleanup := func() {
		for _, fn := range plan.Cleanup {
			fn()
		}
	}
	timeout := req.StartTimeout
	if timeout <= 0 {
		timeout = DefaultStartTimeout
	}
	lctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	proc, err := Launch(lctx, LaunchSpec{
		Dlv: m.opts.Dlv, Dir: m.opts.ProjectDir,
		Subcommand: plan.Subcommand, ProgramArgs: plan.ProgramArgs, Env: m.opts.Env, Output: OutputPath(binDir),
	})
	if err != nil {
		cleanup()
		return nil, err
	}
	client, err := Dial(lctx, proc.Addr())
	if err != nil {
		err = startFailure(proc, err)
		cleanup()
		return nil, err
	}
	idle := m.opts.IdleTimeout
	if idle < 0 {
		idle = 0
	}
	s := newSession(lctx, id, plan.Description, m.opts.ProjectDir, proc, client, idle, plan.Cleanup)
	// dlv can also accept the connection and then give up: a session without a
	// program is a failed start, not a session to hand out.
	if s.DebuggeePID() == 0 && proc.waitDone(startExitGrace) {
		_, _ = s.Stop(context.Background())
		return nil, startFailure(proc, errors.New("dlv exited right after it listened"))
	}
	for _, bp := range req.Breakpoints {
		if _, err := s.Break(lctx, bp.File, bp.Line, bp.Condition); err != nil {
			_, _ = s.Stop(context.Background())
			return nil, err
		}
	}
	return s, nil
}

// startExitGrace is how long a dlv that failed a start gets to finish exiting,
// so its own explanation is complete before it goes into the error.
const startExitGrace = 5 * time.Second

// startFailure builds the error for a start that failed after dlv printed its
// address, and stops dlv. dlv prints the address before it launches the
// program, so the reason (no tests, not a main package) is in its output and not
// in the connection error.
func startFailure(proc *Process, err error) error {
	if !proc.waitDone(startExitGrace) {
		proc.Kill()
	}
	return errorf(CodeStart, err, "dlv did not start the program: %v; output:\n%s", err, strings.TrimSpace(proc.Output()))
}

// Get returns the session with the given id.
func (m *Manager) Get(id string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[id]; s != nil {
		return s, nil
	}
	return nil, errorf(CodeUnknown, nil, "no debug session %q; start one with fw_debug_start", id)
}

// Stop stops and forgets the session with the given id.
func (m *Manager) Stop(ctx context.Context, id string) (StopResult, error) {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		return StopResult{}, errorf(CodeUnknown, nil, "no debug session %q", id)
	}
	return s.Stop(ctx)
}

// List describes the sessions, ordered by id.
func (m *Manager) List() []SessionInfo {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if s != nil {
			all = append(all, s)
		}
	}
	m.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return all[i].id < all[j].id })
	out := make([]SessionInfo, 0, len(all))
	for _, s := range all {
		out = append(out, s.Info())
	}
	return out
}

// Close stops every session and refuses new ones. It is safe to call twice.
func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	m.closed = true
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if s != nil {
			all = append(all, s)
		}
	}
	m.sessions = make(map[string]*Session)
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.Stop(ctx)
		}()
	}
	wg.Wait()
}

// Info describes the session.
func (s *Session) Info() SessionInfo {
	return SessionInfo{
		ID: s.id, Target: s.target, DlvPID: s.proc.PID(), DebuggeePID: s.DebuggeePID(),
		Addr: s.proc.Addr(), Breakpoints: s.Breakpoints(),
	}
}
