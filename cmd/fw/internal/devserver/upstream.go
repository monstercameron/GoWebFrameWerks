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

type upstreamManager struct {
	projectDir string
	serverPkg  string
	configPath string

	mu         sync.Mutex
	cmd        *exec.Cmd
	addr       string
	binPath    string
	seq        int
	restarting bool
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
	if u.addr == "" {
		return ""
	}
	return "http://" + u.addr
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

	u.Stop()

	runCmd := exec.Command(nextBin)
	runCmd.Dir = u.projectDir
	env := append(os.Environ(),
		"ADDR="+addr,
		"PORT="+strconv.Itoa(port),
	)
	if u.configPath != "" {
		env = append(env, "FW_CONFIG_PATH="+u.configPath)
	}
	runCmd.Env = env

	if err := runCmd.Start(); err != nil {
		_ = os.Remove(nextBin)
		return fmt.Errorf("start upstream server: %w", err)
	}

	u.mu.Lock()
	u.cmd = runCmd
	u.addr = addr
	u.binPath = nextBin
	u.mu.Unlock()

	waitForPort(ctx, addr, 3*time.Second)
	return nil
}

func (u *upstreamManager) Stop() {
	if u == nil {
		return
	}
	u.mu.Lock()
	cmd := u.cmd
	bin := u.binPath
	u.cmd = nil
	u.addr = ""
	u.binPath = ""
	u.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	if bin != "" {
		_ = os.Remove(bin)
	}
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

func waitForPort(ctx context.Context, addr string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return
		}
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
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
