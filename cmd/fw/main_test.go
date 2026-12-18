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

func TestCLIUsageAndJSONEnvelope(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "unknowncmd"}, &stdout, &stderr)
	if code != exitUsageOrConfig {
		t.Fatalf("code = %d, want %d", code, exitUsageOrConfig)
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON envelope on stdout: %v\nraw=%s", err, stdout.String())
	}
	if env.OK || env.ExitCode != exitUsageOrConfig || env.SchemaVersion != 1 {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestCLIDoctorJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "doctor"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("doctor exit code = %d, want 0; stderr=%s", code, stderr.String())
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON envelope: %v", err)
	}
	if !env.OK || env.Command != "doctor" {
		t.Fatalf("unexpected doctor envelope: %+v", env)
	}
}

func TestCLIDoctorFixAndUnknownFlag(t *testing.T) {
	dir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// Unknown flag must return exitUsageOrConfig (2), never silently ignored.
	var outBad, errBad bytes.Buffer
	if code := run(context.Background(), []string{"--json", "doctor", "--unknown"}, &outBad, &errBad); code != exitUsageOrConfig {
		t.Fatalf("doctor --unknown code = %d, want %d", code, exitUsageOrConfig)
	}

	// --fix creates missing fw.json and dist/.gitkeep.
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "doctor", "--fix"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("doctor --fix code = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "fw.json")); err != nil {
		t.Fatalf("doctor --fix should create fw.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", ".gitkeep")); err != nil {
		t.Fatalf("doctor --fix should create dist/.gitkeep: %v", err)
	}
}

func TestCLITestWatchReturnsUsageError(t *testing.T) {
	dir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "test", "--watch"}, &stdout, &stderr)
	if code != exitUsageOrConfig {
		t.Fatalf("test --watch code = %d, want %d (stdout=%s)", code, exitUsageOrConfig, stdout.String())
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON envelope: %v", err)
	}
	if env.OK || len(env.Diagnostics) == 0 || !strings.Contains(env.Diagnostics[0].Message, "--watch") {
		t.Fatalf("expected --watch usage diagnostic, got %+v", env)
	}
}

func TestCLISymbolicateFlagAndStdin(t *testing.T) {
	dir := t.TempDir()
	distDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	symJSON := `{"functions":{"42":"main.handleClick","7":"github.com/monstercameron/GoWebFrameWerks/rx.(*Signal[int]).Set"}}`
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.sym.json"), []byte(symJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.abc.wasm"), []byte("wasm"), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	trace := "panic: boom\nwasm-function[42]\n\t/app/ui/app.go:10 +0x1\nwasm-function[7]\n\t/sdk/rx/signal.go:20 +0x2\n"

	// 1. JSON mode with --wasm and --stack.
	var stdout, stderr bytes.Buffer
	code := runWithIO(context.Background(), []string{
		"--json", "symbolicate",
		"--wasm", filepath.Join("dist", "app.abc.wasm"),
		"--stack", trace,
	}, strings.NewReader(""), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("symbolicate --json code = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	data := env.Data.(map[string]any)
	symTrace := data["symbolicatedTrace"].(string)
	if !strings.Contains(symTrace, "main.handleClick") || !strings.Contains(symTrace, "github.com/monstercameron/GoWebFrameWerks/rx.(*Signal[int]).Set") {
		t.Fatalf("unexpected symbolicatedTrace:\n%s", symTrace)
	}

	// 2. Stdin mode without --json.
	var outText, errText bytes.Buffer
	code = runWithIO(context.Background(), []string{
		"symbolicate", "--wasm", filepath.Join("dist", "app.abc.wasm"),
	}, strings.NewReader(trace), &outText, &errText)
	if code != exitOK {
		t.Fatalf("symbolicate stdin code = %d, want 0; stderr=%s", code, errText.String())
	}
	if !strings.Contains(outText.String(), "main.handleClick") {
		t.Fatalf("expected main.handleClick on stdout, got:\n%s", outText.String())
	}
}

func TestCLIReleaseForceFlag(t *testing.T) {
	docker, force, outBin, ok := parseReleaseFlags([]string{"--docker", "--force", "--out", "bin/srv"})
	if !ok || !docker || !force || outBin != "bin/srv" {
		t.Fatalf("unexpected parseReleaseFlags result: docker=%v force=%v outBin=%q ok=%v", docker, force, outBin, ok)
	}
	if _, _, _, ok := parseReleaseFlags([]string{"--bogus"}); ok {
		t.Fatal("expected unknown release flag to fail parsing")
	}
}

func TestCLINewAndImportRejectSingleDashFlags(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "new single-dash flag", args: []string{"--json", "new", "-h"}},
		{name: "new single-dash unknown flag", args: []string{"--json", "new", "-foo"}},
		{name: "import single-dash flag", args: []string{"--json", "import", "-h"}},
		{name: "import single-dash unknown flag", args: []string{"--json", "import", "-foo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), tc.args, &stdout, &stderr)
			if code != exitUsageOrConfig {
				t.Fatalf("code = %d, want %d (stdout=%s stderr=%s)", code, exitUsageOrConfig, stdout.String(), stderr.String())
			}
			var env Envelope
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON envelope: %v", err)
			}
			if env.OK || len(env.Diagnostics) == 0 || env.Diagnostics[0].Code != "FW-CLI-USAGE" {
				t.Fatalf("expected FW-CLI-USAGE diagnostic, got %+v", env)
			}
		})
	}
}

