package devserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

// upstreamReadyTimeout bounds how long a freshly started server may take to
// accept connections before it is treated as failed.
const upstreamReadyTimeout = 3 * time.Second

// upstreamExitTimeout bounds waiting for the processes of a stopped server.
const upstreamExitTimeout = 10 * time.Second

type upstreamManager struct {
	projectDir string
	serverPkg  string
	configPath string
	// distDir is app.outDir, the directory the app server embeds. The dev
	// build overlays it (see writeDevOverlay); "" means the default dist.
	distDir string
	// logs receives the app server's stdout and stderr and keeps a bounded ring.
	logs *serverLog

	mu         sync.Mutex
	cur        upstreamProc
	seq        int
	restarting bool
	stopped    bool
	// startErr is the failure of the last start or restart, empty once one succeeds.
	startErr string
}

// upstreamProc is one server process: its listen address, the binary it runs,
// and how to tear it down. A zero value is a no-op to kill.
type upstreamProc struct {
	cmd *exec.Cmd
	// tree holds cmd and everything it starts, and takes them down with fw dev
	// however fw dev ends.
	tree *proctree.Tree
	addr string
	bin  string
	// stop is an optional extra teardown hook used by tests in place of a process.
	stop func()
	// exited is closed once the process has exited and its output is flushed.
	// Only the waiter goroutine calls cmd.Wait, and kill waits on exited.
	exited <-chan struct{}
	// exitErr holds the process's Wait error. It is written before exited closes.
	exitErr *error
	// mark is the log sequence number taken before the process started.
	mark uint64
}

func (p upstreamProc) kill() {
	if p.tree != nil {
		p.tree.Kill()
		if p.exited != nil {
			<-p.exited // reaps the server; its error only says it was killed
		}
		// What the server started can hold its port a moment longer. Close kills
		// once more whatever is left.
		_ = p.tree.Reap(upstreamExitTimeout)
		p.tree.Close()
	}
	if p.stop != nil {
		p.stop()
	}
	if p.bin != "" {
		removeBinary(p.bin)
	}
}

