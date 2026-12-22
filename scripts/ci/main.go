//go:build !js || !wasm

// Command ci provides cross-platform, shell-independent CI checks and summary
// reporters for GoWebFrameWerks using only the Go standard library.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	miB               = 1024 * 1024
	maxCounterRawSize = 420 * miB / 100 // 4.20 MiB reference raw size for 01-counter (report only)
	maxCounterGzSize  = 116 * miB / 100 // 1.16 MiB reference gzip size for 01-counter (report only)
)

// strictSemVerRE validates SemVer 2.0.0 (major.minor.patch[-prerelease][+build])
// without a leading "v" and without leading zeroes on numeric core components.
var strictSemVerRE = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

var wasmDepsPackages = []string{
	"./sanitize",
	"./internal/errcode",
	"./fwerr",
	"./internal/devhook",
	"./internal/simdfast",
	"./internal/view",
	"./rx",
	"./h",
	"./css",
	"./css/tw",
	"./head",
	"./validate",
	"./i18n",
	"./flags",
	"./devtools",
	"./router",
	"./rpc",
	"./rpc/grpcws",
	"./parallel",
	"./app",
	"./a11y",
	"./anim",
	"./virtual",
	"./web/cache",
	"./web/crypto",
	"./web/intl",
	"./web/workers",
	"./web/graphics",
	"./web/realtime",
	"./web/device",
	"./web/storage",
	"./web/storage/idb",
	"./web/storage/idb/sync",
	"./web/locks",
	"./web/media",
	"./web/push",
	"./web/pwa",
	"./web/observers",
	"./web/interop",
	"./web/scheduler",
	"./web/vitals",
	"./replay",
	"./column",
}

var wasmTestPackages = []string{
	"./sanitize",
	"./internal/errcode",
	"./fwerr",
	"./internal/devhook",
	"./internal/simdfast",
	"./internal/view",
	"./rx",
	"./h",
	"./css",
	"./css/tw",
	"./head",
	"./validate",
	"./i18n",
	"./flags",
	"./devtools",
	"./router",
	"./rpc/grpcws",
	"./a11y",
	"./anim",
	"./virtual",
	"./parallel",
	"./web/crypto",
	"./web/intl",
	"./web/observers",
	"./web/device",
	"./web/storage",
	"./web/storage/idb",
	"./web/interop",
	"./web/scheduler",
	"./web/vitals",
	"./column",
}

var bannedWasmDeps = []string{
	"reflect",
	"fmt",
	"regexp",
	"net/http",
	"encoding/json",
	"encoding/json/v2",
	"html/template",
	"log/slog",
	"database/sql",
}

// wasmDepAllowances documents intentional, narrow per-package exceptions on
// GOOS=js GOARCH=wasm. Specifically, github.com/monstercameron/GoWebFrameWerks/rpc uses encoding/json for
// typed RPC payloads (which transitively imports encoding/json/v2, fmt, and
// reflect in Go 1.27), while all other 30 core/web packages must have zero
// banned imports.
var wasmDepAllowances = map[string]map[string]bool{
	"github.com/monstercameron/GoWebFrameWerks/rpc": {
		"encoding/json":    true,
		"encoding/json/v2": true,
		"fmt":              true,
		"reflect":          true,
	},
}

func main() {
	if err := runCLI(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "ci error: %v\n", err)
		os.Exit(1)
	}
}

func runCLI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stderr)
		return errors.New("missing subcommand")
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "hygiene":
		return cmdHygiene(rest, stdout)
	case "no-sleep":
		return cmdNoSleep(rest, stdout)
	case "docs-snippets":
		return cmdDocsSnippets(rest, stdout)
	case "wasm-deps":
		return cmdWasmDeps(rest, stdout)
	case "prodbytes":
		return cmdProdBytes(rest, stdout)
	case "wasm-test":
		return cmdWasmTest(rest, stdout, stderr)
	case "simd-test":
		return cmdSIMDTest(rest, stdout, stderr)
	case "wasm-examples":
		return cmdWasmExamples(rest, stdout)
	case "coverage":
		return cmdCoverage(rest, stdout)
	case "verify-tag":
		return cmdVerifyTag(rest, stdout)
	case "verify-bench-commit":
		return runVerifyBenchCommitTo(rest, stdout)
	case "sbom":
		return runSBOMTo(rest, stdout)
	case "bench-report":
		return cmdBenchReport(rest, stdout)
	case "bench-gate":
		return runBenchGateTo(rest, stdout)
	case "mutate":
		return runMutateTo(rest, stdout)
	case "size-report":
		return runSizeReportTo(rest, stdout)
	case "claims-check":
		return runClaimsCheckTo(rest, stdout)
	case "apidiff":
		return runAPIDiffTo(rest, stdout)
	case "soak":
		return runSoakTo(rest, stdout, stderr)
	case "release-check":
		return runReleaseCheckTo(rest, stdout)
	case "freshness":
		return runFreshnessTo(rest, stdout)
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown subcommand %q", sub)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage: go run ./scripts/ci <subcommand> [flags]

