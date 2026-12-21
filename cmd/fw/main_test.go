package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestBuildFailsOnInvalidTWClassToken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/twbuildtest\n\ngo 1.25.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	clientSrc := `package main

import "github.com/monstercameron/GoWebFrameWerks/css/tw"

var _ = tw.Class("fixed top-1/2 -translate-x-1/2 -not-a-real-tw-token")

func main() {}
`
	if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte(clientSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	var outBuf, errBuf bytes.Buffer
	code := run(context.Background(), []string{"--json", "build", "--profile", "release"}, &outBuf, &errBuf)
	if code != exitFailure {
		t.Fatalf("fw build with invalid tw token code = %d, want %d; stdout=%s stderr=%s", code, exitFailure, outBuf.String(), errBuf.String())
	}
	var env Envelope
	if err := json.Unmarshal(outBuf.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v\nstdout=%s", err, outBuf.String())
	}
	if env.OK || len(env.Diagnostics) != 1 || env.Diagnostics[0].Code != "FW-VET-TW-CLASS" {
		t.Fatalf("expected 1 FW-VET-TW-CLASS diagnostic, got %+v", env.Diagnostics)
	}
	if !strings.Contains(env.Diagnostics[0].Message, "-not-a-real-tw-token") {
		t.Fatalf("expected diagnostic to name -not-a-real-tw-token, got %+v", env.Diagnostics[0])
	}
}

func TestParseTestBrowserAndSoakFlags(t *testing.T) {
	// 1. fw test --browser with all flags.
	testOpts, errMsg := parseTestFlags([]string{
		"--browser",
		"--url", "http://127.0.0.1:8080",
		"--script=tests/browser/smoke.test.mjs",
		"--timeout", "45s",
	})
	if errMsg != "" {
		t.Fatalf("parseTestFlags() errMsg = %q", errMsg)
	}
	if len(testOpts.Lanes) != 1 || testOpts.Lanes[0] != "browser" {
		t.Fatalf("expected browser lane, got %+v", testOpts.Lanes)
	}
	if testOpts.Browser.URL != "http://127.0.0.1:8080" || testOpts.Browser.Script != "tests/browser/smoke.test.mjs" || testOpts.Browser.Timeout != 45*time.Second {
		t.Fatalf("unexpected browser options: %+v", testOpts.Browser)
	}

	// 2. fw test --lane unit,browser --browser deduplicates browser lane.
	dedupOpts, errMsg := parseTestFlags([]string{"--lane", "unit,browser", "--browser"})
	if errMsg != "" || len(dedupOpts.Lanes) != 2 || dedupOpts.Lanes[0] != "unit" || dedupOpts.Lanes[1] != "browser" {
		t.Fatalf("unexpected dedup lanes: %+v err=%q", dedupOpts.Lanes, errMsg)
	}

	// 3. Invalid --timeout or --url for fw test returns error.
	if _, msg := parseTestFlags([]string{"--browser", "--timeout", "notaduration"}); msg == "" {
		t.Fatal("expected error for invalid --timeout")
	}
	if _, msg := parseTestFlags([]string{"--browser", "--url", "ftp://bad"}); msg == "" {
		t.Fatal("expected error for invalid --url")
	}

	// 3b. fw test --soak flag parsing.
	soakTestOpts, errMsg := parseTestFlags([]string{
		"--soak", "30s",
		"--seed", "42",
		"--url", "http://127.0.0.1:8080",
	})
	if errMsg != "" {
		t.Fatalf("parseTestFlags(--soak) errMsg = %q", errMsg)
	}
	if len(soakTestOpts.Lanes) != 1 || soakTestOpts.Lanes[0] != "soak" {
		t.Fatalf("expected soak lane only, got %+v", soakTestOpts.Lanes)
	}
	if soakTestOpts.SoakDuration != 30*time.Second || soakTestOpts.SoakSeed != 42 || soakTestOpts.Browser.URL != "http://127.0.0.1:8080" {
		t.Fatalf("unexpected soak test opts: %+v", soakTestOpts)
	}
	if _, msg := parseTestFlags([]string{"--soak", "30s"}); msg == "" {
		t.Fatal("expected error when --soak is passed without --url")
	}
	if _, msg := parseTestFlags([]string{"--soak=bad", "--url", "http://127.0.0.1:8080"}); msg == "" {
		t.Fatal("expected error for invalid --soak duration")
	}
	if _, msg := parseTestFlags([]string{"--soak", "10s", "--seed=nope", "--url", "http://127.0.0.1:8080"}); msg == "" {
		t.Fatal("expected error for invalid --seed")
	}
	comboOpts, errMsg := parseTestFlags([]string{"--browser", "--soak=10s", "--url", "http://127.0.0.1:8080"})
	if errMsg != "" || len(comboOpts.Lanes) != 2 || comboOpts.Lanes[0] != "browser" || comboOpts.Lanes[1] != "soak" {
		t.Fatalf("expected browser+soak lanes, got %+v err=%q", comboOpts.Lanes, errMsg)
	}

	// 4. fw soak flag parsing.
	soakOpts, errMsg := parseSoakFlags([]string{
		"--url", "http://127.0.0.1:8080",
		"--duration=15s",
		"--actions", "50",
		"--seed=99",
		"--interval-ms", "10",
	})
	if errMsg != "" {
		t.Fatalf("parseSoakFlags() errMsg = %q", errMsg)
	}
	if soakOpts.URL != "http://127.0.0.1:8080" || soakOpts.Duration != 15*time.Second || soakOpts.Actions != 50 || soakOpts.Seed != 99 || soakOpts.IntervalMs != 10 {
		t.Fatalf("unexpected soak opts: %+v", soakOpts)
	}

	// 5. fw soak defaults when only --url is provided.
	defSoak, errMsg := parseSoakFlags([]string{"--url=https://localhost:3000"})
	if errMsg != "" {
		t.Fatalf("parseSoakFlags(defaults) errMsg = %q", errMsg)
	}
	if defSoak.Duration != 30*time.Second || defSoak.Actions != 0 || defSoak.Seed != 1 || defSoak.IntervalMs != 25 {
		t.Fatalf("unexpected soak defaults: %+v", defSoak)
	}

	// 6. fw soak invalid flag combinations.
	for _, badArgs := range [][]string{
		{},
		{"--url", "http://127.0.0.1:8080", "--unknown"},
		{"--url", "http://127.0.0.1:8080", "--duration", "bad"},
		{"--url", "http://127.0.0.1:8080", "--actions", "-1"},
		{"--url", "http://127.0.0.1:8080", "--seed", "abc"},
		{"--url", "http://127.0.0.1:8080", "--interval-ms", "-5"},
	} {
		if _, msg := parseSoakFlags(badArgs); msg == "" {
			t.Fatalf("expected error for parseSoakFlags(%v)", badArgs)
		}
	}
}