// removeBinary deletes a stopped server's binary. Windows keeps the image of a
// process locked until it is torn down, which can trail its job being empty, so
// a failed removal is retried. A binary that stays is overwritten by a later
// run; .fw holds nothing else of value.
func removeBinary(path string) {
	deadline := time.Now().Add(upstreamExitTimeout)
	for {
		err := os.Remove(path)
		if err == nil || errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// serverBuildError is a failed compile of the app server.
type serverBuildError struct {
	err   error
	diags []diag.Diagnostic
}

func (e *serverBuildError) Error() string { return e.err.Error() }
func (e *serverBuildError) Unwrap() error { return e.err }

// upstreamDiagnostics returns the diagnostics for an error of StartOrRestart.
// The caller adds one for an error that has none.
func upstreamDiagnostics(err error) []diag.Diagnostic {
	var be *serverBuildError
	if errors.As(err, &be) {
		return be.diags
	}
	return []diag.Diagnostic{{Code: serverStartCode, Severity: "error", Message: err.Error()}}
}

func newUpstreamManager(projectDir, serverPkg string) *upstreamManager {
	cfgPath := ""
	if projectDir != "" {
		cand := filepath.Join(projectDir, "fw.json")
		if _, err := os.Stat(cand); err == nil {
			cfgPath = cand
		}
	}
	return &upstreamManager{
		projectDir: projectDir,
		serverPkg:  serverPkg,
		configPath: cfgPath,
		logs:       newServerLog(os.Stderr),
	}
}

// ServerLog returns the recent app-server output, oldest first. n <= 0 returns all.
func (u *upstreamManager) ServerLog(n int) []ServerLogLine {
	if u == nil {
		return nil
	}
	return u.logs.Lines(n)
}

// StartupFailure returns the error of the last failed start while no upstream
// is serving, or "" when an upstream serves or nothing has failed.
func (u *upstreamManager) StartupFailure() string {
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cur.addr != "" {
		return ""
	}
	return u.startErr
}

func (u *upstreamManager) TargetURL() string {
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cur.addr == "" {
		return ""
	}
	return "http://" + u.cur.addr
}

// Starting reports whether a start or restart is in flight and no upstream is
// serving yet. The proxy waits for such an upstream instead of serving the
// fallback shell. During a restart of a running upstream it reports false,
// because the old process keeps serving until the new one is ready.
func (u *upstreamManager) Starting() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.restarting && u.cur.addr == ""
}

func (u *upstreamManager) StartOrRestart(ctx context.Context) error {
	if u == nil || u.projectDir == "" || u.serverPkg == "" {
		return nil
	}
	err := u.startOrRestart(ctx)
	if ctx.Err() == nil {
		u.mu.Lock()
		u.startErr = ""
		if err != nil {
			u.startErr = err.Error()
		}
		u.mu.Unlock()
	}
	return err
}

func (u *upstreamManager) startOrRestart(ctx context.Context) error {
	if err := config.ValidatePackagePath(u.serverPkg); err != nil {
		return fmt.Errorf("invalid serverPkg: %w", err)
	}

	u.mu.Lock()
	if u.restarting {
		u.mu.Unlock()
		return nil
	}
	u.restarting = true
	u.seq++
	seq := u.seq
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.restarting = false
		u.mu.Unlock()
	}()

	fwDir := filepath.Join(u.projectDir, ".fw")
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		return err
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	nextBin := filepath.Join(fwDir, fmt.Sprintf("dev-server-%d%s", seq, ext))

	// The server embeds app.outDir, which a release build owns. The overlay makes
	// it embed the dev build in .fw/dev instead, so it always matches the Wasm
	// this start follows (#174).
	overlay, err := writeDevOverlay(u.projectDir, u.distDir)
	if err != nil {
		return fmt.Errorf("prepare dev overlay: %w", err)
	}
	buildCmd := exec.CommandContext(ctx, "go", "build", "-tags=fwdev", "-overlay="+overlay, "-o", nextBin, u.serverPkg)
	buildCmd.Dir = u.projectDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		_ = os.Remove(nextBin)
		text := diag.GoBuildText(out)
		diags := diag.ParseGoBuildJSON(out, u.projectDir)
		if len(diags) == 0 && text != "" {
			diags = []diag.Diagnostic{{Code: "FW-BUILD-TYPE", Severity: "error", Message: text}}
		}
		return &serverBuildError{
			err:   fmt.Errorf("build upstream server %s: %w: %s", u.serverPkg, err, text),
			diags: diags,
		}
	}

	port, err := reserveLoopbackPort()
	if err != nil {
		_ = os.Remove(nextBin)
		return err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	runCmd := exec.Command(nextBin)
	runCmd.Dir = u.projectDir
	// Output goes through pipes that a reader drains as lines arrive, so the
	// child never blocks on a full pipe and its lines are never split.
	outW := u.logs.writer("stdout")
	errW := u.logs.writer("stderr")
	runCmd.Stdout = outW
	runCmd.Stderr = errW
	env := append(os.Environ(),
		"ADDR="+addr,
		"PORT="+strconv.Itoa(port),
		// Lets the fwdev server renderer tag component roots with data-fw-owner.
		"FW_DEV_COMPONENTS=1",
	)
	// A server that opens dist at run time, and so misses the overlay, reads the
	// dev build from here (app.WithAssets in fwdev builds).
	if devDir, err := filepath.Abs(builder.DevOutDir(u.projectDir)); err == nil {
		env = append(env, "FW_DEV_ASSETS_DIR="+devDir)
	}
	if u.configPath != "" {
		env = append(env, "FW_CONFIG_PATH="+u.configPath)
	}
	runCmd.Env = env

	mark := u.logs.Mark()
	tree, err := proctree.New(runCmd)
	if err == nil {
		err = tree.Start()
	}
	if err != nil {
		_ = os.Remove(nextBin)
		return fmt.Errorf("start upstream server: %w", err)
	}

	exited := make(chan struct{})
	waitErr := new(error)
	next := upstreamProc{cmd: runCmd, tree: tree, addr: addr, bin: nextBin, exited: exited, exitErr: waitErr, mark: mark}
	go func() {
		*waitErr = runCmd.Wait()
		_ = outW.Close()
		_ = errW.Close()
		close(exited)
	}()
	ready := func(c context.Context, a string) bool {
		return waitReadyOrExit(c, a, upstreamReadyTimeout, exited)
	}
	return u.activate(ctx, next, ready)
}

