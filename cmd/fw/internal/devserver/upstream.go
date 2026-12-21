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

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// upstreamReadyTimeout bounds how long a freshly started server may take to
// accept connections before it is treated as failed.
const upstreamReadyTimeout = 3 * time.Second

type upstreamManager struct {
	projectDir string
	serverPkg  string
	configPath string

	mu         sync.Mutex
	cur        upstreamProc
	seq        int
	restarting bool
	stopped    bool
}

// upstreamProc is one server process: its listen address, the binary it runs,
// and how to tear it down. A zero value is a no-op to kill.
type upstreamProc struct {
	cmd  *exec.Cmd
	addr string
	bin  string
	// stop is an optional extra teardown hook used by tests in place of a process.
	stop func()
}

func (p upstreamProc) kill() {
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
	}
	if p.stop != nil {
		p.stop()
	}
	if p.bin != "" {
		_ = os.Remove(p.bin)
	}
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
	}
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

	buildCmd := exec.CommandContext(ctx, "go", "build", "-tags=fwdev", "-o", nextBin, u.serverPkg)
	buildCmd.Dir = u.projectDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		_ = os.Remove(nextBin)
		return fmt.Errorf("build upstream server %s: %w: %s", u.serverPkg, err, strings.TrimSpace(string(out)))
	}

	port, err := reserveLoopbackPort()
	if err != nil {
		_ = os.Remove(nextBin)
		return err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	runCmd := exec.Command(nextBin)
	runCmd.Dir = u.projectDir
	env := append(os.Environ(),
		"ADDR="+addr,
		"PORT="+strconv.Itoa(port),
		// Lets the fwdev server renderer tag component roots with data-fw-owner.
		"FW_DEV_COMPONENTS=1",
	)
	if u.configPath != "" {
		env = append(env, "FW_CONFIG_PATH="+u.configPath)
	}
	runCmd.Env = env

	if err := runCmd.Start(); err != nil {
		_ = os.Remove(nextBin)
		return fmt.Errorf("start upstream server: %w", err)
	}

	next := upstreamProc{cmd: runCmd, addr: addr, bin: nextBin}
	return u.activate(ctx, next, dialUpstreamReady)
}

// activate makes next the serving upstream once ready reports that it accepts
// connections. The previous process keeps serving until the swap, so there is
// never a moment without a working upstream. If next never becomes ready, next
// is torn down and the previous process is left running. The previous process
// is stopped only after the swap.
func (u *upstreamManager) activate(ctx context.Context, next upstreamProc, ready func(context.Context, string) bool) error {
	if !ready(ctx, next.addr) {
		next.kill()
		if err := ctx.Err(); err != nil {
			return err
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
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		select {
		case <-ctx.Done():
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
