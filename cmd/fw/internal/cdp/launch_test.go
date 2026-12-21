package cdp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// useFakeBrowser points Launch at this test binary acting as a browser.
func useFakeBrowser(t *testing.T) LaunchOptions {
	t.Helper()
	t.Setenv(fakeBrowserEnv, "1")
	return LaunchOptions{Executable: os.Args[0], ProfileRoot: t.TempDir(), StartTimeout: 20 * time.Second}
}

// deadPID returns the PID of a process that has already exited.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	// Without this the helper would inherit the fake-browser switch and never exit.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "FW_CDP_FAKE") })
	if err := cmd.Run(); err != nil {
		t.Fatalf("run helper process: %v", err)
	}
	return cmd.ProcessState.Pid()
}

func profilesIn(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestLaunchPortModeLifecycle(t *testing.T) {
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	if b.Mode() != ModePort || b.Port() <= 0 || b.PID() <= 0 {
		t.Fatalf("got mode %q port %d pid %d, want port mode with a port and a PID", b.Mode(), b.Port(), b.PID())
	}
	if b.Version().Product != "FakeChrome/1.0" {
		t.Fatalf("got version %+v, want FakeChrome/1.0", b.Version())
	}
	if !strings.HasPrefix(b.ProfileDir(), opts.ProfileRoot) {
		t.Fatalf("profile %q is not under the profile root %q", b.ProfileDir(), opts.ProfileRoot)
	}
	lock, ok := readProfileLock(b.ProfileDir())
	if !ok || lock.OwnerPID != os.Getpid() || lock.BrowserPID != b.PID() {
		t.Fatalf("got lock %+v ok=%v, want owner %d and browser %d", lock, ok, os.Getpid(), b.PID())
	}

	page, err := b.AttachFirstPage(context.Background())
	if err != nil || page.ID() != "FS1" {
		t.Fatalf("AttachFirstPage got %v, %v; want session FS1", page, err)
	}
	if err := b.Client().Browser().Call(context.Background(), "Nope.method", nil, nil); CodeOf(err) != CodeUnsupported {
		t.Fatalf("unknown method got %v, want FW-CDP-UNSUPPORTED", err)
	}

	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	within(t, b.Done(), "browser exit")
	if isProcessAlive(b.PID()) {
		t.Errorf("browser process %d is still running after Stop", b.PID())
	}
	if _, err := os.Stat(b.ProfileDir()); !os.IsNotExist(err) {
		t.Errorf("profile %s still exists after Stop (stat err %v)", b.ProfileDir(), err)
	}
	if err := b.Stop(); err != nil {
		t.Errorf("second Stop: %v", err)
	}
	if err := b.Client().Browser().Call(context.Background(), "Browser.getVersion", nil, nil); CodeOf(err) != CodeClosed {
		t.Errorf("call after Stop got %v, want FW-CDP-CLOSED", err)
	}
}

// shortStopTimings shortens the waits of Stop for one test.
func shortStopTimings(t *testing.T, quit, grace time.Duration) {
	t.Helper()
	oldQuit, oldGrace := quitTimeout, exitGrace
	quitTimeout, exitGrace = quit, grace
	t.Cleanup(func() { quitTimeout, exitGrace = oldQuit, oldGrace })
}

// Stop escalates from asking to killing, and a browser that had to be killed is
// not an error: only something that is left afterwards is.
func TestStopEscalation(t *testing.T) {
	tests := []struct {
		name string
		// delay is how long the browser takes to exit once asked; stubborn
		// means it never does.
		delay      string
		stubborn   bool
		grace      time.Duration
		wantKilled bool
	}{
		{name: "exits within the grace", delay: "200ms", grace: 20 * time.Second},
		{name: "exits only after the grace", delay: "1m", grace: 300 * time.Millisecond, wantKilled: true},
		{name: "never exits", stubborn: true, grace: 300 * time.Millisecond, wantKilled: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := useFakeBrowser(t)
			opts.Mode = ModePort
			helpers := useFakeHelpers(t)
			t.Setenv(fakeExitDelayEnv, tc.delay)
			if tc.stubborn {
				t.Setenv(fakeStubbornEnv, "1")
			}
			shortStopTimings(t, 5*time.Second, tc.grace)
			b, err := Launch(context.Background(), opts)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			t.Cleanup(func() { _ = b.Stop() })
			procs := helpers()
			assertRunning(t, procs, fakeHelperDepth)
			procs[b.PID()] = watchProcess(t, b.PID())

			if err := b.Stop(); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			within(t, b.Done(), "browser exit")
			// A browser that quits by itself exits 0; a killed one does not.
			if killed := b.cmd.ProcessState.ExitCode() != 0; killed != tc.wantKilled {
				t.Errorf("got killed %v (%v), want %v", killed, b.cmd.ProcessState, tc.wantKilled)
			}
			waitStopped(t, procs)
			if names := profilesIn(t, opts.ProfileRoot); len(names) != 0 {
				t.Errorf("profiles left after Stop: %v", names)
			}
		})
	}
}

