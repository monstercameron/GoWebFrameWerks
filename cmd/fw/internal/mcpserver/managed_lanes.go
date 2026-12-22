package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// managedReplayGlob finds the recorded sessions the browser lane replays.
const managedReplayGlob = "tests/replay/*.fwreplay.json"

// maxManagedReplayBytes bounds one recorded session read for the browser lane.
const maxManagedReplayBytes = 16 << 20

// Artifact file names a failed managed run writes, the same names a failed
// testkit replay writes, so fw_test_failures reads both.
const (
	managedSessionFile = "session.fwreplay.json"
	managedFailureFile = "failure.json"
)

// Web Vitals "good" thresholds the perf lane checks a page against: LCP and INP
// in milliseconds, CLS unitless. They are fixed for now, not configurable.
const (
	perfLCPMaxMs = 2500
	perfINPMaxMs = 200
	perfCLSMax   = 0.1
)

// RunManagedLane runs the browser or perf lane for `fw test --lane` through the
// managed browsers of the running dev server. Without a dev server the lane
// fails with a diagnostic; a failing check leaves its artifacts under artifactDir.
func RunManagedLane(ctx context.Context, projectDir string, cfg config.Config, lane, artifactDir string) tools.LaneResult {
	_ = cfg
	hub := NewRemoteHub(projectDir)
	if !hub.Status().Running {
		return laneNoDevServer(lane, "no dev server is running for this project")
	}
	switch lane {
	case "browser":
		return runBrowserReplayLane(ctx, hub, projectDir, artifactDir)
	case "perf":
		return runPerfLane(ctx, hub, artifactDir)
	}
	return tools.LaneResult{Lane: lane, OK: false, Diagnostics: []diag.Diagnostic{{
		Code: "FW-TEST-LANE", Severity: "error", Message: fmt.Sprintf("lane %q has no managed runner", lane),
	}}}
}

// laneNoDevServer is the lane failure for a run that cannot reach a dev server.
func laneNoDevServer(lane, why string) tools.LaneResult {
	return tools.LaneResult{Lane: lane, OK: false, Summary: diag.TestSummary{Failed: 1}, Diagnostics: []diag.Diagnostic{{
		Code: "FW-TEST-BROWSER", Severity: "error",
		Message: "the " + lane + " lane runs in managed browsers: " + why,
		Hint:    "Start the app with fw dev in another terminal, then run the lane again.",
	}}}
}

// runBrowserReplayLane replays every recorded session under tests/replay in its
// own managed browser. A session passes when every step runs and its DOM hash
// matches the recorded one.
func runBrowserReplayLane(ctx context.Context, hub *RemoteHub, projectDir, artifactDir string) tools.LaneResult {
	const lane = "browser"
	files, err := filepath.Glob(filepath.Join(projectDir, filepath.FromSlash(managedReplayGlob)))
	if err != nil {
		return tools.LaneResult{Lane: lane, OK: false, Diagnostics: []diag.Diagnostic{{Code: "FW-TEST-BROWSER", Severity: "error", Message: err.Error()}}}
	}
	if len(files) == 0 {
		return tools.LaneResult{Lane: lane, OK: true, Skipped: true,
			Note: "no " + managedReplayGlob + " sessions; record one with fw_recording_start and save it there"}
	}
	sort.Strings(files)
	res := tools.LaneResult{Lane: lane, OK: true}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".fwreplay.json")
		session, err := readBounded(file, maxManagedReplayBytes)
		if err != nil {
			res.Summary.Failed++
			res.Diagnostics = append(res.Diagnostics, managedDiag("FW-TEST-BROWSER", name, err.Error(), ""))
			continue
		}
		run, err := replayInManagedBrowser(ctx, hub, session)
		if err != nil {
			res.Summary.Failed++
			res.Diagnostics = append(res.Diagnostics, managedDiag("FW-TEST-BROWSER", name, err.Error(), ""))
			continue
		}
		if run.passed {
			res.Summary.Passed++
			continue
		}
		res.Summary.Failed++
		dir := filepath.Join(artifactDir, name, "run-1")
		writeManagedArtifacts(ctx, hub, run, dir)
		res.Diagnostics = append(res.Diagnostics, managedDiag("FW-TEST-BROWSER", name, run.describe(), dir))
	}
	res.OK = res.Summary.Failed == 0
	return res
}

