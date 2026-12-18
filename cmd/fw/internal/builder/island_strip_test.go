package builder

import (
	"go/build/constraint"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestScanIslandsAndHygiene(t *testing.T) {
	root := t.TempDir()

	// Valid islands: explicit name and default kebab-case name.
	writeTestFile(t, filepath.Join(root, "islands", "counter.go"), `//go:build js && wasm

package islands

import "context"

// CounterWidget renders an interactive counter.
//fw:island name=counter
func CounterWidget(ctx context.Context, props string) any { return nil }

//fw:island
func AnalyticsChart(ctx context.Context, props string) any { return nil }

//fw:island
func unexportedHelper() {}
`)

	// Second package with same base name "islands" under a nested path to test alias collision handling.
	writeTestFile(t, filepath.Join(root, "admin", "islands", "panel.go"), `package islands

//fw:island name="admin.panel"
func AdminPanel() {}
`)

	// Server-only package that must NOT be imported by the generated entrypoint.
	writeTestFile(t, filepath.Join(root, "server", "db.go"), `package server

func QueryUsers() string { return "secret server query" }
`)

	// Skipped files and directories.
	writeTestFile(t, filepath.Join(root, "islands", "counter_test.go"), `package islands
//fw:island name=should-skip-test
func SkipTestIsland() {}
`)
	writeTestFile(t, filepath.Join(root, "vendor", "dep", "dep.go"), `package dep
//fw:island name=should-skip-vendor
func SkipVendor() {}
`)
	writeTestFile(t, filepath.Join(root, "dist", "out.go"), `package dist
//fw:island name=should-skip-dist
func SkipDist() {}
`)
	writeTestFile(t, filepath.Join(root, "node_modules", "pkg", "pkg.go"), `package pkg
//fw:island name=should-skip-nm
func SkipNM() {}
`)
	writeTestFile(t, filepath.Join(root, ".fw", "gen.go"), `package fw
//fw:island name=should-skip-fw
func SkipFW() {}
`)
	// Unparseable future Go syntax behind go1.99 and fwexp constraints must be skipped cleanly.
	writeTestFile(t, filepath.Join(root, "exp", "future.go"), `//go:build go1.99

package exp
this is not valid Go syntax {{{
`)
	writeTestFile(t, filepath.Join(root, "exp", "fwexp.go"), `//go:build fwexp

package exp
this is not valid without fwexp {{{
`)
	// Allowed negated constraint should still be scanned.
	writeTestFile(t, filepath.Join(root, "shared", "banner.go"), `//go:build !js

package shared

//fw:island name=shared-banner
func SharedBanner() {}
`)
	// Satisfiable OR constraint with current Go version should still be scanned.
	writeTestFile(t, filepath.Join(root, "shared", "badge.go"), `//go:build go1.25 || go1.27

package shared

//fw:island name=version-badge
func VersionBadge() {}
`)

	decls, err := ScanIslands(root, "example.com/myapp")
	if err != nil {
		t.Fatalf("ScanIslands failed: %v", err)
	}

	wantNames := []string{"admin.panel", "analytics-chart", "counter", "shared-banner", "version-badge"}
	if len(decls) != len(wantNames) {
		t.Fatalf("got %d decls (%+v), want %d (%v)", len(decls), decls, len(wantNames), wantNames)
	}
	for i, want := range wantNames {
		if decls[i].Name != want {
			t.Errorf("decl[%d].Name = %q, want %q", i, decls[i].Name, want)
		}
		if decls[i].PkgAlias == "" {
			t.Errorf("decl[%d].PkgAlias is empty", i)
		}
	}

	// Aliases for distinct "islands" packages must differ.
	if decls[0].PkgPath == decls[2].PkgPath {
		t.Fatalf("expected distinct PkgPath for admin/islands and islands")
	}
	if decls[0].PkgAlias == decls[2].PkgAlias {
		t.Fatalf("expected unique aliases, both got %q", decls[0].PkgAlias)
	}

	outFile := filepath.Join(root, "cmd", "client", "islands_gen.go")
	writtenDecls, err := WriteIslandEntrypoint(root, outFile, "example.com/myapp")
	if err != nil {
		t.Fatalf("WriteIslandEntrypoint failed: %v", err)
	}
	if len(writtenDecls) != len(decls) {
		t.Fatalf("written decl count %d != %d", len(writtenDecls), len(decls))
	}

	srcBytes, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read %s: %v", outFile, err)
	}
	src := string(srcBytes)

	// Verify go/format idempotence and parseability.
	formatted, err := format.Source(srcBytes)
	if err != nil {
		t.Fatalf("generated code is not gofmt-valid: %v\n%s", err, src)
	}
	if string(formatted) != src {
		t.Fatalf("generated code is not already go/format-clean")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), outFile, srcBytes, parser.ParseComments); err != nil {
		t.Fatalf("generated code failed to parse: %v", err)
	}

	for _, want := range []string{
		"//go:build js && wasm",
		"package main",
		`"example.com/myapp/islands"`,
		`"example.com/myapp/admin/islands"`,
		`[data-fw-island="counter"]`,
		`reg.Register("counter",`,
		`app.MountIslands(ctx, reg)`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated entrypoint missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, "example.com/myapp/server") {
		t.Errorf("generated entrypoint leaked server-only package:\n%s", src)
	}
}

func TestGenerateIslandEntrypointEmptyAndErrors(t *testing.T) {
	empty, err := GenerateIslandEntrypoint(nil)
	if err != nil {
		t.Fatalf("empty GenerateIslandEntrypoint failed: %v", err)
	}
	if !strings.Contains(string(empty), "//go:build js && wasm") || !strings.Contains(string(empty), "func main() {}") {
		t.Fatalf("unexpected empty entrypoint:\n%s", string(empty))
	}

	_, err = GenerateIslandEntrypoint([]IslandDecl{
		{Name: "dup", PkgPath: "example.com/a", FuncName: "A"},
		{Name: "dup", PkgPath: "example.com/b", FuncName: "B"},
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}

	_, err = GenerateIslandEntrypoint([]IslandDecl{
		{Name: "../bad", PkgPath: "example.com/a", FuncName: "A"},
	})
	if err == nil {
		t.Fatalf("expected invalid name error, got nil")
	}
}

func TestScanIslandsDuplicateError(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a", "a.go"), "package a\n//fw:island name=same\nfunc A() {}\n")
	writeTestFile(t, filepath.Join(root, "b", "b.go"), "package b\n//fw:island name=same\nfunc B() {}\n")
	_, err := ScanIslands(root, "example.com/dup")
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}

func TestBuildConstraintFilteringForGo125(t *testing.T) {
	cases := []struct {
		expr string
		keep bool
	}{
		{"//go:build js && wasm", true},
		{"//go:build !js", true},
		{"//go:build !fwexp", true},
		{"//go:build fwexp", false},
		{"//go:build fwexp && js", false},
		{"//go:build fwexp || js", true},
		{"//go:build go1.25", true},
		{"//go:build go1.27", false},
		{"//go:build go1.27 && linux", false},
		{"//go:build go1.25 || go1.27", true},
		{"//go:build !go1.27", true},
	}
	for _, tc := range cases {
		expr, err := constraint.Parse(tc.expr)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.expr, err)
		}
		got := buildExprSatisfiable(expr, true, 1, 25)
		if got != tc.keep {
			t.Errorf("%q satisfiable on go1.25 = %v, want %v", tc.expr, got, tc.keep)
		}
	}
}
