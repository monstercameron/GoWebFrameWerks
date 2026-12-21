package cdp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

// Mode selects how fw talks to a browser it launched.
type Mode string

const (
	// ModeAuto uses a pipe where the platform allows it and loopback otherwise.
	ModeAuto Mode = ""
	// ModePipe uses --remote-debugging-pipe (Linux and macOS).
	ModePipe Mode = "pipe"
	// ModePort uses --remote-debugging-port=0 on loopback and reads the port
	// from DevToolsActivePort in the profile.
	ModePort Mode = "port"
)

// LaunchOptions configures Launch. The zero value is usable.
type LaunchOptions struct {
	// Executable is the browser to run; empty means FindBrowser.
	Executable string
	// ProfileRoot is the directory that holds per-browser profiles; empty means
	// <os temp dir>/fw-browsers. Every browser gets a fresh profile inside it.
	ProfileRoot string
	// Mode picks the connection kind; FW_CDP_MODE=pipe|port overrides ModeAuto.
	Mode Mode
	// URL is the initial page; empty means about:blank.
	URL string
	// Args are extra command-line flags appended after the defaults.
	Args []string
	// StartTimeout bounds waiting for the DevTools endpoint; 0 means 30s.
	StartTimeout time.Duration
	// MaxMessageBytes bounds one protocol message; 0 means DefaultMaxMessageBytes.
	MaxMessageBytes int
}

// Browser is a browser process fw started, its DevTools connection and its
// temporary profile. Stop releases all three.
type Browser struct {
	client  *Client
	cmd     *exec.Cmd
	pid     int
	profile string
	// tmp is a short temp directory outside the profile, or "" when the browser's
	// temp files live inside it. Stop removes it with the profile.
	tmp     string
	port    int
	mode    Mode
	version Version
	stderr  *tailBuffer
	tree    *proctree.Tree

	exited   chan struct{}
	stopOnce sync.Once
	stopErr  error
}

// Client returns the browser-level DevTools connection.
func (b *Browser) Client() *Client { return b.client }

// PID returns the browser's process ID.
func (b *Browser) PID() int { return b.pid }

// Port returns the loopback DevTools port in ModePort, or 0 in ModePipe.
func (b *Browser) Port() int { return b.port }

// Mode returns the connection mode actually used.
func (b *Browser) Mode() Mode { return b.mode }

// ProfileDir returns the temporary user-data-dir, deleted by Stop.
func (b *Browser) ProfileDir() string { return b.profile }

// Version returns what Browser.getVersion answered at launch.
func (b *Browser) Version() Version { return b.version }

// Done is closed when the browser process has exited.
func (b *Browser) Done() <-chan struct{} { return b.exited }

// StderrTail returns the last bytes the browser wrote to stderr.
func (b *Browser) StderrTail() string { return b.stderr.String() }

// Launch starts a headless browser with a fresh temporary profile and connects
// to it. ctx bounds the startup only; the browser lives until Stop.
func Launch(ctx context.Context, opts LaunchOptions) (*Browser, error) {
	exe := opts.Executable
	if exe == "" {
		exe = FindBrowser()
	}
	if exe == "" {
		return nil, newError(CodeBrowserNotFound, "no Chrome, Chromium or Edge executable found (set FW_CHROME to the browser path)", nil)
	}
	root := opts.ProfileRoot
	if root == "" {
		root = filepath.Join(os.TempDir(), "fw-browsers")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, newError(CodeBrowserLaunch, "create profile root "+root, err)
	}

	mode := opts.Mode
	if mode == ModeAuto {
		switch strings.ToLower(os.Getenv("FW_CDP_MODE")) {
		case "pipe":
			mode = ModePipe
		case "port":
			mode = ModePort
		default:
			if pipeSupported {
				mode = ModePipe
			} else {
				mode = ModePort
			}
		}
		b, err := launchOnce(ctx, exe, root, mode, opts)
		if err != nil && mode == ModePipe {
			// A browser that will not speak the pipe still works over loopback.
			if b2, err2 := launchOnce(ctx, exe, root, ModePort, opts); err2 == nil {
				return b2, nil
			}
		}
		return b, err
	}
	if mode == ModePipe && !pipeSupported {
		return nil, newError(CodeBrowserLaunch, "pipe mode is not supported on this platform", nil)
	}
	return launchOnce(ctx, exe, root, mode, opts)
}

