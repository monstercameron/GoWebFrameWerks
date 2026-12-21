package delve_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

func TestPrepareTestTarget(t *testing.T) {
	tests := []struct {
		name     string
		target   delve.Target
		wantCode string
		wantSub  []string
		wantArgs []string
	}{
		{name: "package and test", target: delve.Target{Test: &delve.TestTarget{Pkg: "./internal/cart", Run: "^TestAdd$"}},
			wantSub: []string{"test", "./internal/cart"}, wantArgs: []string{"-test.run=^TestAdd$"}},
		{name: "package only", target: delve.Target{Test: &delve.TestTarget{Pkg: "."}}, wantSub: []string{"test", "."}},
		{name: "import path", target: delve.Target{Test: &delve.TestTarget{Pkg: "example.com/m/cart"}}, wantSub: []string{"test", "example.com/m/cart"}},
		{name: "no target", target: delve.Target{}, wantCode: delve.CodeTarget},
		{name: "both targets", target: delve.Target{Test: &delve.TestTarget{Pkg: "."}, Replay: &delve.ReplayTarget{File: "x"}}, wantCode: delve.CodeTarget},
		{name: "no package", target: delve.Target{Test: &delve.TestTarget{Run: "TestA"}}, wantCode: delve.CodeTarget},
		{name: "flag as package", target: delve.Target{Test: &delve.TestTarget{Pkg: "-gcflags=-N"}}, wantCode: delve.CodeTarget},
		{name: "pattern package", target: delve.Target{Test: &delve.TestTarget{Pkg: "./..."}}, wantCode: delve.CodeTarget},
		{name: "newline in package", target: delve.Target{Test: &delve.TestTarget{Pkg: "./a\n--headless"}}, wantCode: delve.CodeTarget},
		{name: "newline in run", target: delve.Target{Test: &delve.TestTarget{Pkg: ".", Run: "A\nB"}}, wantCode: delve.CodeTarget},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := tc.target.Prepare(t.TempDir(), nil, false)
			if tc.wantCode != "" {
				if codeOf(err) != tc.wantCode {
					t.Fatalf("Prepare = %v, want %s", err, tc.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			if strings.Join(plan.Subcommand, " ") != strings.Join(tc.wantSub, " ") || strings.Join(plan.ProgramArgs, " ") != strings.Join(tc.wantArgs, " ") {
				t.Errorf("plan = %v -- %v, want %v -- %v", plan.Subcommand, plan.ProgramArgs, tc.wantSub, tc.wantArgs)
			}
		})
	}
}

// stubRenderer records its options and emits a recognizable file.
func stubRenderer(got *delve.ReplayOptions) delve.ReplayRenderer {
	return func(raw []byte, o delve.ReplayOptions) (string, error) {
		*got = o
		if !strings.Contains(string(raw), "initialURL") {
			return "", errors.New("not a replay")
		}
		return "package " + o.PackageName + "\n\nfunc " + o.TestName + "() { " + o.AppFactory + " }\n", nil
	}
}

func writeReplay(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bug.fwreplay.json")
	if err := os.WriteFile(p, []byte(`{"formatVersion":1,"initialURL":"/"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrepareReplayInFreshPackage(t *testing.T) {
	project := t.TempDir()
	var got delve.ReplayOptions
	target := delve.Target{Replay: &delve.ReplayTarget{File: writeReplay(t), AppFactory: "myapp.New()", Imports: []string{"example.com/m/myapp"}}}
	plan, err := target.Prepare(project, stubRenderer(&got), false)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got.PackageName != "replay" || got.AppFactory != "myapp.New()" || len(got.Imports) != 1 || !strings.HasPrefix(got.TestName, "TestFWDebugReplay") {
		t.Errorf("renderer options = %+v, want package replay, the factory, one import and a TestFWDebugReplay name", got)
	}
	if !strings.HasPrefix(plan.Pkg, ".fw/debug/replay-") || plan.Subcommand[1] != "./"+plan.Pkg {
		t.Errorf("plan package = %q (dlv %v), want a fresh package under .fw/debug", plan.Pkg, plan.Subcommand)
	}
	if want := "-test.run=^" + got.TestName + "$"; len(plan.ProgramArgs) != 1 || plan.ProgramArgs[0] != want {
		t.Errorf("program args = %v, want %q", plan.ProgramArgs, want)
	}
	src, err := os.ReadFile(plan.Generated)
	if err != nil || !strings.Contains(string(src), "package replay") {
		t.Fatalf("generated file = %q, %v; want package replay source", src, err)
	}
	for _, fn := range plan.Cleanup {
		fn()
	}
	if _, err := os.Stat(filepath.Join(project, ".fw")); !os.IsNotExist(err) {
		t.Errorf("cleanup left %s behind (stat err %v)", filepath.Join(project, ".fw"), err)
	}
}

func TestPrepareReplayKeepsFilesForLaunchJSON(t *testing.T) {
	project := t.TempDir()
	var got delve.ReplayOptions
	plan, err := delve.Target{Replay: &delve.ReplayTarget{File: writeReplay(t), AppFactory: "newApp()"}}.Prepare(project, stubRenderer(&got), true)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if len(plan.Cleanup) != 0 {
		t.Errorf("a kept plan has %d cleanups, want 0", len(plan.Cleanup))
	}
	if _, err := os.Stat(plan.Generated); err != nil {
		t.Errorf("kept file is gone: %v", err)
	}
}

func TestPrepareReplayInExistingPackage(t *testing.T) {
	project := t.TempDir()
	pkgDir := filepath.Join(project, "cmd", "site")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got delve.ReplayOptions
	plan, err := delve.Target{Replay: &delve.ReplayTarget{File: writeReplay(t), AppFactory: "newApp()", Pkg: "cmd/site"}}.Prepare(project, stubRenderer(&got), false)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got.PackageName != "main" {
		t.Errorf("package = %q, want main (the package under test)", got.PackageName)
	}
	if plan.Subcommand[1] != "./cmd/site" || filepath.Dir(plan.Generated) != pkgDir {
		t.Errorf("plan = %v generated %s, want the file inside cmd/site", plan.Subcommand, plan.Generated)
	}
	for _, fn := range plan.Cleanup {
		fn()
	}
	if _, err := os.Stat(plan.Generated); !os.IsNotExist(err) {
		t.Errorf("cleanup left the generated file (stat err %v)", err)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "main.go")); err != nil {
		t.Errorf("cleanup removed the package's own file: %v", err)
	}
}

func TestPrepareReplayRejects(t *testing.T) {
	var got delve.ReplayOptions
	good := writeReplay(t)
	tests := []struct {
		name   string
		target delve.ReplayTarget
		render delve.ReplayRenderer
	}{
		{name: "no file", target: delve.ReplayTarget{AppFactory: "a()"}},
		{name: "no app factory", target: delve.ReplayTarget{File: good}},
		{name: "multi-line factory", target: delve.ReplayTarget{File: good, AppFactory: "a()\nb()"}},
		{name: "missing file", target: delve.ReplayTarget{File: filepath.Join(t.TempDir(), "nope.fwreplay.json"), AppFactory: "a()"}},
		{name: "quote in import", target: delve.ReplayTarget{File: good, AppFactory: "a()", Imports: []string{`x"; import "os`}}},
		{name: "package outside project", target: delve.ReplayTarget{File: good, AppFactory: "a()", Pkg: "../elsewhere"}},
		{name: "absolute package", target: delve.ReplayTarget{File: good, AppFactory: "a()", Pkg: filepath.Join(t.TempDir(), "x")}},
		{name: "renderer failure", target: delve.ReplayTarget{File: good, AppFactory: "a()"}, render: func([]byte, delve.ReplayOptions) (string, error) { return "", errors.New("boom") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			render := tc.render
			if render == nil {
				render = stubRenderer(&got)
			}
			_, err := delve.Target{Replay: &tc.target}.Prepare(project, render, false)
			if codeOf(err) != delve.CodeTarget {
				t.Fatalf("Prepare = %v, want %s", err, delve.CodeTarget)
			}
			if entries, _ := os.ReadDir(project); len(entries) != 0 {
				t.Errorf("a refused target left %d entries in the project", len(entries))
			}
		})
	}
	if _, err := (delve.Target{Replay: &delve.ReplayTarget{File: good, AppFactory: "a()"}}).Prepare(t.TempDir(), nil, false); codeOf(err) != delve.CodeTarget {
		t.Errorf("Prepare without a renderer = %v, want %s", err, delve.CodeTarget)
	}
}

func TestLaunchConfig(t *testing.T) {
	plan, err := delve.Target{Test: &delve.TestTarget{Pkg: "./internal/cart", Run: "^TestAdd$"}}.Prepare(t.TempDir(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg := delve.LaunchConfig(plan)
	b, _ := json.Marshal(cfg)
	for _, want := range []string{`"mode":"test"`, `"type":"go"`, `"request":"launch"`, `"program":"${workspaceFolder}/internal/cart"`, `"-test.run=^TestAdd$"`, `"name":"fw debug: test ./internal/cart -run ^TestAdd$"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config %s lacks %s", b, want)
		}
	}
	root, _ := delve.Target{Test: &delve.TestTarget{Pkg: "."}}.Prepare(t.TempDir(), nil, false)
	if got := delve.LaunchConfig(root)["program"]; got != "${workspaceFolder}" {
		t.Errorf("program for the root package = %v, want ${workspaceFolder}", got)
	}
}

func TestMergeLaunchJSON(t *testing.T) {
	cfg := map[string]any{"name": "fw debug: test ./a", "type": "go", "request": "launch", "mode": "test", "program": "${workspaceFolder}/a"}

	t.Run("new file", func(t *testing.T) {
		out, err := delve.MergeLaunchJSON(nil, cfg)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Version        string           `json:"version"`
			Configurations []map[string]any `json:"configurations"`
		}
		if err := json.Unmarshal(out, &doc); err != nil || doc.Version != "0.2.0" || len(doc.Configurations) != 1 || doc.Configurations[0]["name"] != cfg["name"] {
			t.Fatalf("new launch.json = %s (%v), want version 0.2.0 and one configuration", out, err)
		}
	})

	existing := `{
	"version": "0.2.0",
	"x-keep": {"a": [1, 2]},
	"configurations": [
		{"name": "Launch app", "type": "go", "request": "launch", "mode": "debug", "program": "${workspaceFolder}", "z": 1,},
		{"name": "fw debug: test ./a", "program": "stale"},
	],
}`
	t.Run("keeps other entries and replaces its own", func(t *testing.T) {
		out, err := delve.MergeLaunchJSON([]byte(existing), cfg)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Keep           map[string]any   `json:"x-keep"`
			Configurations []map[string]any `json:"configurations"`
		}
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("merged file is not JSON: %v\n%s", err, out)
		}
		if len(doc.Configurations) != 2 || doc.Configurations[0]["name"] != "Launch app" || doc.Configurations[0]["z"] != float64(1) {
			t.Errorf("configurations = %+v, want the original first untouched", doc.Configurations)
		}
		if doc.Configurations[1]["program"] != "${workspaceFolder}/a" {
			t.Errorf("own entry = %+v, want it replaced, not duplicated", doc.Configurations[1])
		}
		if doc.Keep == nil {
			t.Error("unknown top-level key x-keep was dropped")
		}
	})

	t.Run("appends a new name", func(t *testing.T) {
		other := map[string]any{"name": "fw debug: test ./b", "type": "go"}
		out, err := delve.MergeLaunchJSON([]byte(existing), other)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(out), `"name"`); n != 3 {
			t.Errorf("merged file has %d configurations, want 3:\n%s", n, out)
		}
	})

	t.Run("is idempotent", func(t *testing.T) {
		once, err := delve.MergeLaunchJSON([]byte(existing), cfg)
		if err != nil {
			t.Fatal(err)
		}
		twice, err := delve.MergeLaunchJSON(once, cfg)
		if err != nil || string(once) != string(twice) {
			t.Errorf("second merge changed the file or failed (%v):\n%s\nvs\n%s", err, once, twice)
		}
	})

	t.Run("refuses to drop comments", func(t *testing.T) {
		for _, src := range []string{
			"{\n\t// my launcher\n\t\"configurations\": []\n}",
			"{\"configurations\": [] /* keep me */}",
		} {
			_, err := delve.MergeLaunchJSON([]byte(src), cfg)
			if codeOf(err) != delve.CodeVSCode || !strings.Contains(err.Error(), cfg["name"].(string)) {
				t.Errorf("MergeLaunchJSON(%q) = %v, want %s with the snippet to add by hand", src, err, delve.CodeVSCode)
			}
		}
	})

	t.Run("a comment-looking string is not a comment", func(t *testing.T) {
		src := `{"configurations": [{"name": "x", "program": "http://example.com/a//b"}]}`
		out, err := delve.MergeLaunchJSON([]byte(src), cfg)
		if err != nil || !strings.Contains(string(out), "http://example.com/a//b") {
			t.Fatalf("merge = %v\n%s; want the URL kept", err, out)
		}
	})

	t.Run("rejects malformed files", func(t *testing.T) {
		for _, src := range []string{"[]", `{"configurations": {}}`, "{", `{"a":1} trailing`} {
			if _, err := delve.MergeLaunchJSON([]byte(src), cfg); codeOf(err) != delve.CodeVSCode {
				t.Errorf("MergeLaunchJSON(%q) = %v, want %s", src, err, delve.CodeVSCode)
			}
		}
	})
}