Subcommands:
  hygiene        Check gofmt, VERSION SemVer, llms.txt version sync, zero-dep root go.mod, and stray root files
  no-sleep       Fail on time.Sleep in _test.go files that do not use testing/synctest unless marked fw:realtime with a reason
  docs-snippets  Compile every Go code block in docs/ and README.md that has a package clause, except the allowlisted ones
  wasm-deps      Verify GOOS=js GOARCH=wasm dependency purity across core/web/rpc packages
  prodbytes      Verify production js/wasm builds keep no devtools.Break/Probe or rx.DevName labels or symbols
  wasm-test      Build tools/gowasmexec and run portable Wasm unit tests
  simd-test      Run GOEXPERIMENT=simd host differential tests, 3-arch builds, Node Wasm simd128 tests, and wasm-deps purity
  wasm-examples  Build all examples/*/client for js/wasm and report their sizes
  coverage       Parse a Go coverprofile and enforce minimum statement coverage (--ratchet=<file> also holds each package to its recorded baseline; --also-covered counts other builds)
  verify-tag          Verify a release tag matches v<VERSION> and strict SemVer 2.0.0
  verify-bench-commit Verify bench/vs-react/results-compare.json gitCommit is an ancestor of HEAD with no code drift
  sbom                Generate a CycloneDX 1.5 JSON SBOM via go list -m -json all (zero external tools)
  bench-report        Summarize bench/vs-react/results-compare.json and enforce parity/speedup gates
  bench-gate          Enforce DOM parity, per-scenario (<=10%) and geomean (<=10%) regression gates vs baseline.json
  mutate         Run AST-level -overlay mutation testing across critical-path packages
  size-report    Build production Wasm bundles, report their sizes, and print per-package byte attribution
  claims-check   Verify every Verified claim in docs/CLAIMS_LEDGER.md links to an existing file/test symbol
  apidiff        Extract or diff Tier-1 frozen exported Go API surfaces against docs/api-v1-snapshot.json
  soak           Run randomized multi-thousand-iteration leak & stability soak tests
  release-check  Validate VERSION, api-changelog.json, llms.txt, README.md, error-codes, scaffold and GitHub Pages site sync
  freshness      Fail on docs and site text that names an old release without fw:history, and on stale benchmark provenance`)
}

// --- hygiene ---

func cmdHygiene(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("hygiene", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	var failures []string

	unformatted, err := checkGofmt(rootDir)
	if err != nil {
		return err
	}
	if len(unformatted) > 0 {
		failures = append(failures, fmt.Sprintf("unformatted Go files (%d): %s", len(unformatted), strings.Join(unformatted, ", ")))
	}

	ver, err := readAndValidateVersion(rootDir)
	if err != nil {
		failures = append(failures, err.Error())
	} else {
		fmt.Fprintf(stdout, "VERSION: %s (valid SemVer 2.0.0)\n", ver)
		if syncErr := checkLLMsTxtVersionSync(rootDir, ver); syncErr != nil {
			failures = append(failures, syncErr.Error())
		} else if _, statErr := os.Stat(filepath.Join(rootDir, "llms.txt")); statErr == nil {
			majorMinor, _ := versionMajorMinor(ver)
			fmt.Fprintf(stdout, "llms.txt: synced to VERSION v%s\n", majorMinor)
		}
	}

	extReqs, err := checkRootGoModZeroDeps(filepath.Join(rootDir, "go.mod"))
	if err != nil {
		failures = append(failures, err.Error())
	} else if len(extReqs) > 0 {
		failures = append(failures, fmt.Sprintf("root go.mod must have 0 external dependencies, found: %s", strings.Join(extReqs, ", ")))
	} else {
		fmt.Fprintln(stdout, "go.mod: 0 external dependencies")
	}

	stray, err := findStrayRootFiles(rootDir)
	if err != nil {
		return err
	}
	if len(stray) > 0 {
		failures = append(failures, fmt.Sprintf("stray files in repo root: %s", strings.Join(stray, ", ")))
	} else {
		fmt.Fprintln(stdout, "root tree: 0 stray artifacts")
	}

	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	fmt.Fprintln(stdout, "hygiene: PASS")
	return nil
}

func checkGofmt(rootDir string) ([]string, error) {
	var goFiles []string
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", ".fw":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") {
			if src, readErr := os.ReadFile(p); readErr == nil && requiresNewerGoVersion(string(src), currentGoMinor()) {
				return nil
			}
			rel, err := filepath.Rel(rootDir, p)
			if err != nil {
				return err
			}
			goFiles = append(goFiles, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk Go files: %w", err)
	}
	sort.Strings(goFiles)

	var unformatted []string
	const batchSize = 100
	for i := 0; i < len(goFiles); i += batchSize {
		end := i + batchSize
		if end > len(goFiles) {
			end = len(goFiles)
		}
		args := append([]string{"-l"}, goFiles[i:end]...)
		cmd := exec.Command("gofmt", args...)
		cmd.Dir = rootDir
		var out bytes.Buffer
		var errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("gofmt -l: %w: %s", err, strings.TrimSpace(errBuf.String()))
		}
		for _, line := range strings.Split(out.String(), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				unformatted = append(unformatted, filepath.ToSlash(line))
			}
		}
	}
	return unformatted, nil
}

func isValidSemVer(v string) bool {
	if v == "" {
		return false
	}
	m := strictSemVerRE.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	// SemVer 2.0.0 §9 forbids numeric pre-release identifiers with leading zeroes.
	if m[4] != "" {
		for _, id := range strings.Split(m[4], ".") {
			if len(id) > 1 && id[0] == '0' && isAllDigits(id) {
				return false
			}
		}
	}
	return true
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func readAndValidateVersion(rootDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(rootDir, "VERSION"))
	if err != nil {
		return "", fmt.Errorf("read VERSION: %w", err)
	}
	ver := strings.TrimSpace(string(raw))
	if !isValidSemVer(ver) {
		return "", fmt.Errorf("invalid VERSION %q: must match strict SemVer 2.0.0 (e.g. 0.1.0)", ver)
	}
	return ver, nil
}

func versionMajorMinor(ver string) (string, error) {
	m := strictSemVerRE.FindStringSubmatch(ver)
	if m == nil {
		return "", fmt.Errorf("invalid SemVer %q", ver)
	}
	return m[1] + "." + m[2], nil
}

func checkLLMsTxtVersionSync(rootDir, version string) error {
	majorMinor, err := versionMajorMinor(version)
	if err != nil {
		return err
	}
	llmsPath := filepath.Join(rootDir, "llms.txt")
	raw, err := os.ReadFile(llmsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read llms.txt: %w", err)
	}
	header, _, _ := strings.Cut(string(raw), "\n")
	want := "v" + majorMinor
	if !strings.Contains(header, want) {
		return fmt.Errorf("llms.txt header %q lags VERSION %s (expected %q)", strings.TrimSpace(header), version, want)
	}
	return nil
}

func checkRootGoModZeroDeps(goModPath string) ([]string, error) {
	raw, err := os.ReadFile(goModPath)
	if err != nil {
		return nil, fmt.Errorf("read go.mod: %w", err)
	}
	return findGoModRequires(string(raw))
}

func findGoModRequires(content string) ([]string, error) {
	var requires []string
	var hasModule bool
	var hasGo bool
	inRequireBlock := false

	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if inRequireBlock {
			if line == ")" {
				inRequireBlock = false
				continue
			}
			fields := strings.Fields(line)
			if len(fields) > 0 {
				requires = append(requires, fields[0])
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "module "):
			hasModule = true
		case strings.HasPrefix(line, "go "):
			hasGo = true
		case line == "require (" || strings.HasPrefix(line, "require("):
			inRequireBlock = true
		case strings.HasPrefix(line, "require "):
			rest := strings.TrimSpace(strings.TrimPrefix(line, "require "))
			if strings.HasPrefix(rest, "(") {
				inRequireBlock = true
				rest = strings.TrimSpace(strings.TrimPrefix(rest, "("))
				if rest == ")" {
					inRequireBlock = false
					continue
				}
			}
			if fields := strings.Fields(rest); len(fields) > 0 {
				requires = append(requires, fields[0])
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if !hasModule || !hasGo {
		return nil, errors.New("root go.mod missing module or go directive")
	}
	return requires, nil
}

func findStrayRootFiles(rootDir string) ([]string, error) {
	entries, err := os.ReadDir(rootDir)
	if err != nil {
		return nil, fmt.Errorf("read root dir: %w", err)
	}
	var stray []string
	for _, entry := range entries {
		name := entry.Name()
		if isStrayFileName(name) {
			stray = append(stray, name)
		}
	}
	sort.Strings(stray)
	return stray, nil
}

func isStrayFileName(name string) bool {
	if strings.HasPrefix(name, "$") || name == "css_cov" {
		return true
	}
	lower := strings.ToLower(name)
	for _, ext := range []string{".out", ".exe", ".bak", ".tmp"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// --- wasm-deps ---

type goListPkg struct {
	ImportPath string   `json:"ImportPath"`
	Deps       []string `json:"Deps"`
}

type wasmDepReportRow struct {
	ImportPath string
	TotalDeps  int
	Allowed    []string
	Violations []string
}

func cmdWasmDeps(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("wasm-deps", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	cmdArgs := append([]string{"list", "-json"}, wasmDepsPackages...)
	cmd := exec.Command("go", cmdArgs...)
	cmd.Dir = rootDir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	var out bytes.Buffer
	var errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go list -json (js/wasm): %w: %s", err, strings.TrimSpace(errBuf.String()))
	}

	pkgs, err := decodeGoListPackages(&out)
	if err != nil {
		return err
	}

	rows, failed := auditWasmDeps(pkgs)
	fmt.Fprintf(stdout, "%-36s %6s  %-38s  %s\n", "PACKAGE", "DEPS", "ALLOWED EXCEPTIONS", "VIOLATIONS")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 104))
	for _, r := range rows {
		allowedStr := "-"
		if len(r.Allowed) > 0 {
			allowedStr = strings.Join(r.Allowed, ", ")
		}
		violStr := "OK"
		if len(r.Violations) > 0 {
			violStr = "BANNED: " + strings.Join(r.Violations, ", ")
		}
		fmt.Fprintf(stdout, "%-36s %6d  %-38s  %s\n", r.ImportPath, r.TotalDeps, allowedStr, violStr)
	}

	if len(failed) > 0 {
		return fmt.Errorf("wasm dependency purity violated: %s", strings.Join(failed, "; "))
	}
	fmt.Fprintf(stdout, "wasm-deps: PASS (%d packages checked)\n", len(rows))
	return nil
}

func decodeGoListPackages(r io.Reader) ([]goListPkg, error) {
	dec := json.NewDecoder(r)
	var pkgs []goListPkg
	for {
		var p goListPkg
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list json: %w", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

func auditWasmDeps(pkgs []goListPkg) ([]wasmDepReportRow, []string) {
	bannedSet := make(map[string]bool, len(bannedWasmDeps))
	for _, b := range bannedWasmDeps {
		bannedSet[b] = true
	}

	rows := make([]wasmDepReportRow, 0, len(pkgs))
	var failed []string

	for _, p := range pkgs {
		allow := wasmDepAllowances[p.ImportPath]
		var allowed []string
		var violations []string
		for _, dep := range p.Deps {
			if !bannedSet[dep] {
				continue
			}
			if allow[dep] {
				allowed = append(allowed, dep)
			} else {
				violations = append(violations, dep)
			}
		}
		sort.Strings(allowed)
		sort.Strings(violations)
		rows = append(rows, wasmDepReportRow{
			ImportPath: p.ImportPath,
			TotalDeps:  len(p.Deps),
			Allowed:    allowed,
			Violations: violations,
		})
		if len(violations) > 0 {
			failed = append(failed, fmt.Sprintf("%s imports [%s]", p.ImportPath, strings.Join(violations, ", ")))
		}
	}
	return rows, failed
}

// --- wasm-test ---

func cmdWasmTest(args []string, stdout, stderr io.Writer) error {
	fsFlags := flag.NewFlagSet("wasm-test", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "fw-gowasmexec-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	binName := "gowasmexec"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	execBin := filepath.Join(tmpDir, binName)

	buildCmd := exec.Command("go", "build", "-o", execBin, "./tools/gowasmexec")
	buildCmd.Dir = rootDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build tools/gowasmexec: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	testArgs := append([]string{"test", "-exec", execBin, "-count=1"}, wasmTestPackages...)
	testCmd := exec.Command("go", testArgs...)
	testCmd.Dir = rootDir
	testCmd.Env = cleanWasmTestEnv(os.Environ())
	testCmd.Stdout = stdout
	testCmd.Stderr = stderr
	if err := testCmd.Run(); err != nil {
		return fmt.Errorf("wasm-test failed: %w", err)
	}
	return nil
}

// cleanWasmTestEnv strips unrelated CI/host environment variables so wasm_exec.js
// never overflows its 8 KiB argv+env memory budget when executing Wasm test binaries.
func cleanWasmTestEnv(environ []string) []string {
	keep := map[string]bool{
		"PATH":         true,
		"HOME":         true,
		"USERPROFILE":  true,
		"SYSTEMROOT":   true,
		"WINDIR":       true,
		"TEMP":         true,
		"TMP":          true,
		"TMPDIR":       true,
		"APPDATA":      true,
		"LOCALAPPDATA": true,
		"GOROOT":       true,
		"GOPATH":       true,
		"GOCACHE":      true,
		"GOMODCACHE":   true,
		"GOTMPDIR":     true,
		"GOENV":        true,
	}
	out := make([]string, 0, len(keep)+4)
	for _, entry := range environ {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			continue
		}
		upper := strings.ToUpper(name)
		if upper == "GOOS" || upper == "GOARCH" {
			continue
		}
		if keep[upper] || strings.HasPrefix(upper, "FW_") {
			out = append(out, entry)
		}
	}
	out = append(out, "GOOS=js", "GOARCH=wasm")
	return out
}

// --- simd-test ---

var simdTestPackages = []string{
	"./internal/simdfast",
	"./app",
	"./css",
	"./scale-demo",
}

var simdWasmTestPackages = []string{
	"./internal/simdfast",
	"./css",
}

var simdWasmDepsPackages = []string{
	"./internal/simdfast",
	"./app",
	"./css",
}

func withEnvOverrides(environ []string, overrides ...string) []string {
	overrideKeys := make(map[string]bool, len(overrides))
	for _, ov := range overrides {
		if k, _, ok := strings.Cut(ov, "="); ok && k != "" {
			overrideKeys[strings.ToUpper(k)] = true
		}
	}
	out := make([]string, 0, len(environ)+len(overrides))
	for _, entry := range environ {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		if overrideKeys[strings.ToUpper(k)] {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, overrides...)
	return out
}

func cmdSIMDTest(args []string, stdout, stderr io.Writer) error {
	fsFlags := flag.NewFlagSet("simd-test", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	// 1. Host differential tests with GOEXPERIMENT=simd.
	fmt.Fprintf(stdout, "==> [1/4] Host GOEXPERIMENT=simd differential tests (%s/%s)\n", runtime.GOOS, runtime.GOARCH)
	var hostBuf bytes.Buffer
	hostArgs := append([]string{"test", "-v", "-count=1"}, simdTestPackages...)
	hostCmd := exec.Command("go", hostArgs...)
	hostCmd.Dir = rootDir
	hostCmd.Env = withEnvOverrides(os.Environ(), "GOEXPERIMENT=simd")
	hostCmd.Stdout = io.MultiWriter(stdout, &hostBuf)
	hostCmd.Stderr = stderr
	if err := hostCmd.Run(); err != nil {
		return fmt.Errorf("simd-test host failed: %w", err)
	}
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		if !strings.Contains(hostBuf.String(), "simdfast.Enabled = true") {
			return errors.New("simd-test host: expected simdfast.Enabled = true in test output")
		}
	}

	// 2. Cross-compile GOEXPERIMENT=simd across linux/amd64, linux/arm64, and js/wasm.
	fmt.Fprintln(stdout, "==> [2/4] Cross-compiling GOEXPERIMENT=simd (linux/amd64, linux/arm64, js/wasm)")
	targets := []struct {
		goos   string
		goarch string
	}{
		{goos: "linux", goarch: "amd64"},
		{goos: "linux", goarch: "arm64"},
		{goos: "js", goarch: "wasm"},
	}
	for _, tgt := range targets {
		buildArgs := append([]string{"build"}, simdTestPackages...)
		buildCmd := exec.Command("go", buildArgs...)
		buildCmd.Dir = rootDir
		buildCmd.Env = withEnvOverrides(
			os.Environ(),
			"GOOS="+tgt.goos,
			"GOARCH="+tgt.goarch,
			"GOEXPERIMENT=simd",
		)
		if out, err := buildCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("simd-test cross-build %s/%s failed: %w\n%s", tgt.goos, tgt.goarch, err, strings.TrimSpace(string(out)))
		}
		fmt.Fprintf(stdout, "    cross-build %s/%s (GOEXPERIMENT=simd): PASS\n", tgt.goos, tgt.goarch)
	}

	// 3. Run real Node Wasm simd128 tests via tools/gowasmexec.
	fmt.Fprintln(stdout, "==> [3/4] Running GOOS=js GOARCH=wasm GOEXPERIMENT=simd tests in Node via gowasmexec")
	tmpDir, err := os.MkdirTemp("", "fw-simd-gowasmexec-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	binName := "gowasmexec"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	execBin := filepath.Join(tmpDir, binName)

	buildExecCmd := exec.Command("go", "build", "-o", execBin, "./tools/gowasmexec")
	buildExecCmd.Dir = rootDir
	if out, err := buildExecCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build tools/gowasmexec: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	var wasmBuf bytes.Buffer
	wasmArgs := append([]string{"test", "-v", "-exec", execBin, "-count=1"}, simdWasmTestPackages...)
	wasmCmd := exec.Command("go", wasmArgs...)
	wasmCmd.Dir = rootDir
	wasmCmd.Env = withEnvOverrides(cleanWasmTestEnv(os.Environ()), "GOEXPERIMENT=simd")
	wasmCmd.Stdout = io.MultiWriter(stdout, &wasmBuf)
	wasmCmd.Stderr = stderr
	if err := wasmCmd.Run(); err != nil {
		return fmt.Errorf("simd-test js/wasm failed: %w", err)
	}
	if !strings.Contains(wasmBuf.String(), "simdfast.Enabled = true") {
		return errors.New("simd-test js/wasm: expected simdfast.Enabled = true in Node Wasm simd128 test output")
	}

	// 4. Verify GOEXPERIMENT=simd js/wasm dependency purity (zero banned imports).
	fmt.Fprintln(stdout, "==> [4/4] Verifying GOOS=js GOARCH=wasm GOEXPERIMENT=simd dependency purity")
	listArgs := append([]string{"list", "-json"}, simdWasmDepsPackages...)
	listCmd := exec.Command("go", listArgs...)
	listCmd.Dir = rootDir
	listCmd.Env = withEnvOverrides(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOEXPERIMENT=simd")
	var listOut bytes.Buffer
	var listErr bytes.Buffer
	listCmd.Stdout = &listOut
	listCmd.Stderr = &listErr
	if err := listCmd.Run(); err != nil {
		return fmt.Errorf("simd-test go list -json (js/wasm): %w: %s", err, strings.TrimSpace(listErr.String()))
	}
	pkgs, err := decodeGoListPackages(&listOut)
	if err != nil {
		return err
	}
	rows, failed := auditWasmDeps(pkgs)
	for _, r := range rows {
		status := "OK"
		if len(r.Violations) > 0 {
			status = "BANNED: " + strings.Join(r.Violations, ", ")
		}
		fmt.Fprintf(stdout, "    %-48s %4d deps  %s\n", r.ImportPath, r.TotalDeps, status)
	}
	if len(failed) > 0 {
		return fmt.Errorf("simd-test wasm dependency purity violated: %s", strings.Join(failed, "; "))
	}

	fmt.Fprintln(stdout, "simd-test: PASS")
	return nil
}

// --- wasm-examples ---

type exampleBuildSize struct {
	Name      string
	Pkg       string
	RawBytes  int64
	GzipBytes int64
}

func cmdWasmExamples(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("wasm-examples", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	clientDirs, err := filepath.Glob(filepath.Join(rootDir, "examples", "*", "client"))
	if err != nil {
		return fmt.Errorf("glob examples: %w", err)
	}
	sort.Strings(clientDirs)
	if len(clientDirs) < 10 {
		return fmt.Errorf("expected at least 10 examples/*/client packages, found %d", len(clientDirs))
	}

	tmpDir, err := os.MkdirTemp("", "fw-examples-wasm-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	results := make([]exampleBuildSize, 0, len(clientDirs))
	for _, dir := range clientDirs {
		exName := filepath.Base(filepath.Dir(dir))
		pkg := "./examples/" + exName + "/client"
		outWasm := filepath.Join(tmpDir, exName+".wasm")
		buildTarget := pkg

		buildArgs := []string{"build"}
		// An example with its own go.mod is a nested module outside the root
		// module's package graph, so it must be built from its own directory.
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "go.mod")); statErr == nil {
			buildArgs = append(buildArgs, "-C", filepath.Dir(dir))
			buildTarget = "./client"
		}
		buildArgs = append(buildArgs, "-tags", "production", "-trimpath", "-ldflags=-s -w", "-o", outWasm, buildTarget)
		cmd := exec.Command("go", buildArgs...)
		cmd.Dir = rootDir
		cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("build %s: %w\n%s", pkg, err, strings.TrimSpace(string(out)))
		}

		rawBytes, gzBytes, err := measureFileAndGzip(outWasm)
		_ = os.Remove(outWasm)
		if err != nil {
			return fmt.Errorf("measure %s: %w", pkg, err)
		}
		results = append(results, exampleBuildSize{
			Name:      exName,
			Pkg:       pkg,
			RawBytes:  rawBytes,
			GzipBytes: gzBytes,
		})
	}

	var md strings.Builder
	md.WriteString("### Wasm Example Builds (`-tags production -trimpath -ldflags=\"-s -w\"`)\n\n")
	md.WriteString("| Example | Raw Size | Gzip Size | Status |\n")
	md.WriteString("|---|---:|---:|---|\n")

	fmt.Fprintf(stdout, "%-28s %12s %12s  %s\n", "EXAMPLE", "RAW", "GZIP", "STATUS")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 68))

	var overNotes []string
	var counterResult *exampleBuildSize
	for i := range results {
		r := results[i]
		status := "PASS"
		if r.Name == "01-counter" {
			cp := r
			counterResult = &cp
			var errs []string
			status, errs = evaluateCounterSizeBudget(r.Pkg, r.RawBytes, r.GzipBytes, maxCounterRawSize, maxCounterGzSize)
			overNotes = append(overNotes, errs...)
		}
		rawStr := fmt.Sprintf("%.2f MiB", float64(r.RawBytes)/miB)
		gzStr := fmt.Sprintf("%.2f MiB", float64(r.GzipBytes)/miB)
		fmt.Fprintf(stdout, "%-28s %12s %12s  %s\n", r.Name, rawStr, gzStr, status)
		fmt.Fprintf(&md, "| `%s` | %s (%d B) | %s (%d B) | %s |\n", r.Name, rawStr, r.RawBytes, gzStr, r.GzipBytes, status)
	}
	md.WriteString("\n")

	if counterResult != nil {
		if err := reportCounterSizeAttribution(rootDir, tmpDir, *counterResult, stdout, &md); err != nil {
			fmt.Fprintf(stdout, "warning: 01-counter symbol attribution unavailable: %v\n", err)
		}
	}

	appendStepSummary(md.String())

	// Sizes are reported, never enforced: the maintainer removed every size
	// limit on 2026-12-20. Going over the reference size is noted, not failed.
	if len(overNotes) > 0 {
		fmt.Fprintf(stdout, "note: over the reference size: %s\n", strings.Join(overNotes, "; "))
	}
	fmt.Fprintf(stdout, "wasm-examples: PASS (%d examples built)\n", len(results))
	return nil
}

