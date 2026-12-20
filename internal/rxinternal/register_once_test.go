//go:build !js || !wasm

package rxinternal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	_ "github.com/monstercameron/GoWebFrameWerks/rx"
)

// moduleRoot returns the repository root, two levels above this package.
func moduleRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolving module root: %v", err)
	}
	return root
}

// The hooks table is immutable wiring: Register may be called only from the
// init function of package rx. Any other call site would write the table after
// init, racing readers on other goroutines.
func TestRegisterOnlyCalledFromRxInit(t *testing.T) {
	root := moduleRoot(t)
	var got []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", ".fw", "dist":
				return filepath.SkipDir
			}
			if path != root {
				if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
					return filepath.SkipDir // nested module (cmd/fw, bench, ...)
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			return nil // unparsable files are some other check's concern
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Register" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "rxinternal" {
					return true
				}
				rel, _ := filepath.Rel(root, path)
				got = append(got, filepath.ToSlash(rel)+":"+fn.Name.Name)
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking module: %v", err)
	}
	want := []string{"rx/runtime.go:init"}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("rxinternal.Register call sites = %v, want %v", got, want)
	}
}

// Importing rx must have wired every hook, so callers never see a half-filled table.
func TestRxInitWiresHooks(t *testing.T) {
	if got := rxinternal.NewChildOwners(nil, 1); got == nil {
		t.Fatal("NewChildOwners() = nil after importing rx, want a slab")
	}
}
