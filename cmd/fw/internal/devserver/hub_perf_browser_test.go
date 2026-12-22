package devserver

import (
	"context"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// cpuProbeScript defines window.__cpuMs(n): the median time, in milliseconds, of
// n runs of one fixed piece of work, so it measures the CPU rate the page really
// runs at.
//
// The work is a native buffer fill, so its speed does not depend on what V8 has
// compiled. A JavaScript loop ran about 12 times slower for the first seconds of
// a page in a managed browser, until V8 optimized it, and one measurement then
// differed from the next by that factor under the same emulated rate. The median
// of many short runs is used because Chrome throttles by having a second thread
// interrupt the page's thread: on a loaded machine that thread is not always
// scheduled on time, and a single run can finish at full speed while the
// emulated rate has not changed.
const cpuProbeScript = `(() => {
  const buf = new Uint8Array(1 << 20);
  window.__cpuMs = (runs) => {
    const ms = [];
    for (let i = 0; i < runs; i++) {
      const start = performance.now();
      for (let j = 0; j < 600; j++) buf.fill(j);
      ms.push(performance.now() - start);
    }
    ms.sort((a, b) => a - b);
    return ms[runs >> 1];
  };
  const probe = document.createElement("button");
  probe.id = "cpu-probe";
  probe.textContent = "probe";
  probe.style.cssText = "position:fixed;top:0;left:0;z-index:2147483647";
  probe.addEventListener("click", () => { window.__duringMs = window.__cpuMs(9); });
  document.body.appendChild(probe);
  return true;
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
	eval := func(script string, into any) {
		t.Helper()
		if err := evaluateInto(context.Background(), mb.CDP(), script, false, into); err != nil {
			t.Fatal(err)
		}
	}
	var ready bool
	eval(cpuProbeScript, &ready)
	loop := func() (ms float64) {
		t.Helper()
		eval(`window.__cpuMs(25)`, &ms)
		return ms
	}
	setRate := func(rate float64) {
		t.Helper()
		if err := mb.CDP().Call(context.Background(), "Emulation.setCPUThrottlingRate", map[string]any{"rate": rate}, nil); err != nil {
			t.Fatal(err)
		}
	}
	full := loop()

	// Some browser builds ignore Emulation.setCPUThrottlingRate (Chromium on
	// windows/arm64 does, even through a bare DevTools connection), and nothing
	// the framework sends can make a loop slower there. Probe the protocol
	// directly, so only a browser that is itself unable to throttle skips this.
	setRate(4)
	probe := loop()
	setRate(1)
	if probe < 2*full {
		t.Skipf("this browser ignores CPU throttling (%.0f ms at 4x against %.0f ms at full speed)", probe, full)
	}

	// Other work on the machine can slow any one of the three loops, so a wrong
	// result is measured again. A rate that is not applied, or not restored, is
	// wrong every time.
	const attempts = 3
	for attempt := 1; ; attempt++ {
		dataOf(t, ss.tool(t, "fw_emulate", map[string]any{"leaseId": leaseID, "sessionId": sid, "cpuThrottle": 4}))
		dataOf(t, ss.tool(t, "fw_trace", map[string]any{"leaseId": leaseID, "sessionId": sid, "cpuThrottle": 12,
			"actions": []any{map[string]any{"type": "click", "selector": "#cpu-probe"}}}))
		after := loop()
		var during float64
		eval(`window.__duringMs || 0`, &during)
		// The yardstick is measured right after the loop that checks the trace's
		// effect, so both see the same load. Setting 4 here changes nothing unless
		// the restore failed, and then the loop above has already measured that state.
		setRate(4)
		yardstick := loop()
		t.Logf("attempt %d: busy loop: %.0f ms at full speed, %.0f ms during the 12x trace, %.0f ms after it", attempt, full, during, after)
		t.Logf("a direct 4x rate took %.0f ms (%.0f ms before the trace)", yardstick, probe)
		// 12x is three times as slow as 4x, or more on a loaded machine.
		applied := during >= 1.75*yardstick
		// About full speed would mean the trace lifted the emulation; 2 times the
		// yardstick or more, that it left its own 12x rate behind.
		restored := after >= 0.5*yardstick && after <= 2*yardstick
		if applied && restored {
			break
		}
		if attempt < attempts {
			continue
		}
		if !applied {
			t.Errorf("got %.0f ms during the trace, want well over the %.0f ms of a 4x rate: the 12x rate was not applied", during, yardstick)
		}
		if !restored {
			t.Errorf("got %.0f ms after the trace, want about the %.0f ms a direct 4x rate took (full speed %.0f ms)", after, yardstick, full)
		}
		break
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
