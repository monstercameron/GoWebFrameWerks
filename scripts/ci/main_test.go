//go:build !js || !wasm

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestIsValidSemVer(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{input: "0.1.0", want: true},
		{input: "1.0.0", want: true},
		{input: "1.2.3-alpha.1", want: true},
		{input: "2.10.4-rc-1+build.42", want: true},
		{input: "", want: false},
		{input: "v0.1.0", want: false},
		{input: "01.0.0", want: false},
		{input: "1.02.0", want: false},
		{input: "1.0", want: false},
		{input: "1.0.0-", want: false},
		{input: "1.0.0-alpha..1", want: false},
		{input: "1.0.0-01", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			got := isValidSemVer(tc.input)
			if got != tc.want {
				t.Fatalf("isValidSemVer(%q): got %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

func TestFindGoModRequires(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    []string
		wantErr bool
	}{
		{
			name:    "stdlib only",
			content: "module gowebframewerks\n\ngo 1.25.0\n",
			want:    nil,
		},
		{
			name:    "commented require ignored",
			content: "module gowebframewerks\n\ngo 1.25.0\n// require github.com/pkg/errors v0.9.1\n",
			want:    nil,
		},
		{
			name:    "single line require",
			content: "module gowebframewerks\n\ngo 1.25.0\nrequire github.com/fsnotify/fsnotify v1.10.1\n",
			want:    []string{"github.com/fsnotify/fsnotify"},
		},
		{
			name: "block require",
			content: `module gowebframewerks

go 1.25.0

require (
	github.com/andybalholm/brotli v1.3.0 // indirect
	golang.org/x/sys v0.13.0
)
`,
			want: []string{"github.com/andybalholm/brotli", "golang.org/x/sys"},
		},
		{
			name:    "missing module directive",
			content: "go 1.25.0\n",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := findGoModRequires(tc.content)
			if tc.wantErr {
				if err == nil {
					t.Fatal("findGoModRequires: got nil error, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("findGoModRequires: unexpected error: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("requires len: got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("requires[%d]: got %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestFindStrayRootFiles(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module gowebframewerks\n\ngo 1.25.0\n")
	writeTestFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")
	writeTestFile(t, filepath.Join(dir, "README.md"), "# ok\n")

	got, err := findStrayRootFiles(dir)
	if err != nil {
		t.Fatalf("findStrayRootFiles clean: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("clean dir stray files: got %v, want empty", got)
	}

	strayNames := []string{"$lock", "coverage.out", "fw.exe", "notes.bak", "scratch.tmp", "css_cov"}
	for _, name := range strayNames {
		writeTestFile(t, filepath.Join(dir, name), "x")
	}

	got, err = findStrayRootFiles(dir)
	if err != nil {
		t.Fatalf("findStrayRootFiles dirty: %v", err)
	}
	if len(got) != len(strayNames) {
		t.Fatalf("dirty dir stray files: got %v (len %d), want len %d", got, len(got), len(strayNames))
	}
}

func TestCmdHygiene(t *testing.T) {
	t.Run("passes on clean repo", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "go.mod"), "module example\n\ngo 1.25.0\n")
		writeTestFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")
		writeTestFile(t, filepath.Join(dir, "pkg", "ok.go"), "package pkg\n\nfunc Hello() string { return \"hi\" }\n")

		var out bytes.Buffer
		if err := cmdHygiene([]string{"--root=" + dir}, &out); err != nil {
			t.Fatalf("cmdHygiene clean: got err %v, want nil\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "hygiene: PASS") {
			t.Fatalf("expected hygiene: PASS in output, got:\n%s", out.String())
		}
	})

	t.Run("fails on unformatted go and stray file", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "go.mod"), "module example\n\ngo 1.25.0\n")
		writeTestFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")
		writeTestFile(t, filepath.Join(dir, "pkg", "bad.go"), "package pkg\nfunc   Bad( ){}\n")
		writeTestFile(t, filepath.Join(dir, "debug.tmp"), "junk")

		var out bytes.Buffer
		err := cmdHygiene([]string{"--root=" + dir}, &out)
		if err == nil {
			t.Fatal("cmdHygiene dirty: got nil, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "pkg/bad.go") {
			t.Errorf("error missing unformatted file pkg/bad.go: %s", msg)
		}
		if !strings.Contains(msg, "debug.tmp") {
			t.Errorf("error missing stray file debug.tmp: %s", msg)
		}
	})

	t.Run("enforces llms.txt version sync when present", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "go.mod"), "module example\n\ngo 1.25.0\n")
		writeTestFile(t, filepath.Join(dir, "VERSION"), "1.2.0\n")
		writeTestFile(t, filepath.Join(dir, "llms.txt"), "# GoWebFrameWerks (`llms.txt` — `v1.1`)\n")

		var out bytes.Buffer
		err := cmdHygiene([]string{"--root=" + dir}, &out)
		if err == nil {
			t.Fatal("cmdHygiene stale llms.txt: got nil, want error")
		}
		if !strings.Contains(err.Error(), "llms.txt") || !strings.Contains(err.Error(), "v1.2") {
			t.Fatalf("unexpected error: %v", err)
		}

		writeTestFile(t, filepath.Join(dir, "llms.txt"), "# GoWebFrameWerks (`llms.txt` — `v1.2.0`)\n")
		out.Reset()
		if err := cmdHygiene([]string{"--root=" + dir}, &out); err != nil {
			t.Fatalf("cmdHygiene synced llms.txt: got err %v, want nil\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "llms.txt: synced to VERSION v1.2") {
			t.Fatalf("expected llms.txt sync confirmation, got:\n%s", out.String())
		}
	})
}

func TestAuditWasmDeps(t *testing.T) {
	cases := []struct {
		name     string
		pkgs     []goListPkg
		wantFail bool
		wantSub  string
	}{
		{
			name: "pure core and allowed rpc pass",
			pkgs: []goListPkg{
				{ImportPath: "github.com/monstercameron/GoWebFrameWerks/rx", Deps: []string{"errors", "strconv", "sync"}},
				{ImportPath: "github.com/monstercameron/GoWebFrameWerks/app", Deps: []string{"github.com/monstercameron/GoWebFrameWerks/rx", "syscall/js"}},
				{ImportPath: "github.com/monstercameron/GoWebFrameWerks/rpc", Deps: []string{"encoding/json", "encoding/json/v2", "fmt", "reflect"}},
			},
			wantFail: false,
		},
		{
			name: "core package importing reflect fails",
			pkgs: []goListPkg{
				{ImportPath: "github.com/monstercameron/GoWebFrameWerks/rx", Deps: []string{"errors", "reflect"}},
			},
			wantFail: true,
			wantSub:  "github.com/monstercameron/GoWebFrameWerks/rx imports [reflect]",
		},
		{
			name: "rpc importing net/http fails",
			pkgs: []goListPkg{
				{ImportPath: "github.com/monstercameron/GoWebFrameWerks/rpc", Deps: []string{"encoding/json", "net/http"}},
			},
			wantFail: true,
			wantSub:  "github.com/monstercameron/GoWebFrameWerks/rpc imports [net/http]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, failed := auditWasmDeps(tc.pkgs)
			if len(rows) != len(tc.pkgs) {
				t.Fatalf("rows len: got %d, want %d", len(rows), len(tc.pkgs))
			}
			if tc.wantFail && len(failed) == 0 {
				t.Fatal("auditWasmDeps: got 0 failures, want failure")
			}
			if !tc.wantFail && len(failed) > 0 {
				t.Fatalf("auditWasmDeps: got failures %v, want none", failed)
			}
			if tc.wantSub != "" && !strings.Contains(strings.Join(failed, "; "), tc.wantSub) {
				t.Fatalf("failures %v missing %q", failed, tc.wantSub)
			}
		})
	}
}

func TestDecodeGoListPackages(t *testing.T) {
	stream := `{"ImportPath":"github.com/monstercameron/GoWebFrameWerks/rx","Deps":["errors"]}
{"ImportPath":"github.com/monstercameron/GoWebFrameWerks/h","Deps":["github.com/monstercameron/GoWebFrameWerks/rx","strings"]}`
	pkgs, err := decodeGoListPackages(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("decodeGoListPackages: %v", err)
	}
	if len(pkgs) != 2 || pkgs[0].ImportPath != "github.com/monstercameron/GoWebFrameWerks/rx" || pkgs[1].ImportPath != "github.com/monstercameron/GoWebFrameWerks/h" {
		t.Fatalf("decoded packages mismatch: %+v", pkgs)
	}
}

func TestParseAndCheckCoverage(t *testing.T) {
	profile := `mode: atomic
github.com/monstercameron/GoWebFrameWerks/rx/signal.go:10.1,15.2 4 1
github.com/monstercameron/GoWebFrameWerks/rx/signal.go:10.1,15.2 4 0
github.com/monstercameron/GoWebFrameWerks/rx/signal.go:17.1,20.2 1 0
github.com/monstercameron/GoWebFrameWerks/h/elem.go:5.1,12.2 5 3
`
	rows, total, err := parseCoverProfile(profile)
	if err != nil {
		t.Fatalf("parseCoverProfile: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("package count: got %d, want 2", len(rows))
	}
	if total.Stmts != 10 || total.Covered != 9 {
		t.Fatalf("total coverage: got %d/%d, want 9/10", total.Covered, total.Stmts)
	}

	dir := t.TempDir()
	profPath := filepath.Join(dir, "cov.out")
	summaryPath := filepath.Join(dir, "summary.md")
	writeTestFile(t, profPath, profile)
	t.Setenv("GITHUB_STEP_SUMMARY", summaryPath)

	var out bytes.Buffer
	if err := cmdCoverage([]string{"--profile=" + profPath, "--min=85"}, &out); err != nil {
		t.Fatalf("cmdCoverage min=85: got err %v, want nil", err)
	}
	summaryBytes, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("read summary: %v", err)
	}
	if !strings.Contains(string(summaryBytes), "90.0%") {
		t.Fatalf("summary missing 90.0%% total:\n%s", string(summaryBytes))
	}

	out.Reset()
	if err := cmdCoverage([]string{"--profile=" + profPath, "--min=95"}, &out); err == nil {
		t.Fatal("cmdCoverage min=95: got nil, want error")
	}

	profileWithNonLib := profile + "github.com/monstercameron/GoWebFrameWerks/site/pages.go:1.1,50.2 100 0\ngithub.com/monstercameron/GoWebFrameWerks/examples/01-counter/server/main.go:1.1,10.2 10 0\n"
	profExPath := filepath.Join(dir, "cov_ex.out")
	writeTestFile(t, profExPath, profileWithNonLib)
	out.Reset()
	if err := cmdCoverage([]string{"--profile=" + profExPath, "--min=85", "--exclude=site,examples/"}, &out); err != nil {
		t.Fatalf("cmdCoverage with --exclude: got err %v, want nil\n%s", err, out.String())
	}
}

func TestPackageCoverageFloor(t *testing.T) {
	const mod = "github.com/monstercameron/GoWebFrameWerks/"
	cases := []struct {
		name    string
		pkg     string
		wantMin float64
	}{
		{name: "security package uses security floor", pkg: mod + "validate", wantMin: 95},
		{name: "security nested package uses security floor", pkg: mod + "css/tw", wantMin: 95},
		{name: "core package uses core floor", pkg: mod + "rx", wantMin: 85},
		{name: "unlisted package has no floor", pkg: mod + "sim", wantMin: 0},
		{name: "internal package has no floor", pkg: mod + "internal/pagelife", wantMin: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := packageCoverageFloor(tc.pkg, 85, 95)
			if got != tc.wantMin {
				t.Fatalf("packageCoverageFloor(%q): got %v, want %v", tc.pkg, got, tc.wantMin)
			}
		})
	}
}

func TestCmdCoveragePerPackageFloor(t *testing.T) {
	const mod = "github.com/monstercameron/GoWebFrameWerks/"
	profile := "mode: set\n" +
		mod + "validate/v.go:1.1,10.2 10 0\n" +
		mod + "rx/signal.go:1.1,10.2 10 1\n"
	dir := t.TempDir()
	profPath := filepath.Join(dir, "cov.out")
	writeTestFile(t, profPath, profile)
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(dir, "summary.md"))

	var out bytes.Buffer
	if err := cmdCoverage([]string{"--profile=" + profPath, "--min=40"}, &out); err != nil {
		t.Fatalf("no floors: got err %v, want nil", err)
	}
	out.Reset()
	err := cmdCoverage([]string{"--profile=" + profPath, "--min=40", "--core-min=85", "--security-min=95"}, &out)
	if err == nil || !strings.Contains(err.Error(), mod+"validate 0.0% < 95.0%") {
		t.Fatalf("security floor: got err %v, want validate floor failure", err)
	}
	if strings.Contains(err.Error(), mod+"rx") {
		t.Fatalf("core floor: got err %v, want rx (100%%) to pass", err)
	}
}

func TestCmdVerifyTag(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")

	cases := []struct {
		name    string
		tag     string
		wantErr bool
	}{
		{name: "matching tag", tag: "v0.1.0", wantErr: false},
		{name: "missing v prefix", tag: "0.1.0", wantErr: true},
		{name: "version mismatch", tag: "v0.2.0", wantErr: true},
		{name: "invalid semver", tag: "v01.1.0", wantErr: true},
		{name: "empty tag", tag: "", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := cmdVerifyTag([]string{"--root=" + dir, "--tag=" + tc.tag}, &out)
			if tc.wantErr && err == nil {
				t.Fatalf("cmdVerifyTag(%q): got nil, want error", tc.tag)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("cmdVerifyTag(%q): got err %v, want nil", tc.tag, err)
			}
		})
	}
}

func TestEvaluateBenchReport(t *testing.T) {
	t.Run("strict_2x=false warns on 1.5x and passes", func(t *testing.T) {
		payload := []byte(`{
			"allPassed": false,
			"comparison": {
				"fast": {"reactMedianMs": 10, "fwMedianMs": 2, "speedupRatio": 5.0, "domParity": true, "passed": true},
				"warn": {"reactMedianMs": 6, "fwMedianMs": 4, "speedupRatio": 1.5, "domParity": true, "passed": false}
			}
		}`)
		var out bytes.Buffer
		if err := evaluateBenchReport(payload, false, &out); err != nil {
			t.Fatalf("evaluateBenchReport strict2x=false: %v", err)
		}
		if !strings.Contains(out.String(), "WARN (<2.0x)") {
			t.Fatalf("expected WARN (<2.0x) in output:\n%s", out.String())
		}
	})

	t.Run("strict_2x=true fails on 1.5x", func(t *testing.T) {
		payload := []byte(`{
			"allPassed": false,
			"comparison": {
				"warn": {"reactMedianMs": 6, "fwMedianMs": 4, "speedupRatio": 1.5, "domParity": true, "passed": false}
			}
		}`)
		var out bytes.Buffer
		if err := evaluateBenchReport(payload, true, &out); err == nil {
			t.Fatal("evaluateBenchReport strict2x=true: got nil, want error")
		}
	})

	t.Run("parity failure always fails", func(t *testing.T) {
		payload := []byte(`{
			"allPassed": false,
			"comparison": {
				"broken": {"reactMedianMs": 10, "fwMedianMs": 1, "speedupRatio": 10.0, "domParity": false, "passed": false}
			}
		}`)
		var out bytes.Buffer
		err := evaluateBenchReport(payload, false, &out)
		if err == nil || !strings.Contains(err.Error(), "DOM checksum parity") {
			t.Fatalf("expected DOM parity error, got: %v", err)
		}
	})

	t.Run("catastrophic <1.0x fails even when strict_2x=false", func(t *testing.T) {
		payload := []byte(`{
			"allPassed": false,
			"comparison": {
				"slow": {"reactMedianMs": 4, "fwMedianMs": 8, "speedupRatio": 0.5, "domParity": true, "passed": false}
			}
		}`)
		var out bytes.Buffer
		if err := evaluateBenchReport(payload, false, &out); err == nil {
			t.Fatal("evaluateBenchReport <1.0x: got nil, want error")
		}
	})
}

func TestCleanWasmTestEnv(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"GOROOT=/usr/local/go",
		"FW_TEST=1",
		"GOOS=windows",
		"GOARCH=arm64",
		"GITHUB_HUGE_VAR=" + strings.Repeat("x", 4096),
	}
	got := cleanWasmTestEnv(in)
	joined := strings.Join(got, "\n")
	for _, want := range []string{"PATH=/usr/bin", "GOROOT=/usr/local/go", "FW_TEST=1", "GOOS=js", "GOARCH=wasm"} {
		if !strings.Contains(joined, want) {
			t.Errorf("cleanWasmTestEnv missing %q in %v", want, got)
		}
	}
	if strings.Contains(joined, "GITHUB_HUGE_VAR") {
		t.Errorf("cleanWasmTestEnv unexpectedly kept GITHUB_HUGE_VAR")
	}
}