func evaluateCounterSizeBudget(pkg string, rawBytes, gzBytes, maxRaw, maxGz int64) (string, []string) {
	var parts []string
	var errs []string
	if rawBytes > maxRaw {
		parts = append(parts, fmt.Sprintf("raw %.3f > %.2f MiB", float64(rawBytes)/miB, float64(maxRaw)/miB))
		errs = append(errs, fmt.Sprintf("%s raw=%d B (%.3f MiB) > max=%d B (%.2f MiB)",
			pkg, rawBytes, float64(rawBytes)/miB, maxRaw, float64(maxRaw)/miB))
	}
	if gzBytes > maxGz {
		parts = append(parts, fmt.Sprintf("gzip %.3f > %.2f MiB", float64(gzBytes)/miB, float64(maxGz)/miB))
		errs = append(errs, fmt.Sprintf("%s gzip=%d B (%.3f MiB) > max=%d B (%.2f MiB)",
			pkg, gzBytes, float64(gzBytes)/miB, maxGz, float64(maxGz)/miB))
	}
	if len(parts) > 0 {
		return "OVER (" + strings.Join(parts, "; ") + ")", errs
	}
	return "PASS", nil
}

func reportCounterSizeAttribution(rootDir, tmpDir string, r exampleBuildSize, stdout io.Writer, md *strings.Builder) error {
	rawDelta := maxCounterRawSize - r.RawBytes
	gzDelta := maxCounterGzSize - r.GzipBytes
	fmt.Fprintf(stdout, "\n01-counter size against the reference (report only):\n")
	fmt.Fprintf(stdout, "  Raw : %9d B (%.3f MiB) / budget %9d B (%.2f MiB) [headroom %+d B]\n",
		r.RawBytes, float64(r.RawBytes)/miB, maxCounterRawSize, float64(maxCounterRawSize)/miB, rawDelta)
	fmt.Fprintf(stdout, "  Gzip: %9d B (%.3f MiB) / budget %9d B (%.2f MiB) [headroom %+d B]\n",
		r.GzipBytes, float64(r.GzipBytes)/miB, maxCounterGzSize, float64(maxCounterGzSize)/miB, gzDelta)

	wasmEnv := append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	depsCmd := exec.Command("go", "list", "-deps", "-tags", "production", r.Pkg)
	depsCmd.Dir = rootDir
	depsCmd.Env = wasmEnv
	depsOut, err := depsCmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go list -deps %s: %w", r.Pkg, err)
	}
	var knownPkgs []string
	for _, line := range strings.Split(string(depsOut), "\n") {
		if p := strings.TrimSpace(line); p != "" {
			knownPkgs = append(knownPkgs, p)
		}
	}

	unstrippedWasm := filepath.Join(tmpDir, "01-counter-unstripped.wasm")
	buildCmd := exec.Command("go", "build", "-tags", "production", "-trimpath", "-o", unstrippedWasm, r.Pkg)
	buildCmd.Dir = rootDir
	buildCmd.Env = wasmEnv
	if out, err := buildCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build unstripped %s: %w: %s", r.Pkg, err, strings.TrimSpace(string(out)))
	}
	defer func() { _ = os.Remove(unstrippedWasm) }()

	rows, totalSymBytes, err := attributeWasmSymbols(unstrippedWasm, knownPkgs)
	if err != nil {
		return err
	}
	limit := 10
	if len(rows) < limit {
		limit = len(rows)
	}
	fmt.Fprintf(stdout, "\nTop-%d Package Code Attribution for 01-counter (%d deps, %.1f KiB attributed):\n",
		limit, len(knownPkgs), float64(totalSymBytes)/1024.0)
	fmt.Fprintf(stdout, "%-52s %10s %8s %7s\n", "PACKAGE", "BYTES", "SYMS", "SHARE")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 82))
	if md != nil {
		fmt.Fprintf(md, "#### `01-counter` Size (report only) & Top-%d Package Attribution\n\n", limit)
		fmt.Fprintf(md, "- **Raw**: `%d B` (`%.3f MiB`) / budget `%d B` (`%.2f MiB`), headroom `%+d B`\n",
			r.RawBytes, float64(r.RawBytes)/miB, maxCounterRawSize, float64(maxCounterRawSize)/miB, rawDelta)
		fmt.Fprintf(md, "- **Gzip**: `%d B` (`%.3f MiB`) / budget `%d B` (`%.2f MiB`), headroom `%+d B`\n\n",
			r.GzipBytes, float64(r.GzipBytes)/miB, maxCounterGzSize, float64(maxCounterGzSize)/miB, gzDelta)
		md.WriteString("| Package | Code Bytes | Symbols | Share |\n|---|---:|---:|---:|\n")
	}
	for i := 0; i < limit; i++ {
		row := rows[i]
		share := 0.0
		if totalSymBytes > 0 {
			share = 100.0 * float64(row.Bytes) / float64(totalSymBytes)
		}
		fmt.Fprintf(stdout, "%-52s %10d %8d %6.1f%%\n", row.Pkg, row.Bytes, row.Count, share)
		if md != nil {
			fmt.Fprintf(md, "| `%s` | %d | %d | %.1f%% |\n", row.Pkg, row.Bytes, row.Count, share)
		}
	}
	if md != nil {
		md.WriteString("\n")
	}
	return nil
}

