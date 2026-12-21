//go:build !windows

package cdp

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/proctree"
)

// watchProcess returns a function reporting whether pid is still running. A
// zombie is not.
func watchProcess(t *testing.T, pid int) func() bool {
	t.Helper()
	return func() bool { return proctree.Running(pid) }
}

// descendants lists the other processes in the group pid leads.
func descendants(t *testing.T, pid int) []int {
	t.Helper()
	out, err := exec.Command("ps", "-eo", "pid=,pgid=").Output()
	if err != nil {
		t.Fatalf("list processes: %v", err)
	}
	var found []int
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != strconv.Itoa(pid) {
			continue
		}
		if child, err := strconv.Atoi(fields[0]); err == nil && child != pid {
			found = append(found, child)
		}
	}
	return found
}

// holdProfile makes a directory in the profile read-only, which stops the
// removal of the file inside it.
func holdProfile(t *testing.T, profile string) (release func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root removes files from a read-only directory")
	}
	dir := filepath.Join(profile, "held")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	release = func() { _ = os.Chmod(dir, 0o700) }
	t.Cleanup(release)
	return release
}

// freeze stops a process of a browser this test launched, standing for a
// helper that is stuck and will not exit by itself.
func freeze(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, syscall.SIGSTOP); errors.Is(err, syscall.ESRCH) {
		return // it has already exited
	} else if err != nil {
		t.Fatalf("stop process %d: %v", pid, err)
	}
	// Runs only to tidy up after a failed test.
	running := watchProcess(t, pid)
	t.Cleanup(func() {
		if running() {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}
