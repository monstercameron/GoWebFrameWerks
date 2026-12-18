package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanServerOnlyDirectives(t *testing.T) {
	dir := t.TempDir()

	writeTempGoFile(t, dir, "internal/db/db.go", `//go:build !js || !wasm

//fw:server database access
package db

//fw:server
func LoadSecrets() string {
	// Mentioning //fw:server inside a function body must be ignored.
	return "secret"
}

//fw:serverfoo should not match
func Helper() string { return "ok" }

type Repo struct{}

//fw:server
func (r *Repo) Query() string { return "rows" }
`)

	writeTempGoFile(t, dir, "internal/mail/send_native.go", `package mail

//fw:server
func Send() {}
`)

	writeTempGoFile(t, dir, "cmd/server/handlers.go", `package main

//fw:server
func Handle() {}
`)

	writeTempGoFile(t, dir, "internal/leak/leak.go", `package leak

//fw:server

func Exposed() {}
`)

	writeTempGoFile(t, dir, "internal/leak/db_test.go", `package leak

//fw:server
func TestIgnored() {}
`)

	writeTempGoFile(t, dir, ".fw/gen.go", `package gen

//fw:server
func IgnoredGen() {}
`)

	decls, err := ScanServerOnlyDirectives(dir)
	if err != nil {
		t.Fatalf("ScanServerOnlyDirectives() err = %v", err)
	}

	type key struct {
		file     string
		funcName string
	}
	got := make(map[key]ServerOnlyDecl, len(decls))
	for _, d := range decls {
		got[key{file: d.File, funcName: d.FuncName}] = d
	}

	want := []struct {
		file     string
		funcName string
		guarded  bool
	}{
		{"internal/db/db.go", "", true},
		{"internal/db/db.go", "LoadSecrets", true},
		{"internal/db/db.go", "Query", true},
		{"internal/mail/send_native.go", "Send", true},
		{"cmd/server/handlers.go", "Handle", true},
		{"internal/leak/leak.go", "", false},
	}

	if len(decls) != len(want) {
		t.Fatalf("got %d declarations, want %d: %+v", len(decls), len(want), decls)
	}
	for _, w := range want {
		d, ok := got[key{file: w.file, funcName: w.funcName}]
		if !ok {
			t.Errorf("missing declaration %+v (got: %+v)", w, decls)
			continue
		}
		if d.HasNativeGuard != w.guarded {
			t.Errorf("%s (%q): HasNativeGuard = %v, want %v", w.file, w.funcName, d.HasNativeGuard, w.guarded)
		}
		if d.Line <= 0 {
			t.Errorf("%s (%q): expected Line > 0, got %d", w.file, w.funcName, d.Line)
		}
	}
}

func TestServerOnlyBuildConstraintDetection(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool
	}{
		{"not_js_or_not_wasm", "//go:build !js || !wasm\npackage p\n", true},
		{"not_js_and_not_wasm", "//go:build !js && !wasm\npackage p\n", true},
		{"not_js", "//go:build !js\npackage p\n", true},
		{"not_wasm", "//go:build !wasm\npackage p\n", true},
		{"not_js_and_wasm_group", "//go:build !(js && wasm)\npackage p\n", true},
		{"linux_only", "//go:build linux\npackage p\n", true},
		{"unix_os_union", "//go:build linux || darwin || windows\npackage p\n", true},
		{"guarded_with_extra_tag", "//go:build (!js || !wasm) && cgo\npackage p\n", true},
		{"legacy_plus_build", "// +build !js,!wasm\npackage p\n", true},
		{"no_constraint", "package p\n", false},
		{"wasm_only", "//go:build js && wasm\npackage p\n", false},
		{"fwexp_only", "//go:build fwexp\npackage p\n", false},
		{"not_js_or_arbitrary_tag", "//go:build !js || customtag\npackage p\n", false},
		{"constraint_after_package", "package p\n//go:build !js || !wasm\n", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hasServerOnlyBuildConstraint([]byte(tc.src))
			if got != tc.want {
				t.Errorf("hasServerOnlyBuildConstraint() = %v, want %v for %q", got, tc.want, tc.src)
			}
		})
	}
}