func measureFileAndGzip(filePath string) (int64, int64, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return 0, 0, err
	}
	var gzBuf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		return 0, 0, err
	}
	if _, err := gz.Write(data); err != nil {
		return 0, 0, err
	}
	if err := gz.Close(); err != nil {
		return 0, 0, err
	}
	return int64(len(data)), int64(gzBuf.Len()), nil
}

// --- coverage ---

type pkgCoverage struct {
	Pkg     string
	Stmts   int64
	Covered int64
}

func (c pkgCoverage) Pct() float64 {
	if c.Stmts == 0 {
		return 0
	}
	return 100.0 * float64(c.Covered) / float64(c.Stmts)
}

func cmdCoverage(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("coverage", flag.ContinueOnError)
	profilePath := fsFlags.String("profile", "", "path to go test -coverprofile output")
	alsoCovered := fsFlags.String("also-covered", "", "comma-separated coverprofiles of other builds (such as -tags fwdev): a statement block of --profile that any of them ran counts as covered")
	minPct := fsFlags.Float64("min", 80.0, "minimum required total statement coverage percentage")
	coreMin := fsFlags.Float64("core-min", 0, "per-package minimum for the coreFloorPkgs list (0: not enforced)")
	securityMin := fsFlags.Float64("security-min", 0, "per-package minimum for the securityFloorPkgs list (0: not enforced)")
	excludeFlag := fsFlags.String("exclude", "", "comma-separated relative package path prefixes to exclude from the coverage gate (e.g. examples/,site,scale-demo)")
	ratchetPath := fsFlags.String("ratchet", "", "baseline JSON file (package -> percent): fail when a package drops below it or below its floor once the baseline had reached it")
	ratchetTolerance := fsFlags.Float64("ratchet-tolerance", 0.5, "percentage points a package may drop below its baseline before --ratchet fails")
	updateBaseline := fsFlags.Bool("update-baseline", false, "rewrite the --ratchet baseline file from this profile instead of checking it")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*profilePath) == "" {
		return errors.New("--profile is required")
	}
	if *updateBaseline && strings.TrimSpace(*ratchetPath) == "" {
		return errors.New("--update-baseline requires --ratchet=<baseline file>")
	}

	raw, err := os.ReadFile(*profilePath)
	if err != nil {
		return fmt.Errorf("read coverage profile: %w", err)
	}
	profile := string(raw)
	for _, part := range strings.Split(*alsoCovered, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		extra, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read --also-covered profile: %w", err)
		}
		profile, err = creditCoverage(profile, string(extra))
		if err != nil {
			return fmt.Errorf("--also-covered %s: %w", p, err)
		}
	}
	allRows, _, err := parseCoverProfile(profile)
	if err != nil {
		return err
	}

	var excludes []string
	for _, part := range strings.Split(*excludeFlag, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			excludes = append(excludes, p)
		}
	}

	rows := make([]pkgCoverage, 0, len(allRows))
	total := pkgCoverage{Pkg: "TOTAL"}
	excludedCount := 0
	for _, r := range allRows {
		if matchesCoverageExclude(r.Pkg, excludes) {
			excludedCount++
			continue
		}
		rows = append(rows, r)
		total.Stmts += r.Stmts
		total.Covered += r.Covered
	}
	if total.Stmts == 0 {
		return errors.New("coverage profile contains 0 statements")
	}

	var md strings.Builder
	md.WriteString(fmt.Sprintf("### Native Go Statement Coverage (Floor: %.1f%%)\n\n", *minPct))
	if excludedCount > 0 {
		md.WriteString(fmt.Sprintf("_Excluded %d non-library package(s) matching `--exclude=%s`._\n\n", excludedCount, *excludeFlag))
	}
	md.WriteString("| Package | Statements | Covered | Coverage |\n")
	md.WriteString("|---|---:|---:|---:|\n")

	fmt.Fprintf(stdout, "%-48s %8s %8s %9s\n", "PACKAGE", "STMTS", "COVERED", "COVERAGE")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 78))
	for _, r := range rows {
		fmt.Fprintf(stdout, "%-48s %8d %8d %8.1f%%\n", r.Pkg, r.Stmts, r.Covered, r.Pct())
		fmt.Fprintf(&md, "| `%s` | %d | %d | %.1f%% |\n", r.Pkg, r.Stmts, r.Covered, r.Pct())
	}
	var floorFailures []string
	for _, r := range rows {
		if *ratchetPath != "" {
			// The ratchet applies each floor once the baseline has reached it.
			break
		}
		floor := packageCoverageFloor(r.Pkg, *coreMin, *securityMin)
		if floor > 0 && r.Pct() < floor {
			floorFailures = append(floorFailures, fmt.Sprintf("%s %.1f%% < %.1f%%", r.Pkg, r.Pct(), floor))
		}
	}
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 78))
	fmt.Fprintf(stdout, "%-48s %8d %8d %8.1f%% (min %.1f%%)\n", "TOTAL", total.Stmts, total.Covered, total.Pct(), *minPct)
	fmt.Fprintf(&md, "| **TOTAL** | **%d** | **%d** | **%.1f%%** |\n\n", total.Stmts, total.Covered, total.Pct())
	appendStepSummary(md.String())

	if *updateBaseline {
		b := newCoverageBaseline(rows)
		if err := writeCoverageBaseline(*ratchetPath, b); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "coverage: wrote %d package baselines to %s\n", len(b), *ratchetPath)
		return nil
	}
	if total.Pct() < *minPct {
		return fmt.Errorf("total statement coverage %.2f%% is below minimum %.2f%%", total.Pct(), *minPct)
	}
	if *ratchetPath != "" {
		baseline, err := loadCoverageBaseline(*ratchetPath)
		if err != nil {
			return err
		}
		res := checkCoverageRatchet(rows, baseline, *ratchetTolerance, *coreMin, *securityMin)
		if err := reportCoverageRatchet(stdout, res, *ratchetPath); err != nil {
			return err
		}
	}
	if len(floorFailures) > 0 {
		return fmt.Errorf("per-package coverage below floor: %s", strings.Join(floorFailures, "; "))
	}
	fmt.Fprintf(stdout, "coverage: PASS (%.1f%% >= %.1f%%)\n", total.Pct(), *minPct)
	return nil
}