func TestCLISizeRouteBudgetsJSONDiagnostics(t *testing.T) {
	dir := t.TempDir()
	routesDir := filepath.Join(dir, "dist", "routes")
	if err := os.MkdirAll(routesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "admin.wasm"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "admin.wasm.br"), make([]byte, 1200), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(routesDir, "billing.wasm"), make([]byte, 900), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. Passing per-route budgets via CLI --route-budget flags.
	var outPass, errPass bytes.Buffer
	code := run(context.Background(), []string{
		"--json", "size",
		"--route-budget", "admin=1500",
		"--route-budget=billing=1000",
	}, &outPass, &errPass)
	if code != exitOK {
		t.Fatalf("fw size (pass) code = %d, want 0; stdout=%s stderr=%s", code, outPass.String(), errPass.String())
	}
	var envPass Envelope
	if err := json.Unmarshal(outPass.Bytes(), &envPass); err != nil {
		t.Fatalf("unmarshal pass envelope: %v", err)
	}
	if !envPass.OK || len(envPass.Diagnostics) != 0 {
		t.Fatalf("unexpected pass envelope: %+v", envPass)
	}

	// 2. Overrun per-route budget exits non-zero (exitPolicyGate=3) with structured FW-SIZE-BUDGET JSON diagnostic.
	var outFail, errFail bytes.Buffer
	code = run(context.Background(), []string{
		"--json", "size",
		"--route-budget", "admin=1000,billing=1000",
	}, &outFail, &errFail)
	if code != exitPolicyGate {
		t.Fatalf("fw size (overrun) code = %d, want %d; stdout=%s stderr=%s", code, exitPolicyGate, outFail.String(), errFail.String())
	}
	var envFail Envelope
	if err := json.Unmarshal(outFail.Bytes(), &envFail); err != nil {
		t.Fatalf("unmarshal fail envelope: %v", err)
	}
	if envFail.OK || envFail.ExitCode != exitPolicyGate {
		t.Fatalf("unexpected fail envelope status: %+v", envFail)
	}
	if len(envFail.Diagnostics) != 1 || envFail.Diagnostics[0].Code != "FW-SIZE-BUDGET" || envFail.Diagnostics[0].Severity != "error" {
		t.Fatalf("expected FW-SIZE-BUDGET error diagnostic, got %+v", envFail.Diagnostics)
	}
	if !strings.Contains(envFail.Diagnostics[0].Message, "admin") || !strings.Contains(envFail.Diagnostics[0].File, "admin.wasm.br") {
		t.Fatalf("unexpected FW-SIZE-BUDGET details: %+v", envFail.Diagnostics[0])
	}

	// 3. Malformed --route-budget flag exits exitUsageOrConfig (2).
	var outBad, errBad bytes.Buffer
	code = run(context.Background(), []string{"--json", "size", "--route-budget", "admin=notanumber"}, &outBad, &errBad)
	if code != exitUsageOrConfig {
		t.Fatalf("fw size (bad flag) code = %d, want %d", code, exitUsageOrConfig)
	}
}