func TestLaunchFailuresLeaveNothingBehind(t *testing.T) {
	t.Run("executable cannot start", func(t *testing.T) {
		root := t.TempDir()
		_, err := Launch(context.Background(), LaunchOptions{Executable: filepath.Join(root, "no-such-browser"), ProfileRoot: root, Mode: ModePort})
		if CodeOf(err) != CodeBrowserLaunch {
			t.Fatalf("got %v, want FW-BROWSER-LAUNCH", err)
		}
		if names := profilesIn(t, root); len(names) != 0 {
			t.Errorf("profiles left behind: %v", names)
		}
	})
	t.Run("browser exits before it is ready", func(t *testing.T) {
		opts := useFakeBrowser(t)
		opts.Mode = ModePort
		t.Setenv("FW_CDP_FAKE_EXIT_EARLY", "1")
		_, err := Launch(context.Background(), opts)
		if CodeOf(err) != CodeBrowserLaunch || !strings.Contains(err.Error(), "refusing to start") {
			t.Fatalf("got %v, want FW-BROWSER-LAUNCH carrying the browser's stderr", err)
		}
		if names := profilesIn(t, opts.ProfileRoot); len(names) != 0 {
			t.Errorf("profiles left behind: %v", names)
		}
	})
	t.Run("pipe mode unsupported", func(t *testing.T) {
		if pipeSupported {
			t.Skip("pipe mode is supported on this platform")
		}
		_, err := Launch(context.Background(), LaunchOptions{Executable: os.Args[0], ProfileRoot: t.TempDir(), Mode: ModePipe})
		if CodeOf(err) != CodeBrowserLaunch {
			t.Fatalf("got %v, want FW-BROWSER-LAUNCH", err)
		}
	})
}

func TestLaunchWithoutBrowserIsCoded(t *testing.T) {
	t.Setenv("FW_CHROME", "")
	t.Setenv("CHROME_BIN", "")
	t.Setenv("PATH", t.TempDir())
	if FindBrowser() != "" {
		t.Skip("a browser exists in a fixed install location on this machine")
	}
	_, err := Launch(context.Background(), LaunchOptions{ProfileRoot: t.TempDir()})
	if CodeOf(err) != CodeBrowserNotFound {
		t.Fatalf("got %v, want FW-BROWSER-NOT-FOUND", err)
	}
}

func TestBrowserArgs(t *testing.T) {
	tests := []struct {
		name     string
		exe      string
		mode     Mode
		opts     LaunchOptions
		env      string
		want     []string
		wantNot  []string
		wantLast string
	}{
		{"port mode uses an ephemeral loopback port", "/x/chrome", ModePort, LaunchOptions{},
			"", []string{"--headless=new", "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1", "--user-data-dir=/p"}, []string{"--remote-debugging-pipe", "--no-sandbox"}, "about:blank"},
		{"pipe mode uses the debugging pipe", "/x/chrome", ModePipe, LaunchOptions{},
			"", []string{"--remote-debugging-pipe"}, []string{"--remote-debugging-port=0"}, "about:blank"},
		{"headless shell has no headless flag", "/x/chrome-headless-shell", ModePort, LaunchOptions{},
			"", []string{"--remote-debugging-port=0"}, []string{"--headless=new"}, "about:blank"},
		{"extra args and URL", "/x/chrome", ModePort, LaunchOptions{Args: []string{"--foo"}, URL: "http://127.0.0.1:1/"},
			"", []string{"--foo"}, nil, "http://127.0.0.1:1/"},
		{"explicit no-sandbox", "/x/chrome", ModePort, LaunchOptions{},
			"1", []string{"--no-sandbox"}, nil, "about:blank"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FW_CHROME_NO_SANDBOX", tc.env)
			got := browserArgs(tc.exe, "/p", tc.mode, tc.opts)
			for _, w := range tc.want {
				if !slices.Contains(got, w) {
					t.Errorf("args %v miss %s", got, w)
				}
			}
			for _, w := range tc.wantNot {
				if slices.Contains(got, w) {
					t.Errorf("args %v contain %s", got, w)
				}
			}
			if got[len(got)-1] != tc.wantLast {
				t.Errorf("got last arg %q, want %q", got[len(got)-1], tc.wantLast)
			}
		})
	}
}

