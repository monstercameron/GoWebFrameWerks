package devserver

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

// TestCloseStopsDebugSessions proves the dev server's Close stops the debug
// sessions its embedded MCP server owns.
func TestCloseStopsDebugSessions(t *testing.T) {
	t.Setenv("FW_DLV", delvetest.BuildFakeDlv(t))
	t.Setenv("FW_FAKE_DLV_SCRIPT", `{"stops":[]}`)
	srv, err := New(Options{ProjectDir: t.TempDir(), Config: config.Default()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	sess, err := srv.MCPServer().DebugManager().Start(context.Background(), delve.StartRequest{
		Target: delve.Target{Test: &delve.TestTarget{Pkg: "./cart"}},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	pids := []int{sess.DlvPID(), sess.DebuggeePID()}

	if err := srv.Close(); err != nil {
		t.Logf("Close: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for _, pid := range pids {
		for delve.ProcessAlive(pid) {
			if time.Now().After(deadline) {
				t.Fatalf("process %d is still running after Close", pid)
			}
			<-time.After(20 * time.Millisecond) // an OS process exit has no channel to wait on
		}
	}
}
