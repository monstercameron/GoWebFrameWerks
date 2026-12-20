//go:build !js || !wasm

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seedValidReleaseRepo(t *testing.T, dir, version string) {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, "VERSION"), version+"\n")
	writeTestFile(t, filepath.Join(dir, "docs", "api-changelog.json"), `{
  "schemaVersion": 1,
  "module": "github.com/monstercameron/GoWebFrameWerks",
  "currentVersion": "`+version+`",
  "versions": [
    {"version": "`+version+`", "date": "2026-12-18", "summary": "Release"}
  ]
}
`)
	writeTestFile(t, filepath.Join(dir, "llms.txt"), "# GoWebFrameWerks (`llms.txt` — `v"+version+"`)\n")
	writeTestFile(t, filepath.Join(dir, "README.md"), `<h1 align="center">GoWebFrameWerks</h1>
<p align="center"><code>v`+version+`</code> &middot; <code>Go 1.25+</code></p>
`+"```bash\ngo get github.com/monstercameron/GoWebFrameWerks@v"+version+"\n```\n")
	writeTestFile(t, filepath.Join(dir, "internal", "errcode", "errcode.go"), `package errcode

type Code string

const (
	BuildType Code = "FW-BUILD-TYPE"
	RXCycle   Code = "FW-RX-CYCLE"
)
`)
	writeTestFile(t, filepath.Join(dir, "docs", "error-codes.md"), `# Error Codes

| Code | Family |
| --- | --- |
| `+"`FW-BUILD-TYPE`"+` | `+"`build`"+` |
| `+"`FW-RX-CYCLE`"+` | `+"`rx`"+` |
`)
	writeTestFile(t, filepath.Join(dir, "cmd", "fw", "internal", "diag", "diag.go"), `package diag

const docRef = "docs/error-codes.md#fw-build-type"
`)
	writeTestFile(t, filepath.Join(dir, "cmd", "fw", "internal", "tools", "scaffold.go"), `package tools

const FrameworkModuleVersion = "v`+version+`"
const starterGoMod = "require github.com/monstercameron/GoWebFrameWerks v`+version+`"
`)
	line := version[:strings.LastIndex(version, ".")]
	seedSiteRelease(t, dir, line, line)
}

// seedSiteRelease writes the GitHub Pages site files that release-check reads.
func seedSiteRelease(t *testing.T, dir, siteVersion, notesFor string) {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, "site", "release.go"), `package main

const (
	siteVersion         = "`+siteVersion+`"
	siteReleaseNotesFor = "`+notesFor+`"
)
`)
	writeTestFile(t, filepath.Join(dir, "site", "static", "index.html"), `<title>GoWebFrameWerks `+siteVersion+` - web apps in pure Go</title>
<span class="fw-boot-ver">`+siteVersion+`</span>
`)
	writeTestFile(t, filepath.Join(dir, "site", "static", "boot.css"), "/* GoWebFrameWerks "+siteVersion+" site */\n")
	writeTestFile(t, filepath.Join(dir, "site", "static", "boot.js"), `const buildHash = "`+siteVersion+`";`+"\n")
	writeTestFile(t, filepath.Join(dir, "site", "bench_data.go"), "package main\n\nconst benchBuild = \""+siteVersion+"\"\n")
}

