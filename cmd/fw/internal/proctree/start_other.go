//go:build !windows && !linux

package proctree

import (
	"os/exec"
	"syscall"
)

// setParentDeathSignal does nothing: this system has no parent-death signal.
func setParentDeathSignal(*syscall.SysProcAttr) {}

func startCommand(cmd *exec.Cmd, _ <-chan struct{}) error { return cmd.Start() }