func TestVetServerOnlyMissingNativeGuard(t *testing.T) {
	t.Run("flags_unguarded_file_and_func", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "internal/auth/file_level.go", `//fw:server
package auth

func Token() string { return "t" }
`)
		writeTempGoFile(t, dir, "internal/auth/func_level.go", `package auth

//fw:server
func SignJWT() string { return "jwt" }
`)
		writeTempGoFile(t, dir, "internal/auth/bad_tag.go", `//go:build fwexp

package auth

//fw:server
func ExpOnly() string { return "x" }
`)
		// Wait: fwexp is skipped by shouldSkipBuildTagSource in RunVet; add an unguarded js&&wasm case instead.
		writeTempGoFile(t, dir, "internal/auth/wasm_tag.go", `//go:build js && wasm

package auth

//fw:server
func WrongTag() string { return "w" }
`)

		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-SERVER-ONLY-IN-WASM"); got != 3 {
			t.Fatalf("got %d FW-VET-SERVER-ONLY-IN-WASM diagnostics, want 3: %+v", got, res.Diagnostics)
		}
		var sawFuncName bool
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-SERVER-ONLY-IN-WASM" {
				continue
			}
			if d.Severity != "error" {
				t.Errorf("expected severity=error, got %q (%+v)", d.Severity, d)
			}
			if strings.Contains(d.Message, "SignJWT") {
				sawFuncName = true
			}
		}
		if !sawFuncName {
			t.Errorf("expected diagnostic message to mention func SignJWT: %+v", res.Diagnostics)
		}
	})

	t.Run("accepts_native_guarded_files", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "internal/db/pool.go", `//go:build !js || !wasm

//fw:server
package db

func Open() {}
`)
		writeTempGoFile(t, dir, "internal/db/conn_native.go", `package db

//fw:server
func Ping() {}
`)
		writeTempGoFile(t, dir, "cmd/server/main.go", `package main

//fw:server
func main() {}
`)

		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-SERVER-ONLY-IN-WASM"); got != 0 {
			t.Fatalf("expected 0 FW-VET-SERVER-ONLY-IN-WASM diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetServerOnlyImportedInWasm(t *testing.T) {
	t.Run("with_gomod_flags_client_and_wasm_imports_even_when_guarded", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.25.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Put client file lexicographically before pkg/z_secrets to verify cross-package order independence.
		writeTempGoFile(t, dir, "cmd/client/main.go", `package main

import (
	"example.com/app/pkg/z_secrets"
	"example.com/app/internal/shared"
)

func main() {
	_ = z_secrets.APIKey()
	_ = shared.Version()
}
`)
		writeTempGoFile(t, dir, "ui/panel_wasm.go", `//go:build js && wasm

package ui

import "example.com/app/pkg/z_secrets"

func Key() string { return z_secrets.APIKey() }
`)
		// Server and native files may legitimately import the server-only package.
		writeTempGoFile(t, dir, "cmd/server/main.go", `package main

import "example.com/app/pkg/z_secrets"

func main() { _ = z_secrets.APIKey() }
`)
		writeTempGoFile(t, dir, "ui/panel_native.go", `package ui

import "example.com/app/pkg/z_secrets"

func Key() string { return z_secrets.APIKey() }
`)
		writeTempGoFile(t, dir, "internal/shared/version.go", `package shared

func Version() string { return "1.0.0" }
`)
		// Multiple //fw:server declarations in one package should still emit one diagnostic per import.
		writeTempGoFile(t, dir, "pkg/z_secrets/keys.go", `//go:build !js || !wasm

//fw:server
package z_secrets

//fw:server
func APIKey() string { return "k" }
`)

		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-SERVER-ONLY-IN-WASM"); got != 2 {
			t.Fatalf("got %d FW-VET-SERVER-ONLY-IN-WASM diagnostics, want 2: %+v", got, res.Diagnostics)
		}
		flagged := make(map[string]bool)
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-SERVER-ONLY-IN-WASM" {
				continue
			}
			if d.Severity != "error" {
				t.Errorf("expected error severity, got %q", d.Severity)
			}
			flagged[d.File] = true
		}
		if !flagged["cmd/client/main.go"] || !flagged["ui/panel_wasm.go"] {
			t.Fatalf("expected cmd/client/main.go and ui/panel_wasm.go flagged, got %+v", res.Diagnostics)
		}
	})

	t.Run("without_gomod_uses_suffix_match", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "internal/secrets/env_native.go", `package secrets

//fw:server
func Env() string { return "secret" }
`)
		writeTempGoFile(t, dir, "ui/app_wasm.go", `package ui

import "example.com/custom/internal/secrets"

func Leak() string { return secrets.Env() }
`)

		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-SERVER-ONLY-IN-WASM"); got != 1 {
			t.Fatalf("got %d FW-VET-SERVER-ONLY-IN-WASM diagnostics, want 1: %+v", got, res.Diagnostics)
		}
	})
}

func TestDocLintKnowsPPRFlag(t *testing.T) {
	if !KnownCLIFlags["--ppr"] {
		t.Fatal("expected KnownCLIFlags[\"--ppr\"] to be true")
	}
}
