package agentbridge_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// TestManagedBrowserLanes runs `fw test --lane browser` and `--lane perf`
// against a running dev server. A recorded session under tests/replay replays
// in a managed browser and passes; a session with a wrong recorded hash fails
// and leaves its artifacts. The perf lane passes the fixture page.
func TestManagedBrowserLanes(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs an app in a browser; skipped with -short")
	}
	browser := cdp.FindBrowser()
	if browser == "" {
		if os.Getenv("FW_REQUIRE_BROWSER") == "1" {
			t.Fatal("FW_REQUIRE_BROWSER=1 but no Chrome, Chromium or Edge was found (set FW_CHROME)")
		}
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	f := startDevFixture(t, browser)
	s := &session{calls: map[string]int{}, c: startStdioClient(t, f)}

	// Record: a navigate and a click, stamped with the hash of every step.
	const recorded = `{"formatVersion":1,"initialURL":"/","steps":[` +
		`{"seq":1,"offsetMs":0,"kind":"navigate","target":"/"},` +
		`{"seq":2,"offsetMs":1,"kind":"click","selector":"#inc"}]}`
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	s.ok(t, "fw_browser_open", map[string]any{"url": "/", "viewport": map[string]any{"width": 900, "height": 700}}, &opened)
	s.sid = opened.SessionID
	defer s.call(t, "fw_browser_close", map[string]any{"sessionId": s.sid})
	s.ok(t, "fw_reload", map[string]any{"hard": true}, nil)
	s.waitText(t, "Bridge fixture")
	s.ready(t)
	var stamped struct {
		OK      bool            `json:"ok"`
		Session json.RawMessage `json:"session"`
	}
	s.ok(t, "fw_replay_run", map[string]any{"sessionId": s.sid, "sessionJson": recorded, "stampHashes": true}, &stamped)
	if !stamped.OK || len(stamped.Session) == 0 {
		t.Fatalf("record: fw_replay_run stamp ok=%v session=%d bytes", stamped.OK, len(stamped.Session))
	}

	replays := filepath.Join(f.appDir, "tests", "replay")
	if err := os.MkdirAll(replays, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(replays, "counter.fwreplay.json"), stamped.Session, 0o644); err != nil {
		t.Fatal(err)
	}
	// The same session with the second step's recorded hash changed: the
	// replay must diverge there.
	var broken map[string]any
	if err := json.Unmarshal(stamped.Session, &broken); err != nil {
		t.Fatal(err)
	}
	steps := broken["steps"].([]any)
	steps[1].(map[string]any)["meta"].(map[string]any)["domHash"] = "fnv1a64:0000000000000000"
	raw, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(replays, "broken.fwreplay.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	artifacts := t.TempDir()
	browserLane := mcpserver.RunManagedLane(ctx, f.appDir, config.Config{}, "browser", artifacts)
	if browserLane.OK || browserLane.Summary.Passed != 1 || browserLane.Summary.Failed != 1 {
		t.Fatalf("browser lane: got ok=%v summary=%+v diagnostics=%+v, want one replay passed and one failed", browserLane.OK, browserLane.Summary, browserLane.Diagnostics)
	}
	if len(browserLane.Diagnostics) != 1 || !strings.Contains(browserLane.Diagnostics[0].Message, "broken") {
		t.Errorf("browser lane diagnostic: got %+v, want it to name the broken replay", browserLane.Diagnostics)
	}
	brokenRun := filepath.Join(artifacts, "broken", "run-1")
	for _, name := range []string{"failure.json", "session.fwreplay.json", "snapshot.json", "console.json", "network.json", "screenshot.png"} {
		if _, err := os.Stat(filepath.Join(brokenRun, name)); err != nil {
			t.Errorf("failed replay artifact %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(artifacts, "counter")); err == nil {
		t.Errorf("a passing replay left artifacts in %s", filepath.Join(artifacts, "counter"))
	}

	perfLane := mcpserver.RunManagedLane(ctx, f.appDir, config.Config{}, "perf", artifacts)
	if !perfLane.OK || perfLane.Summary.Passed != 1 {
		t.Errorf("perf lane: got ok=%v summary=%+v diagnostics=%+v, want the fixture page within budget", perfLane.OK, perfLane.Summary, perfLane.Diagnostics)
	}

	// Through the test runner the same lanes run, and the run's artifacts land
	// under the directory the caller gives it.
	rep := tools.RunTestsWithOptions(ctx, f.appDir, config.Config{}, tools.TestOptions{
		Lanes: []string{"browser", "perf"}, ArtifactDir: artifacts, Managed: mcpserver.RunManagedLane,
	})
	if rep.OK || len(rep.Lanes) != 2 || rep.Lanes[0].Lane != "browser" || rep.Lanes[1].Lane != "perf" {
		t.Errorf("RunTestsWithOptions browser+perf: got ok=%v lanes=%+v, want browser failing on the broken replay and perf passing", rep.OK, rep.Lanes)
	}

	// Over MCP: fw_test_run runs the same two lanes, and fw_test_failures
	// reports the broken replay with its artifacts.
	var run struct {
		OK    bool   `json:"ok"`
		RunID string `json:"runId"`
		Lanes []struct {
			Lane string `json:"lane"`
			OK   bool   `json:"ok"`
		} `json:"lanes"`
	}
	r := s.call(t, "fw_test_run", map[string]any{"lanes": []string{"browser", "perf"}})
	if err := json.Unmarshal(r.Data, &run); err != nil || run.RunID == "" {
		t.Fatalf("fw_test_run browser+perf: got %.600s, want a run ID (%v)", r.raw, err)
	}
	if run.OK || len(run.Lanes) != 2 || run.Lanes[0].OK || !run.Lanes[1].OK {
		t.Errorf("fw_test_run browser+perf: got ok=%v lanes=%+v, want browser failing and perf passing", run.OK, run.Lanes)
	}
	var failures struct {
		Failures []struct {
			Test      string            `json:"test"`
			Artifacts map[string]string `json:"artifacts"`
		} `json:"failures"`
	}
	s.ok(t, "fw_test_failures", map[string]any{"runId": run.RunID}, &failures)
	var found bool
	for _, f := range failures.Failures {
		if f.Test == "broken" {
			found = true
			for _, k := range []string{"failure", "session", "snapshot", "console", "network"} {
				if f.Artifacts[k] == "" {
					t.Errorf("fw_test_failures broken: no %s artifact in %+v", k, f.Artifacts)
				}
			}
		}
	}
	if !found {
		t.Errorf("fw_test_failures: got %+v, want the broken replay", failures.Failures)
	}
}
