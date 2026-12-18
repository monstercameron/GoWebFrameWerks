//go:build !js || !wasm

package errcode_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate go.mod from %s", dir)
		}
		dir = parent
	}
}

// ratchetPackages lists framework packages enforced by the AST CI ratchet.
// Extend this slice as additional Wave 1+ core packages land.
var ratchetPackages = []string{
	"sanitize",
	"internal/errcode",
	"internal/devhook",
	"internal/view",
	"rx",
	"h",
	"css",
	"router",
	"rpc",
	"parallel",
	"app",
	"head",
	"a11y",
	"validate",
	"i18n",
	"flags",
	"anim",
	"virtual",
}

func collectFrameworkGoFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	for _, pkg := range ratchetPackages {
		pkgDir := filepath.Join(root, filepath.FromSlash(pkg))
		err := filepath.WalkDir(pkgDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path != pkgDir {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("WalkDir(%s): %v", pkgDir, err)
		}
	}
	if len(files) == 0 {
		t.Fatalf("found 0 non-test Go files under %s", root)
	}
	return files
}

func isCodedErrorCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		if id, ok := fn.X.(*ast.Ident); ok {
			return id.Name == "errcode" && fn.Sel.Name == "New"
		}
	case *ast.Ident:
		return fn.Name == "New"
	}
	return false
}

func collectRecoveredIdents(fn ast.Node) map[string]bool {
	recovered := make(map[string]bool)
	ast.Inspect(fn, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Rhs) != 1 || len(assign.Lhs) != 1 {
			return true
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "recover" {
			if lhs, ok := assign.Lhs[0].(*ast.Ident); ok {
				recovered[lhs.Name] = true
			}
		}
		return true
	})
	return recovered
}

// TestNoNewUncodedPanics enforces AGENTS.md: every framework panic(...) MUST
// use errcode.New(...) or re-panic a recovered value.
func TestNoNewUncodedPanics(t *testing.T) {
	root := findRepoRoot(t)
	files := collectFrameworkGoFiles(t, root)
	fset := token.NewFileSet()

	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("ParseFile(%s): %v", path, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			recovered := collectRecoveredIdents(fn.Body)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if !ok || id.Name != "panic" || len(call.Args) != 1 {
					return true
				}
				arg := call.Args[0]
				if isCodedErrorCall(arg) {
					return true
				}
				if argID, ok := arg.(*ast.Ident); ok && recovered[argID.Name] {
					return true
				}
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d: uncoded panic(...) — use errcode.New(code, msg, cause)", pos.Filename, pos.Line)
				return true
			})
		}
	}
}

// TestNoNewUncodedErrors enforces that framework functions do not construct
// ad-hoc errors.New(...) or fmt.Errorf(...) instead of errcode.New(...).
// Package-level sentinel declarations (var ErrX = errors.New(...)) are allowed.
func TestNoNewUncodedErrors(t *testing.T) {
	root := findRepoRoot(t)
	files := collectFrameworkGoFiles(t, root)
	fset := token.NewFileSet()

	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("ParseFile(%s): %v", path, err)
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
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				if (pkg.Name == "errors" && sel.Sel.Name == "New") || (pkg.Name == "fmt" && sel.Sel.Name == "Errorf") {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: uncoded %s.%s(...) — use errcode.New(code, msg, cause)", pos.Filename, pos.Line, pkg.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}
