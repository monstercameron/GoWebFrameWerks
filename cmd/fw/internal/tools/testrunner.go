package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// LaneResult records the outcome of a single test lane in `fw test`.
type LaneResult struct {
	Lane        string            `json:"lane"`
	OK          bool              `json:"ok"`
	Skipped     bool              `json:"skipped,omitempty"`
	Summary     diag.TestSummary  `json:"summary,omitempty"`
	Diagnostics []diag.Diagnostic `json:"diagnostics,omitempty"`
	Note        string            `json:"note,omitempty"`
}

// TestRunResult aggregates all executed lanes.
type TestRunResult struct {
	OK    bool         `json:"ok"`
	Lanes []LaneResult `json:"lanes"`
	// RunID and ArtifactDir are set by callers that keep failure artifacts
	// (fw_test_run): the artifacts of a failing test land under ArtifactDir.
	RunID       string `json:"runId,omitempty"`
	ArtifactDir string `json:"artifactDir,omitempty"`
}

// CheckResult aggregates `fw check` CI gates.
type CheckResult struct {
	OK          bool              `json:"ok"`
	Framework   FrameworkCheck    `json:"framework"`
	Vet         VetResult         `json:"vet"`
	DevBuildOK  *bool             `json:"devBuildOk,omitempty"`
	DevBuildErr []diag.Diagnostic `json:"devBuildDiagnostics,omitempty"`
	DocLint     DocLintResult     `json:"doclint"`
	Tests       TestRunResult     `json:"tests"`
	Size        *SizeReport       `json:"size,omitempty"`
}

// FrameworkCheck reports the selected framework module requirement and
// statically registered typed RPC procedure names for project review.
type FrameworkCheck struct {
	Version    string   `json:"version,omitempty"`
	Wire       string   `json:"wire,omitempty"`
	Procedures []string `json:"procedures,omitempty"`
	// Diagnostics lists module requirements the selected versions cannot
	// satisfy together; any error stops `fw check` before the gates run.
	Diagnostics []diag.Diagnostic `json:"diagnostics,omitempty"`
}

// TestOptions configures `fw test` lane execution and optional browser/soak runner flags.
type TestOptions struct {
	Lanes        []string
	Experimental bool
	Browser      BrowserTestOptions
	SoakDuration time.Duration
	SoakSeed     int64
	// Matrix runs the matrix lane; nil fails that lane with a diagnostic.
	Matrix MatrixRunner
	// ArtifactDir, when set, is passed to the go test lanes as FW_TEST_ARTIFACTS,
	// where testkit replays write the artifacts of a failing test.
	ArtifactDir string
	// Managed runs the browser and perf lanes through managed browser sessions
	// of the running dev server. Nil keeps the browser lane on the bundled
	// harness and the perf lane skipped.
	Managed ManagedLaneRunner
}

// artifactEnvName is the environment variable the replay package reads for the
// directory of failure artifacts (replay.EnvArtifactDir).
const artifactEnvName = "FW_TEST_ARTIFACTS"

// laneEnv returns the extra environment for a go test lane.
func laneEnv(opts TestOptions, extra ...string) []string {
	env := append([]string{}, extra...)
	if opts.ArtifactDir != "" {
		env = append(env, artifactEnvName+"="+opts.ArtifactDir)
	}
	return env
}

// CheckOptions configures `fw check` CI gates.
type CheckOptions struct {
	WasmPath     string
	Experimental bool
}

// RunTests executes the requested test lanes: unit, race, wasm, tinygo, hydration, browser, perf.
func RunTests(ctx context.Context, projectDir string, cfg config.Config, lanes []string) TestRunResult {
	return RunTestsWithOptions(ctx, projectDir, cfg, TestOptions{Lanes: lanes})
}

// RunTestsWithOptions executes the requested test lanes with extended lane options
// (such as `--browser --url --script --timeout`).
func RunTestsWithOptions(ctx context.Context, projectDir string, cfg config.Config, opts TestOptions) TestRunResult {
	lanes := opts.Lanes
	if len(lanes) == 0 {
		lanes = []string{"unit"}
	}
	res := TestRunResult{OK: true}
	for _, lane := range lanes {
		lr := runLane(ctx, projectDir, cfg, lane, opts)
		res.Lanes = append(res.Lanes, lr)
		if !lr.OK && !lr.Skipped {
			res.OK = false
		}
	}
	return res
}

