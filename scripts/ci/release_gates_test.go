//go:build !js || !wasm

package main

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "ci-test@example.com")
	run("config", "user.name", "CI Test")
	return dir
}

func gitCommitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", msg}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}
	out, err := runGit(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD: %v", err)
	}
	return strings.TrimSpace(out)
}

func TestIsAllowedBenchCommitDiffPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"README.md", true},
		{"CHANGELOG.md", true},
		{"VERSION", true},
		{"docs/README.md", true},
		{"docs/architecture.svg", true},
		{"bench/vs-react/results-compare.json", true},
		{"bench/vs-react/results-fw.json", true},
		{"bench/vs-react/baseline.json", true},
		{"rx/signal.go", false},
		{"app/dom_fast_wasm.go", false},
		{"go.mod", false},
		{"go.sum", false},
		{"cmd/fw/go.mod", false},
		{"bench/vs-react/run.mjs", false},
		{"bench/vs-react/react/app.js", false},
		{"bench/vs-react/package.json", false},
		{"bench/vs-react/fw/main.go", false},
		{".github/workflows/release.yml", false},
		{"site/index.html", false},
		{"", false},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			if got := isAllowedBenchCommitDiffPath(tc.path); got != tc.want {
				t.Fatalf("isAllowedBenchCommitDiffPath(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestExtractBenchGitCommit(t *testing.T) {
	sha := "7078fc9da77ebe7d0a1db6ef3784f312642357f6"

	t.Run("top-level gitCommit", func(t *testing.T) {
		got, err := extractBenchGitCommit([]byte(`{"gitCommit":"` + sha + `"}`))
		if err != nil || got != sha {
			t.Fatalf("got (%q, %v), want (%q, nil)", got, err, sha)
		}
	})

	t.Run("meta.gitCommit fallback", func(t *testing.T) {
		got, err := extractBenchGitCommit([]byte(`{"meta":{"gitCommit":"` + sha + `"}}`))
		if err != nil || got != sha {
			t.Fatalf("got (%q, %v), want (%q, nil)", got, err, sha)
		}
	})

	t.Run("fw.gitCommit fallback", func(t *testing.T) {
		got, err := extractBenchGitCommit([]byte(`{"fw":{"gitCommit":"` + sha + `"}}`))
		if err != nil || got != sha {
			t.Fatalf("got (%q, %v), want (%q, nil)", got, err, sha)
		}
	})

	t.Run("rejects flag injection or invalid sha", func(t *testing.T) {
		if _, err := extractBenchGitCommit([]byte(`{"gitCommit":"--upload-pack=evil"}`)); err == nil {
			t.Fatal("expected error for non-hex gitCommit, got nil")
		}
		if _, err := extractBenchGitCommit([]byte(`{}`)); err == nil {
			t.Fatal("expected error for missing gitCommit, got nil")
		}
	})
}

func TestRunVerifyBenchCommit(t *testing.T) {
	t.Run("passes when only docs, VERSION, CHANGELOG, and bench JSON changed", func(t *testing.T) {
		dir := initTempGitRepo(t)
		writeTestFile(t, filepath.Join(dir, "go.mod"), "module example\n\ngo 1.25.0\n")
		writeTestFile(t, filepath.Join(dir, "VERSION"), "1.0.0\n")
		writeTestFile(t, filepath.Join(dir, "rx", "signal.go"), "package rx\n")
		benchCommit := gitCommitAll(t, dir, "code commit")

		// Follow-up release prep commit modifying only docs, VERSION, CHANGELOG, and bench JSON.
		writeTestFile(t, filepath.Join(dir, "VERSION"), "1.1.0\n")
		writeTestFile(t, filepath.Join(dir, "CHANGELOG.md"), "## 1.1.0\n- release\n")
		writeTestFile(t, filepath.Join(dir, "README.md"), "# Updated\n")
		writeTestFile(t, filepath.Join(dir, "bench", "vs-react", "results-compare.json"),
			`{"gitCommit":"`+benchCommit+`"}`)
		gitCommitAll(t, dir, "docs + bench results + version bump")

		var out bytes.Buffer
		if err := runVerifyBenchCommitTo([]string{"--root=" + dir}, &out); err != nil {
			t.Fatalf("runVerifyBenchCommitTo clean release commit failed: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "verify-bench-commit: PASS") {
			t.Fatalf("expected PASS in output, got:\n%s", out.String())
		}
		if !strings.Contains(out.String(), benchCommit) {
			t.Fatalf("expected bench commit %s in output, got:\n%s", benchCommit, out.String())
		}
	})

	t.Run("fails when Go runtime code changed after benchmark commit", func(t *testing.T) {
		dir := initTempGitRepo(t)
		writeTestFile(t, filepath.Join(dir, "rx", "signal.go"), "package rx\n")
		benchCommit := gitCommitAll(t, dir, "bench commit")

		writeTestFile(t, filepath.Join(dir, "bench", "vs-react", "results-compare.json"),
			`{"gitCommit":"`+benchCommit+`"}`)
		writeTestFile(t, filepath.Join(dir, "rx", "signal.go"), "package rx\n// modified\n")
		gitCommitAll(t, dir, "post-bench Go change")

		var out bytes.Buffer
		err := runVerifyBenchCommitTo([]string{"--root=" + dir}, &out)
		if err == nil {
			t.Fatalf("expected error on Go code drift, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "rx/signal.go") {
			t.Fatalf("expected rx/signal.go in error, got: %v", err)
		}
	})

	t.Run("fails when JS benchmark harness changed after benchmark commit", func(t *testing.T) {
		dir := initTempGitRepo(t)
		writeTestFile(t, filepath.Join(dir, "bench", "vs-react", "run.mjs"), "console.log(1);\n")
		benchCommit := gitCommitAll(t, dir, "bench commit")

		writeTestFile(t, filepath.Join(dir, "bench", "vs-react", "results-compare.json"),
			`{"gitCommit":"`+benchCommit+`"}`)
		writeTestFile(t, filepath.Join(dir, "bench", "vs-react", "run.mjs"), "console.log(2);\n")
		gitCommitAll(t, dir, "post-bench harness edit")

		var out bytes.Buffer
		err := runVerifyBenchCommitTo([]string{"--root=" + dir}, &out)
		if err == nil {
			t.Fatalf("expected error on JS harness drift, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "bench/vs-react/run.mjs") {
			t.Fatalf("expected bench/vs-react/run.mjs in error, got: %v", err)
		}
	})

	t.Run("fails when gitCommit is not an ancestor of HEAD", func(t *testing.T) {
		dir := initTempGitRepo(t)
		writeTestFile(t, filepath.Join(dir, "README.md"), "base\n")
		baseCommit := gitCommitAll(t, dir, "base")

		// Create a sibling branch commit that is NOT an ancestor of main HEAD.
		if _, err := runGit(dir, "checkout", "-b", "side-branch"); err != nil {
			t.Fatalf("checkout side-branch: %v", err)
		}
		writeTestFile(t, filepath.Join(dir, "README.md"), "side\n")
		sideCommit := gitCommitAll(t, dir, "side commit")

		if _, err := runGit(dir, "checkout", "-"); err != nil {
			t.Fatalf("checkout back: %v", err)
		}
		_ = baseCommit
		writeTestFile(t, filepath.Join(dir, "bench", "vs-react", "results-compare.json"),
			`{"gitCommit":"`+sideCommit+`"}`)
		gitCommitAll(t, dir, "record non-ancestor bench commit")

		var out bytes.Buffer
		err := runVerifyBenchCommitTo([]string{"--root=" + dir}, &out)
		if err == nil {
			t.Fatalf("expected error for non-ancestor commit, got nil\n%s", out.String())
		}
		if !strings.Contains(err.Error(), "not an ancestor") {
			t.Fatalf("expected 'not an ancestor' error, got: %v", err)
		}
	})
}

func TestBuildCycloneDXSBOM(t *testing.T) {
	stream := `{"Path":"github.com/monstercameron/GoWebFrameWerks","Main":true,"GoVersion":"1.25.0"}
{"Path":"github.com/monstercameron/GoWebFrameWerks/cmd/fw","Main":true,"GoVersion":"1.25.0"}
{"Path":"golang.org/x/sys","Version":"v0.13.0","GoVersion":"1.17","Sum":"h1:abc="}
{"Path":"github.com/andybalholm/brotli","Version":"v1.3.0","GoVersion":"1.22","Sum":"h1:def="}
{"Path":"github.com/xyproto/randomstring","Version":"v1.0.5","Indirect":true,"GoVersion":"1.17"}
{"Path":"golang.org/x/sys","Version":"v0.13.0","Indirect":true,"GoVersion":"1.17"}`

	mods, err := decodeGoListModules(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("decodeGoListModules: %v", err)
	}

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	bom, err := buildCycloneDXSBOM("1.1.0", "github.com/monstercameron/GoWebFrameWerks", mods, now)
	if err != nil {
		t.Fatalf("buildCycloneDXSBOM: %v", err)
	}

	if bom.BOMFormat != "CycloneDX" || bom.SpecVersion != "1.5" {
		t.Fatalf("unexpected bom header: %+v", bom)
	}
	if !strings.HasPrefix(bom.SerialNumber, "urn:uuid:") || len(bom.SerialNumber) != len("urn:uuid:00000000-0000-0000-0000-000000000000") {
		t.Fatalf("unexpected serialNumber: %q", bom.SerialNumber)
	}
	if bom.Metadata.Component.PURL != "pkg:golang/github.com/monstercameron/GoWebFrameWerks@v1.1.0" {
		t.Fatalf("unexpected metadata component PURL: %q", bom.Metadata.Component.PURL)
	}
	// Main modules excluded, duplicates merged -> 3 sorted external libraries.
	if len(bom.Components) != 3 {
		t.Fatalf("components len = %d, want 3: %+v", len(bom.Components), bom.Components)
	}
	if bom.Components[0].Name != "github.com/andybalholm/brotli" ||
		bom.Components[1].Name != "github.com/xyproto/randomstring" ||
		bom.Components[2].Name != "golang.org/x/sys" {
		t.Fatalf("unexpected component order: %+v", bom.Components)
	}
	// Verify JSON round-trip.
	raw, err := json.Marshal(bom)
	if err != nil {
		t.Fatalf("marshal bom: %v", err)
	}
	if !strings.Contains(string(raw), `"bomFormat":"CycloneDX"`) {
		t.Fatalf("marshaled JSON missing bomFormat: %s", string(raw))
	}
}