// replayRun is one replay of a session in a managed browser. The browser stays
// open until its artifacts are written, so they show the page the replay left.
type replayRun struct {
	sid     string
	session []byte
	reply   []byte // the fw_replay_run output, as the dev server returned it
	passed  bool
	step    int
	text    string
}

func (r replayRun) describe() string {
	if r.step > 0 {
		return fmt.Sprintf("step %d: %s", r.step, r.text)
	}
	return r.text
}

// replayRunReply is the part of the fw_replay_run output the lane reads.
type replayRunReply struct {
	OK         bool            `json:"ok"`
	Error      string          `json:"error"`
	Divergence json.RawMessage `json:"divergence"`
	Steps      []struct {
		Seq    int    `json:"seq"`
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"steps"`
}

// replayInManagedBrowser opens a managed browser on the app and replays session
// in it. The caller closes the browser with closeManaged.
func replayInManagedBrowser(ctx context.Context, hub *RemoteHub, session []byte) (replayRun, error) {
	info, err := hub.OpenBrowser(ctx, BrowserOpenRequest{URL: "/"})
	if err != nil {
		return replayRun{}, err
	}
	run := replayRun{sid: info.SessionID, session: session}
	args := map[string]any{"sessionId": info.SessionID, "sessionJson": string(session)}
	var raw json.RawMessage
	if err := hub.callMutatingToolWith(ctx, hub.slow, "fw_replay_run", args, &raw); err != nil {
		closeManaged(ctx, hub, run.sid)
		return replayRun{}, err
	}
	run.reply = raw
	var reply replayRunReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		closeManaged(ctx, hub, run.sid)
		return replayRun{}, fmt.Errorf("decode fw_replay_run output: %w", err)
	}
	if reply.OK && (len(reply.Divergence) == 0 || string(reply.Divergence) == "null") {
		run.passed = true
		closeManaged(ctx, hub, run.sid)
		return run, nil
	}
	run.text = reply.Error
	for _, st := range reply.Steps {
		if st.Status != "ok" {
			run.step = st.Seq
			run.text = st.Error
			if run.text == "" {
				run.text = "the DOM differs from the recorded hash (" + st.Status + ")"
			}
			break
		}
	}
	if run.text == "" {
		run.text = "the replay did not match its recorded DOM"
	}
	return run, nil
}

func closeManaged(ctx context.Context, hub *RemoteHub, sid string) {
	_ = hub.CloseBrowser(ctx, sid)
}

// writeManagedArtifacts writes the evidence of one failed browser replay into
// dir, from the browser the replay left: the session and the replay output, the
// DOM snapshot, a screenshot, and the page's console and network entries. Text
// is redacted like telemetry. Then it closes the browser.
func writeManagedArtifacts(ctx context.Context, hub *RemoteHub, run replayRun, dir string) {
	defer closeManaged(ctx, hub, run.sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	put := func(name string, data []byte) {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(telemetry.RedactText(string(data))+"\n"), 0o600)
	}
	put(managedSessionFile, run.session)
	put(managedFailureFile, run.reply)
	if snap, err := hub.Snapshot(ctx, run.sid, true); err == nil {
		writeScreenshot(dir, snap.Screenshot)
		snap.Screenshot = ""
		if raw, err := json.Marshal(snap); err == nil {
			put("snapshot.json", raw)
		}
	}
	if con, err := hub.Console(ctx, run.sid, telemetry.ConsoleQuery{}); err == nil {
		if raw, err := json.Marshal(con); err == nil {
			put("console.json", raw)
		}
	}
	if net, err := hub.Network(ctx, run.sid, telemetry.NetworkQuery{}); err == nil {
		if raw, err := json.Marshal(net); err == nil {
			put("network.json", raw)
		}
	}
}

// writeScreenshot writes a base64 PNG, as fw_snapshot returns it, to screenshot.png.
func writeScreenshot(dir, b64 string) {
	png, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(png) == 0 {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "screenshot.png"), png, 0o600)
}

// runPerfLane opens a managed browser on the app and checks the page's Web
// Vitals against the good thresholds. A failing page leaves its metrics and a
// screenshot under artifactDir.
func runPerfLane(ctx context.Context, hub *RemoteHub, artifactDir string) tools.LaneResult {
	const lane = "perf"
	info, err := hub.OpenBrowser(ctx, BrowserOpenRequest{URL: "/"})
	if err != nil {
		return laneNoDevServer(lane, err.Error())
	}
	defer closeManaged(ctx, hub, info.SessionID)
	m, err := awaitPaint(ctx, hub, info.SessionID)
	if err != nil {
		return tools.LaneResult{Lane: lane, OK: false, Summary: diag.TestSummary{Failed: 1}, Diagnostics: []diag.Diagnostic{{
			Code: "FW-TEST-PERF", Severity: "error", Message: "read the page's metrics: " + err.Error()}}}
	}
	problems := perfProblems(m.WebVitals)
	if len(problems) == 0 {
		return tools.LaneResult{Lane: lane, OK: true, Summary: diag.TestSummary{Passed: 1},
			Note: fmt.Sprintf("page within budget: lcp=%s inp=%s cls=%.3f", msOrNone(m.WebVitals.LCPMs), msOrNone(m.WebVitals.INPMs), m.WebVitals.CLS)}
	}
	dir := filepath.Join(artifactDir, "perf", "run-1")
	if err := os.MkdirAll(dir, 0o755); err == nil {
		if raw, err := json.Marshal(m); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "metrics.json"), []byte(telemetry.RedactText(string(raw))+"\n"), 0o600)
		}
		if snap, err := hub.Snapshot(ctx, info.SessionID, true); err == nil {
			writeScreenshot(dir, snap.Screenshot)
		}
	}
	return tools.LaneResult{Lane: lane, OK: false, Summary: diag.TestSummary{Failed: 1}, Diagnostics: []diag.Diagnostic{{
		Code: "FW-TEST-PERF", Severity: "error", Message: strings.Join(problems, "; "), Hint: "Artifacts: " + dir,
	}}}
}

// perfPaintTimeout bounds the wait for a fresh page to report its first
// largest contentful paint before the perf lane reads the page's metrics.
const perfPaintTimeout = 10 * time.Second

// awaitPaint reads the page's metrics until the page has a largest contentful
// paint, or until perfPaintTimeout. A page that never paints is read as it is,
// and the perf lane then reports the missing LCP.
func awaitPaint(ctx context.Context, hub *RemoteHub, sid string) (perf.Metrics, error) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(perfPaintTimeout)
	defer deadline.Stop()
	for {
		m, err := hub.Metrics(ctx, sid)
		if err != nil || m.WebVitals.LCPMs != nil {
			return m, err
		}
		select {
		case <-ctx.Done():
			return m, ctx.Err()
		case <-deadline.C:
			return m, nil
		case <-tick.C:
		}
	}
}

// perfProblems lists the Web Vitals that are over their thresholds. A missing
// LCP is a problem: the page painted nothing measurable.
func perfProblems(v perf.WebVitals) []string {
	var out []string
	if v.LCPMs == nil {
		out = append(out, "no largest contentful paint was recorded")
	} else if *v.LCPMs > perfLCPMaxMs {
		out = append(out, fmt.Sprintf("LCP %.0f ms is over %d ms", *v.LCPMs, perfLCPMaxMs))
	}
	if v.INPMs != nil && *v.INPMs > perfINPMaxMs {
		out = append(out, fmt.Sprintf("INP %.0f ms is over %d ms", *v.INPMs, perfINPMaxMs))
	}
	if v.CLS > perfCLSMax {
		out = append(out, fmt.Sprintf("CLS %.3f is over %.1f", v.CLS, perfCLSMax))
	}
	return out
}

func msOrNone(v *float64) string {
	if v == nil {
		return "none"
	}
	return fmt.Sprintf("%.0fms", *v)
}

func managedDiag(code, name, msg, dir string) diag.Diagnostic {
	d := diag.Diagnostic{Code: code, Severity: "error", Message: name + ": " + msg}
	if dir != "" {
		d.Hint = "Artifacts: " + dir + " (" + managedSessionFile + " reproduces it with fw_replay_run)"
	}
	return d
}

// readBounded reads a file that must be no bigger than limit bytes.
func readBounded(path string, limit int64) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("%s is %d bytes, over the %d byte limit", filepath.Base(path), fi.Size(), limit)
	}
	return os.ReadFile(path)
}
