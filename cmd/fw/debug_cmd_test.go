package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

func TestParseDebugArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
		check   func(t *testing.T, a debugArgs)
	}{
		{name: "test with run and breakpoints", args: []string{"test", "./cart", "-run", "^TestAdd$", "--break", "cart/cart.go:19", "--break=cart/cart.go:20 if qty > 1"},
			check: func(t *testing.T, a debugArgs) {
				if a.target.Test == nil || a.target.Test.Pkg != "./cart" || a.target.Test.Run != "^TestAdd$" {
					t.Errorf("target = %+v, want ./cart -run ^TestAdd$", a.target.Test)
				}
				if len(a.breaks) != 2 || a.breaks[0].Line != 19 || a.breaks[1].Condition != "qty > 1" || a.breaks[1].File != "cart/cart.go" {
					t.Errorf("breaks = %+v, want two with the condition on the second", a.breaks)
				}
			}},
		{name: "flags may come first", args: []string{"test", "--vscode", "--dry-run", "./cart"},
			check: func(t *testing.T, a debugArgs) {
				if !a.vscode || !a.dryRun || a.target.Test.Pkg != "./cart" {
					t.Errorf("parsed = %+v", a)
				}
			}},
		{name: "replay", args: []string{"replay", "bug.fwreplay.json", "--app-factory", "newApp()", "--import", "example.com/m/x", "--pkg", "cmd/site"},
			check: func(t *testing.T, a debugArgs) {
				r := a.target.Replay
				if r == nil || !filepath.IsAbs(r.File) || r.AppFactory != "newApp()" || len(r.Imports) != 1 || r.Pkg != "cmd/site" {
					t.Errorf("replay target = %+v", r)
				}
			}},
		{name: "no args", wantErr: "usage"},
		{name: "unknown action", args: []string{"attach"}, wantErr: "unknown fw debug action"},
		{name: "no package", args: []string{"test"}, wantErr: "exactly one package"},
		{name: "two packages", args: []string{"test", "./a", "./b"}, wantErr: "exactly one package"},
		{name: "unknown flag", args: []string{"test", "./a", "--attach"}, wantErr: "unknown flag"},
		{name: "run without value", args: []string{"test", "./a", "-run"}, wantErr: "missing value for -run"},
		{name: "break without line", args: []string{"test", "./a", "--break", "cart.go"}, wantErr: "invalid --break"},
		{name: "break with a bad line", args: []string{"test", "./a", "--break", "cart.go:zero"}, wantErr: "invalid --break"},
		{name: "replay flag on test", args: []string{"test", "./a", "--app-factory", "x()"}, wantErr: "apply to fw debug replay only"},
		{name: "run on replay", args: []string{"replay", "a.fwreplay.json", "-run", "X"}, wantErr: "applies to fw debug test only"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, msg := parseDebugArgs(tc.args)
			if tc.wantErr != "" {
				if !strings.Contains(msg, tc.wantErr) {
					t.Fatalf("parseDebugArgs(%v) message = %q, want it to contain %q", tc.args, msg, tc.wantErr)
				}
				return
			}
			if msg != "" {
				t.Fatalf("parseDebugArgs(%v) = %q, want ok", tc.args, msg)
			}
			tc.check(t, got)
		})
	}
}

func TestDebugInitScript(t *testing.T) {
	got := debugInitScript([]delve.BreakpointSpec{{File: "cart/cart.go", Line: 19}, {File: "cart/cart.go", Line: 20, Condition: "qty > 1"}})
	want := "break cart/cart.go:19\nbreak cart/cart.go:20\ncondition 2 qty > 1\ncontinue\n"
	if got != want {
		t.Errorf("init script = %q, want %q", got, want)
	}
	if got := debugInitScript(nil); got != "" {
		t.Errorf("init script without breakpoints = %q, want empty", got)
	}
}

// fakeDlvFile writes a file FW_DLV can name; --dry-run only checks it exists.
func fakeDlvFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dlv")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

type debugEnvelope struct {
	OK          bool        `json:"ok"`
	ExitCode    int         `json:"exitCode"`
	Data        debugResult `json:"data"`
	Diagnostics []struct {
		Code string `json:"code"`
	} `json:"diagnostics"`
}

func runDebugCLI(t *testing.T, wd string, args ...string) (int, debugEnvelope, string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(wd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	var stdout, stderr bytes.Buffer
	code := runWithIO(context.Background(), append([]string{"--json", "debug"}, args...), strings.NewReader(""), &stdout, &stderr)
	var env debugEnvelope
	if stdout.Len() > 0 {
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("stdout is not a JSON envelope: %v\n%s", err, stdout.String())
		}
	}
	return code, env, stderr.String()
}

func TestDebugDryRunPrintsTheDlvCommand(t *testing.T) {
	t.Setenv("FW_DLV", fakeDlvFile(t))
	project := t.TempDir()
	code, env, _ := runDebugCLI(t, project, "test", "./cart", "-run", "^TestAdd$", "--break", "cart/cart.go:19", "--dry-run")
	if code != exitOK || !env.OK {
		t.Fatalf("exit = %d, envelope %+v, want ok", code, env)
	}
	cmd := strings.Join(env.Data.Command, " ")
	for _, want := range []string{"test ./cart", "--output=", "--init", "-- -test.run=^TestAdd$"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command %q lacks %q", cmd, want)
		}
	}
	if !strings.Contains(cmd, "--allow-non-terminal-interactive=true") {
		t.Errorf("command %q should allow scripted stdin when stdin is not a terminal", cmd)
	}
}