func launchOnce(ctx context.Context, exe, root string, mode Mode, opts LaunchOptions) (*Browser, error) {
	timeout := opts.StartTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	profile, err := os.MkdirTemp(root, profilePrefix)
	if err != nil {
		return nil, newError(CodeBrowserLaunch, "create profile directory", err)
	}
	tmp, outside, err := makeBrowserTemp(profile)
	if err != nil {
		_ = os.RemoveAll(profile)
		return nil, newError(CodeBrowserLaunch, "create browser temp directory", err)
	}
	if outside == "" {
		tmp = filepath.Join(profile, "tmp")
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			_ = os.RemoveAll(profile)
			return nil, newError(CodeBrowserLaunch, "create profile temp directory", err)
		}
	}
	// discard removes everything this launch created when it fails before a
	// Browser owns it.
	discard := func() {
		_ = os.RemoveAll(profile)
		removeOutsideTemp(outside)
	}
	if err := writeProfileLock(profile, profileLock{OwnerPID: os.Getpid(), StartedAt: time.Now().UTC().Format(time.RFC3339), TmpDir: outside}); err != nil {
		discard()
		return nil, newError(CodeBrowserLaunch, "write profile lock", err)
	}

	cmd := exec.Command(exe, browserArgs(exe, profile, mode, opts)...)
	// The browser's own temp files go inside the profile (or a short directory
	// the Browser owns, see makeBrowserTemp) and are removed with it.
	cmd.Env = append(os.Environ(), "TEMP="+tmp, "TMP="+tmp, "TMPDIR="+tmp)
	stderr := &tailBuffer{max: 4 << 10}
	cmd.Stderr = stderr
	// Helper processes inherit stderr; do not let a straggler hold Wait open.
	cmd.WaitDelay = 2 * time.Second
	tree, err := proctree.New(cmd)
	if err != nil {
		discard()
		return nil, newError(CodeBrowserLaunch, "prepare the browser's process group", err)
	}

	var pipes *pipePair
	if mode == ModePipe {
		if pipes, err = newPipePair(); err != nil {
			discard()
			tree.Close()
			return nil, newError(CodeBrowserLaunch, "create debugging pipe", err)
		}
		pipes.attach(cmd)
	}
	if err := tree.Start(); err != nil {
		if pipes != nil {
			pipes.abort()
		}
		_ = removeProfile(profile)
		removeOutsideTemp(outside)
		return nil, newError(CodeBrowserLaunch, "start "+exe, err)
	}
	b := &Browser{cmd: cmd, pid: cmd.Process.Pid, profile: profile, tmp: outside, mode: mode, stderr: stderr, tree: tree, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		// Helpers can outlive the main process and keep profile files open.
		tree.Kill()
		close(b.exited)
	}()
	_ = writeProfileLock(profile, profileLock{OwnerPID: os.Getpid(), BrowserPID: b.pid, StartedAt: time.Now().UTC().Format(time.RFC3339), TmpDir: outside})

	fail := func(msg string, cause error) (*Browser, error) {
		if pipes != nil {
			pipes.abort()
		}
		// A browser that never got ready has nothing to save by quitting.
		tree.Kill()
		if stopErr := b.Stop(); stopErr != nil {
			cause = errors.Join(cause, stopErr)
		}
		if tail := stderr.String(); tail != "" {
			msg += "\nbrowser stderr (tail):\n" + tail
		}
		return nil, newError(CodeBrowserLaunch, msg, cause)
	}

	startCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch mode {
	case ModePipe:
		pipes.started()
		r, w := pipes.streams()
		b.client = newClient(newPipeTransport(r, w, opts.MaxMessageBytes))
	default:
		port, wsURL, err := b.waitForPort(startCtx)
		if err != nil {
			return fail("the browser did not report a DevTools endpoint", err)
		}
		b.port = port
		c, err := dialMax(startCtx, wsURL, opts.MaxMessageBytes)
		if err != nil {
			return fail("connect to the browser", err)
		}
		b.client = c
	}
	v, err := b.client.Version(startCtx)
	if err != nil {
		return fail("the browser did not answer Browser.getVersion", err)
	}
	b.version = v
	return b, nil
}

// browserArgs returns the command line for one headless launch.
func browserArgs(exe, profile string, mode Mode, opts LaunchOptions) []string {
	var args []string
	if !strings.Contains(strings.ToLower(exe), "headless-shell") {
		args = append(args, "--headless=new")
	}
	switch mode {
	case ModePipe:
		args = append(args, "--remote-debugging-pipe")
	default:
		args = append(args, "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1")
	}
	args = append(args,
		"--user-data-dir="+profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding",
		"--disable-extensions",
		"--disable-sync",
		"--mute-audio",
		"--enable-precise-memory-info",
	)
	if os.Getenv("FW_CHROME_NO_SANDBOX") == "1" || runningAsRoot() {
		args = append(args, "--no-sandbox")
	}
	args = append(args, opts.Args...)
	url := opts.URL
	if url == "" {
		url = "about:blank"
	}
	return append(args, url)
}