func TestFindBrowserHonoursEnvironment(t *testing.T) {
	dir := t.TempDir()
	fw := filepath.Join(dir, "fw-chrome")
	bin := filepath.Join(dir, "bin-chrome")
	for _, p := range []string{fw, bin} {
		if err := os.WriteFile(p, []byte("x"), 0o700); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	t.Setenv("FW_CHROME", fw)
	t.Setenv("CHROME_BIN", bin)
	if got := FindBrowser(); got != fw {
		t.Errorf("got %q, want FW_CHROME %q", got, fw)
	}
	t.Setenv("FW_CHROME", filepath.Join(dir, "missing"))
	if got := FindBrowser(); got != bin {
		t.Errorf("got %q, want CHROME_BIN %q when FW_CHROME is missing", got, bin)
	}
	t.Setenv("FW_CHROME", dir) // a directory is not an executable
	if got := FindBrowser(); got != bin {
		t.Errorf("got %q, want CHROME_BIN %q when FW_CHROME is a directory", got, bin)
	}
}

func TestCleanStaleProfiles(t *testing.T) {
	root := t.TempDir()
	dead := deadPID(t)
	mk := func(name string, lock *profileLock) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if lock != nil {
			if err := writeProfileLock(dir, *lock); err != nil {
				t.Fatalf("writeProfileLock: %v", err)
			}
		}
		return dir
	}
	crashed := mk("p-crashed", &profileLock{OwnerPID: dead})
	crashedBrowserGone := mk("p-gone", &profileLock{OwnerPID: dead, BrowserPID: dead})
	live := mk("p-live", &profileLock{OwnerPID: os.Getpid()})
	noLock := mk("p-nolock", nil)
	notOurs := mk("other-dir", &profileLock{OwnerPID: dead})
	// The owner is dead but the recorded browser PID is a live process whose
	// command line does not name this profile (PID reuse): it must be left alone.
	reused := mk("p-reused", &profileLock{OwnerPID: dead, BrowserPID: os.Getpid()})
	corrupt := mk("p-corrupt", nil)
	if err := os.WriteFile(filepath.Join(corrupt, lockName), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	stray := filepath.Join(root, "p-file")
	if err := os.WriteFile(stray, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if got := CleanStaleProfiles(root); got != 2 {
		t.Errorf("CleanStaleProfiles removed %d, want 2", got)
	}
	for _, dir := range []string{crashed, crashedBrowserGone} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("stale profile %s still exists", dir)
		}
	}
	for _, dir := range []string{live, noLock, notOurs, reused, corrupt, stray} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("profile %s should have been kept: %v", dir, err)
		}
	}
	if got := CleanStaleProfiles(filepath.Join(root, "missing")); got != 0 {
		t.Errorf("missing root removed %d, want 0", got)
	}
}

func TestCleanStaleProfilesStopsOrphanedBrowser(t *testing.T) {
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// Simulate a SIGKILLed dev server: the owner is dead, the browser lives on.
	if err := writeProfileLock(b.ProfileDir(), profileLock{OwnerPID: deadPID(t), BrowserPID: b.PID()}); err != nil {
		t.Fatalf("writeProfileLock: %v", err)
	}
	if runtime.GOOS == "windows" {
		// PowerShell is slow to start; give the command-line proof its time.
		t.Log("verifying orphan through PowerShell")
	}
	if got := CleanStaleProfiles(opts.ProfileRoot); got != 1 {
		_ = b.Stop()
		t.Fatalf("CleanStaleProfiles removed %d, want 1", got)
	}
	within(t, b.Done(), "orphaned browser exit")
	if isProcessAlive(b.PID()) {
		t.Errorf("orphaned browser %d survived cleanup", b.PID())
	}
	if _, err := os.Stat(b.ProfileDir()); !os.IsNotExist(err) {
		t.Errorf("orphaned profile still exists (stat err %v)", err)
	}
	_ = b.Stop()
}

func TestProcessCommandLine(t *testing.T) {
	got, err := processCommandLine(os.Getpid())
	if err != nil || got == "" {
		t.Fatalf("processCommandLine got %q, %v; want this process's command line", got, err)
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	tb := &tailBuffer{max: 8}
	_, _ = tb.Write([]byte("0123456789"))
	_, _ = tb.Write([]byte("abc"))
	if got := tb.String(); got != "56789abc" {
		t.Fatalf("got %q, want the last 8 bytes", got)
	}
}
