//go:build windows

package main

import (
	"os"
	"syscall"
)

// shutdownSignals lists the signals on which fw stops what it started and exits.
func shutdownSignals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM} }
