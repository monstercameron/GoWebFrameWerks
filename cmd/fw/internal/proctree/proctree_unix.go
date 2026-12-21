//go:build !windows

package proctree

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Tree is the process group of a child process. Its descendants stay in the
// group after the child has exited. A process that starts its own group or
// session leaves the tree and is not covered.
type Tree struct {
	cmd *exec.Cmd
	// release ends the goroutine that keeps the parent-death signal armed.
	release     chan struct{}
	releaseOnce sync.Once

	mu   sync.Mutex
	pgid int
	// gone is set once the group has been seen empty. Its ID can then be given
	// to an unrelated process, so it is never signalled again.
	gone bool
}

// New prepares cmd, which must not have been started, to run in a tree of its
// own. Start it with Tree.Start and release the tree with Close.
func New(cmd *exec.Cmd) (*Tree, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	setParentDeathSignal(cmd.SysProcAttr)
	return &Tree{cmd: cmd, release: make(chan struct{})}, nil
}

// Start starts the command in the tree. When it fails no process is left and
// the tree is closed.
func (t *Tree) Start() error {
	if err := startCommand(t.cmd, t.release); err != nil {
		t.Close()
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pgid = t.cmd.Process.Pid
	return nil
}

// Kill sends SIGKILL to the whole group. It is safe to call repeatedly and from
// several goroutines.
func (t *Tree) Kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pgid > 0 && !t.gone && errors.Is(syscall.Kill(-t.pgid, syscall.SIGKILL), syscall.ESRCH) {
		t.gone = true
	}
}

// Alive reports whether any process of the group is still running. A zombie is
// not: it has released its files and only waits to be reaped, which may never
// happen in a container whose first process does not reap.
func (t *Tree) Alive() bool {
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

// Close releases the tree; anything still in it is killed. It is safe to call
// more than once.
func (t *Tree) Close() {
	t.Kill()
	t.mu.Lock()
	t.gone = true
	t.mu.Unlock()
	t.releaseOnce.Do(func() { close(t.release) })
}

// Running reports whether pid names a running process. A zombie is not.
func Running(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && err != syscall.EPERM {
		return false
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		// Without /proc (macOS) the signal check is all there is to go on; with
		// it, the process exited between the two.
		_, statErr := os.Stat("/proc/self/stat")
		return statErr != nil
	}
	state, _, ok := parseStat(string(raw))
	return !ok || (state != "Z" && state != "X")
}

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
