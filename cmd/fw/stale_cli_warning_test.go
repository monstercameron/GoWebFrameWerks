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

// staleProject writes a project whose go.mod requires a far newer framework.
func staleProject(t *testing.T, require string) {
	t.Helper()
	dir := t.TempDir()
	mod := "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks " + require + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

func TestStaleCLIWarningOnCommands(t *testing.T) {
	for _, cmd := range []string{"vet", "check"} {
		t.Run(cmd+" text", func(t *testing.T) {
			staleProject(t, "v99.0.0")
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{cmd}, &stdout, &stderr)
			if n := strings.Count(stderr.String(), "go install github.com/monstercameron/GoWebFrameWerks/cmd/fw@v99.0.0"); n != 1 {
				t.Fatalf("code %d: stderr has %d warnings, want 1: %q", code, n, stderr.String())
			}
		})
		t.Run(cmd+" json", func(t *testing.T) {
			staleProject(t, "v99.0.0")
			var stdout, stderr bytes.Buffer
			run(context.Background(), []string{"--json", cmd}, &stdout, &stderr)
			var env struct {
				Warnings []string `json:"warnings"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
			}
			if len(env.Warnings) == 0 || !strings.Contains(env.Warnings[0], "fw@v99.0.0") {
				t.Fatalf("warnings = %q, want the stale warning first", env.Warnings)
			}
			if strings.Contains(stderr.String(), "fw@v99.0.0") {
				t.Fatalf("stderr %q repeats the warning in --json mode", stderr.String())
			}
		})
	}
}

func TestStaleCLIWarningSilent(t *testing.T) {
	tests := []struct {
		name    string
		require string
		env     string
	}{
		{"older project", "v1.0.0", ""},
		{"patch only", "v1.13.99", ""},
		{"suppressed by env", "v99.0.0", "1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			staleProject(t, tc.require)
			t.Setenv("FW_SKIP_VERSION_CHECK", tc.env)
			var stdout, stderr bytes.Buffer
			run(context.Background(), []string{"vet"}, &stdout, &stderr)
			if strings.Contains(stderr.String(), "go install") {
				t.Fatalf("stderr %q has a staleness warning", stderr.String())
			}
		})
	}
}

func TestStaleCLIWarningKeepsExitCode(t *testing.T) {
	staleProject(t, "v1.0.0")
	var a, b bytes.Buffer
	want := run(context.Background(), []string{"vet"}, &a, &b)
	staleProject(t, "v99.0.0")
	a.Reset()
	b.Reset()
	if got := run(context.Background(), []string{"vet"}, &a, &b); got != want {
		t.Fatalf("exit code got %d, want %d", got, want)
	}
}
