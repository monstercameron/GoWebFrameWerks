package agentbridge_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

// checkPerformanceTools answers "which Go function made this interaction slow"
// with fw_trace, fw_cpu_profile and fw_metrics alone.
func checkPerformanceTools(t *testing.T, s *session) {
	t.Helper()
	slow := []map[string]any{{"type": "click", "selector": "#slow"}}

	var trace struct {
		Path string `json:"path"`
		perf.TraceSummary
		Drive *driveResult `json:"drive"`
	}
	raw := s.ok(t, "fw_trace", map[string]any{"actions": slow}, &trace)
	if trace.Drive == nil || !trace.Drive.Passed {
		t.Errorf("fw_trace: got drive %+v, want a passed drive", trace.Drive)
	}
	named := slices.ContainsFunc(trace.LongFrames, func(f perf.LongFrame) bool {
		return f.DurationMs >= 300 && slices.ContainsFunc(f.Causes, func(c perf.Span) bool {
			return c.Label == "on:click" && c.Detail == "button#slow" && c.DurationMs >= 300
		})
	})
	if !named {
		t.Errorf("fw_trace: got %.2000s, want a long frame naming the on:click span of button#slow", raw)
	}
	if trace.StyleRecalc.Count == 0 || trace.Paint.Count == 0 || len(trace.LongTasks) == 0 {
		t.Errorf("fw_trace: got %d style recalcs, %d paints and %d long tasks, want all three", trace.StyleRecalc.Count, trace.Paint.Count, len(trace.LongTasks))
	}
	t.Logf("fw_trace: %.1500s", raw)
	f, err := os.Open(trace.Path)
	if err != nil {
		t.Fatalf("fw_trace file: %v", err)
	}
	defer f.Close()
	events, err := perf.ReadTrace(f)
	if err != nil {
		t.Fatalf("fw_trace file: %v", err)
	}
	for _, e := range events {
		if e.Name == "" && e.Ph == "" {
			t.Fatalf("fw_trace file: got an event without name and phase, want trace events: %+v", e)
		}
	}

	var shift struct {
		Path string `json:"path"`
		perf.TraceSummary
	}
	s.ok(t, "fw_trace", map[string]any{"actions": []map[string]any{{"type": "click", "selector": "#shift"}}, "durationMs": 1500}, &shift)
	if shift.LayoutShifts.Count == 0 || shift.LayoutShifts.Score <= 0 {
		t.Errorf("fw_trace: got layout shifts %+v, want one from the banner inserted after the click", shift.LayoutShifts)
	}

	var churn struct {
		Path string `json:"path"`
		perf.TraceSummary
	}
	s.ok(t, "fw_trace", map[string]any{"actions": []map[string]any{{"type": "click", "selector": "#churn"}}, "durationMs": 1500}, &churn)
	goGC := slices.ContainsFunc(churn.Spans, func(sp perf.SpanStat) bool { return sp.Track == "Go GC" })
	if churn.GC.Count == 0 && !goGC {
		t.Errorf("fw_trace: got gc %+v and no Go GC span, want a collection during the churn", churn.GC)
	}

	var throttled struct {
		Path string `json:"path"`
	}
	s.ok(t, "fw_trace", map[string]any{"durationMs": 300, "cpuThrottle": 2, "network": "fast-3g"}, &throttled)
	s.fails(t, "fw_trace", map[string]any{"cpuThrottle": 101}, perf.CodeRecord)

	var profile struct {
		Path string `json:"path"`
		perf.ProfileSummary
	}
	raw = s.ok(t, "fw_cpu_profile", map[string]any{"actions": slow}, &profile)
	t.Logf("fw_cpu_profile: %.2000s", raw)
	top := profile.Top[:min(3, len(profile.Top))]
	if !slices.ContainsFunc(top, func(c perf.FunctionCost) bool { return c.Name == "app/ui.burnCPU" }) {
		t.Errorf("fw_cpu_profile: got top %+v, want app/ui.burnCPU in the first 3", top)
	}
	if !slices.ContainsFunc(profile.AppTop, func(c perf.FunctionCost) bool { return c.Name == "app/ui.burnCPU" }) {
		t.Errorf("fw_cpu_profile: got appTop %+v, want app/ui.burnCPU", profile.AppTop)
	}
	// The Go file and line of the hot function come from the module's line table.
	if len(profile.Warnings) != 0 {
		t.Errorf("fw_cpu_profile: got warnings %v, want none", profile.Warnings)
	}
	i := slices.IndexFunc(profile.Top, func(c perf.FunctionCost) bool { return c.Name == "app/ui.burnCPU" })
	if i < 0 {
		t.Fatalf("fw_cpu_profile: got top %+v, want app/ui.burnCPU", profile.Top)
	}
	first, last := funcLines(t, "testdata/app/ui/app.go", "burnCPU")
	if c := profile.Top[i]; !strings.HasSuffix(c.File, "ui/app.go") || c.Line < first || c.Line > last {
		t.Errorf("fw_cpu_profile: got burnCPU at %s:%d, want ui/app.go lines %d to %d", c.File, c.Line, first, last)
	}
	cmd := exec.Command("go", "tool", "pprof", "-top", profile.Path)
	cmd.Env = append(os.Environ(), "PPROF_TMPDIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "app/ui.burnCPU") {
		t.Errorf("go tool pprof -top: got %v and %.1500s, want app/ui.burnCPU", err, out)
	}

	var metrics perf.Metrics
	raw = s.ok(t, "fw_metrics", nil, &metrics)
	v := metrics.WebVitals
	if v.LCPMs == nil || v.INPMs == nil || *v.INPMs < 300 || metrics.Runtime["JSHeapUsedSize"] <= 0 || metrics.Runtime["Nodes"] <= 0 {
		data, _ := json.Marshal(metrics.WebVitals)
		t.Errorf("fw_metrics: got vitals %s, want LCP, an INP of at least 300 ms and heap and node counts", data)
	}
	t.Logf("fw_metrics: %.900s", raw)
	checkWasmDebug(t, s)
}

