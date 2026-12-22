package devserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// pausedEvent is the part of Debugger.paused the test reads.
type pausedEvent struct {
	Reason     string `json:"reason"`
	CallFrames []struct {
		CallFrameID  string `json:"callFrameId"`
		FunctionName string `json:"functionName"`
	} `json:"callFrames"`
}

// waitForJS polls expr in the page until it is true, or fails at ctx's deadline.
func waitForJS(t *testing.T, ctx context.Context, page *cdp.Session, expr string) {
	t.Helper()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		ev, err := page.Evaluate(ctx, expr, false)
		if err == nil && ev.Exception == "" && string(ev.Value) == "true" {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v (last %s, %v)", expr, ctx.Err(), ev.Value, err)
		case <-tick.C:
		}
	}
}

// TestBreakPauseInBrowser proves the pause decision in real Chrome, through the
// CDP Debugger domain: an unconfigured devtools.Break stops a person's tab with
// the Go frame on the call stack, and a managed agent session records the same
// hit without ever stopping.
func TestBreakPauseInBrowser(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss, _ := startFwdevFixture(t, "break_app")
	const click = `setTimeout(() => document.getElementById("bump").click(), 0)`

	t.Run("a person's tab pauses at an unconfigured break", func(t *testing.T) {
		page, _ := openManualTab(t, ss)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		waitForJS(t, ctx, page, `!!document.getElementById("bump")`)
		if err := page.Call(ctx, "Debugger.enable", nil, nil); err != nil {
			t.Fatalf("Debugger.enable: %v", err)
		}
		paused := page.Subscribe("Debugger.paused", 4)
		defer paused.Close()
		if _, err := page.Evaluate(ctx, click, false); err != nil {
			t.Fatalf("click: %v", err)
		}
		select {
		case ev := <-paused.C:
			var p pausedEvent
			if err := json.Unmarshal(ev.Params, &p); err != nil {
				t.Fatalf("decode Debugger.paused: %v", err)
			}
			if len(p.CallFrames) == 0 || !strings.Contains(p.CallFrames[0].FunctionName, "fwBreak") {
				t.Fatalf("paused with frames %+v, want the dev script's fwBreak on top", p.CallFrames)
			}
			// Chrome shows the wasm runtime frames, so the Go call chain is read from
			// the goStack argument fwBreak receives, which DevTools has in scope.
			var frame struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			if err := page.Call(ctx, "Debugger.evaluateOnCallFrame", map[string]any{
				"callFrameId": p.CallFrames[0].CallFrameID, "expression": "JSON.stringify(goStack)", "returnByValue": true,
			}, &frame); err != nil {
				t.Fatalf("evaluate goStack in the paused frame: %v", err)
			}
			if !strings.Contains(frame.Result.Value, "bump") {
				t.Errorf("goStack = %s, want the Go function bump in the call chain", frame.Result.Value)
			}
		case <-ctx.Done():
			t.Fatalf("the person's tab did not pause: %v", ctx.Err())
		}
		if err := page.Call(ctx, "Debugger.resume", nil, nil); err != nil {
			t.Fatalf("Debugger.resume: %v", err)
		}
	})

	t.Run("a managed session records the hit and is never frozen", func(t *testing.T) {
		lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "pause-test", "reason": "test", "ttlSec": 300}))
		open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": lease["leaseId"]}))
		sid, _ := open["sessionId"].(string)
		t.Cleanup(func() {
			ss.tool(t, "fw_browser_close", map[string]any{"leaseId": lease["leaseId"], "sessionId": sid})
		})
		mb, ok := ss.srv.Browsers().BySession(sid)
		if !ok {
			t.Fatalf("no managed browser for session %s", sid)
		}
		page := mb.CDP()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		waitForJS(t, ctx, page, `!!document.getElementById("bump")`)
		if err := page.Call(ctx, "Debugger.enable", nil, nil); err != nil {
			t.Fatalf("Debugger.enable: %v", err)
		}
		paused := page.Subscribe("Debugger.paused", 4)
		defer paused.Close()
		if _, err := page.Evaluate(ctx, click, false); err != nil {
			t.Fatalf("click: %v", err)
		}
		waitForJS(t, ctx, page, `document.getElementById("count").textContent === "Count: 1"`)
		// A paused page cannot run this, so the round trip is the proof it kept going.
		if ev, err := page.Evaluate(ctx, `1 + 1`, false); err != nil || string(ev.Value) != "2" {
			t.Fatalf("the managed page did not answer after the break: %v %s", err, ev.Value)
		}
		select {
		case ev := <-paused.C:
			t.Fatalf("the managed session paused: %s", ev.Params)
		default:
		}
		snaps := dataOf(t, ss.tool(t, "fw_breaks", map[string]any{"sessionId": sid, "label": "pause.demo"}))
		list, _ := snaps["breaks"].([]any)
		if len(list) != 1 {
			t.Fatalf("fw_breaks got %d snapshots, want the one hit: %v", len(list), snaps)
		}
		if first, _ := list[0].(map[string]any); first["paused"] == true {
			t.Errorf("the managed snapshot says paused: %v", first)
		}
	})
}
