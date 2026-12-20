package tools

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func inspectFramework(projectDir string) FrameworkCheck {
	var result FrameworkCheck
	if raw, err := os.ReadFile(filepath.Join(projectDir, "go.mod")); err == nil {
		lines := strings.Split(string(raw), "\n")
		for _, line := range lines {
			fields := strings.Fields(line)
			for i, field := range fields {
				if field == "github.com/monstercameron/GoWebFrameWerks" && i+1 < len(fields) {
					result.Version = fields[i+1]
				}
			}
		}
	}
	fset := token.NewFileSet()
	_ = filepath.WalkDir(projectDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			fun := call.Fun
			switch indexed := fun.(type) {
			case *ast.IndexExpr:
				fun = indexed.X
			case *ast.IndexListExpr:
				fun = indexed.X
			}
			selector, ok := fun.(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Query" && selector.Sel.Name != "Action" && selector.Sel.Name != "Stream" {
				return true
			}
			lit, ok := call.Args[1].(*ast.BasicLit)
			if ok && lit.Kind == token.STRING {
				name := strings.Trim(lit.Value, "\"`")
				if name != "" {
					result.Procedures = append(result.Procedures, name)
				}
			}
			return true
		})
		return nil
	})
	sort.Strings(result.Procedures)
	return result
}