func TestDebugReportsMissingDlv(t *testing.T) {
	t.Setenv("FW_DLV", filepath.Join(t.TempDir(), "nope"))
	code, env, _ := runDebugCLI(t, t.TempDir(), "test", "./cart")
	if code != exitMissingDep || len(env.Diagnostics) != 1 || env.Diagnostics[0].Code != delve.CodeDlvMissing {
		t.Fatalf("exit = %d, diagnostics %+v, want exitMissingDep with %s", code, env.Diagnostics, delve.CodeDlvMissing)
	}
}

func TestDebugUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"attach"}, {"test"}, {"replay"}} {
		if code, env, _ := runDebugCLI(t, t.TempDir(), args...); code != exitUsageOrConfig {
			t.Errorf("fw debug %v exit = %d (%+v), want %d", args, code, env.Diagnostics, exitUsageOrConfig)
		}
	}
}

const debugReplayJSON = `{"formatVersion":1,"initialURL":"/","steps":[{"seq":1,"kind":"click","selector":"testid:inc"}]}`

func TestDebugReplayDryRunLeavesNothingBehind(t *testing.T) {
	t.Setenv("FW_DLV", fakeDlvFile(t))
	project := t.TempDir()
	file := filepath.Join(project, "bug.fwreplay.json")
	if err := os.WriteFile(file, []byte(debugReplayJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	code, env, _ := runDebugCLI(t, project, "replay", file, "--app-factory", "newApp()", "--dry-run")
	if code != exitOK {
		t.Fatalf("exit = %d, %+v", code, env)
	}
	if !strings.Contains(strings.Join(env.Data.Command, " "), "./.fw/debug/replay-") || env.Data.Generated == "" {
		t.Errorf("result = %+v, want a generated package under .fw/debug", env.Data)
	}
	if _, err := os.Stat(filepath.Join(project, ".fw")); !os.IsNotExist(err) {
		t.Errorf("the dry run left .fw behind (stat err %v)", err)
	}
	if code, env, _ := runDebugCLI(t, project, "replay", file, "--dry-run"); code != exitUsageOrConfig || env.Diagnostics[0].Code != delve.CodeTarget {
		t.Errorf("replay without --app-factory = exit %d %+v, want exitUsageOrConfig with %s", code, env.Diagnostics, delve.CodeTarget)
	}
}

func TestDebugVSCodeMergesWithoutClobbering(t *testing.T) {
	project := t.TempDir()
	vs := filepath.Join(project, ".vscode", "launch.json")
	if err := os.MkdirAll(filepath.Dir(vs), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `{"version":"0.2.0","configurations":[{"name":"Launch app","type":"go","request":"launch","mode":"debug","program":"${workspaceFolder}"}]}`
	if err := os.WriteFile(vs, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	code, env, _ := runDebugCLI(t, project, "test", "./cart", "-run", "^TestAdd$", "--vscode")
	if code != exitOK || env.Data.LaunchJSON == "" {
		t.Fatalf("exit = %d, %+v, want launch.json written", code, env)
	}
	read := func() (names []string) {
		raw, err := os.ReadFile(vs)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Configurations []struct {
				Name string `json:"name"`
				Mode string `json:"mode"`
				Prog string `json:"program"`
			} `json:"configurations"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("launch.json is not JSON: %v\n%s", err, raw)
		}
		for _, c := range doc.Configurations {
			names = append(names, c.Name+"|"+c.Mode+"|"+c.Prog)
		}
		return names
	}
	want := []string{"Launch app|debug|${workspaceFolder}", "fw debug: test ./cart -run ^TestAdd$|test|${workspaceFolder}/cart"}
	if got := read(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("configurations = %v, want %v", got, want)
	}
	if code, _, _ := runDebugCLI(t, project, "test", "./cart", "-run", "^TestAdd$", "--vscode"); code != exitOK {
		t.Fatalf("second --vscode exit = %d", code)
	}
	if got := read(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("after a rerun configurations = %v, want the same %v (no duplicates)", got, want)
	}

	// A launch.json with comments is refused and left untouched.
	commented := "{\n\t// my launcher\n\t\"configurations\": []\n}\n"
	if err := os.WriteFile(vs, []byte(commented), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, env, _ := runDebugCLI(t, project, "test", "./other", "--vscode"); code != exitUsageOrConfig || env.Diagnostics[0].Code != delve.CodeVSCode {
		t.Fatalf("commented launch.json: exit %d %+v, want exitUsageOrConfig with %s", code, env.Diagnostics, delve.CodeVSCode)
	}
	if raw, _ := os.ReadFile(vs); string(raw) != commented {
		t.Errorf("a refused merge changed launch.json to %q", raw)
	}
}

func TestDebugVSCodeReplayKeepsOneGeneratedPackage(t *testing.T) {
	project := t.TempDir()
	file := filepath.Join(project, "bug.fwreplay.json")
	if err := os.WriteFile(file, []byte(debugReplayJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if code, env, _ := runDebugCLI(t, project, "replay", file, "--app-factory", "newApp()", "--vscode"); code != exitOK {
			t.Fatalf("run %d exit = %d %+v", i, code, env)
		}
	}
	entries, err := os.ReadDir(filepath.Join(project, ".fw", "debug"))
	if err != nil || len(entries) != 1 {
		t.Fatalf(".fw/debug = %v, %v; want exactly one stable generated package", entries, err)
	}
	raw, err := os.ReadFile(filepath.Join(project, ".vscode", "launch.json"))
	if err != nil || strings.Count(string(raw), `"name"`) != 1 || !strings.Contains(string(raw), `.fw/debug/replay-`) {
		t.Errorf("launch.json = %s (%v), want one configuration pointing at the generated package", raw, err)
	}
}