func TestRunCLIDispatchAndMeasureGzip(t *testing.T) {
	var out, errBuf bytes.Buffer
	if err := runCLI([]string{"help"}, &out, &errBuf); err != nil {
		t.Fatalf("runCLI help: %v", err)
	}
	if !strings.Contains(out.String(), "wasm-deps") {
		t.Fatalf("help output missing wasm-deps:\n%s", out.String())
	}

	if err := runCLI(nil, &out, &errBuf); err == nil {
		t.Fatal("runCLI empty args: got nil, want error")
	}
	if err := runCLI([]string{"bogus"}, &out, &errBuf); err == nil {
		t.Fatal("runCLI unknown subcommand: got nil, want error")
	}

	dir := t.TempDir()
	binPath := filepath.Join(dir, "sample.wasm")
	writeTestFile(t, binPath, strings.Repeat("hello-wasm-", 100))
	rawSz, gzSz, err := measureFileAndGzip(binPath)
	if err != nil {
		t.Fatalf("measureFileAndGzip: %v", err)
	}
	if rawSz != 1100 || gzSz <= 0 || gzSz >= rawSz {
		t.Fatalf("unexpected sizes raw=%d gz=%d", rawSz, gzSz)
	}

	cmpPath := filepath.Join(dir, "compare.json")
	writeTestFile(t, cmpPath, `{"comparison":{"a":{"reactMedianMs":8,"fwMedianMs":2,"speedupRatio":4,"domParity":true,"passed":true}}}`)
	out.Reset()
	if err := runCLI([]string{"bench-report", "--compare=" + cmpPath, "--strict-2x=true"}, &out, &errBuf); err != nil {
		t.Fatalf("runCLI bench-report: %v", err)
	}
}

