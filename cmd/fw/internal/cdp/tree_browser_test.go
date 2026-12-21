package cdp

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestRealBrowserTreeIsReaped suspends the helpers of an installed browser and
// kills only its main process, so that the helpers are left as after a crash in
// which they are stuck, and then checks that no process and no profile remain.
// Without suspending them they usually exit by themselves, which proves nothing.
// It skips when no browser is installed.
func TestRealBrowserTreeIsReaped(t *testing.T) {
	exe := FindBrowser()
	if exe == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Launch(ctx, LaunchOptions{Executable: exe, ProfileRoot: root})
	if err != nil {
		t.Fatalf("Launch(%s): %v", exe, err)
	}
	t.Cleanup(func() { _ = b.Stop() })
	page, err := b.AttachFirstPage(ctx)
	if err != nil {
		t.Fatalf("AttachFirstPage: %v", err)
	}
	// Evaluating needs a renderer.
	if _, err := page.Evaluate(ctx, "1+1", false); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}

	procs := map[int]func() bool{}
	for _, pid := range descendants(t, b.PID()) {
		procs[pid] = watchProcess(t, pid)
		freeze(t, pid)
	}
	if len(procs) == 0 {
		t.Fatalf("got no descendants of browser %d, want at least a renderer", b.PID())
	}
	if err := b.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill the main process: %v", err)
	}
	outlived := 0
	for _, running := range procs {
		if running() {
			outlived++
		}
	}
	t.Logf("%s %s: %d descendants suspended, %d running just after the main process was killed", exe, b.Version().Product, len(procs), outlived)
	if outlived == 0 {
		t.Fatalf("got no helper left running, want the suspended ones")
	}
	within(t, b.Done(), "browser exit")

	if err := b.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitStopped(t, procs)
	if _, err := os.Stat(b.ProfileDir()); !os.IsNotExist(err) {
		t.Errorf("profile %s still exists after Stop (stat err %v)", b.ProfileDir(), err)
	}
	if left := processesMentioning(t, root); len(left) != 0 {
		t.Errorf("processes still mention the profile root: %v", left)
	}
}