// waitForPort polls the profile's DevToolsActivePort file, which the browser
// writes once its debugging server listens: line 1 is the port, line 2 the
// browser WebSocket path.
func (b *Browser) waitForPort(ctx context.Context) (int, string, error) {
	path := filepath.Join(b.profile, "DevToolsActivePort")
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if raw, err := os.ReadFile(path); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) >= 2 {
				port, perr := strconv.Atoi(strings.TrimSpace(lines[0]))
				wsPath := strings.TrimSpace(lines[1])
				if perr == nil && port > 0 && strings.HasPrefix(wsPath, "/devtools/") {
					return port, fmt.Sprintf("ws://127.0.0.1:%d%s", port, wsPath), nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case <-b.exited:
			return 0, "", errors.New("the browser exited before it was ready")
		case <-ticker.C:
		}
	}
}

// AttachFirstPage waits for the browser's initial page target and attaches a
// flattened session to it. Launching with about:blank guarantees one exists.
func (b *Browser) AttachFirstPage(ctx context.Context) (*Session, error) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		targets, err := b.client.Targets(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range targets {
			if t.Type == "page" {
				return b.client.Attach(ctx, t.TargetID)
			}
		}
		select {
		case <-ctx.Done():
			return nil, newError(CodeTimeout, "the browser has no page target: "+ctx.Err().Error(), ctx.Err())
		case <-b.exited:
			return nil, newError(CodeClosed, "the browser exited before a page target appeared", nil)
		case <-ticker.C:
		}
	}
}

// Stop closes the browser and deletes its profile. In order it:
//
//  1. asks the browser to quit over DevTools,
//  2. waits for the main process to exit,
//  3. kills the browser's job object (Windows) or process group if it has not,
//  4. waits until no process of the browser runs, including helpers that
//     outlived a main process that exited on its own,
//  5. removes the profile, retrying while the system still holds files in it.
//
// Only processes in the browser's own job or group are killed. Stop returns a
// FW-BROWSER-CLEANUP error only when a process or the profile remains after all
// of those steps; a browser that was merely slow is not an error. It is safe to
// call more than once and from several goroutines; every call returns the first
// call's result.
func (b *Browser) Stop() error {
	b.stopOnce.Do(func() { b.stopErr = b.stop() })
	return b.stopErr
}

// Shutdown timings; variables so tests can shorten them. Each wait ends as soon
// as what it waits for happens, so a generous limit costs nothing for a healthy
// browser. They are sized for Edge on a loaded windows/arm64 machine, where a
// quit has taken 13s and the teardown of a killed browser 25s.
var (
	// quitTimeout bounds the reply to Browser.close.
	quitTimeout = 5 * time.Second
	// exitGrace is how long the browser may take to exit after being asked,
	// before it is killed.
	exitGrace = 30 * time.Second
	// killTimeout bounds waiting for killed processes to be gone.
	killTimeout = 60 * time.Second
)

func (b *Browser) stop() error {
	if b.client != nil {
		quit, cancel := context.WithTimeout(context.Background(), quitTimeout)
		_ = b.client.Browser().Call(quit, "Browser.close", nil, nil) // a failure only means step 3 is needed
		cancel()
		_ = b.client.Close()
		if !waitFor(b.exited, exitGrace) {
			b.tree.Kill()
		}
	}
	// Helpers can still be running, and hold profile files open while they do.
	deadline := time.Now().Add(killTimeout)
	reapErr := b.tree.Reap(killTimeout)
	exited := waitFor(b.exited, time.Until(deadline))
	removeErr := removeProfile(b.profile)
	removeOutsideTemp(b.tmp)

	// A teardown can finish while the profile removal waits for it.
	if !exited {
		exited = waitFor(b.exited, 0)
	}
	if reapErr != nil && !b.tree.Alive() {
		reapErr = nil
	}
	b.tree.Close()

	pid := strconv.Itoa(b.pid)
	var left []string
	if !exited {
		left = append(left, "browser process "+pid+" did not exit")
	} else if reapErr != nil {
		left = append(left, "processes of browser "+pid+" are still running")
	}
	if removeErr != nil {
		left = append(left, "its profile "+b.profile+" was left in place")
	}
	if len(left) == 0 {
		return nil
	}
	return newError(CodeBrowserCleanup, strings.Join(left, "; "), errors.Join(removeErr, reapErr))
}

// waitFor reports whether ch was closed within d; d of zero or less only checks.
func waitFor(ch <-chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	default:
	}
	if d <= 0 {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return false
	}
}
