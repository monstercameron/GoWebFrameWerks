//go:build !js || !wasm

package docsnippets_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

type snippetError struct {
	File    string
	Line    int
	Col     int
	Message string
}

func (e snippetError) String() string {
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Message)
}

type snippetResult struct {
	Snippet snippet
	Mode    string // "file", "decls", "stmts", or "skipped"
	Target  string // "native" or "wasm"
	Errors  []snippetError
}

var stdlibByName = map[string]string{
	"atomic":   "sync/atomic",
	"base64":   "encoding/base64",
	"bytes":    "bytes",
	"context":  "context",
	"errors":   "errors",
	"fmt":      "fmt",
	"hex":      "encoding/hex",
	"html":     "html",
	"http":     "net/http",
	"io":       "io",
	"js":       "syscall/js",
	"json":     "encoding/json",
	"log":      "log",
	"maps":     "maps",
	"math":     "math",
	"os":       "os",
	"path":     "path",
	"filepath": "path/filepath",
	"rand":     "crypto/rand",
	"regexp":   "regexp",
	"sha256":   "crypto/sha256",
	"slices":   "slices",
	"slog":     "log/slog",
	"sort":     "sort",
	"strconv":  "strconv",
	"strings":  "strings",
	"sync":     "sync",
	"testing":  "testing",
	"time":     "time",
	"unicode":  "unicode",
	"url":      "net/url",
}

func (env *moduleEnv) checkSnippet(s snippet) snippetResult {
	if s.SkipReason != "" {
		return snippetResult{Snippet: s, Mode: "skipped"}
	}

	wrapped, lineOffset, mode := wrapSnippet(s, env.pkgByName)
	target := detectTarget(s, wrapped)
	imp := env.nativeImp
	arch := "amd64"
	if target == "wasm" {
		imp = env.wasmImp
		arch = "wasm"
	}

	res := snippetResult{
		Snippet: s,
		Mode:    mode,
		Target:  target,
	}

	fset := token.NewFileSet()
	file, parseErr := parser.ParseFile(fset, s.File, wrapped, 0)
	if parseErr != nil {
		if el, ok := parseErr.(scanner.ErrorList); ok {
			for _, e := range el {
				res.Errors = append(res.Errors, snippetError{
					File:    s.File,
					Line:    mapLine(s.CodeLine, e.Pos.Line, lineOffset),
					Col:     e.Pos.Column,
					Message: e.Msg,
				})
			}
			return res
		}
		res.Errors = append(res.Errors, snippetError{
			File:    s.File,
			Line:    s.Line,
			Message: parseErr.Error(),
		})
		return res
	}

	pkgName := "snippet"
	if file.Name != nil && file.Name.Name != "" {
		pkgName = file.Name.Name
	}

	var errs []snippetError
	cfg := types.Config{
		Importer: imp,
		Sizes:    types.SizesFor("gc", arch),
		Error: func(err error) {
			if te, ok := err.(types.Error); ok {
				pos := fset.Position(te.Pos)
				errs = append(errs, snippetError{
					File:    s.File,
					Line:    mapLine(s.CodeLine, pos.Line, lineOffset),
					Col:     pos.Column,
					Message: te.Msg,
				})
				return
			}
			errs = append(errs, snippetError{
				File:    s.File,
				Line:    s.Line,
				Message: err.Error(),
			})
		},
	}
	_, _ = cfg.Check(pkgName, fset, []*ast.File{file}, nil)
	res.Errors = errs
	return res
}

func mapLine(codeStartLine, syntheticLine, headerLines int) int {
	l := codeStartLine + syntheticLine - headerLines - 1
	if l < codeStartLine {
		return codeStartLine
	}
	return l
}

func detectTarget(s snippet, wrapped string) string {
	for _, line := range strings.Split(s.Code, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//go:build") {
			if strings.Contains(trimmed, "js") && strings.Contains(trimmed, "wasm") && !strings.Contains(trimmed, "!js") {
				return "wasm"
			}
			if strings.Contains(trimmed, "!js") || strings.Contains(trimmed, "!wasm") {
				return "native"
			}
		}
	}
	if strings.Contains(wrapped, `"syscall/js"`) {
		return "wasm"
	}
	return "native"
}

