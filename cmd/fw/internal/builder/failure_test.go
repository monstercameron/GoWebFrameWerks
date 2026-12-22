package builder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

func TestFailureDiagnostics(t *testing.T) {
	compile := diag.Diagnostic{Code: "FW-BUILD-TYPE", Severity: "error", Message: "undefined: x"}
	warning := diag.Diagnostic{Code: "FW-W", Severity: "warning", Message: "slow"}
	empty := diag.Diagnostic{Code: "FW-BUILD-TYPE", Severity: "error"}
	full := errors.New("create outDir: no space left on device")
	cases := []struct {
		name  string
		diags []diag.Diagnostic
		err   error
		want  []string
	}{
		{"success", []diag.Diagnostic{warning}, nil, []string{"slow"}},
		{"compiler error stays alone", []diag.Diagnostic{compile}, full, []string{"undefined: x"}},
		{"no diagnostics", nil, full, []string{full.Error()}},
		{"only a warning", []diag.Diagnostic{warning}, full, []string{"slow", full.Error()}},
		{"empty message", []diag.Diagnostic{empty}, full, []string{full.Error()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, d := range FailureDiagnostics(tc.diags, tc.err) {
				got = append(got, d.Message)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("messages = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBuildWasmMissingTempDirSaysWhy covers issue #214: a build that fails
// because of the machine must carry the go command's own words.
func TestBuildWasmMissingTempDirSaysWhy(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":             "module tmpgone\n\ngo 1.25.0\n",
		"cmd/client/main.go": "package main\n\nfunc main() {}\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gone := filepath.Join(t.TempDir(), "gone")
	t.Setenv("GOTMPDIR", gone)
	res, err := BuildWasm(context.Background(), BuildOptions{ProjectDir: dir, OutDir: DevOutDir(dir), Config: config.Default(), Profile: ProfileDev})
	if err == nil {
		t.Fatal("BuildWasm succeeded without a temporary directory")
	}
	diags := FailureDiagnostics(res.Diagnostics, err)
	if len(diags) != 1 || !strings.Contains(diags[0].Message, "gone") || strings.Contains(diags[0].Message, `"Action"`) {
		t.Errorf("diagnostics = %+v, want one that names the missing directory in plain text", diags)
	}
}
