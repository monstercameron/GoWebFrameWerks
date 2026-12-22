package agentbridge_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

// checkWasmSteps steps through three calls on three known lines, steps into the
// first of them. Each run must end with
// the page resumed and the click finished.
func checkWasmSteps(t *testing.T, s *session) {
	t.Helper()
	const source = "testdata/app/ui/steps.go"
	first := lineOf(t, source, "first := stepOne(1)")
	second := lineOf(t, source, "second := stepTwo(first)")
	third := lineOf(t, source, "return stepLast(second)")
	click := []map[string]any{{"type": "click", "selector": "#step"}}

	type report struct {
		Paused  bool `json:"paused"`
		Resumed bool `json:"resumed"`
		Steps   []struct {
			Function     string `json:"function"`
			File         string `json:"file"`
			Line         int    `json:"line"`
			Exact        bool   `json:"exact"`
			Lines        []int  `json:"lines"`
			Instructions int    `json:"instructions"`
		} `json:"steps"`
		StepStopped string `json:"stepStopped"`
		Memory      *struct {
			Addr int    `json:"addr"`
			Len  int    `json:"len"`
			Hex  string `json:"hex"`
		} `json:"memory"`
		Drive    *driveResult `json:"drive"`
		Warnings []string     `json:"warnings"`
	}
	debug := func(extra map[string]any) report {
		t.Helper()
		args := map[string]any{"file": "ui/steps.go", "line": first, "actions": click, "timeoutMs": 8000}
		for k, v := range extra {
			args[k] = v
		}
		var rep report
		raw := s.ok(t, "fw_wasm_debug", args, &rep)
		t.Logf("fw_wasm_debug %v: steps=%+v stopped=%q warnings=%v", extra, rep.Steps, rep.StepStopped, rep.Warnings)
		if !rep.Paused || !rep.Resumed || rep.Drive == nil || !rep.Drive.Passed {
			t.Fatalf("fw_wasm_debug %v: got %.1500s, want a pause that resumed and a finished click", extra, raw)
		}
		return rep
	}

	over := debug(map[string]any{"step": 2})
	if len(over.Steps) != 2 || over.StepStopped != "" {
		t.Fatalf("step 2: got %+v stopped %q, want two steps", over.Steps, over.StepStopped)
	}
	for i, want := range []int{second, third} {
		if got := over.Steps[i]; got.Function != "app/ui.stepThree" || !strings.HasSuffix(got.File, "ui/steps.go") || got.Line != want || !(got.Exact || slices.Equal(got.Lines, []int{want})) {
			t.Errorf("step %d: got %+v, want app/ui.stepThree at ui/steps.go:%s, certain", i+1, got, strconv.Itoa(want))
		}
	}

	into := debug(map[string]any{"step": 1, "stepInto": true})
	inside := lineOf(t, source, "stepSink = append(stepSink[:0], n)")
	if len(into.Steps) != 1 || into.Steps[0].Function != "app/ui.stepOne" || into.Steps[0].Line < inside || into.Steps[0].Line > inside+1 {
		t.Errorf("step into: got %+v stopped %q, want app/ui.stepOne at line %d or %d", into.Steps, into.StepStopped, inside, inside+1)
	}

	// A loop on one line never reaches another, so the steps give up at their
	// bound and the page still resumes and finishes the click.
	loop := debug(map[string]any{
		"file": "ui/app.go", "line": lineOf(t, "testdata/app/ui/app.go", "for i := uint32(0); i < 1<<18; i++ {"),
		"actions": []map[string]any{{"type": "click", "selector": "#slow"}}, "step": 3,
	})
	if loop.StepStopped == "" {
		t.Errorf("stepping in a one-line loop: got %+v, want it to say why it stopped", loop.Steps)
	}

	s.fails(t, "fw_wasm_debug", map[string]any{"file": "ui/steps.go", "line": first, "step": 21}, perf.CodeRecord)
}
