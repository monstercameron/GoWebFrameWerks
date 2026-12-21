package devserver

import (
	"testing"
	"time"
)

// waitForSession fails the test unless the hub registers a browser session within
// two seconds. It waits on a ticker channel and a timer channel instead of sleeping,
// so the deadline is enforced by the select and the test never blocks a goroutine
// on a fixed delay.
func waitForSession(t *testing.T, hub *AgentHub) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for WS session registration")
		case <-tick.C:
			if len(hub.Sessions()) > 0 {
				return
			}
		}
	}
}
