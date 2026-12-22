package agentbridge_test

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// lineOf returns the line of the first line of the file at path that holds text.
func lineOf(t *testing.T, path, text string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(string(raw), "\n") {
		if strings.Contains(l, text) {
			return i + 1
		}
	}
	t.Fatalf("%s: no line holds %q", path, text)
	return 0
}

// checkNestedPanic panics through nested calls, three of them to one function
// from different lines, and checks that the console record, fw_crash_report and
// the overlay give the file and line of the call that failed. It also checks
// that the Wasm frames of the console record are Go frames.
func checkNestedPanic(t *testing.T, s *session) {
	t.Helper()
	const source = "testdata/app/ui/nested.go"
	inPick := lineOf(t, source, "return picks[i]")
	failing := lineOf(t, source, "total += pick(last)")
	caller := lineOf(t, source, "return sumPicks(7) + 1")

	const dismiss = "#fw-dev-runtime-overlay button"
	// The overlay of the #crash panic covers the page.
	s.drive(t, map[string]any{"type": "click", "selector": dismiss})
	s.drive(t, map[string]any{"type": "click", "selector": "#nested"})
	s.ok(t, "fw_wait_for", map[string]any{"condition": "consoleMatch", "contains": "index out of range [7]"}, nil)

	var crash struct {
		Crash *struct {
			Where string `json:"where"`
			Stack struct {
				App []struct {
					Function string `json:"function"`
					File     string `json:"file"`
					Line     int    `json:"line"`
				} `json:"app"`
			} `json:"stack"`
		} `json:"crash"`
	}
	raw := s.ok(t, "fw_crash_report", nil, &crash)
	if crash.Crash == nil || len(crash.Crash.Stack.App) < 3 {
		t.Fatalf("fw_crash_report: got %.1500s, want the three app frames of the panic", raw)
	}
	for i, want := range []struct {
		function string
		line     int
	}{{"app/ui.pick", inPick}, {"app/ui.sumPicks", failing}, {"app/ui.outerPicks", caller}} {
		f := crash.Crash.Stack.App[i]
		if !strings.HasPrefix(f.Function, want.function+"(") || !strings.HasSuffix(f.File, "ui/nested.go") || f.Line != want.line {
			t.Errorf("fw_crash_report app frame %d: got %+v, want %s at ui/nested.go:%d", i, f, want.function, want.line)
		}
	}
	if !strings.Contains(crash.Crash.Where, "app/ui.pick") {
		t.Errorf("fw_crash_report where: got %q, want the panicking function", crash.Crash.Where)
	}

	var console struct {
		Entries []struct {
			Text  string `json:"text"`
			Stack []struct {
				Function string `json:"function"`
				URL      string `json:"url"`
				Line     int    `json:"line"`
			} `json:"stack"`
		} `json:"entries"`
	}
	raw = s.ok(t, "fw_console", map[string]any{"level": "error"}, &console)
	i := slices.IndexFunc(console.Entries, func(e struct {
		Text  string `json:"text"`
		Stack []struct {
			Function string `json:"function"`
			URL      string `json:"url"`
			Line     int    `json:"line"`
		} `json:"stack"`
	}) bool {
		return strings.Contains(e.Text, "index out of range [7]")
	})
	if i < 0 {
		t.Fatalf("fw_console: got %.1500s, want the panic", raw)
	}
	entry := console.Entries[i]
	if !strings.Contains(entry.Text, "ui/nested.go:"+strconv.Itoa(failing)) {
		t.Errorf("fw_console text: got %.1500s, want ui/nested.go:%d", entry.Text, failing)
	}
	goFrames := 0
	for _, f := range entry.Stack {
		if strings.HasPrefix(f.URL, "wasm:") {
			t.Errorf("fw_console stack: got the Wasm frame %+v, want its Go function, file and line", f)
		}
		if strings.HasSuffix(f.URL, ".go") && f.Line > 0 {
			goFrames++
		}
	}
	if goFrames == 0 {
		t.Errorf("fw_console stack: got %+v, want Go frames", entry.Stack)
	}

	s.ok(t, "fw_wait_for", map[string]any{"condition": "textPresent", "text": "ui/nested.go:" + strconv.Itoa(failing), "timeoutMs": 4000}, nil)
	s.drive(t, map[string]any{"type": "click", "selector": dismiss})
}