func TestCLISoakUsageAndTestBrowserJSON(t *testing.T) {
	// 1. `fw soak --json` without --url returns exitUsageOrConfig (2) with FW-CLI-USAGE.
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "soak"}, &stdout, &stderr)
	if code != exitUsageOrConfig {
		t.Fatalf("fw soak (no --url) code = %d, want %d; stdout=%s", code, exitUsageOrConfig, stdout.String())
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.OK || env.Command != "soak" || len(env.Diagnostics) == 0 || env.Diagnostics[0].Code != "FW-CLI-USAGE" {
		t.Fatalf("unexpected soak usage envelope: %+v", env)
	}

	// 2. `fw test --browser --script ... --json` runs script with preloaded harness.
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	t.Setenv("FW_BROWSER_ALLOW_NO_CHROMIUM", "1")

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "check.mjs")
	if err := os.WriteFile(scriptPath, []byte(`if (!process.env.FW_HARNESS_PATH || typeof globalThis.fwHarness?.seed !== "function") process.exit(1);`), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	var outTest, errTest bytes.Buffer
	code = run(context.Background(), []string{
		"--json", "test", "--browser",
		"--url", "http://127.0.0.1:8080",
		"--script", "check.mjs",
		"--timeout", "15s",
	}, &outTest, &errTest)
	if code != exitOK {
		t.Fatalf("fw test --browser code = %d, want 0; stdout=%s stderr=%s", code, outTest.String(), errTest.String())
	}
	var testEnv Envelope
	if err := json.Unmarshal(outTest.Bytes(), &testEnv); err != nil {
		t.Fatalf("unmarshal test envelope: %v", err)
	}
	if !testEnv.OK || testEnv.Command != "test" {
		t.Fatalf("unexpected test --browser envelope: %+v", testEnv)
	}
}

