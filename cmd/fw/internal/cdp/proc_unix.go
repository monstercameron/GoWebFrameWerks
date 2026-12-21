//go:build !windows

package cdp

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// isProcessAlive reports whether pid names a running process.
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// procTree is the process group of a launched browser. Its helpers stay in the
// group after the main process has exited. A helper that starts its own session
// leaves the group and is not covered.
type procTree struct {
	mu   sync.Mutex
	pgid int
	// gone is set once the group has been seen empty. Its ID can then be given
	// to an unrelated process, so it is never signalled again.
	gone bool
}

// newProcTree makes cmd start in its own process group.
func newProcTree(cmd *exec.Cmd) (*procTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &procTree{}, nil
}

// adopt records the group of the started process, which leads it.
func (t *procTree) adopt(pid int) error {
	if pid <= 0 {
		return errors.New("no process to adopt")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pgid = pid
	return nil
}

// kill sends SIGKILL to the whole group. It is safe to call repeatedly.
func (t *procTree) kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pgid > 0 && !t.gone && errors.Is(syscall.Kill(-t.pgid, syscall.SIGKILL), syscall.ESRCH) {
		t.gone = true
	}
}

// alive reports whether any process of the group is still running. A zombie is
// not: it has released its files and only waits to be reaped, which may never
// happen in a container whose first process does not reap.
func (t *procTree) alive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pgid <= 0 || t.gone {
		return false
	}
	if errors.Is(syscall.Kill(-t.pgid, 0), syscall.ESRCH) {
		t.gone = true
		return false
	}
	return groupRuns("/proc", t.pgid)
}

// close releases nothing: a process group has no handle.
func (t *procTree) close() {}

// groupRuns reports whether a process under procDir belongs to the group and is
// not a zombie. Without a readable procDir, as on macOS, it assumes one does.
func groupRuns(procDir string, pgid int) bool {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		raw, err := os.ReadFile(procDir + "/" + e.Name() + "/stat")
		if err != nil {
			continue // it exited while we were reading
		}
		if state, group, ok := parseStat(string(raw)); ok && group == pgid && state != "Z" && state != "X" {
			return true
		}
	}
	return false
}

// parseStat returns the state and process group from the text of
// /proc/<pid>/stat: "pid (command) state ppid pgrp ...". The command may
// contain spaces and parentheses, so fields are counted from its last ")".
func parseStat(stat string) (state string, pgrp int, ok bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return "", 0, false
	}
	fields := strings.Fields(stat[i+1:])
	if len(fields) < 3 {
		return "", 0, false
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return "", 0, false
	}
	return fields[0], pgrp, true
}

// killTree stops the browser with the given PID and the helpers in its process
// group. It is only for a browser left behind by an earlier run. It never
// matches by name.
func killTree(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// processCommandLine returns the command line of pid, for proving that a
// process is a browser this package started.
func processCommandLine(pid int) (string, error) {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	return string(out), err
}