func runLane(ctx context.Context, projectDir string, cfg config.Config, lane string, opts TestOptions) LaneResult {
	expEnabled := opts.Experimental || cfg.Build.Experimental
	switch lane {
	case "unit":
		args := []string{"test", "-json", "-count=1"}
		if expEnabled {
			args = append(args, "-tags=fwexp")
		}
		args = append(args, "./...")
		return execGoTest(ctx, projectDir, lane, laneEnv(opts), args)
	case "race":
		if !supportsRace() {
			return LaneResult{
				Lane:    lane,
				OK:      true,
				Skipped: true,
				Note:    fmt.Sprintf("go test -race is not supported on %s/%s", runtime.GOOS, runtime.GOARCH),
			}
		}
		args := []string{"test", "-json", "-race", "-count=1"}
		if expEnabled {
			args = append(args, "-tags=fwexp")
		}
		args = append(args, "./...")
		return execGoTest(ctx, projectDir, lane, laneEnv(opts, "CGO_ENABLED=1"), args)
	case "wasm":
		execBin := findGoWasmExec(projectDir)
		args := []string{"test", "-json", "-count=1"}
		if expEnabled {
			args = append(args, "-tags=fwexp")
		}
		if execBin != "" {
			args = append(args, "-exec="+execBin)
		}
		args = append(args, "./...")
		return execGoTest(ctx, projectDir, lane, laneEnv(opts, "GOOS=js", "GOARCH=wasm"), args)
	case "tinygo":
		if _, err := exec.LookPath("tinygo"); err != nil {
			return LaneResult{Lane: lane, OK: true, Skipped: true, Note: "tinygo not installed"}
		}
		pkg := cfg.App.ClientPkg
		if pkg == "" {
			pkg = "./cmd/client"
		}
		if err := config.ValidatePackagePath(pkg); err != nil {
			return LaneResult{
				Lane: lane,
				OK:   false,
				Diagnostics: []diag.Diagnostic{{
					Code:     "FW-BUILD-TYPE",
					Severity: "error",
					Message:  fmt.Sprintf("invalid clientPkg: %v", err),
				}},
			}
		}
		tgArgs := []string{"build", "-target=wasm", "-opt=z"}
		if expEnabled {
			tgArgs = append(tgArgs, "-tags=fwexp")
		}
		tgArgs = append(tgArgs, "-o", os.DevNull, pkg)
		cmd := exec.CommandContext(ctx, "tinygo", tgArgs...)
		cmd.Dir = projectDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return LaneResult{
				Lane: lane,
				OK:   false,
				Diagnostics: []diag.Diagnostic{{
					Code:     "FW-BUILD-TYPE",
					Severity: "error",
					Message:  strings.TrimSpace(string(out)),
				}},
			}
		}
		return LaneResult{Lane: lane, OK: true}
	case "hydration":
		args := []string{"test", "-json", "-count=1"}
		if expEnabled {
			args = append(args, "-tags=fwexp")
		}
		args = append(args, "-run", "Hydrat", "./...")
		return execGoTest(ctx, projectDir, lane, laneEnv(opts), args)
	case "browser":
		if opts.Managed != nil && opts.Browser.URL == "" && opts.Browser.Script == "" {
			return opts.Managed(ctx, projectDir, cfg, lane, opts.ArtifactDir)
		}
		return RunBrowserTests(ctx, projectDir, cfg, opts.Browser)
	case "matrix":
		return matrixLane(ctx, projectDir, cfg, opts.Matrix)
	case "soak":
		return runSoakLane(ctx, opts)
	case "perf":
		if opts.Managed != nil {
			return opts.Managed(ctx, projectDir, cfg, lane, opts.ArtifactDir)
		}
		return LaneResult{
			Lane:    lane,
			OK:      true,
			Skipped: true,
			Note:    fmt.Sprintf("%s lane requires nested Playwright harness", lane),
		}
	default:
		return LaneResult{
			Lane: lane,
			OK:   false,
			Diagnostics: []diag.Diagnostic{{
				Code:     "FW-TEST-LANE",
				Severity: "error",
				Message:  fmt.Sprintf("unknown test lane %q", lane),
			}},
		}
	}
}

func runSoakLane(ctx context.Context, opts TestOptions) LaneResult {
	soakOpts := SoakOptions{
		URL:        opts.Browser.URL,
		Duration:   opts.SoakDuration,
		Seed:       opts.SoakSeed,
		IntervalMs: 25,
	}
	res, err := RunSoak(ctx, soakOpts)
	ok := err == nil && res.OK
	lr := LaneResult{
		Lane:        "soak",
		OK:          ok,
		Diagnostics: res.Diagnostics,
	}
	if ok {
		lr.Summary.Passed = 1
		lr.Note = fmt.Sprintf("soak passed: actions=%d duration=%dms", res.Actions, res.DurationMs)
	} else {
		lr.Summary.Failed = 1
		if res.GeneratedTestCode != "" {
			lr.Note = fmt.Sprintf("soak failed (%d invariant failure(s)); replay session and regression test captured", len(res.InvariantFailures))
		} else if err != nil {
			lr.Note = err.Error()
		}
	}
	return lr
}

