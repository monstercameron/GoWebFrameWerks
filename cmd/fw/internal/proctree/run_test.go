package proctree

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// helperEnv turns this test binary into a helper: "parent" starts a "child" and
// prints its PID, then waits unless helperEnv says to leave.
const helperEnv = "FW_PROCTREE_HELPER"

// TestHelperProcess is not a test: it is the process the other tests run.
func TestHelperProcess(t *testing.T) {
	switch mode := os.Getenv(helperEnv); mode {
	case "":
		t.Skip("only runs as a helper process")
	case "parent", "leaver":
		child := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		child.Env = append(os.Environ(), helperEnv+"=child")
		// Holds the parent's output open, as an inherited handle does.
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("child " + strconv.Itoa(child.Process.Pid) + "\n")
		if mode == "leaver" {
			os.Exit(0)
		}
	}
	// Bounded, so a failed test leaves nothing behind for good.
	<-time.After(2 * time.Minute)
}

// Run takes down what the command started, both when it is cancelled and when
// it exits and leaves a process behind.
func TestRunStopsTheTree(t *testing.T) {
	tests := []struct {
		name   string
		mode   string
		cancel bool
	}{
		{name: "cancelled", mode: "parent", cancel: true},
		{name: "exits and leaves a process", mode: "leaver"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(), helperEnv+"="+tc.mode)
			r, w := io.Pipe()
			cmd.Stdout = w
			cmd.WaitDelay = time.Second
			done := make(chan error, 1)
			go func() {
				done <- Run(cmd)
				_ = w.Close()
			}()

			br := bufio.NewReader(r)
			line, err := br.ReadString('\n')
			pid, perr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "child ")))
			if err != nil || perr != nil {
				t.Fatalf("got %q (%v), want the child's PID", line, err)
			}
			go func() { _, _ = io.Copy(io.Discard, br) }()
			t.Cleanup(func() {
				if Running(pid) {
					if p, err := os.FindProcess(pid); err == nil {
						_ = p.Kill()
					}
				}
			})
			if tc.cancel {
				cancel()
			}

			select {
			case err := <-done:
				if tc.cancel && err == nil {
					t.Errorf("got no error from a cancelled Run")
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("Run did not return")
			}
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			deadline := time.After(10 * time.Second)
			for Running(pid) {
				select {
				case <-deadline:
					t.Fatalf("got child %d running after Run returned, want it stopped", pid)
				case <-tick.C:
				}
			}
		})
	}
}
