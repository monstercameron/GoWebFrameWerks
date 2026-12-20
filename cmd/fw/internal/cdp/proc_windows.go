//go:build windows

package cdp

import (
	"os/exec"
	"strconv"

	"golang.org/x/sys/windows"
)

const stillActiveExitCode = 259

// isProcessAlive reports whether pid names a running process.
func isProcessAlive(pid int) bool {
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

// killTree stops the browser with the given PID and its child processes.
// taskkill /T selects the tree by PID, never by image name.
func killTree(pid int) {
	if pid <= 0 {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

// processCommandLine returns the command line of pid, for proving that a
// process is a browser this package started. It is only used on the rare
// path that cleans up after a crashed dev server.
func processCommandLine(pid int) (string, error) {
	script := "(Get-CimInstance Win32_Process -Filter 'ProcessId=" + strconv.Itoa(pid) + "').CommandLine"
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	return string(out), err
}
