//go:build !windows

package cdp

import (
	"os/exec"
	"strconv"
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