// activate makes next the serving upstream once ready reports that it accepts
// connections. The previous process keeps serving until the swap, so there is
// never a moment without a working upstream. If next never becomes ready, next
// is torn down and the previous process is left running. The previous process
// is stopped only after the swap.
func (u *upstreamManager) activate(ctx context.Context, next upstreamProc, ready func(context.Context, string) bool) error {
	if !ready(ctx, next.addr) {
		exitErr := next.exitedErr()
		next.kill()
		if err := ctx.Err(); err != nil {
			return err
		}
		if exitErr != nil {
			return u.startupExitError(next, exitErr)
		}
		return fmt.Errorf("upstream server %s did not accept connections within %s", next.addr, upstreamReadyTimeout)
	}

	u.mu.Lock()
	if u.stopped {
		u.mu.Unlock()
		next.kill()
		return errors.New("upstream manager stopped")
	}
	old := u.cur
	u.cur = next
	u.mu.Unlock()

	old.kill()
	return nil
}

// exitedErr returns the process's exit error when it has exited during startup,
// or nil when it is still running.
func (p upstreamProc) exitedErr() error {
	if p.exited == nil {
		return nil
	}
	select {
	case <-p.exited:
		if *p.exitErr == nil {
			return errors.New("exit status 0")
		}
		return *p.exitErr
	default:
		return nil
	}
}

// startupExitError reports a server that exited before it became ready. It
// quotes the output the server wrote since it started, which carries any panic.
func (u *upstreamManager) startupExitError(p upstreamProc, exitErr error) error {
	const excerptLines = 40
	lines := u.logs.Since(p.mark, excerptLines)
	var b strings.Builder
	fmt.Fprintf(&b, "upstream server exited during startup: %v", exitErr)
	for _, ln := range lines {
		b.WriteString("\n")
		b.WriteString(ln.Text)
	}
	return errors.New(b.String())
}

// Stop shuts the managed upstream down for good; later restarts are refused.
func (u *upstreamManager) Stop() {
	if u == nil {
		return
	}
	u.mu.Lock()
	cur := u.cur
	u.stopped = true
	u.cur = upstreamProc{}
	u.mu.Unlock()

	cur.kill()
}

func reserveLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	ta, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address")
	}
	return ta.Port, nil
}

func dialUpstreamReady(ctx context.Context, addr string) bool {
	return waitForPort(ctx, addr, upstreamReadyTimeout)
}

// waitForPort polls addr until it accepts a TCP connection, reporting whether it did before timeout or ctx end.
func waitForPort(ctx context.Context, addr string, timeout time.Duration) bool {
	return waitReadyOrExit(ctx, addr, timeout, nil)
}

// waitReadyOrExit is waitForPort that also gives up as soon as exited is
// closed, so a server that dies during startup is reported at once rather
// than after the full timeout. A nil exited never fires.
func waitReadyOrExit(ctx context.Context, addr string, timeout time.Duration, exited <-chan struct{}) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		select {
		case <-exited:
			return false
		default:
		}
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-exited:
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return false
}

func hasGoPackageFiles(projectDir, pkgPath string) bool {
	if projectDir == "" || pkgPath == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(projectDir, "go.mod")); err != nil {
		return false
	}
	rel := strings.TrimPrefix(pkgPath, "./")
	pkgDir := filepath.Join(projectDir, filepath.FromSlash(rel))
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			return true
		}
	}
	return false
}
