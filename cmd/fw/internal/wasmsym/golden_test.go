package wasmsym

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// harnessJS runs a Go js/wasm module under Node. It records the wasm stack
// that Error reports inside each probe call, and the stack at the exit call,
// which is where a panic's frames are still live. Node prints the same
// wasm-function[N]:0xOFF positions that Chrome prints.
const harnessJS = `
const fs = require('fs');
const [execPath, wasmPath] = process.argv.slice(2);
const Go = new Function(fs.readFileSync(execPath, 'utf8') + '; return Go;')();
Error.stackTraceLimit = 200;
const frames = (stack) => {
  const out = [];
  const re = /wasm-function\[(\d+)\]:0x([0-9a-f]+)/g;
  let m;
  while ((m = re.exec(stack)) !== null) out.push([Number(m[1]), parseInt(m[2], 16)]);
  return out;
};
const out = { probes: [], exit: null };
global.probe = (goFrames) => { out.probes.push({ go: goFrames, wasm: frames(new Error().stack) }); };
global.done = () => {};
const go = new Go();
const exit = go.importObject.gojs['runtime.wasmExit'];
go.importObject.gojs['runtime.wasmExit'] = (sp) => { out.exit = frames(new Error().stack); return exit(sp); };
process.on('exit', () => { process.stdout.write('WASMSYM ' + JSON.stringify(out) + '\n'); });
WebAssembly.instantiate(fs.readFileSync(wasmPath), go.importObject)
  .then((r) => go.run(r.instance))
  .then(() => process.exit(go.exitCode || 0));
`

// goldenSrc is the program whose stacks are checked. It reaches its probe
// through a direct call, a recursive call, an interface method call and a
// closure call, so the mapping sees every kind of resumed call.
const goldenSrc = `package main

import (
	"runtime"
	"strconv"
	"strings"
	"syscall/js"
)

type shape interface{ area(probe func()) int }

type sq struct{ n int }

func (s sq) area(probe func()) int {
	probe()
	return s.n * s.n
}

//go:noinline
func emit() {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(1, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		f, more := frames.Next()
		b.WriteString(f.Function + "|" + f.File + "|" + strconv.Itoa(f.Line) + "\n")
		if !more {
			break
		}
	}
	js.Global().Call("probe", b.String())
}

func deep(n int) {
	if n == 0 {
		emit()
		return
	}
	deep(n - 1)
}

func main() {
	var s shape = sq{2}
	s.area(func() { deep(3) })
	js.Global().Call("done")
}
`

// panicSrc panics three calls deep. Its traceback is printed to stderr, and
// the stack at the exit call holds the same frames.
const panicSrc = `package main

func boom(n int) {
	if n == 0 {
		panic("boom")
	}
	boom(n - 1)
}

func main() {
	boom(2)
}
`

// goldenToolchains lists the Go releases the golden tests build with: the
// go.mod floor and the current release. FW_WASMSYM_ALL adds the others.
func goldenToolchains() []string {
	tc := []string{"go1.25.5", "go1.27.5"}
	if os.Getenv("FW_WASMSYM_ALL") != "" {
		tc = append(tc, "go1.26.0")
	}
	return tc
}

// requireTool returns the path of a tool or skips the test without it.
func requireTool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not on PATH: %v", name, err)
	}
	return p
}

// goToolchainEnv runs the go command of toolchain tc (GOTOOLCHAIN makes the
// go command fetch that release when it is not cached).
func goToolchainEnv(tc string) []string {
	return append(os.Environ(), "GOTOOLCHAIN="+tc, "GOOS=js", "GOARCH=wasm")
}

// buildGo builds src as a js/wasm module with the toolchain tc and returns
// the module and the path of the toolchain's wasm_exec.js.
func buildGo(t *testing.T, goBin, tc, src string, ldflags string) ([]byte, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/golden\n\ngo 1.25.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "app.wasm")
	args := []string{"build", "-o", out}
	if ldflags != "" {
		args = append(args, "-ldflags="+ldflags)
	}
	args = append(args, ".")
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = goToolchainEnv(tc)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build with %s: %v\n%s", tc, err, msg)
	}
	root := exec.Command(goBin, "env", "GOROOT")
	root.Env = goToolchainEnv(tc)
	rootOut, err := root.Output()
	if err != nil {
		t.Fatalf("go env GOROOT with %s: %v", tc, err)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return wasm, filepath.Join(strings.TrimSpace(string(rootOut)), "lib", "wasm", "wasm_exec.js")
}

