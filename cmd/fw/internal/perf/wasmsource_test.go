package perf

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestConvertGroupsGoLines checks that a WebAssembly function mapped to Go
// source is one summary entry, whatever lines its samples fell on, that its
// file and line are the line with the most self time, and that its total is
// counted once per sample.
func TestConvertGroupsGoLines(t *testing.T) {
	wasmFrame := func(name string, column int) CallFrame {
		return CallFrame{FunctionName: name, URL: "wasm://wasm/abc", ColumnNumber: column}
	}
	p := CPUProfile{
		Nodes: []ProfileNode{
			{ID: 1, CallFrame: CallFrame{FunctionName: "(root)"}, Children: []int{2, 3}},
			{ID: 2, CallFrame: wasmFrame("app_ui.burnCPU", 10)},
			{ID: 3, CallFrame: wasmFrame("app_ui.burnCPU", 20)},
		},
		EndTime: 3000, Samples: []int{2, 3, 3}, TimeDeltas: []float64{1000, 1000, 1000},
	}
	names := Names{AppModule: "app", Locate: func(f CallFrame) (GoLocation, bool) {
		switch f.ColumnNumber {
		case 10:
			return GoLocation{Function: "app/ui.burnCPU", File: "/src/ui/app.go", Line: 106}, true
		case 20:
			return GoLocation{Function: "app/ui.burnCPU", File: "/src/ui/app.go", Line: 110}, true
		}
		return GoLocation{}, false
	}}
	data, sum, err := Convert(p, names, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []FunctionCost{{Name: "app/ui.burnCPU", File: "/src/ui/app.go", Line: 110, SelfMs: 3, TotalMs: 3, SelfPct: 100}}
	if !slices.Equal(sum.Top, want) {
		t.Errorf("got top %+v, want %+v", sum.Top, want)
	}
	if !slices.Equal(sum.AppTop, want) {
		t.Errorf("got appTop %+v, want %+v", sum.AppTop, want)
	}
	if len(data) == 0 {
		t.Error("Convert returned no pprof data")
	}
}

// TestConvertWithoutLocateKeepsNames checks the fallback: a frame that cannot
// be mapped keeps its WebAssembly name and has no file or line.
func TestConvertWithoutLocateKeepsNames(t *testing.T) {
	p := CPUProfile{
		Nodes: []ProfileNode{
			{ID: 1, CallFrame: CallFrame{FunctionName: "(root)"}, Children: []int{2}},
			{ID: 2, CallFrame: CallFrame{FunctionName: "app_ui.burnCPU", URL: "wasm://wasm/abc", ColumnNumber: 10}},
		},
		EndTime: 1000, Samples: []int{2}, TimeDeltas: []float64{1000},
	}
	_, sum, err := Convert(p, Names{}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Top) != 1 || sum.Top[0].Name != "app_ui.burnCPU" || sum.Top[0].File != "" || sum.Top[0].Line != 0 {
		t.Errorf("got top %+v, want the WebAssembly name without a source position", sum.Top)
	}
}

// TestWasmLocatorReasons checks that a build output that cannot be read gives
// no locator and a reason, so the caller can warn and keep the names.
func TestWasmLocatorReasons(t *testing.T) {
	missing := t.TempDir()
	garbage := t.TempDir()
	if err := os.WriteFile(filepath.Join(garbage, "fw-manifest.json"), []byte(`{"assets":{"wasm":"app.wasm"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(garbage, "app.wasm"), []byte("not a module"), 0o600); err != nil {
		t.Fatal(err)
	}
	escape := t.TempDir()
	if err := os.WriteFile(filepath.Join(escape, "fw-manifest.json"), []byte(`{"assets":{"wasm":"../app.wasm"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"no manifest":   missing,
		"bad module":    garbage,
		"escaping path": escape,
	}
	for name, dir := range tests {
		t.Run(name, func(t *testing.T) {
			locate, reason := WasmLocator(dir)
			if locate != nil {
				t.Error("got a locator, want none")
			}
			if !strings.HasPrefix(reason, "Go line mapping unavailable: ") {
				t.Errorf("got reason %q, want the unavailable reason", reason)
			}
		})
	}
}