// funcLines returns the first and last line of the top-level function name in
// the Go file path, from its declaration to its closing brace.
func funcLines(t *testing.T, path, name string) (int, int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	first := -1
	for i, l := range lines {
		if first < 0 && strings.HasPrefix(l, "func "+name+"(") {
			first = i
		}
		if first >= 0 && i > first && l == "}" {
			return first + 1, i + 1
		}
	}
	t.Fatalf("%s: no top-level function %s", path, name)
	return 0, 0
}

// checkWasmDebug breaks in the hot loop of burnCPU, clicks the slow button,
// and checks the Go stack at the pause. The page must resume and finish the
// click, and a line without code or a line never reached must fail or time
// out without leaving the page paused.
func checkWasmDebug(t *testing.T, s *session) {
	t.Helper()
	type frame struct {
		Function string `json:"function"`
		File     string `json:"file"`
		Line     int    `json:"line"`
		Wasm     bool   `json:"wasm"`
	}
	var dbg struct {
		Paused      bool         `json:"paused"`
		Breakpoints int          `json:"breakpoints"`
		Resumed     bool         `json:"resumed"`
		Stack       []frame      `json:"stack"`
		Drive       *driveResult `json:"drive"`
	}
	// The loop body has no entry in the line table (Go reports it as the loop's
	// line), so the break is at the loop's line.
	loopLine := lineOf(t, "testdata/app/ui/app.go", "for i := uint32(0); i < 1<<18; i++ {")
	s.ok(t, "fw_wasm_debug", map[string]any{"file": "ui/app.go", "line": loopLine, "actions": []map[string]any{{"type": "click", "selector": "#slow"}}, "timeoutMs": 8000}, &dbg)
	t.Logf("fw_wasm_debug: breakpoints=%d paused=%v resumed=%v stack=%+v", dbg.Breakpoints, dbg.Paused, dbg.Resumed, dbg.Stack)
	if !dbg.Paused || !dbg.Resumed || dbg.Breakpoints == 0 {
		t.Fatalf("fw_wasm_debug: got paused=%v resumed=%v breakpoints=%d, want a pause at line %d that resumed", dbg.Paused, dbg.Resumed, dbg.Breakpoints, loopLine)
	}
	if dbg.Drive == nil || !dbg.Drive.Passed {
		t.Errorf("fw_wasm_debug: got drive %+v, want the click to finish after the resume", dbg.Drive)
	}
	if len(dbg.Stack) == 0 {
		t.Fatalf("fw_wasm_debug: got an empty stack at the pause")
	}
	if top := dbg.Stack[0]; top.Function != "app/ui.burnCPU" || !top.Wasm || !strings.HasSuffix(top.File, "ui/app.go") || top.Line != loopLine {
		t.Errorf("fw_wasm_debug: got innermost frame %+v, want app/ui.burnCPU at ui/app.go:%d", top, loopLine)
	}
	if !slices.ContainsFunc(dbg.Stack, func(f frame) bool { return strings.Contains(f.Function, "HomePage") }) {
		t.Errorf("fw_wasm_debug: got stack %+v, want the click handler below burnCPU", dbg.Stack)
	}

	checkWasmSteps(t, s)

	// A line with no code is refused.
	s.fails(t, "fw_wasm_debug", map[string]any{"file": "ui/app.go", "line": 1}, perf.CodeRecord)

	// A line that the page never reaches times out without a pause.
	var none struct {
		Paused      bool `json:"paused"`
		Breakpoints int  `json:"breakpoints"`
		Resumed     bool `json:"resumed"`
	}
	s.ok(t, "fw_wasm_debug", map[string]any{"file": "ui/app.go", "line": loopLine, "timeoutMs": 300}, &none)
	if none.Paused || none.Resumed || none.Breakpoints == 0 {
		t.Errorf("fw_wasm_debug timeout: got %+v, want no pause and breakpoints set", none)
	}
}
