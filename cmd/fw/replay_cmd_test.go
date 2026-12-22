package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseReplayRunFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
		check   func(replayRunFlags) bool
	}{
		{"file only", []string{"a.fwreplay.json"}, false, func(f replayRunFlags) bool { return f.file == "a.fwreplay.json" && !f.testkit }},
		{"testkit with factory and imports", []string{"a.json", "--testkit", "--app-factory", "x.New()", "--import=example.com/x", "--import", "y"},
			false, func(f replayRunFlags) bool {
				return f.testkit && f.appFactory == "x.New()" && len(f.imports) == 2 && f.imports[0] == "example.com/x"
			}},
		{"session and stop", []string{"a.json", "--session", "s1", "--stop-at=3"}, false, func(f replayRunFlags) bool {
			return f.session == "s1" && f.stopAt == 3
		}},
		{"stamp with html", []string{"a.json", "--stamp", "out.json", "--with-html"}, false, func(f replayRunFlags) bool {
			return f.stamp == "out.json" && f.withHTML
		}},
		{"no file", []string{"--testkit"}, true, nil},
		{"unknown flag", []string{"a.json", "--nope"}, true, nil},
		{"missing value", []string{"a.json", "--session"}, true, nil},
		{"bad stop", []string{"a.json", "--stop-at", "0"}, true, nil},
		{"testkit and session", []string{"a.json", "--testkit", "--session", "s"}, true, nil},
		{"two files", []string{"a.json", "b.json"}, true, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fl, msg := parseReplayRunFlags(tc.args)
			if (msg != "") != tc.wantErr {
				t.Fatalf("message %q, want error=%v", msg, tc.wantErr)
			}
			if tc.check != nil && !tc.check(fl) {
				t.Fatalf("flags %+v", fl)
			}
		})
	}
}

// runReplayCLI runs `fw --json replay run ...` in the framework checkout, where
// the testkit target can compile its generated runner.
func runReplayCLI(t *testing.T, wd string, args ...string) (int, map[string]any, string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(wd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	var stdout, stderr bytes.Buffer
	code := runWithIO(context.Background(), append([]string{"--json", "replay"}, args...), strings.NewReader(""), &stdout, &stderr)
	var env map[string]any
	if stdout.Len() > 0 {
		if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
			t.Fatalf("stdout is not a JSON envelope: %v\n%s", err, stdout.String())
		}
	}
	return code, env, stderr.String()
}

// TestReplayRunCLIExitCodesAndStamp drives `fw replay run` on the testkit target.
// A stamped run writes the session, a clean replay exits 0, and a broken handler
// exits 1 with a FW-REPLAY-DIVERGED diagnostic that names the step.
func TestReplayRunCLIExitCodesAndStamp(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the framework test runner")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "internal", "replayfixture", "replayfixture.go")); err != nil {
		t.Skip("the framework checkout is not here")
	}
	dir := filepath.Join(root, ".fw", "replay-cli-test")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	session := `{"formatVersion":1,"initialURL":"/","steps":[{"seq":1,"offsetMs":0,"kind":"click","selector":"testid:inc"}]}`
	if err := os.WriteFile(filepath.Join(dir, "counter.fwreplay.json"), []byte(session), 0o600); err != nil {
		t.Fatal(err)
	}
	rel := filepath.ToSlash(filepath.Join(".fw", "replay-cli-test", "counter.fwreplay.json"))
	fixture := "github.com/monstercameron/GoWebFrameWerks/internal/replayfixture"

	code, env, stderr := runReplayCLI(t, root, "run", rel, "--app-factory", "replayfixture.Counter()", "--import", fixture,
		"--stamp", ".fw/replay-cli-test/stamped.fwreplay.json", "--with-html")
	if code != exitOK || env["ok"] != true {
		t.Fatalf("clean stamp run: exit %d, env %v, stderr %s", code, env, stderr)
	}
	stampedRaw, err := os.ReadFile(filepath.Join(dir, "stamped.fwreplay.json"))
	if err != nil || !strings.Contains(string(stampedRaw), "fnv1a64:") {
		t.Fatalf("stamped file: %v %s", err, stampedRaw)
	}

	stamped := ".fw/replay-cli-test/stamped.fwreplay.json"
	code, env, _ = runReplayCLI(t, root, "run", stamped, "--app-factory", "replayfixture.Counter()", "--import", fixture)
	if code != exitOK {
		t.Fatalf("matching replay exit %d, want 0: %v", code, env)
	}

	code, env, _ = runReplayCLI(t, root, "run", stamped, "--app-factory", "replayfixture.BrokenCounter()", "--import", fixture)
	if code != exitFailure {
		t.Fatalf("broken replay exit %d, want %d", code, exitFailure)
	}
	diags, _ := env["diagnostics"].([]any)
	found := false
	for _, d := range diags {
		m, _ := d.(map[string]any)
		if m["code"] == "FW-REPLAY-DIVERGED" && strings.Contains(m["message"].(string), "step 1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no FW-REPLAY-DIVERGED naming step 1 in %v", env)
	}
}