func TestCLINewCRUDFlagsAndRun(t *testing.T) {
	feedDir := t.TempDir()
	feedWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(feedDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(feedWD) })
	var feedOut, feedErr bytes.Buffer
	if code := run(context.Background(), []string{"new", "feed-app", "--template=feed"}, &feedOut, &feedErr); code != exitOK {
		t.Fatalf("fw new --template=feed code = %d, want 0; stdout=%s stderr=%s", code, feedOut.String(), feedErr.String())
	}
	if _, err := os.Stat(filepath.Join(feedDir, "feed-app", "shared", "feed.go")); err != nil {
		t.Fatalf("generated feed contract missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(feedDir, "feed-app", "cmd", "server", "main.go")); err != nil {
		t.Fatalf("generated feed server missing: %v", err)
	}

	// 1. Shorthand: `fw new crud --table tasks`
	proj, opts, errMsg := parseNewFlags([]string{"crud", "--table", "tasks"})
	if errMsg != "" {
		t.Fatalf("parseNewFlags(crud --table tasks) errMsg = %q", errMsg)
	}
	if proj != "tasks" || opts.Template != "crud" || opts.Table != "tasks" {
		t.Fatalf("unexpected parseNewFlags result: proj=%q opts=%+v", proj, opts)
	}

	// 2. Shorthand with snake_case table and `--dir` / `--name` override.
	proj, opts, errMsg = parseNewFlags([]string{"crud", "--table=work_items"})
	if errMsg != "" || proj != "work-items" || opts.Template != "crud" || opts.Table != "work_items" {
		t.Fatalf("unexpected work_items parse: proj=%q opts=%+v err=%q", proj, opts, errMsg)
	}
	proj, opts, errMsg = parseNewFlags([]string{"crud", "--table", "tasks", "--dir", "my-tasks"})
	if errMsg != "" || proj != "my-tasks" || opts.Template != "crud" || opts.Table != "tasks" {
		t.Fatalf("unexpected --dir parse: proj=%q opts=%+v err=%q", proj, opts, errMsg)
	}
	proj, opts, errMsg = parseNewFlags([]string{"crud", "--table", "tasks", "--name=named-tasks"})
	if errMsg != "" || proj != "named-tasks" || opts.Template != "crud" || opts.Table != "tasks" {
		t.Fatalf("unexpected --name parse: proj=%q opts=%+v err=%q", proj, opts, errMsg)
	}

	// 3. Explicit project name + `--template crud` with and without `--table`.
	proj, opts, errMsg = parseNewFlags([]string{"my-app", "--template", "crud", "--table", "invoices"})
	if errMsg != "" || proj != "my-app" || opts.Template != "crud" || opts.Table != "invoices" {
		t.Fatalf("unexpected explicit crud parse: proj=%q opts=%+v err=%q", proj, opts, errMsg)
	}
	proj, opts, errMsg = parseNewFlags([]string{"my-app", "--template=crud"})
	if errMsg != "" || proj != "my-app" || opts.Template != "crud" || opts.Table != "items" {
		t.Fatalf("unexpected default-table crud parse: proj=%q opts=%+v err=%q", proj, opts, errMsg)
	}

	// 4. Invalid invocations fail cleanly.
	for _, bad := range [][]string{
		{"crud", "--table", "bad table!"},
		{"my-app", "--template", "default", "--table", "tasks"},
		{"crud", "--table"},
	} {
		if _, _, msg := parseNewFlags(bad); msg == "" {
			t.Fatalf("expected parseNewFlags(%v) error, got none", bad)
		}
	}

	// 5. End-to-end CLI invocation: `fw --json new crud --table tasks`.
	dir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--json", "new", "crud", "--table", "tasks"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("fw new crud --table tasks code = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var env Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v\nstdout=%s", err, stdout.String())
	}
	if !env.OK || env.Command != "new" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	modelBytes, err := os.ReadFile(filepath.Join(dir, "tasks", "shared", "model.go"))
	if err != nil {
		t.Fatalf("expected tasks/shared/model.go: %v", err)
	}
	if !strings.Contains(string(modelBytes), "type Task struct") {
		t.Fatalf("expected `type Task struct` in scaffolded tasks/shared/model.go")
	}
}

