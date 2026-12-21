//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// shutdownSignals lists the signals on which fw stops what it started and exits.
func shutdownSignals() []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// A closed terminal sends SIGHUP, which does not reach children that lead
	// their own process group, so fw has to stop them. Under nohup SIGHUP is
	// ignored and stays so.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}