// TestReleaseCheckSiteVersion covers the rule that the GitHub Pages site must
// document the MAJOR.MINOR release line of VERSION.
func TestReleaseCheckSiteVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		mutate  func(t *testing.T, dir string)
		wantErr string
	}{
		{name: "site on the release line", version: "1.6.2"},
		{name: "patch bump needs no site change", version: "1.6.9"},
		{
			name:    "full version on the release line is accepted",
			version: "1.6.2",
			mutate:  func(t *testing.T, dir string) { seedSiteRelease(t, dir, "1.6.2", "1.6") },
		},
		{
			name:    "minor bump with a stale site version",
			version: "1.7.0",
			mutate:  func(t *testing.T, dir string) { seedSiteRelease(t, dir, "1.6", "1.7") },
			wantErr: "siteVersion drift",
		},
		{
			name:    "minor bump with stale release notes",
			version: "1.7.0",
			mutate:  func(t *testing.T, dir string) { seedSiteRelease(t, dir, "1.7", "1.6") },
			wantErr: "siteReleaseNotesFor drift",
		},
		{
			name:    "major bump with a stale site",
			version: "2.0.0",
			mutate:  func(t *testing.T, dir string) { seedSiteRelease(t, dir, "1.9", "1.9") },
			wantErr: "want release line 2.0",
		},
		{
			name:    "a longer minor number is not the same line",
			version: "1.1.0",
			mutate:  func(t *testing.T, dir string) { seedSiteRelease(t, dir, "1.10", "1.10") },
			wantErr: "siteVersion drift",
		},
		{
			name:    "stale static title",
			version: "1.6.2",
			mutate: func(t *testing.T, dir string) {
				writeTestFile(t, filepath.Join(dir, "site", "static", "index.html"), "<title>GoWebFrameWerks 1.3.0</title>\n")
			},
			wantErr: "site/static/index.html:1 site version drift",
		},
		{
			name:    "stale boot script build hash",
			version: "1.6.2",
			mutate: func(t *testing.T, dir string) {
				writeTestFile(t, filepath.Join(dir, "site", "static", "boot.js"), "const buildHash = \"1.3.0\";\n")
			},
			wantErr: "site/static/boot.js:1 site version drift",
		},
		{
			name:    "release file missing",
			version: "1.6.2",
			mutate: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, "site", "release.go")); err != nil {
					t.Fatalf("remove: %v", err)
				}
			},
			wantErr: "site/release.go: read failed",
		},
		{
			name:    "constant missing",
			version: "1.6.2",
			mutate: func(t *testing.T, dir string) {
				writeTestFile(t, filepath.Join(dir, "site", "release.go"), "package main\n\nconst siteVersion = \"1.6\"\n")
			},
			wantErr: "constant siteReleaseNotesFor not found",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			seedValidReleaseRepo(t, dir, tc.version)
			if tc.mutate != nil {
				tc.mutate(t, dir)
			}
			var out bytes.Buffer
			err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("release-check: got error %v, want none\n%s", err, out.String())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("release-check: got error %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestRunReleaseCheck(t *testing.T) {
	t.Run("passes on consistent repo", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")

		var out bytes.Buffer
		if err := runReleaseCheckTo([]string{"--root=" + dir}, &out); err != nil {
			t.Fatalf("release-check on consistent repo failed: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "release-check: PASS") {
			t.Fatalf("expected release-check: PASS, got:\n%s", out.String())
		}
	})

	t.Run("fails on invalid semver VERSION", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "VERSION"), "v1.3.0\n")

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "invalid VERSION") {
			t.Fatalf("expected invalid VERSION error, got: %v", err)
		}
	})

	t.Run("fails on api-changelog currentVersion drift", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "docs", "api-changelog.json"), `{"currentVersion":"1.2.1","versions":[{"version":"1.2.1"}]}`)

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "api-changelog.json") || !strings.Contains(err.Error(), "1.2.1") {
			t.Fatalf("expected api-changelog drift error, got: %v", err)
		}
	})

	t.Run("fails on llms.txt header drift", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "llms.txt"), "# GoWebFrameWerks (`llms.txt` — `v1.2.1`)\n")

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "llms.txt") {
			t.Fatalf("expected llms.txt drift error, got: %v", err)
		}
	})

	t.Run("fails on README badge or install version drift", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "README.md"), `<h1 align="center">GoWebFrameWerks</h1>
<p align="center"><code>v1.2.1</code> &middot; <code>Go 1.25+</code></p>
`+"```bash\ngo get github.com/monstercameron/GoWebFrameWerks@v1.3.0\n```\n")

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "README.md:2") || !strings.Contains(err.Error(), "v1.2.1") {
			t.Fatalf("expected README.md:2 drift error, got: %v", err)
		}
	})

	t.Run("fails on error-codes.md drift vs internal/errcode", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "docs", "error-codes.md"), `# Error Codes

| Code | Family |
| --- | --- |
| `+"`FW-BUILD-TYPE`"+` | `+"`build`"+` |
| `+"`FW-STALE-DOC`"+` | `+"`old`"+` |
`)

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil {
			t.Fatal("expected error-codes sync failure, got nil")
		}
		if !strings.Contains(err.Error(), "FW-RX-CYCLE") || !strings.Contains(err.Error(), "FW-STALE-DOC") {
			t.Fatalf("expected missing and extra code diff, got: %v", err)
		}
	})

	t.Run("fails on stale diag doc anchor", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "cmd", "fw", "internal", "diag", "diag.go"), `package diag

const docRef = "docs/error-codes.md#fw-missing-code"
`)

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "fw-missing-code") {
			t.Fatalf("expected diag doc anchor failure, got: %v", err)
		}
	})

	t.Run("fails on scaffold FrameworkModuleVersion drift", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "cmd", "fw", "internal", "tools", "scaffold.go"), `package tools

const FrameworkModuleVersion = "v1.2.1"
`)

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "FrameworkModuleVersion drift") || !strings.Contains(err.Error(), "v1.2.1") {
			t.Fatalf("expected FrameworkModuleVersion drift error, got: %v", err)
		}
	})

	t.Run("fails on secondary scaffold file outdated v0 reference", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "cmd", "fw", "internal", "tools", "scaffold_crud.go"), `package tools

const crudGoMod = "require github.com/monstercameron/GoWebFrameWerks v0.2.0"
`)

		var out bytes.Buffer
		err := runReleaseCheckTo([]string{"--root=" + dir}, &out)
		if err == nil || !strings.Contains(err.Error(), "scaffold_crud.go") || !strings.Contains(err.Error(), "v0.2.0") {
			t.Fatalf("expected scaffold_crud.go v0.2.0 drift error, got: %v", err)
		}
	})

	t.Run("passes when scaffold uses FrameworkModuleVersion constant with format verb", func(t *testing.T) {
		dir := t.TempDir()
		seedValidReleaseRepo(t, dir, "1.3.0")
		writeTestFile(t, filepath.Join(dir, "cmd", "fw", "internal", "tools", "scaffold.go"), `package tools

const FrameworkModuleVersion = "v1.3.0"
const starterGoMod = "require github.com/monstercameron/GoWebFrameWerks %s"
`)

		var out bytes.Buffer
		if err := runReleaseCheckTo([]string{"--root=" + dir}, &out); err != nil {
			t.Fatalf("expected PASS with FrameworkModuleVersion constant, got: %v\n%s", err, out.String())
		}
	})
}