func TestEvaluateBenchReportErrors(t *testing.T) {
	var out bytes.Buffer
	if err := evaluateBenchReport([]byte(`{"comparison":{}}`), false, &out); err == nil {
		t.Fatal("empty comparison: got nil, want error")
	}
	if err := evaluateBenchReport([]byte(`{"comparison":{"x":{"error":"missing in fw"}}}`), false, &out); err == nil {
		t.Fatal("scenario error: got nil, want error")
	}
}

func TestEvaluateCounterSizeBudget(t *testing.T) {
	status, errs := evaluateCounterSizeBudget("./examples/01-counter/client", maxCounterRawSize-1024, maxCounterGzSize-1024, maxCounterRawSize, maxCounterGzSize)
	if status != "PASS" || len(errs) != 0 {
		t.Fatalf("within budget: got status=%q errs=%v, want PASS/nil", status, errs)
	}

	status, errs = evaluateCounterSizeBudget("./examples/01-counter/client", maxCounterRawSize+1, maxCounterGzSize-1, maxCounterRawSize, maxCounterGzSize)
	if !strings.HasPrefix(status, "OVER") || len(errs) != 1 || !strings.Contains(errs[0], "raw=") {
		t.Fatalf("raw exceeded: got status=%q errs=%v", status, errs)
	}

	status, errs = evaluateCounterSizeBudget("./examples/01-counter/client", maxCounterRawSize-1, maxCounterGzSize+1, maxCounterRawSize, maxCounterGzSize)
	if !strings.HasPrefix(status, "OVER") || len(errs) != 1 || !strings.Contains(errs[0], "gzip=") {
		t.Fatalf("gzip exceeded: got status=%q errs=%v", status, errs)
	}

	status, errs = evaluateCounterSizeBudget("./examples/01-counter/client", maxCounterRawSize+10, maxCounterGzSize+10, maxCounterRawSize, maxCounterGzSize)
	if !strings.HasPrefix(status, "OVER") || len(errs) != 2 {
		t.Fatalf("both exceeded: got status=%q errs=%v, want 2 errors", status, errs)
	}
}
