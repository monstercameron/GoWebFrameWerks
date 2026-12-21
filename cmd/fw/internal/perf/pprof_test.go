package perf

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// recorded is a Profiler.stop result from Edge profiling a 400 ms click handler
// of a Go app, thinned to every tenth sample.
func recorded(t *testing.T) CPUProfile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "cpuprofile.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p CPUProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConvertRecordedProfile(t *testing.T) {
	names := Names{AppModule: "app", Modules: []string{"github.com/monstercameron/GoWebFrameWerks"}}
	data, sum, err := Convert(recorded(t), names, 3, 1_700_000_000_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Top) == 0 || sum.Top[0].Name != "app/ui.burnCPU" || sum.Top[0].SelfPct < 90 {
		t.Errorf("got top %+v, want app/ui.burnCPU first with most of the time", sum.Top)
	}
	if len(sum.Top) > 3 {
		t.Errorf("got %d functions, want at most topN 3", len(sum.Top))
	}
	if !slices.ContainsFunc(sum.AppTop, func(c FunctionCost) bool { return c.Name == "app/ui.HomePage.func7" && c.TotalMs > 300 }) {
		t.Errorf("got appTop %+v, want the click handler by total time", sum.AppTop)
	}
	if sum.BusyMs <= 0 || sum.BusyMs >= sum.DurationMs {
		t.Errorf("got busy %v of %v ms, want idle time left out", sum.BusyMs, sum.DurationMs)
	}

	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(zr); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "cpu.pb.gz")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found: cannot run go tool pprof")
	}
	cmd := exec.Command(goBin, "tool", "pprof", "-top", file)
	cmd.Env = append(os.Environ(), "PPROF_TMPDIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go tool pprof -top: %v\n%s", err, out)
	}
	for _, want := range []string{"Type: cpu", "app/ui.burnCPU", "(*eventManager).dispatch"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("got pprof -top %s, want it to contain %q", out, want)
		}
	}
}

func TestConvertWithoutSamples(t *testing.T) {
	_, _, err := Convert(CPUProfile{}, Names{}, 0, 0)
	var coded *Error
	if !errors.As(err, &coded) || coded.FWCode() != CodeRecord {
		t.Errorf("got %v, want %s", err, CodeRecord)
	}
}

func TestConvertRecursionCountsOnce(t *testing.T) {
	frame := func(name string) CallFrame { return CallFrame{FunctionName: name} }
	p := CPUProfile{
		Nodes: []ProfileNode{
			{ID: 1, CallFrame: frame("(root)"), Children: []int{2, 4}},
			{ID: 2, CallFrame: frame("main.walk"), Children: []int{3}},
			{ID: 3, CallFrame: frame("main.walk")},
			{ID: 4, CallFrame: frame("(idle)")},
		},
		EndTime: 3000, Samples: []int{3, 4, 9}, TimeDeltas: []float64{1000, 1000, -5},
	}
	_, sum, err := Convert(p, Names{}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []FunctionCost{{Name: "main.walk", SelfMs: 1, TotalMs: 1, SelfPct: 100}}
	if !slices.Equal(sum.Top, want) || !slices.Equal(sum.AppTop, want) {
		t.Errorf("got top %+v and appTop %+v, want %+v", sum.Top, sum.AppTop, want)
	}
}

func TestNames(t *testing.T) {
	names := Names{AppModule: "example.com/my-shop", Modules: []string{"github.com/monstercameron/GoWebFrameWerks"}}
	tests := []struct{ name, in, want string }{
		{"app package", "example.com_my_shop_ui_cart.total", "example.com/my-shop/ui/cart.total"},
		{"app root", "example.com_my_shop.Run", "example.com/my-shop.Run"},
		{"framework method", "github.com_monstercameron_GoWebFrameWerks_rx.__Runtime_.flush", "github.com/monstercameron/GoWebFrameWerks/rx.(*Runtime).flush"},
		{"standard library", "runtime.mallocgc", "runtime.mallocgc"},
		{"standard method", "strings.__Builder_.WriteString", "strings.(*Builder).WriteString"},
		{"prefix of another module", "example.com_my_shopping.Run", "example.com_my_shopping.Run"},
		{"browser function", "querySelector", "querySelector"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := names.Go(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateThrottle(t *testing.T) {
	tests := []struct {
		name    string
		cpu     float64
		network string
		ok      bool
	}{
		{"none", 0, "", true},
		{"both", 4, "slow-3g", true},
		{"cpu below one", 0.5, "", false},
		{"cpu too high", 101, "", false},
		{"unknown network", 0, "5g", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidateThrottle(tc.cpu, tc.network) == nil; got != tc.ok {
				t.Errorf("got ok %v, want %v", got, tc.ok)
			}
		})
	}
}
