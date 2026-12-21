package delve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

// listenPrefix starts the line dlv prints once its API server accepts connections.
const listenPrefix = "API server listening at: "

// outputLimit bounds the stdout and stderr tail kept from dlv and the debuggee.
const outputLimit = 64 << 10

// FindDlv returns the dlv executable: FW_DLV when set, otherwise PATH, then the
// Go install directories. A missing dlv yields FW-DEBUG-DLV-MISSING with the
// install command.
func FindDlv() (string, error) {
	if p := os.Getenv("FW_DLV"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", errorf(CodeDlvMissing, err, "FW_DLV points to %q, which is not usable: %v", p, err)
		}
		return p, nil
	}
	if p, err := exec.LookPath("dlv"); err == nil {
		return p, nil
	}
	name := "dlv"
	if runtime.GOOS == "windows" {
		name = "dlv.exe"
	}
	var dirs []string
	if d := os.Getenv("GOBIN"); d != "" {
		dirs = append(dirs, d)
	}
	for _, d := range filepath.SplitList(os.Getenv("GOPATH")) {
		dirs = append(dirs, filepath.Join(d, "bin"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "go", "bin"))
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	msg := "dlv (Delve) is not installed; install it with: " + InstallHint
	if runtime.GOOS == "windows" && runtime.GOARCH == "arm64" {
		msg += " (note: Delve does not support windows/arm64)"
	}
	return "", errorf(CodeDlvMissing, nil, "%s", msg)
}

// tailBuffer keeps the last outputLimit bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - outputLimit; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// lineSink receives dlv's combined stdout and stderr: it keeps a tail for
// error messages and reports the API address from the first listening line.
type lineSink struct {
	mu      sync.Mutex
	tail    *tailBuffer
	partial []byte
	sent    bool
	addr    chan<- string
}

func (l *lineSink) Write(p []byte) (int, error) {
	_, _ = l.tail.Write(p)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent {
		return len(p), nil
	}
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(l.partial[:i]))
		l.partial = l.partial[i+1:]
		if rest, ok := strings.CutPrefix(line, listenPrefix); ok {
			l.sent = true
			l.partial = nil
			l.addr <- strings.TrimSpace(rest)
			break
		}
	}
	if len(l.partial) > outputLimit {
		l.partial = nil
	}
	return len(p), nil
}

// Process is one running headless dlv child. fw owns it: it is stopped by PID
// through Kill and never by image name.
type Process struct {
	tree    *proctree.Tree
	cmd     *exec.Cmd
	addr    string
	out     *tailBuffer
	done    chan struct{}
	waitErr error
}

// LaunchSpec describes the dlv process to start.
type LaunchSpec struct {
	// Dlv is the dlv executable; empty means FindDlv.
	Dlv string
	// Dir is dlv's working directory (the project root).
	Dir string
	// Subcommand is the dlv subcommand and its package argument, for example
	// ["test", "./pkg"].
	Subcommand []string
	// ProgramArgs follow "--" and reach the debuggee (test flags for dlv test).
	ProgramArgs []string
	// Env is extra environment for dlv and the debuggee.
	Env []string
	// Output is where dlv test writes the test binary. Without it dlv writes
	// debug.test into Dir, which leaves a binary in the project when dlv is killed.
	Output string
}

// OutputPath returns a test binary path inside dir, with the platform's
// executable suffix.
func OutputPath(dir string) string {
	name := "debug.test"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

// DlvArgs returns the full dlv command line for spec: the subcommand, the
// headless API flags bound to a loopback port the OS picks, and the program args.
func DlvArgs(spec LaunchSpec) []string {
	args := append([]string(nil), spec.Subcommand...)
	if spec.Output != "" {
		args = append(args, "--output="+spec.Output)
	}
	args = append(args,
		"--headless",
		"--api-version=2",
		"--accept-multiclient=false",
		"--listen=127.0.0.1:0",
	)
	if len(spec.ProgramArgs) > 0 {
		args = append(args, "--")
		args = append(args, spec.ProgramArgs...)
	}
	return args
}

// Launch starts dlv headless and waits until it prints the address of its API
// server. It fails with FW-DEBUG-DLV-MISSING when dlv is not installed,
// otherwise with FW-DEBUG-START, carrying the tail of dlv's output (compile
// errors of the test package appear there).
func Launch(ctx context.Context, spec LaunchSpec) (*Process, error) {
	dlv := spec.Dlv
	if dlv == "" {
		var err error
		if dlv, err = FindDlv(); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(dlv, DlvArgs(spec)...)
	cmd.Dir = spec.Dir
	cmd.Env = append(os.Environ(), spec.Env...)
	// dlv and the debuggee it starts stop together, and with this process.
	tree, err := proctree.New(cmd)
	if err != nil {
		return nil, errorf(CodeStart, err, "prepare dlv's processes: %v", err)
	}
	p := &Process{cmd: cmd, tree: tree, out: &tailBuffer{}, done: make(chan struct{})}
	addrCh := make(chan string, 1)
	sink := &lineSink{tail: p.out, addr: addrCh}
	cmd.Stdout = sink
	cmd.Stderr = sink
	// A debuggee that outlives dlv would keep the pipes open forever; WaitDelay
	// closes them a moment after dlv exits so Wait cannot hang.
	cmd.WaitDelay = 2 * time.Second
	if err := tree.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, errorf(CodeDlvMissing, err, "dlv %q cannot be run: %v; install it with: %s", dlv, err, InstallHint)
		}
		return nil, errorf(CodeStart, err, "start dlv: %v", err)
	}
	go func() {
		p.waitErr = cmd.Wait()
		tree.Close() // a debuggee must not outlive dlv
		close(p.done)
	}()

	select {
	case p.addr = <-addrCh:
		return p, nil
	case <-p.done:
		return nil, errorf(CodeStart, p.waitErr, "dlv exited before it listened (%v); output:\n%s", p.waitErr, strings.TrimSpace(p.Output()))
	case <-ctx.Done():
		p.Kill()
		return nil, errorf(CodeStart, ctx.Err(), "dlv did not report its API address before the start deadline (%v); output so far:\n%s", ctx.Err(), strings.TrimSpace(p.Output()))
	}
}

// PID returns the dlv process ID.
func (p *Process) PID() int { return p.cmd.Process.Pid }

// Addr returns the loopback address of dlv's JSON-RPC API.
func (p *Process) Addr() string { return p.addr }

// Done is closed once dlv has exited and its output is drained.
func (p *Process) Done() <-chan struct{} { return p.done }

// Output returns the tail of dlv's stdout and stderr, which includes the
// debuggee's output.
func (p *Process) Output() string { return p.out.String() }

// ExitErr returns dlv's exit error after Done is closed.
func (p *Process) ExitErr() error {
	select {
	case <-p.done:
		return p.waitErr
	default:
		return nil
	}
}

// Kill force-stops dlv and its process tree and waits for it.
func (p *Process) Kill() {
	p.tree.Kill()
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
	}
}

// waitDone waits up to d for dlv to exit on its own.
func (p *Process) waitDone(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-p.done:
		return true
	case <-t.C:
		return false
	}
}