func TestCLIAuditJSONAndPolicyGate(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// Clean project passes with exitOK (0).
	var outPass, errPass bytes.Buffer
	code := run(context.Background(), []string{"--json", "audit"}, &outPass, &errPass)
	if code != exitOK {
		t.Fatalf("fw audit (clean) code = %d, want 0; stdout=%s stderr=%s", code, outPass.String(), errPass.String())
	}
	var envPass Envelope
	if err := json.Unmarshal(outPass.Bytes(), &envPass); err != nil {
		t.Fatalf("unmarshal audit pass envelope: %v", err)
	}
	if !envPass.OK || envPass.Command != "audit" {
		t.Fatalf("unexpected audit pass envelope: %+v", envPass)
	}

	// Leaked *.sym.json in public/ fails policy gate (exitPolicyGate = 3).
	if err := os.WriteFile(filepath.Join(dir, "public", "app.abc.sym.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var outFail, errFail bytes.Buffer
	code = run(context.Background(), []string{"audit", "--json"}, &outFail, &errFail)
	if code != exitPolicyGate {
		t.Fatalf("fw audit (fail) code = %d, want %d; stdout=%s stderr=%s", code, exitPolicyGate, outFail.String(), errFail.String())
	}
	var envFail Envelope
	if err := json.Unmarshal(outFail.Bytes(), &envFail); err != nil {
		t.Fatalf("unmarshal audit fail envelope: %v", err)
	}
	if envFail.OK || envFail.ExitCode != exitPolicyGate {
		t.Fatalf("unexpected audit fail envelope: %+v", envFail)
	}
}

func TestCLIExperimentalFlagParsing(t *testing.T) {
	prof, fast, simd, exp, outDir, ok := parseBuildFlags([]string{"--profile", "release", "--simd", "--experimental", "--out", "dist2"})
	if !ok || prof != "release" || fast || !simd || !exp || outDir != "dist2" {
		t.Fatalf("unexpected parseBuildFlags result: prof=%q fast=%v simd=%v exp=%v outDir=%q ok=%v", prof, fast, simd, exp, outDir, ok)
	}

	docker, force, relExp, outBin, ok := parseReleaseOptions([]string{"--docker", "--force", "--experimental", "--out=bin/srv"})
	if !ok || !docker || !force || !relExp || outBin != "bin/srv" {
		t.Fatalf("unexpected parseReleaseOptions result: docker=%v force=%v exp=%v outBin=%q ok=%v", docker, force, relExp, outBin, ok)
	}

	testOpts, errMsg := parseTestFlags([]string{"--lane", "unit", "--experimental"})
	if errMsg != "" || !testOpts.Experimental {
		t.Fatalf("unexpected parseTestFlags result: opts=%+v errMsg=%q", testOpts, errMsg)
	}

	checkOpts, errMsg := parseCheckFlags([]string{"--experimental", "--wasm=dist/app.wasm"})
	if errMsg != "" || !checkOpts.Experimental || checkOpts.WasmPath != "dist/app.wasm" {
		t.Fatalf("unexpected parseCheckFlags result: opts=%+v errMsg=%q", checkOpts, errMsg)
	}
	if _, errMsg := parseCheckFlags([]string{"--unknown"}); errMsg == "" {
		t.Fatal("expected error for unknown flag in parseCheckFlags")
	}

	docker, force, relExp, dualSIMD, outBin, ok := parseReleaseCommandFlags([]string{"--docker", "--force", "--experimental", "--dual-simd", "--out=bin/srv"})
	if !ok || !docker || !force || !relExp || !dualSIMD || outBin != "bin/srv" {
		t.Fatalf("unexpected parseReleaseCommandFlags result: docker=%v force=%v exp=%v dualSIMD=%v outBin=%q ok=%v", docker, force, relExp, dualSIMD, outBin, ok)
	}
}
