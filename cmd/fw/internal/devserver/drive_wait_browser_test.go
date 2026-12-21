package devserver

import (
	"strings"
	"testing"
)

// slowSave makes #btn update the page 1.5 s after a click, the way an app does
// after a save: a new element, a failed follow-up logged as an error, a console
// line and one more request.
const slowSave = `document.getElementById("btn").addEventListener("click", function () {
  setTimeout(function () {
    var d = document.createElement("div");
    d.id = "saved"; d.textContent = "Saved your changes";
    document.body.appendChild(d);
    console.error("audit log failed");
    fetch("/fixture.css").then(function () { console.log("save finished"); });
  }, 1500);
})`

// TestDriveWaitForAfterTrustedClick drives fw_drive as an agent does in a real
// managed browser: a trusted click starts an asynchronous update and waitFor
// steps block until it has landed, both the conditions watched in the page and
// those decided from the protocol capture.
func TestDriveWaitForAfterTrustedClick(t *testing.T) {
	f := newFixtureBrowser(t)
	f.reset()
	f.eval(slowSave)
	drive := func(t *testing.T, actions ...any) map[string]any {
		t.Helper()
		return f.ss.tool(t, "fw_drive", map[string]any{"leaseId": f.leaseID, "sessionId": f.sid, "actions": actions})
	}
	stepsOf := func(t *testing.T, env map[string]any) []map[string]any {
		t.Helper()
		raw, _ := dataOf(t, env)["steps"].([]any)
		steps := make([]map[string]any, 0, len(raw))
		for _, s := range raw {
			m, _ := s.(map[string]any)
			steps = append(steps, m)
		}
		return steps
	}

	t.Run("waits for the update the click started", func(t *testing.T) {
		env := drive(t,
			map[string]any{"type": "click", "selector": "#btn"},
			map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#saved", "timeoutMs": 20000},
			map[string]any{"type": "waitFor", "condition": "consoleMatch", "contains": "save finished", "timeoutMs": 20000},
			map[string]any{"type": "waitFor", "condition": "networkIdle", "quietMs": 100, "timeoutMs": 20000},
			map[string]any{"type": "waitFor", "condition": "textPresent", "text": "Saved your changes"},
			map[string]any{"type": "assertText", "selector": "#saved", "text": "Saved"},
		)
		data := dataOf(t, env)
		if data["passed"] != true || data["trusted"] != true {
			t.Fatalf("got %v, want a passed, trusted drive", env)
		}
		steps := stepsOf(t, env)
		if len(steps) != 6 {
			t.Fatalf("got %d steps, want 6: %v", len(steps), env)
		}
		if steps[0]["trusted"] != true {
			t.Errorf("click step = %v, want trusted", steps[0])
		}
		if ms, _ := steps[1]["durationMs"].(float64); ms < 500 {
			t.Errorf("selectorVisible took %vms, want it to have waited for the delayed update", ms)
		}
		for i, step := range steps[1:5] {
			if d, _ := step["detail"].(string); d == "" {
				t.Errorf("waitFor step %d = %v, want a detail saying what matched", i+1, step)
			}
		}
		// The error the page logged while the drive was waiting is reported, once.
		var errs []string
		for _, step := range steps {
			list, _ := step["consoleErrors"].([]any)
			for _, e := range list {
				s, _ := e.(string)
				errs = append(errs, s)
			}
		}
		if len(errs) != 1 || errs[0] != "console.error: audit log failed" {
			t.Errorf("got console errors %q, want the one the delayed update logged", errs)
		}
		if got := f.events(); !contains(got, "click@btn") {
			t.Errorf("events = %q, want a trusted click on the button", got)
		}
	})

	t.Run("a wait that never holds fails the step with the telemetry code", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			wait map[string]any
			want string
		}{
			{
				name: "watched in the page",
				wait: map[string]any{"type": "waitFor", "condition": "selectorVisible", "selector": "#never", "timeoutMs": 300},
				want: `[FW-TELEMETRY-WAIT-TIMEOUT] condition selectorVisible "#never" did not hold within 300ms`,
			},
			{
				name: "decided from the protocol capture",
				wait: map[string]any{"type": "waitFor", "condition": "consoleMatch", "contains": "never logged", "timeoutMs": 300},
				want: `[FW-TELEMETRY-WAIT-TIMEOUT] condition consoleMatch "never logged" did not hold within 300ms`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f.reset()
				env := drive(t,
					map[string]any{"type": "click", "selector": "#btn"},
					tc.wait,
					map[string]any{"type": "click", "selector": "#boom"},
				)
				steps := stepsOf(t, env)
				if dataOf(t, env)["passed"] != false || len(steps) != 2 {
					t.Fatalf("got %v, want a failed drive that stopped at the wait", env)
				}
				if msg, _ := steps[1]["error"].(string); !strings.HasPrefix(msg, tc.want) {
					t.Errorf("got error %q, want it to start with %q", msg, tc.want)
				}
				if got := f.events(); contains(got, "click@boom") {
					t.Errorf("events = %q, want no step after the failed wait", got)
				}
			})
		}
	})

	t.Run("a malformed wait is refused before any input", func(t *testing.T) {
		f.reset()
		env := drive(t,
			map[string]any{"type": "click", "selector": "#btn"},
			map[string]any{"type": "waitFor", "condition": "selectorVisible"},
		)
		if env["ok"] != false || env["code"] != "FW-TELEMETRY-WAIT-INVALID" {
			t.Errorf("got %v, want FW-TELEMETRY-WAIT-INVALID", env)
		}
		requireEvents(t, f.events(), nil)
	})
}
