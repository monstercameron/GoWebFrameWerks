package tools

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// ServerOnlyDecl describes a `//fw:server` directive found at file or func scope.
type ServerOnlyDecl struct {
	File           string `json:"file"`
	Line           int    `json:"line"`
	FuncName       string `json:"funcName,omitempty"`
	HasNativeGuard bool   `json:"hasNativeGuard"`
}

// serverOnlyWasmFile captures imports of a Wasm/client file for cross-package checking.
type serverOnlyWasmFile struct {
	file    string
	imports []serverOnlyImport
}

type serverOnlyImport struct {
	path string
	pos  token.Position
}

// ScanServerOnlyDirectives scans non-test Go source files under rootDir for
// `//fw:server` pragma comments (either file-level or directly above a func
// declaration) and returns each declaration along with whether its file has a
// server-only guard (`//go:build !js || !wasm`, `*_native.go`, or `cmd/server/`).
func ScanServerOnlyDirectives(rootDir string) ([]ServerOnlyDecl, error) {
	var decls []ServerOnlyDecl
	fset := token.NewFileSet()

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" || name == ".fw" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}

		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)
		decls = append(decls, scanServerOnlyFile(fset, f, src, relSlash)...)
		return nil
	})
	return decls, err
}

func scanServerOnlyFile(fset *token.FileSet, f *ast.File, src []byte, relSlash string) []ServerOnlyDecl {
	if f == nil {
		return nil
	}
	guarded := hasServerOnlyNativeGuard(src, relSlash)
	handled := make(map[*ast.CommentGroup]bool)
	var decls []ServerOnlyDecl

	// 1. Check func-level `//fw:server` pragmas attached directly to FuncDecl.Doc.
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Doc == nil {
			continue
		}
		if line, ok := findServerOnlyPragmaLine(fset, fn.Doc); ok {
			handled[fn.Doc] = true
			decls = append(decls, ServerOnlyDecl{
				File:           relSlash,
				Line:           line,
				FuncName:       fn.Name.Name,
				HasNativeGuard: guarded,
			})
		}
	}

	// 2. Check file-level `//fw:server` pragmas (any comment group outside function bodies).
	for _, cg := range f.Comments {
		if handled[cg] || isInsideAnyFuncBody(f, cg) {
			continue
		}
		if line, ok := findServerOnlyPragmaLine(fset, cg); ok {
			decls = append(decls, ServerOnlyDecl{
				File:           relSlash,
				Line:           line,
				HasNativeGuard: guarded,
			})
		}
	}

	return decls
}

func findServerOnlyPragmaLine(fset *token.FileSet, cg *ast.CommentGroup) (int, bool) {
	for _, c := range cg.List {
		if isServerOnlyPragma(c.Text) {
			return fset.Position(c.Pos()).Line, true
		}
	}
	return 0, false
}

func isServerOnlyPragma(text string) bool {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "//fw:server") {
		return false
	}
	rest := trimmed[len("//fw:server"):]
	return rest == "" || rest[0] == ' ' || rest[0] == '\t'
}

func isInsideAnyFuncBody(f *ast.File, cg *ast.CommentGroup) bool {
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if cg.Pos() >= fn.Body.Lbrace && cg.End() <= fn.Body.Rbrace {
			return true
		}
	}
	return false
}

func isWasmOrClientFile(relSlash string) bool {
	return strings.HasSuffix(relSlash, "_wasm.go") || strings.Contains("/"+relSlash, "/cmd/client/")
}

func hasServerOnlyNativeGuard(src []byte, relSlash string) bool {
	if strings.HasSuffix(relSlash, "_native.go") {
		return true
	}
	if strings.Contains("/"+relSlash, "/cmd/server/") {
		return true
	}
	return hasServerOnlyBuildConstraint(src)
}

func hasServerOnlyBuildConstraint(src []byte) bool {
	inBlockComment := false
	for _, raw := range strings.Split(string(src), "\n") {
		line := strings.TrimSpace(raw)
		if inBlockComment {
			if idx := strings.Index(line, "*/"); idx >= 0 {
				inBlockComment = false
				line = strings.TrimSpace(line[idx+2:])
			} else {
				continue
			}
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/*") {
			if idx := strings.Index(line, "*/"); idx >= 0 {
				line = strings.TrimSpace(line[idx+2:])
				if line == "" {
					continue
				}
			} else {
				inBlockComment = true
				continue
			}
		}
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !strings.HasPrefix(line, "//go:build") && !strings.HasPrefix(line, "// +build") {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			continue
		}
		if isServerOnlyConstraintExpr(expr) {
			return true
		}
	}
	return false
}

