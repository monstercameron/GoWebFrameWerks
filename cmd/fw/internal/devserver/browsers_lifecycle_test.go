package devserver

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// processesWith lists the command lines of running processes that mention
// needle. The needle goes in the environment so the search does not find itself.
func processesWith(t *testing.T, needle string) []string {
	t.Helper()
	var out []byte
	var err error
	if runtime.GOOS == "windows" {
		script := "Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:FW_NEEDLE) } | ForEach-Object { $_.CommandLine }"
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.Env = append(os.Environ(), "FW_NEEDLE="+needle)
		out, err = cmd.Output()
	} else {
		out, err = exec.Command("ps", "-eo", "args=").Output()
	}
	if err != nil {
		t.Fatalf("list processes: %v", err)
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" && strings.Contains(line, needle) {
			found = append(found, line)
		}
	}
	return found
}

// TestManagedBrowserOpenCloseRepeatedly opens and closes a real managed browser
// ten times in a row. Every close must succeed and leave no process and no
// profile: a browser that is merely slow to exit is not a cleanup failure. It
// needs an installed Chrome, Chromium or Edge and skips without one.
func TestManagedBrowserOpenCloseRepeatedly(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	root := t.TempDir()
	ss := startDevServerWithRoot(t, root)
	const rounds = 10
	for i := 1; i <= rounds; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		info, err := ss.srv.Browsers().Open(ctx, mcpserver.BrowserOpenRequest{})
		if err != nil {
			cancel()
			t.Fatalf("round %d: Open: %v", i, err)
		}
		start := time.Now()
		err = ss.srv.Browsers().Close(ctx, info.SessionID)
		cancel()
		t.Logf("round %d: pid %d closed in %s", i, info.PID, time.Since(start).Round(time.Millisecond))
		if err != nil {
			t.Fatalf("round %d: Close: %v", i, err)
		}
		requireNoLeftovers(t, root, info.PID)
		if t.Failed() {
			t.Fatalf("round %d left something behind", i)
		}
	}
	if left := processesWith(t, root); len(left) != 0 {
		t.Errorf("processes still mention the profile root: %v", left)
	}
}
