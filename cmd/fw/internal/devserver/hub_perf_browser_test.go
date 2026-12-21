package devserver

import (
	"context"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// busyLoopScript times a fixed amount of work, so it measures the CPU rate the
// page really runs at.
const busyLoopScript = `(() => {
  let best = Infinity;
  for (let run = 0; run < 3; run++) {
    const start = performance.now();
    let x = 0;
    for (let i = 0; i < 3e8; i++) x = (x + i) | 0;
    best = Math.min(best, performance.now() - start);
  }
  return best;
})()`

func TestThrottledTraceKeepsFwEmulateInARealBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startMatrixFixture(t)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "perf-test", "reason": "test", "ttlSec": 300}))
	leaseID, _ := lease["leaseId"].(string)
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID}))
	sid, _ := open["sessionId"].(string)
	mb, ok := ss.srv.browsers.BySession(sid)
	if !ok {
		t.Fatalf("got no managed browser for %q", sid)
	}
	loop := func() (ms float64) {
		t.Helper()
		if err := evaluateInto(context.Background(), mb.CDP(), busyLoopScript, false, &ms); err != nil {
			t.Fatal(err)
		}
		return ms
	}
	full := loop()

	dataOf(t, ss.tool(t, "fw_emulate", map[string]any{"leaseId": leaseID, "sessionId": sid, "cpuThrottle": 4}))
	dataOf(t, ss.tool(t, "fw_trace", map[string]any{"leaseId": leaseID, "sessionId": sid, "cpuThrottle": 12, "durationMs": 200}))
	after := loop()
	t.Logf("busy loop: %.0f ms at full speed, %.0f ms after a 12x trace over a 4x emulation", full, after)
	// 4x is expected. About 1x would mean the trace lifted the emulation, and
	// well over 10x that it left its own 12x rate behind.
	if after < 2*full || after > 10*full {
		t.Errorf("got %.0f ms against %.0f ms at full speed, want about 4 times as long", after, full)
	}
	state := dataOf(t, ss.tool(t, "fw_emulate", map[string]any{"leaseId": leaseID, "sessionId": sid}))["state"]
	if got, _ := state.(map[string]any)["cpuThrottle"].(float64); got != 4 {
		t.Errorf("got emulated cpuThrottle %v, want 4", got)
	}
}

// Chrome traces the whole browser process, so recordings of two tabs that
// share one browser must take turns instead of failing.
func TestTracesOfTwoTabsInOneBrowserTakeTurns(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startMatrixFixture(t)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "perf-test", "reason": "test", "ttlSec": 300}))
	leaseID, _ := lease["leaseId"].(string)
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID}))
	first, _ := open["sessionId"].(string)
	tab := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID, "sameContext": first}))
	second, _ := tab["sessionId"].(string)

	var wg sync.WaitGroup
	for _, sid := range []string{first, second} {
		wg.Go(func() {
			_, err := ss.srv.hub.Trace(context.Background(), sid, mcpserver.TraceRequest{
				RecordOptions: mcpserver.RecordOptions{DurationMs: 500},
			})
			if err != nil {
				t.Errorf("Trace(%s): got %v, want nil", sid, err)
			}
		})
	}
	wg.Wait()
}