// runNode runs the module under Node with the harness and returns what the
// harness printed, and the stderr of the run.
func runNode(t *testing.T, node, execPath string, wasm []byte) (harnessOut, string) {
	t.Helper()
	dir := t.TempDir()
	h := filepath.Join(dir, "harness.js")
	w := filepath.Join(dir, "app.wasm")
	if err := os.WriteFile(h, []byte(harnessJS), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w, wasm, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, h, execPath, w)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// The program exits with a non-zero status when it panics; the output is
	// what matters, so the exit error is not a failure.
	_ = cmd.Run()
	var out harnessOut
	var text strings.Builder
	sc := bufio.NewScanner(&stdout)
	found := false
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "WASMSYM "); ok {
			if err := json.Unmarshal([]byte(rest), &out); err != nil {
				t.Fatalf("harness output: %v", err)
			}
			found = true
			continue
		}
		text.WriteString(sc.Text() + "\n")
	}
	if !found {
		t.Fatalf("the harness printed no result; stdout %q stderr %q", stdout.String(), stderr.String())
	}
	// The browser build of wasm_exec.js writes both file descriptors through
	// console.log, so the Go traceback arrives on stdout.
	return out, text.String() + stderr.String()
}

// harnessOut is the JSON the harness prints.
type harnessOut struct {
	Probes []struct {
		Go   string      `json:"go"`
		Wasm [][2]uint32 `json:"wasm"`
	} `json:"probes"`
	Exit [][2]uint32 `json:"exit"`
}

// goFrame is one frame as the Go runtime reports it.
type goFrame struct {
	fn   string
	line int
}

// parseGoFrames parses the "function|file|line" lines that emit sends.
func parseGoFrames(t *testing.T, s string) []goFrame {
	t.Helper()
	var out []goFrame
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		parts := strings.Split(l, "|")
		if len(parts) != 3 {
			t.Fatalf("bad Go frame line %q", l)
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil {
			t.Fatalf("bad Go frame line %q: %v", l, err)
		}
		out = append(out, goFrame{fn: parts[0], line: n})
	}
	return out
}

// checkAgainstRuntime maps every wasm frame of the stack with Lookup and
// checks each main-package logical frame against the Go runtime's frames, in
// order. Inlined frames are logical frames in both, so they are checked too.
// It returns how many frames it checked.
func checkAgainstRuntime(t *testing.T, m *Module, wasmFrames [][2]uint32, runtimeFrames []goFrame) int {
	t.Helper()
	checked, next := 0, 0
	for _, wf := range wasmFrames {
		frames, err := m.Lookup(wf[0], wf[1])
		if err != nil {
			t.Fatalf("wasm-function[%d]:%#x: %v", wf[0], wf[1], err)
		}
		for _, f := range frames {
			t.Logf("wasm %d:%#x -> %s %s:%d exact=%v", wf[0], wf[1], f.Function, filepath.Base(f.File), f.Line, f.Exact)
			if !strings.HasPrefix(f.Function, "main.") || f.Function == "main.emit" {
				continue
			}
			if !frames[0].Exact {
				t.Errorf("%s at %#x is not an exact call site", f.Function, wf[1])
			}
			found := false
			for ; next < len(runtimeFrames); next++ {
				if runtimeFrames[next].fn == f.Function {
					found = true
					if runtimeFrames[next].line != f.Line {
						t.Errorf("%s: mapped line %d, runtime line %d", f.Function, f.Line, runtimeFrames[next].line)
					}
					next++
					break
				}
			}
			if !found {
				t.Errorf("%s from wasm-function[%d] has no Go runtime frame", f.Function, wf[0])
			}
			checked++
		}
	}
	return checked
}

