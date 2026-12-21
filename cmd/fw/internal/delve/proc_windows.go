//go:build windows

package delve

import (
	"os/exec"
	"strconv"

	"golang.org/x/sys/windows"
)

const stillActiveExitCode = 259

// ProcessAlive reports whether pid names a running process.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActiveExitCode
}

// configureProcess is a no-op on Windows: killTree walks the tree by PID.
func configureProcess(cmd *exec.Cmd) {}

// killTree force-stops pid and its child processes. taskkill /T selects the
// tree by PID, never by image name.
func killTree(pid int) {
	if pid <= 0 {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

// killPID force-stops one process by its PID.
func killPID(pid int) {
	if pid <= 0 {
		return
	}
	_ = exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid)).Run()
}
