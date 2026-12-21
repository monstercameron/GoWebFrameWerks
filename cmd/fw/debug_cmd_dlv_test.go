package main

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

// TestDebugReplayRunsInRealDelve drives `fw debug replay` against a real dlv
// with a scripted stdin: the init script runs to the --break line inside the
// click handler, and the script reads the wrong value from there. It skips
// without dlv; Linux CI installs it.
func TestDebugReplayRunsInRealDelve(t *testing.T) {
	if _, err := delve.FindDlv(); err != nil {
		t.Skipf("dlv is not available: %v", err)
	}
	bug := delvetest.WriteBugApp(t)
	old, _ := os.Getwd()
	if err := os.Chdir(bug.Dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })

	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("print next\nprint before\nexit\n")
	code := runWithIO(context.Background(), []string{
		"debug", "replay", bug.Replay,
		"--app-factory", "bugapp.NewApp()", "--import", "example.com/bugapp",
		"--break", "bugapp.go:" + strconv.Itoa(bug.BreakLine),
	}, stdin, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("fw debug replay exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "bugapp.go:"+strconv.Itoa(bug.BreakLine)) {
		t.Errorf("dlv never reported the breakpoint at bugapp.go:%d:\n%s", bug.BreakLine, out)
	}
	// dlv echoes each answer after its prompt: "(dlv) 2".
	if !strings.Contains(out, "(dlv) 2\n") || !strings.Contains(out, "(dlv) 0\n") {
		t.Errorf("print next and print before did not show 2 and 0:\n%s", out)
	}
	if _, err := os.Stat(".fw/debug"); !os.IsNotExist(err) {
		t.Errorf("the generated replay package outlived the session (stat err %v)", err)
	}
}