// coreFloorPkgs lists the core framework packages held to the per-package
// core floor (AGENTS.md section 7.5). Paths are relative to the module root.
var coreFloorPkgs = []string{"a11y", "anim", "app", "column", "db", "flags", "h", "head", "i18n", "parallel", "router", "rpc", "rx", "testkit", "virtual"}

// securityFloorPkgs lists the parser and security packages held to the
// per-package security floor (AGENTS.md section 7.5). Paths are relative to
// the module root.
var securityFloorPkgs = []string{"auth", "content", "css", "css/tw", "fwerr", "replay", "sanitize", "validate"}

// packageCoverageFloor returns the per-package minimum for pkg, or 0 when the
// package is on neither list or its floor is disabled. Security packages take
// precedence over core packages.
func packageCoverageFloor(pkg string, coreMin, securityMin float64) float64 {
	rel := strings.TrimPrefix(pkg, "github.com/monstercameron/GoWebFrameWerks/")
	if slices.Contains(securityFloorPkgs, rel) {
		return securityMin
	}
	if slices.Contains(coreFloorPkgs, rel) {
		return coreMin
	}
	return 0
}

func matchesCoverageExclude(pkg string, excludes []string) bool {
	if len(excludes) == 0 {
		return false
	}
	const modPrefix = "github.com/monstercameron/GoWebFrameWerks/"
	rel := strings.TrimPrefix(pkg, modPrefix)
	for _, ex := range excludes {
		if strings.HasSuffix(ex, "/") {
			if strings.HasPrefix(rel, ex) || strings.HasPrefix(pkg, ex) {
				return true
			}
			continue
		}
		if rel == ex || strings.HasPrefix(rel, ex+"/") || pkg == ex || strings.HasPrefix(pkg, ex+"/") {
			return true
		}
	}
	return false
}

