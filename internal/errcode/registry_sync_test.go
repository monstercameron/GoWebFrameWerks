//go:build !js || !wasm

package errcode_test

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestRegistryDeclaredConstantsAreCataloged parses the Code constants declared in
// errcode.go and requires each one to have a catalog row, so a constant cannot be
// added to the registry without Lookup, All and docs/error-codes.md knowing it.
func TestRegistryDeclaredConstantsAreCataloged(t *testing.T) {
	root := findRepoRoot(t)
	path := filepath.Join(root, "internal", "errcode", "errcode.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	declared := make(map[string]bool)
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			typ, ok := vs.Type.(*ast.Ident)
			if !ok || typ.Name != "Code" || len(vs.Values) != 1 {
				continue
			}
			lit, ok := vs.Values[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Fatalf("Code constant %s is not a string literal", vs.Names[0].Name)
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", lit.Value, err)
			}
			declared[value] = true
		}
	}
	if len(declared) == 0 {
		t.Fatal("found 0 Code constants in errcode.go, want the registry")
	}

	cataloged := make(map[string]bool)
	for _, spec := range errcode.All() {
		cataloged[string(spec.Code)] = true
	}
	for code := range declared {
		if !cataloged[code] {
			t.Errorf("constant %q declared in errcode.go has no catalog row", code)
		}
	}
	for code := range cataloged {
		if !declared[code] {
			t.Errorf("catalog row %q has no Code constant in errcode.go", code)
		}
	}
}

// registryEmitCodeRE matches a FW-* code spelled inside a Go string literal.
var registryEmitCodeRE = regexp.MustCompile(`FW-[A-Z][A-Z0-9]*(?:-[A-Z0-9]+)+`)

// TestEmittedFWLiteralsAreRegistered walks every non-test Go file of the root
// module (nested modules such as cmd/fw are separate Go modules and cannot import
// internal/errcode) and requires each FW-* code spelled in a string literal to be
// a registered canonical code. Comments are not string literals and are ignored.
func TestEmittedFWLiteralsAreRegistered(t *testing.T) {
	root := findRepoRoot(t)
	registered := make(map[string]bool)
	for _, spec := range errcode.All() {
		registered[string(spec.Code)] = true
	}

	fset := token.NewFileSet()
	var literals int
	var violations []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && skipRegistryScanDir(name, path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		// go/scanner only tokenizes, so files gated to a newer Go version
		// (generic methods, for example) still scan under an older toolchain.
		tokFile := fset.AddFile(path, -1, len(src))
		var sc scanner.Scanner
		sc.Init(tokFile, src, nil, 0)
		for {
			pos, tok, lit := sc.Scan()
			if tok == token.EOF {
				break
			}
			if tok != token.STRING {
				continue
			}
			value, err := strconv.Unquote(lit)
			if err != nil {
				continue
			}
			for _, code := range registryEmitCodeRE.FindAllString(value, -1) {
				literals++
				if !registered[code] {
					rel, _ := filepath.Rel(root, path)
					violations = append(violations, rel+":"+strconv.Itoa(tokFile.Line(pos))+": "+code)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if literals == 0 {
		t.Fatal("found 0 FW-* string literals, want the framework emit sites")
	}
	for _, v := range violations {
		t.Errorf("%s emits an unregistered code, want a constant from internal/errcode", v)
	}
}

// skipRegistryScanDir reports whether a directory is outside the root module's
// framework code: VCS and generated trees, and any nested module (own go.mod).
func skipRegistryScanDir(name, path string) bool {
	switch name {
	case ".git", "node_modules", "testdata", "dist":
		return true
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	_, err := os.Stat(filepath.Join(path, "go.mod"))
	return err == nil
}
