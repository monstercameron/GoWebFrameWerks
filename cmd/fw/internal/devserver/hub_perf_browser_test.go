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

	// Some browser builds ignore Emulation.setCPUThrottlingRate (Chromium on
	// windows/arm64 does, even through a bare DevTools connection), and nothing
	// the framework sends can make a loop slower there. Probe the protocol
	// directly, so only a browser that is itself unable to throttle skips this.
	if err := mb.CDP().Call(context.Background(), "Emulation.setCPUThrottlingRate", map[string]any{"rate": 4}, nil); err != nil {
		t.Fatal(err)
	}
	probe := loop()
	if err := mb.CDP().Call(context.Background(), "Emulation.setCPUThrottlingRate", map[string]any{"rate": 1}, nil); err != nil {
		t.Fatal(err)
	}
	if probe < 2*full {
		t.Skipf("this browser ignores CPU throttling (%.0f ms at 4x against %.0f ms at full speed)", probe, full)
	}

	dataOf(t, ss.tool(t, "fw_emulate", map[string]any{"leaseId": leaseID, "sessionId": sid, "cpuThrottle": 4}))
	dataOf(t, ss.tool(t, "fw_trace", map[string]any{"leaseId": leaseID, "sessionId": sid, "cpuThrottle": 12, "durationMs": 200}))
	after := loop()
	// The yardstick is a 4x loop measured right after the one that checks the
	// trace's effect, so both see the same load: a 4x loop measured earlier drifted
	// by more than half on a busy machine. Setting 4 here changes nothing unless
	// the restore failed, and then the loop above has already measured that state.
	if err := mb.CDP().Call(context.Background(), "Emulation.setCPUThrottlingRate", map[string]any{"rate": 4}, nil); err != nil {
		t.Fatal(err)
	}
	yardstick := loop()
	t.Logf("busy loop: %.0f ms at full speed, %.0f ms after a 12x trace over a 4x emulation", full, after)
	t.Logf("a direct 4x rate took %.0f ms (%.0f ms before the trace)", yardstick, probe)
	// About full speed would mean the trace lifted the emulation; 2 times the
	// yardstick or more, that it left its own 12x rate behind.
	if after < 0.6*yardstick || after > 2*yardstick {
		t.Errorf("got %.0f ms, want about the %.0f ms a direct 4x rate took (full speed %.0f ms)", after, yardstick, full)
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