func execGoTest(ctx context.Context, projectDir, lane string, extraEnv, args []string) LaneResult {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = projectDir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	out, err := cmd.CombinedOutput()
	sum, diags := diag.ParseGoTestJSON(out)
	if err != nil && len(diags) == 0 {
		diags = diag.ParseGoBuildJSON(out, projectDir)
		if len(diags) == 0 {
			diags = append(diags, diag.Diagnostic{
				Code:     "FW-TEST-FAIL",
				Severity: "error",
				Message:  strings.TrimSpace(string(out)),
			})
		}
	}
	return LaneResult{
		Lane:        lane,
		OK:          err == nil,
		Summary:     sum,
		Diagnostics: diags,
	}
}

func findGoWasmExec(projectDir string) string {
	candidates := []string{
		filepath.Join(projectDir, "tools", "gowasmexec"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(filepath.Join(c, "main.go")); err == nil {
			// Caller can run `go run ./tools/gowasmexec` or prebuilt binary; check PATH first.
			break
		}
	}
	if p, err := exec.LookPath("gowasmexec"); err == nil {
		return p
	}
	return ""
}

func supportsRace() bool {
	return (runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "windows") &&
		(runtime.GOARCH == "amd64" || (runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"))
}

// RunCheck executes the aggregate `fw check` CI gate: vet + doclint + unit tests + size check.
func RunCheck(ctx context.Context, projectDir string, cfg config.Config, wasmPath string) (CheckResult, int) {
	return RunCheckWithOptions(ctx, projectDir, cfg, CheckOptions{WasmPath: wasmPath})
}

// RunCheckWithOptions executes the aggregate `fw check` CI gate with optional experimental flags.
func RunCheckWithOptions(ctx context.Context, projectDir string, cfg config.Config, opts CheckOptions) (CheckResult, int) {
	var out CheckResult
	out.OK = true
	out.Framework = inspectFramework(projectDir)
	if hasErrorDiag(out.Framework.Diagnostics) {
		out.OK = false
	}
	expEnabled := opts.Experimental || cfg.Build.Experimental

	vetRes, err := RunVet(projectDir)
	out.Vet = vetRes
	if err != nil || hasErrorDiag(vetRes.Diagnostics) {
		out.OK = false
	}

	docRes, err := RunDocLint(projectDir, nil)
	out.DocLint = docRes
	if err != nil || hasErrorDiag(docRes.Diagnostics) {
		out.OK = false
	}

	if !out.OK {
		return out, 3
	}

	// Verify client Wasm compiles cleanly in dev mode (-tags fwdev) whenever a
	// client package exists so dev-only checks and prod builds stay aligned.
	clientPkg := cfg.App.ClientPkg
	if clientPkg == "" {
		clientPkg = "./cmd/client"
	}
	clientDir := filepath.Join(projectDir, filepath.FromSlash(strings.TrimPrefix(clientPkg, "./")))
	if fi, statErr := os.Stat(clientDir); statErr == nil && fi.IsDir() {
		tagsArg := "-tags=fwdev"
		if expEnabled {
			tagsArg = "-tags=fwdev,fwexp"
		}
		cmd := exec.CommandContext(ctx, "go", "build", tagsArg, "-o", os.DevNull, clientPkg)
		cmd.Dir = projectDir
		cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		rawOut, buildErr := cmd.CombinedOutput()
		ok := buildErr == nil
		out.DevBuildOK = &ok
		if buildErr != nil {
			out.OK = false
			out.DevBuildErr = append(out.DevBuildErr, diag.Diagnostic{
				Code:     "FW-BUILD-TYPE",
				Severity: "error",
				Message:  "dev-mode Wasm build check failed: " + strings.TrimSpace(string(rawOut)),
				Hint:     "Fix dev-mode compilation or tw/vet issues before shipping.",
			})
			return out, 1
		}
	}

	testRes := RunTestsWithOptions(ctx, projectDir, cfg, TestOptions{
		Lanes:        []string{"unit"},
		Experimental: expEnabled,
	})
	out.Tests = testRes
	if !testRes.OK {
		out.OK = false
		return out, 1
	}

	if opts.WasmPath != "" {
		sz, err := AnalyzeSize(ctx, projectDir, cfg, opts.WasmPath)
		out.Size = &sz
		if err != nil || !sz.BudgetPassed {
			out.OK = false
			return out, 3
		}
	}
	return out, 0
}

func hasErrorDiag(diags []diag.Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == "error" {
			return true
		}
	}
	return false
}
