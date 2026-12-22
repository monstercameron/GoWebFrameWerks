package devserver

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// replayRunSession is a session that clicks the counter twice. Its steps carry no
// hashes until a stamped run adds them.
const replayRunSession = `{"formatVersion":1,"initialURL":"/","steps":[` +
	`{"seq":1,"offsetMs":0,"kind":"click","selector":"testid:inc"},` +
	`{"seq":2,"offsetMs":1,"kind":"click","selector":"testid:inc"}]}`

// newReplayFixtureBrowser opens a managed browser on the counter page.
func newReplayFixtureBrowser(t *testing.T) *fixtureBrowser {
	t.Helper()
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startNamedFixtureServer(t, "replay_fixture")
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "replay-run-test", "reason": "test", "ttlSec": 300}))
	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{
		"leaseId":  lease["leaseId"],
		"viewport": map[string]any{"width": 800, "height": 600},
	}))
	sid, _ := open["sessionId"].(string)
	mb, ok := ss.srv.Browsers().BySession(sid)
	if !ok {
		t.Fatalf("no managed browser for session %q", sid)
	}
	leaseID, _ := lease["leaseId"].(string)
	f := &fixtureBrowser{t: t, ss: ss, sid: sid, mb: mb, leaseID: leaseID}
	waitForReplayFixture(t, f)
	return f
}

// waitForReplayFixture waits until counter.js has installed the page's handlers.
func waitForReplayFixture(t *testing.T, f *fixtureBrowser) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if string(f.eval(`typeof window.__reset === "function"`)) == "true" {
			return
		}
		<-time.After(50 * time.Millisecond)
	}
	t.Fatal("the replay fixture page never loaded")
}

// replayRun calls fw_replay_run in the managed browser and returns its data.
func (f *fixtureBrowser) replayRun(args map[string]any) map[string]any {
	f.t.Helper()
	args["leaseId"] = f.leaseID
	args["sessionId"] = f.sid
	return dataOf(f.t, f.ss.tool(f.t, "fw_replay_run", args))
}

// TestReplayRunManagedBrowser replays a recorded session in a real managed
// browser. A stamped run gives the baseline hashes, a clean replay matches every
// step, and a broken click handler diverges at the first step with a DOM diff.
func TestReplayRunManagedBrowser(t *testing.T) {
	f := newReplayFixtureBrowser(t)

	f.eval(`window.__reset()`)
	stamped := f.replayRun(map[string]any{"sessionJson": replayRunSession, "stampHashes": true, "withHTML": true})
	if stamped["ok"] != true || stamped["target"] != "browser" {
		t.Fatalf("stamp run: %v", stamped)
	}
	stampedRaw, err := json.Marshal(stamped["session"])
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a recorded session matches every step", func(t *testing.T) {
		f.eval(`window.__reset()`)
		run := f.replayRun(map[string]any{"sessionJson": string(stampedRaw)})
		if run["ok"] != true || run["divergence"] != nil {
			t.Fatalf("clean replay diverged: %v", run)
		}
		steps, _ := run["steps"].([]any)
		if len(steps) != 2 {
			t.Fatalf("got %d steps, want 2: %v", len(steps), run)
		}
		for i, raw := range steps {
			st, _ := raw.(map[string]any)
			if st["status"] != "ok" || st["expectedDOMHash"] == nil || st["expectedDOMHash"] != st["domHash"] {
				t.Errorf("step %d = %v, want a matching hash", i+1, st)
			}
			if d, _ := st["durationMs"].(float64); d < 0 {
				t.Errorf("step %d has a negative duration", i+1)
			}
		}
		if got := f.evalString(`document.getElementById("count").textContent`); got != "2" {
			t.Errorf("count after two clicks = %q, want 2", got)
		}
	})

	t.Run("a broken handler diverges at the exact step with a diff", func(t *testing.T) {
		f.eval(`window.__reset()`)
		f.eval(`window.__step = 2`)
		run := f.replayRun(map[string]any{"sessionJson": string(stampedRaw)})
		if run["ok"] == true {
			t.Fatalf("broken handler passed: %v", run)
		}
		dv, _ := run["divergence"].(map[string]any)
		if dv == nil {
			t.Fatalf("no divergence: %v", run)
		}
		if seq, _ := dv["seq"].(float64); seq != 1 {
			t.Fatalf("diverged at step %v, want 1", dv["seq"])
		}
		if dv["kind"] != "click" || dv["expected"] == dv["got"] {
			t.Fatalf("divergence %v", dv)
		}
		diff, _ := dv["diff"].(map[string]any)
		changes, _ := diff["changes"].([]any)
		if diff["changed"] == nil || len(changes) == 0 {
			t.Fatalf("divergence has no DOM diff: %v", dv)
		}
		first, _ := changes[0].(map[string]any)
		if first["op"] != "changed" || first["want"] != "1" || first["got"] != "2" {
			t.Errorf("first change %v, want the count text changed 1 -> 2", first)
		}
		if why, _ := dv["why"].(string); why == "" {
			t.Error("no why explanation")
		}
		if _, ok := dv["explanation"].(map[string]any); !ok {
			t.Errorf("no fw_why explanation of the differing node: %v", dv)
		}
		steps, _ := run["steps"].([]any)
		if len(steps) != 2 {
			t.Fatalf("a divergence must not stop the run: got %d steps", len(steps))
		}
	})

	t.Run("stopAtStep replays a prefix", func(t *testing.T) {
		f.eval(`window.__reset()`)
		run := f.replayRun(map[string]any{"sessionJson": string(stampedRaw), "stopAtStep": 1})
		if steps, _ := run["steps"].([]any); len(steps) != 1 {
			t.Fatalf("got %d steps, want 1", len(steps))
		}
	})
}
