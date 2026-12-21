// Package proctree starts a child process so that it, and everything it starts,
// can be stopped together and does not outlive fw.
//
// On Windows the child is put in a Job Object with KILL_ON_JOB_CLOSE before it
// runs, so the system kills the whole tree when fw ends for any reason. On
// Linux and macOS the child leads its own process group, which Kill and Close
// signal. Linux also sends the child SIGKILL when fw dies without doing so
// (Pdeathsig); that reaches the direct child only. macOS has no such signal, so
// there a tree outlives an fw that is killed outright.
package proctree

import (
	"errors"
	"os/exec"
	"time"
)

// Run is cmd.Run with the command in a tree of its own. Cancelling the context
// of a command made with exec.CommandContext kills the whole tree, and what is
// still running when the command returns is killed too.
//
// A process the command leaves behind can hold its output pipes open; set
// cmd.WaitDelay so that Run does not wait for it.
func Run(cmd *exec.Cmd) error {
	t, err := New(cmd)
	if err != nil {
		return err
	}
	defer t.Close()
	// Only a command made with a context has Cancel set, and may have it.
	if cmd.Cancel != nil {
		cmd.Cancel = func() error {
			t.Kill()
			// Also covers a cancel before the process joined the tree.
			_ = cmd.Process.Kill()
			return nil
		}
	}
	if err := t.Start(); err != nil {
		return err
	}
	return cmd.Wait()
}

// Reap kills every process left in the tree and waits until none runs.
// Termination is asynchronous, so a nil result is what lets the caller rely on
// the processes having released their files and ports.
//
// The direct child must be waited for (cmd.Wait) as well: without /proc, as on
// macOS, it counts as running until then.
func (t *Tree) Reap(timeout time.Duration) error { return reap(t, timeout) }

// killable is what reap needs of a Tree.
type killable interface {
	Kill()
	Alive() bool
}

func reap(t killable, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		t.Kill()
		if !t.Alive() {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("processes are still running after " + timeout.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
