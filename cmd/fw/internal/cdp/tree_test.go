package cdp

import (
	"context"
	"os"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

// fakeTree stays alive until it has been killed survives times.
type fakeTree struct{ survives, kills int }

func (f *fakeTree) kill()       { f.kills++ }
func (f *fakeTree) alive() bool { return f.kills <= f.survives }

func TestReapTree(t *testing.T) {
	tests := []struct {
		name     string
		survives int
		wantErr  bool
	}{
		{"nothing left to wait for", 0, false},
		{"processes take a while to exit", 20, false},
		{"a process never exits", 1 << 30, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tree := &fakeTree{survives: tc.survives}
				err := reapTree(tree, time.Second)
				if (err != nil) != tc.wantErr {
					t.Fatalf("got error %v, want error %v", err, tc.wantErr)
				}
				if !tc.wantErr && tree.kills != tc.survives+1 {
					t.Errorf("got %d kills, want %d", tree.kills, tc.survives+1)
				}
			})
		})
	}
}

// useFakeHelpers makes the fake browser start helpers. The returned function
// lists them, watched from then on.
func useFakeHelpers(t *testing.T) func() map[int]func() bool {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(fakeHelpersEnv, dir)
	return func() map[int]func() bool {
		t.Helper()
		helpers := make(map[int]func() bool, fakeHelperDepth)
		for _, name := range profilesIn(t, dir) {
			pid, err := strconv.Atoi(name)
			if err != nil {
				t.Fatalf("helper PID file %q: %v", name, err)
			}
			helpers[pid] = watchProcess(t, pid)
		}
		return helpers
	}
}

// waitStopped fails the test for every watched process that does not exit.
func waitStopped(t *testing.T, procs map[int]func() bool) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for pid, running := range procs {
		for running() {
			select {
			case <-deadline:
				t.Errorf("process %d is still running", pid)
				return
			case <-tick.C:
			}
		}
	}
}

func assertRunning(t *testing.T, procs map[int]func() bool, want int) {
	t.Helper()
	if len(procs) != want {
		t.Fatalf("got %d helpers, want %d", len(procs), want)
	}
	for pid, running := range procs {
		if !running() {
			t.Fatalf("got helper %d stopped, want it running before the browser is stopped", pid)
		}
	}
}

func TestStopReapsHelpers(t *testing.T) {
	tests := []struct {
		name string
		// end runs between launch and Stop.
		end      func(t *testing.T, b *Browser)
		stubborn bool
	}{
		{name: "browser quits when asked", end: func(*testing.T, *Browser) {}},
		{name: "browser ignores the request", end: func(*testing.T, *Browser) {}, stubborn: true},
		{name: "main process killed before Stop", end: func(t *testing.T, b *Browser) {
			if err := b.cmd.Process.Kill(); err != nil {
				t.Fatalf("kill the main process: %v", err)
			}
		}},
		{name: "main process gone before Stop", end: func(t *testing.T, b *Browser) {
			if err := b.cmd.Process.Kill(); err != nil {
				t.Fatalf("kill the main process: %v", err)
			}
			within(t, b.Done(), "browser exit")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := useFakeBrowser(t)
			opts.Mode = ModePort
			helpers := useFakeHelpers(t)
			if tc.stubborn {
				t.Setenv(fakeStubbornEnv, "1")
				quitTimeout, exitGrace = 200*time.Millisecond, 300*time.Millisecond
				t.Cleanup(func() { quitTimeout, exitGrace = 2*time.Second, 3*time.Second })
			}
			b, err := Launch(context.Background(), opts)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			t.Cleanup(func() { _ = b.Stop() })
			procs := helpers()
			assertRunning(t, procs, fakeHelperDepth)

			tc.end(t, b)
			if err := b.Stop(); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			waitStopped(t, procs)
			if names := profilesIn(t, opts.ProfileRoot); len(names) != 0 {
				t.Errorf("profiles left after Stop: %v", names)
			}
		})
	}
}

// A browser that exits by itself takes its helpers with it, without a Stop.
func TestHelpersDieWithTheMainProcess(t *testing.T) {
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	helpers := useFakeHelpers(t)
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	procs := helpers()
	assertRunning(t, procs, fakeHelperDepth)
	if err := b.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill the main process: %v", err)
	}
	within(t, b.Done(), "browser exit")
	waitStopped(t, procs)
}

func TestFailedLaunchReapsHelpers(t *testing.T) {
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	helpers := useFakeHelpers(t)
	t.Setenv("FW_CDP_FAKE_EXIT_EARLY", "1")
	_, err := Launch(context.Background(), opts)
	if CodeOf(err) != CodeBrowserLaunch {
		t.Fatalf("got %v, want FW-BROWSER-LAUNCH", err)
	}
	procs := helpers()
	if len(procs) != fakeHelperDepth {
		t.Fatalf("got %d helpers, want %d", len(procs), fakeHelperDepth)
	}
	waitStopped(t, procs)
	if names := profilesIn(t, opts.ProfileRoot); len(names) != 0 {
		t.Errorf("profiles left behind: %v", names)
	}
}

func TestStopReportsAProfileItCannotRemove(t *testing.T) {
	opts := useFakeBrowser(t)
	opts.Mode = ModePort
	b, err := Launch(context.Background(), opts)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	release := holdProfile(t, b.ProfileDir())
	removeTries = 3
	t.Cleanup(func() { removeTries = 100 })

	err = b.Stop()
	release()
	if CodeOf(err) != CodeBrowserCleanup {
		t.Fatalf("got %v, want FW-BROWSER-CLEANUP", err)
	}
	if again := b.Stop(); again != err {
		t.Errorf("got second result %v, want the first %v", again, err)
	}
	if _, err := os.Stat(b.ProfileDir()); err != nil {
		t.Errorf("stat the held profile: %v", err)
	}
}
