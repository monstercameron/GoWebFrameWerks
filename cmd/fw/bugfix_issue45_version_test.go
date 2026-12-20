package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// TestVersionCommandReportsCLIAndProject covers #45: fw version and
// fw --version print the CLI version, and the framework version a project
// requires when a go.mod is present.
func TestVersionCommandReportsCLIAndProject(t *testing.T) {
	for _, cmd := range []string{"version", "--version"} {
		t.Run(cmd, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"--json", cmd}, &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("code = %d, want %d; stderr=%s", code, exitOK, stderr.String())
			}
			var env struct {
				Data struct {
					CLI string `json:"cli"`
				} `json:"data"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
			}
			if env.Data.CLI != tools.FrameworkModuleVersion {
				t.Fatalf("cli got %q, want %q", env.Data.CLI, tools.FrameworkModuleVersion)
			}
		})
	}
}

// TestVersionCommandWarnsOnProjectMismatch checks that a project pinned to an
// older framework than the CLI gets a warning, not a failure.
func TestVersionCommandWarnsOnProjectMismatch(t *testing.T) {
	dir := t.TempDir()
	mod := "module example.com/app\n\ngo 1.25.0\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.0.0\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Cleanup(func() { _ = os.Chdir(wd) })

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"version"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("code = %d, want %d", code, exitOK)
	}
	if !strings.Contains(stdout.String(), "project framework v1.0.0") {
		t.Fatalf("stdout %q lacks the project version", stdout.String())
	}
	if !strings.Contains(stderr.String(), "warning") || !strings.Contains(stderr.String(), "v1.0.0") {
		t.Fatalf("stderr %q lacks a mismatch warning", stderr.String())
	}
}