// tracebackFrame matches the file:line line of a traceback frame. Inlined
// frames have no +0x offset.
var tracebackFrame = regexp.MustCompile(`^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?$`)

// tracebackFrames parses the goroutine traceback that Go prints on a panic:
// each function line is followed by a tab-indented file:line line.
func tracebackFrames(t *testing.T, stderr string) []goFrame {
	t.Helper()
	var out []goFrame
	var fn string
	for _, l := range strings.Split(stderr, "\n") {
		if m := tracebackFrame.FindStringSubmatch(l); m != nil {
			n, err := strconv.Atoi(m[2])
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, goFrame{fn: fn, line: n})
			continue
		}
		if strings.HasPrefix(l, "\t") || strings.HasPrefix(l, "goroutine") || l == "" {
			continue
		}
		if i := strings.Index(l, "("); i > 0 {
			fn = l[:i]
		}
	}
	return out
}

// TestGoldenMappingAcrossToolchains builds the golden program with each
// supported toolchain, in a dev build and a stripped (-s -w) build, runs it
// under Node and checks the mapping of every main-package frame against the
// Go runtime's own frames in the same stack.
func TestGoldenMappingAcrossToolchains(t *testing.T) {
	node := requireTool(t, "node")
	goBin := requireTool(t, "go")
	for _, tc := range goldenToolchains() {
		for _, variant := range []struct{ name, ldflags string }{{"dev", ""}, {"stripped", "-s -w"}} {
			t.Run(tc+"/"+variant.name, func(t *testing.T) {
				wasm, execPath := buildGo(t, goBin, tc, goldenSrc, variant.ldflags)
				m, err := Open(wasm)
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				if !strings.HasPrefix(m.Version(), tc) {
					t.Fatalf("module built with %s reports version %s", tc, m.Version())
				}
				out, stderr := runNode(t, node, execPath, wasm)
				if len(out.Probes) != 1 {
					t.Fatalf("got %d probes, want 1; stderr %s", len(out.Probes), stderr)
				}
				checked := checkAgainstRuntime(t, m, out.Probes[0].Wasm, parseGoFrames(t, out.Probes[0].Go))
				if checked < 6 {
					t.Fatalf("checked %d main frames, want at least 6 (deep x4, area, main.main)", checked)
				}
				t.Logf("%s %s: %d main frames checked against runtime.CallersFrames", tc, variant.name, checked)
			})
		}
	}
}

// TestGoldenPanicTraceAcrossToolchains checks the mapping against the
// traceback Go prints for a panic: the frames of the exiting goroutine are
// live in the exit call, and each main-package frame must carry the line the
// traceback prints.
func TestGoldenPanicTraceAcrossToolchains(t *testing.T) {
	node := requireTool(t, "node")
	goBin := requireTool(t, "go")
	for _, tc := range goldenToolchains() {
		t.Run(tc, func(t *testing.T) {
			wasm, execPath := buildGo(t, goBin, tc, panicSrc, "-s -w")
			m, err := Open(wasm)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			out, stderr := runNode(t, node, execPath, wasm)
			if !strings.Contains(stderr, "panic: boom") {
				t.Fatalf("no panic in stderr: %s", stderr)
			}
			want := tracebackFrames(t, stderr)
			var got []goFrame
			for _, wf := range out.Exit {
				frames, err := m.Lookup(wf[0], wf[1])
				if err != nil {
					t.Fatalf("wasm-function[%d]:%#x: %v", wf[0], wf[1], err)
				}
				for _, f := range frames {
					if strings.HasPrefix(f.Function, "main.") {
						got = append(got, goFrame{fn: f.Function, line: f.Line})
					}
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(filterMain(want)) {
				t.Errorf("mapped frames %v, traceback frames %v", got, filterMain(want))
			}
		})
	}
}

// filterMain keeps the main-package frames of a traceback.
func filterMain(fs []goFrame) []goFrame {
	var out []goFrame
	for _, f := range fs {
		if strings.HasPrefix(f.fn, "main.") {
			out = append(out, f)
		}
	}
	return out
}