func parseCoverProfile(content string) ([]pkgCoverage, pkgCoverage, error) {
	type blockKey struct {
		file string
		span string
	}
	type blockVal struct {
		stmts int64
		count int64
	}
	blocks := make(map[blockKey]blockVal)

	sc := bufio.NewScanner(strings.NewReader(content))
	sawMode := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "mode:") {
			sawMode = true
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, pkgCoverage{}, fmt.Errorf("malformed coverage line %q", line)
		}
		colonIdx := strings.LastIndexByte(fields[0], ':')
		if colonIdx <= 0 {
			return nil, pkgCoverage{}, fmt.Errorf("malformed coverage target %q", fields[0])
		}
		file := fields[0][:colonIdx]
		span := fields[0][colonIdx+1:]
		stmts, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return nil, pkgCoverage{}, fmt.Errorf("parse statement count in %q: %w", line, err)
		}
		count, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			return nil, pkgCoverage{}, fmt.Errorf("parse hit count in %q: %w", line, err)
		}
		if stmts < 0 || count < 0 {
			return nil, pkgCoverage{}, fmt.Errorf("negative count in coverage line %q", line)
		}
		key := blockKey{file: file, span: span}
		prev := blocks[key]
		if stmts > prev.stmts {
			prev.stmts = stmts
		}
		if count > prev.count {
			prev.count = count
		}
		blocks[key] = prev
	}
	if err := sc.Err(); err != nil {
		return nil, pkgCoverage{}, err
	}
	if !sawMode {
		return nil, pkgCoverage{}, errors.New("coverage profile missing mode header")
	}

	byPkg := make(map[string]*pkgCoverage)
	var total pkgCoverage
	total.Pkg = "TOTAL"
	for k, v := range blocks {
		pkg := path.Dir(filepath.ToSlash(k.file))
		entry, ok := byPkg[pkg]
		if !ok {
			entry = &pkgCoverage{Pkg: pkg}
			byPkg[pkg] = entry
		}
		entry.Stmts += v.stmts
		total.Stmts += v.stmts
		if v.count > 0 {
			entry.Covered += v.stmts
			total.Covered += v.stmts
		}
	}

	rows := make([]pkgCoverage, 0, len(byPkg))
	for _, entry := range byPkg {
		rows = append(rows, *entry)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Pkg < rows[j].Pkg })
	return rows, total, nil
}

