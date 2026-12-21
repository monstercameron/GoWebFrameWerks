package proctree

import (
	"os/exec"
	"runtime"
	"syscall"
)

// setParentDeathSignal makes the kernel kill the child when this process dies.
func setParentDeathSignal(attr *syscall.SysProcAttr) { attr.Pdeathsig = syscall.SIGKILL }

// startCommand starts cmd from a thread that lives until release is closed.
// Linux sends Pdeathsig when the thread that created the child exits, not the
// process, and the Go runtime is free to end a thread no goroutine holds.
func startCommand(cmd *exec.Cmd, release <-chan struct{}) error {
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err == nil {
			<-release
		}
	}()
	return <-started
}
