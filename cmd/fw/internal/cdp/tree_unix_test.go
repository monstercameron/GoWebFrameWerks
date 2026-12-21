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
)

// watchProcess returns a function reporting whether pid is still running. A
// zombie is not.
func watchProcess(t *testing.T, pid int) func() bool {
	t.Helper()
	return func() bool {
		if !isProcessAlive(pid) {
			return false
		}
		raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			// No /proc (macOS): kill(pid, 0) is all there is to go on.
			_, statErr := os.Stat("/proc/self/stat")
			return statErr != nil
		}
		state, _, ok := parseStat(string(raw))
		return !ok || (state != "Z" && state != "X")
	}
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

func TestParseStat(t *testing.T) {
	tests := []struct {
		name, stat, state string
		pgrp              int
		ok                bool
	}{
		{"running", "12 (chrome) R 1 12 12 0", "R", 12, true},
		{"zombie", "13 (chrome) Z 12 12 12 0", "Z", 12, true},
		{"name with spaces and parentheses", "14 (a ) R (x)) S 1 7 7 0", "S", 7, true},
		{"no command", "15 S 1 7", "", 0, false},
		{"truncated", "16 (chrome) S 1", "", 0, false},
		{"group is not a number", "17 (chrome) S 1 x", "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state, pgrp, ok := parseStat(tc.stat)
			if state != tc.state || pgrp != tc.pgrp || ok != tc.ok {
				t.Errorf("got %q %d %v, want %q %d %v", state, pgrp, ok, tc.state, tc.pgrp, tc.ok)
			}
		})
	}
}

func TestGroupRuns(t *testing.T) {
	proc := t.TempDir()
	for name, stat := range map[string]string{
		"10":   "10 (chrome) S 1 10 10 0",
		"20":   "20 (chrome) Z 1 20 20 0",
		"self": "30 (chrome) S 1 30 30 0",
	} {
		if err := os.Mkdir(filepath.Join(proc, name), 0o700); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(proc, name, "stat"), []byte(stat), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	tests := []struct {
		name string
		dir  string
		pgid int
		want bool
	}{
		{"a member runs", proc, 10, true},
		{"only a zombie is left", proc, 20, false},
		{"entries that are not processes are ignored", proc, 30, false},
		{"no members", proc, 40, false},
		{"without /proc a member is assumed", filepath.Join(proc, "missing"), 10, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := groupRuns(tc.dir, tc.pgid); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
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
