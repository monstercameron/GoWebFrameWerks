package tools

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestScaffoldInputsHaveAnIdOrName checks every form control the templates render. An
// input with neither id nor name is reported by the browser's audit as a form
// issue, and the template is what a new app starts from.
func TestScaffoldInputsHaveAnIdOrName(t *testing.T) {
	for _, tc := range []struct {
		name     string
		template string
	}{
		{"default", TemplateDefault}, {"local-first", TemplateLocalFirst}, {"crud", TemplateCRUD}, {"feed", TemplateFeed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ScaffoldProjectWithOptions(t.TempDir(), "inputs-app", ScaffoldOptions{Template: tc.template, Table: "notes"})
			if err != nil {
				t.Fatalf("scaffold: %v", err)
			}
			for _, rel := range result.Files {
				if !strings.HasSuffix(rel, ".go") {
					continue
				}
				path := filepath.Join(result.ProjectDir, filepath.FromSlash(rel))
				src, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				fset := token.NewFileSet()
				file, err := parser.ParseFile(fset, path, src, 0)
				if err != nil {
					t.Fatalf("parse %s: %v", rel, err)
				}
				ast.Inspect(file, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || !isHTMLControl(call.Fun) {
						return true
					}
					if !hasIDOrName(call.Args) {
						t.Errorf("%s:%d: %s has no id and no name", rel, fset.Position(call.Pos()).Line, call.Fun.(*ast.SelectorExpr).Sel.Name)
					}
					return true
				})
			}
		})
	}
}

// isHTMLControl matches the framework's form controls, h.Input, h.Select and
// h.Textarea, and not some other type's method of the same name. The browser's
// form audit covers all three.
func isHTMLControl(fn ast.Expr) bool {
	sel, ok := fn.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "h" {
		return false
	}
	switch sel.Sel.Name {
	case "Input", "Select", "Textarea":
		return true
	}
	return false
}

func isSelectorNamed(fn ast.Expr, name string) bool {
	sel, ok := fn.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == name
}

// hasIDOrName reports whether an argument list sets an id, or a name, through
// h.ID(...), h.Attr("id"|"name", ...) or h.Name(...).
func hasIDOrName(args []ast.Expr) bool {
	for _, a := range args {
		call, ok := a.(*ast.CallExpr)
		if !ok {
			continue
		}
		if isSelectorNamed(call.Fun, "ID") || isSelectorNamed(call.Fun, "Name") {
			return true
		}
		if isSelectorNamed(call.Fun, "Attr") && len(call.Args) > 0 {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok {
				if key, err := strconv.Unquote(lit.Value); err == nil && (key == "id" || key == "name") {
					return true
				}
			}
		}
	}
	return false
}
