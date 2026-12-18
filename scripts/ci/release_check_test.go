//go:build !js || !wasm

package main

import (
	"bytes"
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
