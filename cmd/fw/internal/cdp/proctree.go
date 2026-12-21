package cdp

import (
	"errors"
	"time"
)

// treeExitTimeout bounds waiting for a killed process tree to be gone; a
// variable so tests can shorten it.
var treeExitTimeout = 10 * time.Second

// processTree is what reapTree needs of a procTree.
type processTree interface {
	kill()
	alive() bool
}

// reapTree kills every process left in the tree and waits until none runs.
// Termination is asynchronous, so a returned nil is what lets the caller rely
// on the processes having released their files.
func reapTree(t processTree, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		t.kill()
		if !t.alive() {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("processes of the browser are still running after " + timeout.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
