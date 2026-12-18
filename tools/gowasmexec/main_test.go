//go:build !js || !wasm

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain doubles as a stub "node" binary when GOWASMEXEC_STUB=1 so unit tests
// can verify verbatim argument forwarding and exit code propagation without Node.
func TestMain(m *testing.M) {
	if os.Getenv("GOWASMEXEC_STUB") == "1" {
		for _, arg := range os.Args[1:] {
			os.Stdout.WriteString("ARG[" + arg + "]\n")
		}
		if os.Getenv("GOWASMEXEC_EXIT") == "7" {
			os.Exit(7)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRunWasmExecForwardsArgsVerbatim(t *testing.T) {
	t.Setenv("GOWASMEXEC_STUB", "1")
	t.Setenv("GOWASMEXEC_EXIT", "7")

	var out, errBuf bytes.Buffer
	args := []string{"x.wasm", "-test.run=^TestFoo$", "-test.bench=A|B", "-test.v=true", "a b", `c"d`}
	code := runWasmExec(os.Args[0], "script.js", args, strings.NewReader(""), &out, &errBuf)
	if code != 7 {
		t.Fatalf("exit code: got %d, want 7 (stderr: %s)", code, errBuf.String())
	}

	want := "ARG[script.js]\n"
	for _, arg := range args {
		want += "ARG[" + arg + "]\n"
	}
	if out.String() != want {
		t.Fatalf("forwarded args:\n got %q\nwant %q", out.String(), want)
	}
}

func TestRunWasmExecStartFailure(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := runWasmExec("definitely-not-a-binary-xyz", "s.js", nil, strings.NewReader(""), &out, &errBuf)
	if code != 1 {
		t.Fatalf("exit code: got %d, want 1", code)
	}
}

func TestPruneEnv(t *testing.T) {
	nodePath := filepath.Join(t.TempDir(), "node")
	huge := strings.Repeat("x", 10*1024)

	cases := []struct {
		name        string
		environ     []string
		wantContain []string
		wantDrop    []string
	}{
		{
			name: "preserves essential vars and drops huge var",
			environ: []string{
				"HOME=/home/dev",
				"SystemRoot=C:\\Windows",
				"TEMP=C:\\Temp",
				"TMP=C:\\Temp",
				"USERPROFILE=C:\\Users\\dev",
				"FW_MODE=test",
				"GOROOT=C:\\Go",
				"GOPATH=C:\\gopath",
				"PATH=C:\\Windows\\System32",
				"LARGE_INHERITED=" + huge,
			},
			wantContain: []string{
				"HOME=/home/dev",
				"SystemRoot=C:\\Windows",
				"TEMP=C:\\Temp",
				"TMP=C:\\Temp",
				"USERPROFILE=C:\\Users\\dev",
				"FW_MODE=test",
				"GOROOT=C:\\Go",
				"GOPATH=C:\\gopath",
			},
			wantDrop: []string{
				"LARGE_INHERITED=",
			},
		},
		{
			name: "falls back to minimal PATH when PATH is oversized",
			environ: []string{
				"SystemRoot=C:\\Windows",
				"PATH=" + huge,
			},
			wantContain: []string{
				"SystemRoot=C:\\Windows",
				"PATH=" + filepath.Dir(nodePath),
			},
			wantDrop: []string{
				huge,
			},
		},
		{
			name: "caps total environment size at 8 KiB",
			environ: func() []string {
				env := []string{"HOME=/home/dev", "PATH=C:\\bin"}
				for i := range 30 {
					env = append(env, "EXTRA_"+string(rune('A'+i))+"="+strings.Repeat("v", 500))
				}
				return env
			}(),
			wantContain: []string{
				"HOME=/home/dev",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pruneEnv(nodePath, tc.environ, maxEnvBytes)
			total := 0
			for _, entry := range got {
				total += len(entry) + 1
			}
			if total > maxEnvBytes {
				t.Fatalf("total env bytes: got %d, want <= %d", total, maxEnvBytes)
			}
			joined := strings.Join(got, "\x00")
			for _, want := range tc.wantContain {
				if !strings.Contains(joined, want) {
					t.Errorf("pruned env missing %q", want)
				}
			}
			for _, drop := range tc.wantDrop {
				if strings.Contains(joined, drop) {
					t.Errorf("pruned env unexpectedly kept %q", drop)
				}
			}
		})
	}
}

func TestFindWasmExecJS(t *testing.T) {
	writeDummy := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte("// stub\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	t.Run("prefers lib/wasm on Go 1.24+", func(t *testing.T) {
		root := t.TempDir()
		libJS := filepath.Join(root, "lib", "wasm", "wasm_exec.js")
		libNode := filepath.Join(root, "lib", "wasm", "wasm_exec_node.js")
		miscJS := filepath.Join(root, "misc", "wasm", "wasm_exec.js")
		writeDummy(t, libJS)
		writeDummy(t, libNode)
		writeDummy(t, miscJS)

		gotJS, err := findWasmExecJS(root)
		if err != nil {
			t.Fatalf("findWasmExecJS: got err %v, want nil", err)
		}
		if gotJS != libJS {
			t.Fatalf("findWasmExecJS: got %q, want %q", gotJS, libJS)
		}

		gotNode, err := findWasmExecNode(root)
		if err != nil {
			t.Fatalf("findWasmExecNode: got err %v, want nil", err)
		}
		if gotNode != libNode {
			t.Fatalf("findWasmExecNode: got %q, want %q", gotNode, libNode)
		}
	})

	t.Run("falls back to misc/wasm", func(t *testing.T) {
		root := t.TempDir()
		miscJS := filepath.Join(root, "misc", "wasm", "wasm_exec.js")
		miscNode := filepath.Join(root, "misc", "wasm", "wasm_exec_node.js")
		writeDummy(t, miscJS)
		writeDummy(t, miscNode)

		gotJS, err := findWasmExecJS(root)
		if err != nil {
			t.Fatalf("findWasmExecJS: got err %v, want nil", err)
		}
		if gotJS != miscJS {
			t.Fatalf("findWasmExecJS: got %q, want %q", gotJS, miscJS)
		}

		gotNode, err := findWasmExecNode(root)
		if err != nil {
			t.Fatalf("findWasmExecNode: got err %v, want nil", err)
		}
		if gotNode != miscNode {
			t.Fatalf("findWasmExecNode: got %q, want %q", gotNode, miscNode)
		}
	})

	t.Run("errors when missing", func(t *testing.T) {
		root := t.TempDir()
		if _, err := findWasmExecJS(root); err == nil {
			t.Fatal("findWasmExecJS: got nil, want error")
		}
	})
}

func TestEndToEndGoTestExecWasm(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not found in PATH")
	}

	tmpDir := t.TempDir()
	exeName := "gowasmexec"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	runnerBin := filepath.Join(tmpDir, exeName)

	buildCmd := exec.Command("go", "build", "-o", runnerBin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build gowasmexec: %v\n%s", err, out)
	}

	modDir := filepath.Join(tmpDir, "wasmtest")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatalf("mkdir modDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/wasmtest\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	smokeSrc := `package wasmtest

import (
	"runtime"
	"testing"
)

func TestSmokePass(t *testing.T) {
	if runtime.GOOS != "js" || runtime.GOARCH != "wasm" {
		t.Fatalf("platform: got %s/%s, want js/wasm", runtime.GOOS, runtime.GOARCH)
	}
}

func TestSmokeFail(t *testing.T) {
	t.Fatal("TestSmokeFail should have been filtered out by ^TestSmokePass$")
}
`
	if err := os.WriteFile(filepath.Join(modDir, "smoke_test.go"), []byte(smokeSrc), 0o644); err != nil {
		t.Fatalf("write smoke_test.go: %v", err)
	}

	cmd := exec.Command("go", "test", "-v", "-count=1", "-exec", runnerBin, "-run", "^TestSmokePass$", ".")
	cmd.Dir = modDir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test -exec gowasmexec failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "--- PASS: TestSmokePass") {
		t.Fatalf("expected TestSmokePass to run and pass, got:\n%s", out)
	}
	if strings.Contains(string(out), "TestSmokeFail") {
		t.Fatalf("expected TestSmokeFail to be filtered out, got:\n%s", out)
	}
}