// wrapSnippet wraps declaration or statement fragments with package header and
// inferred imports (for only the selectors actually referenced).
func wrapSnippet(s snippet, pkgByName map[string]string) (wrapped string, headerLines int, mode string) {
	if hasPackageClause(s.Code) {
		return s.Code, 0, "file"
	}

	// Probe whether the fragment parses as top-level declarations.
	declsProbe := "package snippet\n" + s.Code
	fset := token.NewFileSet()
	declsFile, declsErr := parser.ParseFile(fset, s.File, declsProbe, 0)

	if declsErr == nil {
		imports := inferImports(declsFile, pkgByName)
		return buildDeclsWrapper(s.Code, imports)
	}

	// Probe whether the fragment parses as statements inside a function body.
	stmtsProbe := "package snippet\nfunc _snippet(ctx context.Context) {\n_ = ctx\n" + s.Code + "\n}\n"
	stmtsFile, stmtsErr := parser.ParseFile(fset, s.File, stmtsProbe, 0)
	if stmtsErr == nil {
		imports := inferImports(stmtsFile, pkgByName)
		return buildStmtsWrapper(s.Code, imports)
	}

	// Neither parsed cleanly: choose the wrapper matching the first code token.
	if looksLikeDecls(s.Code) {
		return buildDeclsWrapper(s.Code, nil)
	}
	return buildStmtsWrapper(s.Code, nil)
}

func hasPackageClause(code string) bool {
	for _, line := range strings.Split(code, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "/*") {
			continue
		}
		return strings.HasPrefix(trimmed, "package ") || trimmed == "package"
	}
	return false
}

func looksLikeDecls(code string) bool {
	for _, line := range strings.Split(code, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		for _, kw := range []string{"import ", "import(", "func ", "type ", "var ", "const "} {
			if strings.HasPrefix(trimmed, kw) {
				return true
			}
		}
		return false
	}
	return false
}

func buildDeclsWrapper(code string, imports []string) (string, int, string) {
	var b strings.Builder
	headerLines := 0
	b.WriteString("package snippet\n")
	headerLines++
	if len(imports) > 0 {
		b.WriteString("import (\n")
		headerLines++
		for _, p := range imports {
			b.WriteString("\t\"")
			b.WriteString(p)
			b.WriteString("\"\n")
			headerLines++
		}
		b.WriteString(")\n")
		headerLines++
	}
	b.WriteString(code)
	return b.String(), headerLines, "decls"
}

func buildStmtsWrapper(code string, imports []string) (string, int, string) {
	var b strings.Builder
	headerLines := 0
	b.WriteString("package snippet\n")
	headerLines++
	if len(imports) > 0 {
		b.WriteString("import (\n")
		headerLines++
		for _, p := range imports {
			b.WriteString("\t\"")
			b.WriteString(p)
			b.WriteString("\"\n")
			headerLines++
		}
		b.WriteString(")\n")
		headerLines++
	}
	b.WriteString("func _snippet(ctx context.Context) {\n")
	headerLines++
	b.WriteString("\t_ = ctx\n")
	headerLines++
	b.WriteString(code)
	b.WriteString("\n}\n")
	return b.String(), headerLines, "stmts"
}

func inferImports(file *ast.File, pkgByName map[string]string) []string {
	existing := make(map[string]bool)
	for _, imp := range file.Imports {
		existing[strings.Trim(imp.Path.Value, `"`)] = true
	}

	// Collect locally declared identifiers so we don't mistake local variables
	// like `h := ...` or `url := ...` for package selectors.
	localNames := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Name != nil && x.Name.Name != "_snippet" {
				localNames[x.Name.Name] = true
			}
			if x.Recv != nil {
				for _, f := range x.Recv.List {
					for _, id := range f.Names {
						localNames[id.Name] = true
					}
				}
			}
			if x.Type != nil && x.Type.Params != nil {
				for _, f := range x.Type.Params.List {
					for _, id := range f.Names {
						if id.Name != "ctx" {
							localNames[id.Name] = true
						}
					}
				}
			}
		case *ast.FuncLit:
			if x.Type != nil && x.Type.Params != nil {
				for _, f := range x.Type.Params.List {
					for _, id := range f.Names {
						localNames[id.Name] = true
					}
				}
			}
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						localNames[id.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok && id.Name != "_" {
					localNames[id.Name] = true
				}
				if id, ok := x.Value.(*ast.Ident); ok && id.Name != "_" {
					localNames[id.Name] = true
				}
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				if id.Name != "_" {
					localNames[id.Name] = true
				}
			}
		case *ast.TypeSpec:
			if x.Name != nil {
				localNames[x.Name.Name] = true
			}
		}
		return true
	})

	needed := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		name := id.Name
		if name == "context" {
			needed["context"] = true
			return true
		}
		if localNames[name] {
			return true
		}
		if p, ok := pkgByName[name]; ok {
			needed[p] = true
			return true
		}
		if p, ok := stdlibByName[name]; ok {
			needed[p] = true
		}
		return true
	})

	// Ensure context is imported when the _snippet(ctx context.Context) signature is used.
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "_snippet" {
			needed["context"] = true
		}
	}

	var out []string
	for p := range needed {
		if !existing[p] {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}