var nonWasmBuildTags = map[string]bool{
	"linux":     true,
	"darwin":    true,
	"windows":   true,
	"freebsd":   true,
	"openbsd":   true,
	"netbsd":    true,
	"dragonfly": true,
	"solaris":   true,
	"illumos":   true,
	"aix":       true,
	"plan9":     true,
	"unix":      true,
	"amd64":     true,
	"arm64":     true,
	"386":       true,
	"arm":       true,
}

func isServerOnlyConstraintExpr(expr constraint.Expr) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return nonWasmBuildTags[e.Tag]
	case *constraint.NotExpr:
		switch inner := e.X.(type) {
		case *constraint.TagExpr:
			return inner.Tag == "js" || inner.Tag == "wasm"
		case *constraint.AndExpr:
			// !(js && wasm)
			return isJSOrWasmPair(inner.X, inner.Y)
		default:
			return false
		}
	case *constraint.AndExpr:
		return isServerOnlyConstraintExpr(e.X) || isServerOnlyConstraintExpr(e.Y)
	case *constraint.OrExpr:
		return isServerOnlyConstraintExpr(e.X) && isServerOnlyConstraintExpr(e.Y)
	default:
		return false
	}
}

func isJSOrWasmPair(x, y constraint.Expr) bool {
	tx, okX := x.(*constraint.TagExpr)
	ty, okY := y.(*constraint.TagExpr)
	if !okX || !okY {
		return false
	}
	return (tx.Tag == "js" && ty.Tag == "wasm") || (tx.Tag == "wasm" && ty.Tag == "js")
}

func readModulePath(rootDir string) string {
	raw, err := os.ReadFile(filepath.Join(rootDir, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "module ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				return strings.Trim(fields[1], `"`)
			}
		}
	}
	return ""
}

// checkServerOnlyDirectives enforces FW-VET-SERVER-ONLY-IN-WASM rules across
// collected `//fw:server` declarations and Wasm/client file imports.
func checkServerOnlyDirectives(rootDir string, decls []ServerOnlyDecl, wasmFiles []serverOnlyWasmFile) []diag.Diagnostic {
	if len(decls) == 0 {
		return nil
	}

	var diags []diag.Diagnostic
	serverPkgDirs := make(map[string]bool)

	// Rule 1: Every `//fw:server` file must carry a server-only native guard.
	for _, decl := range decls {
		dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(decl.File)))
		serverPkgDirs[dir] = true

		if !decl.HasNativeGuard {
			msg := "file marked //fw:server lacks a server-only build guard and may leak into the Wasm binary"
			if decl.FuncName != "" {
				msg = fmt.Sprintf("func %s marked //fw:server lacks a server-only build guard and may leak into the Wasm binary", decl.FuncName)
			}
			diags = append(diags, diag.Diagnostic{
				Code:     "FW-VET-SERVER-ONLY-IN-WASM",
				Severity: "error",
				File:     decl.File,
				Line:     decl.Line,
				Col:      1,
				Message:  msg,
				Hint:     "Add `//go:build !js || !wasm` at the top of the file, rename it to `*_native.go`, or move it under `cmd/server/`.",
			})
		}
	}

	if len(wasmFiles) == 0 {
		return diags
	}

	modPath := readModulePath(rootDir)
	fullServerPkgs := make(map[string]bool, len(serverPkgDirs))
	if modPath != "" {
		for dir := range serverPkgDirs {
			if dir == "." {
				fullServerPkgs[modPath] = true
			} else {
				fullServerPkgs[modPath+"/"+dir] = true
			}
		}
	}

	isServerOnlyImport := func(impPath string) bool {
		if modPath != "" {
			return fullServerPkgs[impPath]
		}
		for dir := range serverPkgDirs {
			if dir == "." {
				continue
			}
			if impPath == dir || strings.HasSuffix(impPath, "/"+dir) {
				return true
			}
		}
		return false
	}

	// Rule 2: Wasm/client files must not import any package marked `//fw:server`.
	for _, wf := range wasmFiles {
		for _, imp := range wf.imports {
			if isServerOnlyImport(imp.path) {
				diags = append(diags, diag.Diagnostic{
					Code:     "FW-VET-SERVER-ONLY-IN-WASM",
					Severity: "error",
					File:     wf.file,
					Line:     imp.pos.Line,
					Col:      imp.pos.Column,
					Message:  fmt.Sprintf("client/Wasm file imports server-only package %q marked with //fw:server", imp.path),
					Hint:     "Remove this import from `*_wasm.go` / `cmd/client/` and invoke server logic over HTTP/RPC instead.",
				})
			}
		}
	}

	return diags
}