// --- verify-tag ---

func cmdVerifyTag(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("verify-tag", flag.ContinueOnError)
	rootFlag := fsFlags.String("root", ".", "repository root directory")
	tagFlag := fsFlags.String("tag", "", "git tag to verify (e.g. v0.1.0)")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	rootDir, err := filepath.Abs(*rootFlag)
	if err != nil {
		return err
	}

	tag := strings.TrimSpace(*tagFlag)
	if tag == "" {
		return errors.New("--tag is required")
	}
	if !strings.HasPrefix(tag, "v") {
		return fmt.Errorf("tag %q must start with 'v'", tag)
	}
	tagVer := strings.TrimPrefix(tag, "v")
	if !isValidSemVer(tagVer) {
		return fmt.Errorf("tag %q does not contain a valid SemVer 2.0.0 version", tag)
	}

	fileVer, err := readAndValidateVersion(rootDir)
	if err != nil {
		return err
	}
	if tagVer != fileVer {
		return fmt.Errorf("tag %q does not match VERSION file %q (expected v%s)", tag, fileVer, fileVer)
	}
	fmt.Fprintf(stdout, "verify-tag: PASS (%s matches VERSION %s)\n", tag, fileVer)
	return nil
}

// --- bench-report ---

type benchCompareFile struct {
	Timestamp  string                     `json:"timestamp"`
	AllPassed  bool                       `json:"allPassed"`
	React      benchTargetReport          `json:"react"`
	Comparison map[string]benchComparison `json:"comparison"`
}

type benchTargetReport struct {
	Scenarios map[string]json.RawMessage `json:"scenarios"`
}

type benchComparison struct {
	ReactMedianMs float64 `json:"reactMedianMs"`
	ReactP95Ms    float64 `json:"reactP95Ms"`
	FWMedianMs    float64 `json:"fwMedianMs"`
	FWP95Ms       float64 `json:"fwP95Ms"`
	SpeedupRatio  float64 `json:"speedupRatio"`
	DOMParity     bool    `json:"domParity"`
	Passed        bool    `json:"passed"`
	Error         string  `json:"error,omitempty"`
}

func cmdBenchReport(args []string, stdout io.Writer) error {
	fsFlags := flag.NewFlagSet("bench-report", flag.ContinueOnError)
	comparePath := fsFlags.String("compare", "bench/vs-react/results-compare.json", "path to results-compare.json")
	strict2x := fsFlags.Bool("strict-2x", false, "require >= 2.0x speedup on every scenario")
	parityOnly := fsFlags.Bool("parity-only", false, "enforce strict 23/23 DOM parity without failing on <1.0x vs React (pair with bench-gate for mount regression gating)")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}

	raw, err := os.ReadFile(*comparePath)
	if err != nil {
		return fmt.Errorf("read bench compare file: %w", err)
	}
	return evaluateBenchReportWithMode(raw, *strict2x, *parityOnly, stdout)
}

func evaluateBenchReport(raw []byte, strict2x bool, stdout io.Writer) error {
	return evaluateBenchReportWithMode(raw, strict2x, false, stdout)
}

func evaluateBenchReportWithMode(raw []byte, strict2x bool, parityOnly bool, stdout io.Writer) error {
	var rep benchCompareFile
	if err := json.Unmarshal(raw, &rep); err != nil {
		return fmt.Errorf("parse bench compare json: %w", err)
	}
	if len(rep.Comparison) == 0 {
		return errors.New("bench comparison report contains 0 scenarios")
	}

	names := make([]string, 0, len(rep.Comparison))
	for name := range rep.Comparison {
		names = append(names, name)
	}
	sort.Strings(names)

	var md strings.Builder
	mode := "VM-safe (>= 1.0x median, strict DOM parity)"
	if parityOnly && !strict2x {
		mode = "strict DOM parity + honest speedup telemetry (use bench-gate for regression gating)"
	} else if strict2x {
		mode = "strict (>= 2.0x median on all scenarios, strict DOM parity)"
	}
	md.WriteString(fmt.Sprintf("### GoWebFrameWerks vs React 19.2.4 (%s)\n\n", mode))
	md.WriteString("| Scenario | React (ms) | FW (ms) | Speedup | Parity | Status |\n")
	md.WriteString("|---|---:|---:|---:|---|---|\n")

	fmt.Fprintf(stdout, "%-28s %10s %10s %9s %8s  %s\n", "SCENARIO", "REACT(ms)", "FW(ms)", "SPEEDUP", "PARITY", "STATUS")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 82))

	var parityFails []string
	var speedFails []string
	warnCount := 0

	for _, name := range names {
		c := rep.Comparison[name]
		if c.Error != "" {
			parityFails = append(parityFails, fmt.Sprintf("%s (%s)", name, c.Error))
			fmt.Fprintf(stdout, "%-28s %10s %10s %9s %8s  FAIL (%s)\n", name, "-", "-", "-", "ERR", c.Error)
			fmt.Fprintf(&md, "| `%s` | - | - | - | ERR | FAIL (%s) |\n", name, c.Error)
			continue
		}

		parityStr := "OK"
		if !c.DOMParity {
			parityStr = "DIFF"
			parityFails = append(parityFails, name)
		}

		status := "PASS"
		switch {
		case !c.DOMParity:
			status = "FAIL (parity)"
		case c.SpeedupRatio < 1.0:
			if parityOnly && !strict2x {
				status = "WARN (<1.0x)"
				warnCount++
			} else {
				status = "FAIL (<1.0x)"
				speedFails = append(speedFails, fmt.Sprintf("%s=%.2fx", name, c.SpeedupRatio))
			}
		case c.SpeedupRatio < 2.0:
			if strict2x {
				status = "FAIL (<2.0x)"
				speedFails = append(speedFails, fmt.Sprintf("%s=%.2fx", name, c.SpeedupRatio))
			} else {
				status = "WARN (<2.0x)"
				warnCount++
			}
		}

		fmt.Fprintf(stdout, "%-28s %10.3f %10.3f %8.2fx %8s  %s\n",
			name, c.ReactMedianMs, c.FWMedianMs, c.SpeedupRatio, parityStr, status)
		fmt.Fprintf(&md, "| `%s` | %.3f | %.3f | %.2fx | %s | %s |\n",
			name, c.ReactMedianMs, c.FWMedianMs, c.SpeedupRatio, parityStr, status)
	}
	md.WriteString("\n")
	appendStepSummary(md.String())

	if len(parityFails) > 0 {
		return fmt.Errorf("DOM checksum parity failed on %d scenario(s): %s", len(parityFails), strings.Join(parityFails, ", "))
	}
	if len(speedFails) > 0 {
		return fmt.Errorf("speedup gate failed (%s): %s", mode, strings.Join(speedFails, ", "))
	}
	fmt.Fprintf(stdout, "bench-report: PASS (%d scenarios, %d <2.0x warnings)\n", len(names), warnCount)
	return nil
}

func appendStepSummary(markdown string) {
	summaryPath := strings.TrimSpace(os.Getenv("GITHUB_STEP_SUMMARY"))
	if summaryPath == "" {
		return
	}
	f, err := os.OpenFile(summaryPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = io.WriteString(f, markdown)
}
