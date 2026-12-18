package tools

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// VetResult summarizes `fw vet` AST policy findings.
type VetResult struct {
	FilesScanned int               `json:"filesScanned"`
	Diagnostics  []diag.Diagnostic `json:"diagnostics,omitempty"`
}

var bannedWasmPkgs = map[string]bool{
	"reflect":          true,
	"net/http":         true,
	"encoding/json/v2": true,
	"fmt":              true,
	"regexp":           true,
	"html/template":    true,
	"log/slog":         true,
	"database/sql":     true,
}

// RunVet performs GoWebFrameWerks static AST checks across Go source files under rootDir.
func RunVet(rootDir string) (VetResult, error) {
	var res VetResult
	fset := token.NewFileSet()

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}

		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		res.FilesScanned++
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		checkGlobalSignals(fset, f, relSlash, &res)
		checkCallAudits(fset, f, relSlash, &res)
		checkWasmBannedImports(fset, f, relSlash, &res)
		checkParallelClosures(fset, f, relSlash, &res)
		checkInitDOMGlobals(fset, f, relSlash, &res)
		checkEffectSSR(fset, f, relSlash, &res)
		return nil
	})
	return res, err
}

func checkGlobalSignals(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, val := range vs.Values {
				if isSelectorCall(val, "rx", "New") || isSelectorCall(val, "rx", "NewEqual") || isSelectorCall(val, "rx", "NewSignal") || isSelectorCall(val, "rx", "NewMemo") {
					pos := fset.Position(vs.Pos())
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-VET-GLOBAL-SIGNAL",
						Severity: "error",
						File:     file,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  "package-level mutable rx.Signal/Memo is forbidden in shared/SSR code",
						Hint:     "Move the signal inside a component function or request-scoped rx.Provide.",
						Docs:     "docs/error-codes.md#fw-vet-global-signal",
					})
				}
			}
		}
	}
}

func checkCallAudits(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		pos := fset.Position(call.Pos())
		switch {
		case isSelectorCall(call, "h", "UnsafeURL"):
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-VET-UNSAFE-URL",
				Severity: "warning",
				File:     file,
				Line:     pos.Line,
				Col:      pos.Column,
				Message:  "audited use of h.UnsafeURL",
				Hint:     "Prefer sanitize.URL or typed h.Href/h.Src unless a trusted constant is required.",
			})
		case isSelectorCall(call, "css", "RawDecl"), isSelectorCall(call, "css", "UnsafeExternalClass"):
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-VET-RAW-CSS",
				Severity: "warning",
				File:     file,
				Line:     pos.Line,
				Col:      pos.Column,
				Message:  "audited use of css.RawDecl or css.UnsafeExternalClass",
				Hint:     "Prefer typed css.* property builders where possible.",
			})
		case isSelectorCall(call, "h", "Table"):
			hasTbody := false
			for _, arg := range call.Args {
				if isSelectorCall(arg, "h", "Tbody") {
					hasTbody = true
					break
				}
			}
			if !hasTbody && len(call.Args) > 0 {
				res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
					Code:     "FW-VET-TABLE-TBODY",
					Severity: "warning",
					File:     file,
					Line:     pos.Line,
					Col:      pos.Column,
					Message:  "h.Table without explicit h.Tbody may cause browser/SSR hydration mismatch",
					Hint:     "Wrap table rows in explicit h.Tbody(...).",
				})
			}
		}
		return true
	})
}

func checkWasmBannedImports(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	isWasmFile := strings.HasSuffix(file, "_wasm.go") || strings.Contains("/"+file, "/cmd/client/")
	if !isWasmFile {
		return
	}
	for _, imp := range f.Imports {
		pkg := strings.Trim(imp.Path.Value, `"`)
		if bannedWasmPkgs[pkg] {
			pos := fset.Position(imp.Pos())
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-VET-BANNED-WASM-IMPORT",
				Severity: "error",
				File:     file,
				Line:     pos.Line,
				Col:      pos.Column,
				Message:  fmt.Sprintf("banned heavy import %q in client/Wasm file", pkg),
				Hint:     "Remove this import from _wasm.go / cmd/client to keep Wasm bundles lean and TinyGo-compatible.",
			})
		}
	}
}

func isSelectorCall(n ast.Node, pkg, fn string) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	fun := call.Fun
	if idx, ok := fun.(*ast.IndexExpr); ok {
		fun = idx.X
	} else if idx, ok := fun.(*ast.IndexListExpr); ok {
		fun = idx.X
	}
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	return id.Name == pkg && sel.Sel.Name == fn
}

func importIdent(f *ast.File, pkgPath string, suffixMatch bool) (alias string, dot bool, found bool) {
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		matched := p == pkgPath || (suffixMatch && strings.HasSuffix(p, "/"+pkgPath))
		if !matched {
			continue
		}
		if imp.Name != nil {
			switch imp.Name.Name {
			case "_":
				continue
			case ".":
				return "", true, true
			default:
				return imp.Name.Name, false, true
			}
		}
		parts := strings.Split(p, "/")
		return parts[len(parts)-1], false, true
	}
	return "", false, false
}

type vetScopeStack struct {
	scopes []map[string]bool
}

func (s *vetScopeStack) push() {
	s.scopes = append(s.scopes, make(map[string]bool))
}

func (s *vetScopeStack) pop() {
	if len(s.scopes) > 0 {
		s.scopes = s.scopes[:len(s.scopes)-1]
	}
}

func (s *vetScopeStack) declare(name string) {
	if name == "" || name == "_" || len(s.scopes) == 0 {
		return
	}
	s.scopes[len(s.scopes)-1][name] = true
}

func (s *vetScopeStack) declareFields(fl *ast.FieldList) {
	if fl == nil {
		return
	}
	for _, field := range fl.List {
		for _, id := range field.Names {
			s.declare(id.Name)
		}
	}
}

func (s *vetScopeStack) has(name string) bool {
	for i := len(s.scopes) - 1; i >= 0; i-- {
		if s.scopes[i][name] {
			return true
		}
	}
	return false
}

func (s *vetScopeStack) snapshot() map[string]bool {
	out := make(map[string]bool)
	for _, sc := range s.scopes {
		for k := range sc {
			out[k] = true
		}
	}
	return out
}

func isParallelDefineCall(call *ast.CallExpr, alias string, dot bool) bool {
	fun := call.Fun
	switch ix := fun.(type) {
	case *ast.IndexExpr:
		fun = ix.X
	case *ast.IndexListExpr:
		fun = ix.X
	}
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if alias == "" {
			return false
		}
		id, ok := fn.X.(*ast.Ident)
		return ok && id.Name == alias && (fn.Sel.Name == "Define" || fn.Sel.Name == "DefineStream")
	case *ast.Ident:
		return dot && (fn.Name == "Define" || fn.Name == "DefineStream")
	default:
		return false
	}
}

func checkParallelClosures(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	alias, dot, found := importIdent(f, "parallel", true)
	if !found {
		return
	}

	var stack vetScopeStack
	var onCall func(*ast.CallExpr)
	onCall = func(e *ast.CallExpr) {
		if !isParallelDefineCall(e, alias, dot) || len(e.Args) < 3 {
			return
		}
		fnLit, ok := e.Args[2].(*ast.FuncLit)
		if !ok {
			return
		}
		enclosing := stack.snapshot()
		if len(enclosing) > 0 {
			checkFuncLitCaptures(fset, fnLit, enclosing, file, res)
		}
	}

	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		stack.push()
		stack.declareFields(fn.Recv)
		stack.declareFields(fn.Type.Params)
		stack.declareFields(fn.Type.Results)
		walkScopedStmt(fn.Body, &stack, onCall, nil)
		stack.pop()
	}
}

func checkFuncLitCaptures(fset *token.FileSet, fnLit *ast.FuncLit, enclosing map[string]bool, file string, res *VetResult) {
	var inner vetScopeStack
	inner.push()
	inner.declareFields(fnLit.Type.Params)
	inner.declareFields(fnLit.Type.Results)
	reported := make(map[string]bool)

	onIdent := func(id *ast.Ident) {
		if id == nil {
			return
		}
		name := id.Name
		if name == "_" || name == "nil" || name == "true" || name == "false" || name == "iota" {
			return
		}
		if inner.has(name) || !enclosing[name] || reported[name] {
			return
		}
		reported[name] = true
		pos := fset.Position(id.Pos())
		res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
			Code:     "FW-VET-PARALLEL-CLOSURE",
			Severity: "error",
			File:     file,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  fmt.Sprintf("parallel task literal captures enclosing local variable %q; Web Workers run in isolated memory and cannot see main-thread closure state", name),
			Hint:     "Pass required data through the task input parameter or define the task handler as a package-level function.",
		})
	}

	walkScopedStmt(fnLit.Body, &inner, nil, onIdent)
	inner.pop()
}

func walkScopedStmt(stmt ast.Stmt, stack *vetScopeStack, onCall func(*ast.CallExpr), onIdent func(*ast.Ident)) {
	if stmt == nil {
		return
	}
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		stack.push()
		for _, sub := range s.List {
			walkScopedStmt(sub, stack, onCall, onIdent)
		}
		stack.pop()
	case *ast.IfStmt:
		stack.push()
		walkScopedStmt(s.Init, stack, onCall, onIdent)
		walkScopedExpr(s.Cond, stack, onCall, onIdent)
		walkScopedStmt(s.Body, stack, onCall, onIdent)
		walkScopedStmt(s.Else, stack, onCall, onIdent)
		stack.pop()
	case *ast.ForStmt:
		stack.push()
		walkScopedStmt(s.Init, stack, onCall, onIdent)
		walkScopedExpr(s.Cond, stack, onCall, onIdent)
		walkScopedStmt(s.Post, stack, onCall, onIdent)
		walkScopedStmt(s.Body, stack, onCall, onIdent)
		stack.pop()
	case *ast.RangeStmt:
		stack.push()
		walkScopedExpr(s.X, stack, onCall, onIdent)
		if s.Tok == token.DEFINE {
			if id, ok := s.Key.(*ast.Ident); ok {
				stack.declare(id.Name)
			}
			if id, ok := s.Value.(*ast.Ident); ok {
				stack.declare(id.Name)
			}
		} else {
			walkScopedExpr(s.Key, stack, onCall, onIdent)
			walkScopedExpr(s.Value, stack, onCall, onIdent)
		}
		walkScopedStmt(s.Body, stack, onCall, onIdent)
		stack.pop()
	case *ast.SwitchStmt:
		stack.push()
		walkScopedStmt(s.Init, stack, onCall, onIdent)
		walkScopedExpr(s.Tag, stack, onCall, onIdent)
		walkScopedStmt(s.Body, stack, onCall, onIdent)
		stack.pop()
	case *ast.TypeSwitchStmt:
		stack.push()
		walkScopedStmt(s.Init, stack, onCall, onIdent)
		walkScopedStmt(s.Assign, stack, onCall, onIdent)
		walkScopedStmt(s.Body, stack, onCall, onIdent)
		stack.pop()
	case *ast.SelectStmt:
		walkScopedStmt(s.Body, stack, onCall, onIdent)
	case *ast.CaseClause:
		stack.push()
		for _, e := range s.List {
			walkScopedExpr(e, stack, onCall, onIdent)
		}
		for _, sub := range s.Body {
			walkScopedStmt(sub, stack, onCall, onIdent)
		}
		stack.pop()
	case *ast.CommClause:
		stack.push()
		walkScopedStmt(s.Comm, stack, onCall, onIdent)
		for _, sub := range s.Body {
			walkScopedStmt(sub, stack, onCall, onIdent)
		}
		stack.pop()
	case *ast.DeclStmt:
		gd, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, v := range vs.Values {
				walkScopedExpr(v, stack, onCall, onIdent)
			}
			for _, name := range vs.Names {
				stack.declare(name.Name)
			}
		}
	case *ast.AssignStmt:
		for _, rhs := range s.Rhs {
			walkScopedExpr(rhs, stack, onCall, onIdent)
		}
		if s.Tok == token.DEFINE {
			for _, lhs := range s.Lhs {
				if id, ok := lhs.(*ast.Ident); ok {
					stack.declare(id.Name)
				}
			}
		} else {
			for _, lhs := range s.Lhs {
				walkScopedExpr(lhs, stack, onCall, onIdent)
			}
		}
	case *ast.ExprStmt:
		walkScopedExpr(s.X, stack, onCall, onIdent)
	case *ast.ReturnStmt:
		for _, r := range s.Results {
			walkScopedExpr(r, stack, onCall, onIdent)
		}
	case *ast.DeferStmt:
		walkScopedExpr(s.Call, stack, onCall, onIdent)
	case *ast.GoStmt:
		walkScopedExpr(s.Call, stack, onCall, onIdent)
	case *ast.SendStmt:
		walkScopedExpr(s.Chan, stack, onCall, onIdent)
		walkScopedExpr(s.Value, stack, onCall, onIdent)
	case *ast.IncDecStmt:
		walkScopedExpr(s.X, stack, onCall, onIdent)
	case *ast.LabeledStmt:
		walkScopedStmt(s.Stmt, stack, onCall, onIdent)
	}
}

func walkScopedExpr(expr ast.Expr, stack *vetScopeStack, onCall func(*ast.CallExpr), onIdent func(*ast.Ident)) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if onIdent != nil {
			onIdent(e)
		}
	case *ast.SelectorExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
	case *ast.CallExpr:
		if onCall != nil {
			onCall(e)
		}
		walkScopedExpr(e.Fun, stack, onCall, onIdent)
		start := 0
		if fnID, ok := e.Fun.(*ast.Ident); ok && (fnID.Name == "make" || fnID.Name == "new") && len(e.Args) > 0 {
			start = 1
		}
		for i := start; i < len(e.Args); i++ {
			walkScopedExpr(e.Args[i], stack, onCall, onIdent)
		}
	case *ast.FuncLit:
		stack.push()
		stack.declareFields(e.Type.Params)
		stack.declareFields(e.Type.Results)
		walkScopedStmt(e.Body, stack, onCall, onIdent)
		stack.pop()
	case *ast.BinaryExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
		walkScopedExpr(e.Y, stack, onCall, onIdent)
	case *ast.UnaryExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
	case *ast.StarExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
	case *ast.ParenExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
	case *ast.IndexExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
		walkScopedExpr(e.Index, stack, onCall, onIdent)
	case *ast.IndexListExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
		for _, idx := range e.Indices {
			walkScopedExpr(idx, stack, onCall, onIdent)
		}
	case *ast.SliceExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
		walkScopedExpr(e.Low, stack, onCall, onIdent)
		walkScopedExpr(e.High, stack, onCall, onIdent)
		walkScopedExpr(e.Max, stack, onCall, onIdent)
	case *ast.TypeAssertExpr:
		walkScopedExpr(e.X, stack, onCall, onIdent)
	case *ast.CompositeLit:
		_, isMap := e.Type.(*ast.MapType)
		_, isArr := e.Type.(*ast.ArrayType)
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if isMap || isArr {
					walkScopedExpr(kv.Key, stack, onCall, onIdent)
				}
				walkScopedExpr(kv.Value, stack, onCall, onIdent)
				continue
			}
			walkScopedExpr(elt, stack, onCall, onIdent)
		}
	case *ast.KeyValueExpr:
		walkScopedExpr(e.Value, stack, onCall, onIdent)
	}
}

var domInitGlobals = map[string]bool{
	"window":         true,
	"document":       true,
	"localStorage":   true,
	"sessionStorage": true,
}

func checkInitDOMGlobals(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	jsAlias, dot, found := importIdent(f, "syscall/js", false)
	if !found {
		return
	}

	topFuncs := make(map[string]*ast.FuncDecl)
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Body != nil {
			topFuncs[fn.Name.Name] = fn
		}
	}

	isJSGlobalCall := func(expr ast.Expr) bool {
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		switch fn := call.Fun.(type) {
		case *ast.SelectorExpr:
			if jsAlias == "" {
				return false
			}
			id, ok := fn.X.(*ast.Ident)
			return ok && id.Name == jsAlias && fn.Sel.Name == "Global"
		case *ast.Ident:
			return dot && fn.Name == "Global"
		default:
			return false
		}
	}

	visited := make(map[string]bool)
	var scanBody func(body *ast.BlockStmt)
	scanBody = func(body *ast.BlockStmt) {
		globalVars := make(map[string]bool)
		ast.Inspect(body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.AssignStmt:
				for i, rhs := range node.Rhs {
					if isJSGlobalCall(rhs) && i < len(node.Lhs) {
						if id, ok := node.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
							globalVars[id.Name] = true
						}
					}
				}
			case *ast.ValueSpec:
				for i, val := range node.Values {
					if isJSGlobalCall(val) && i < len(node.Names) && node.Names[i].Name != "_" {
						globalVars[node.Names[i].Name] = true
					}
				}
			case *ast.CallExpr:
				// Check same-file helper calls from init().
				if fnID, ok := node.Fun.(*ast.Ident); ok {
					if helper, exists := topFuncs[fnID.Name]; exists && fnID.Name != "init" && !visited[fnID.Name] {
						visited[fnID.Name] = true
						scanBody(helper.Body)
					}
				}
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Get" || len(node.Args) != 1 {
					return true
				}
				lit, ok := node.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				target := strings.Trim(lit.Value, `"`)
				if !domInitGlobals[target] {
					return true
				}
				isGlobalRecv := isJSGlobalCall(sel.X)
				if !isGlobalRecv {
					if id, ok := sel.X.(*ast.Ident); ok && globalVars[id.Name] {
						isGlobalRecv = true
					}
				}
				if isGlobalRecv {
					pos := fset.Position(node.Pos())
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-VET-INIT-DOM",
						Severity: "warning",
						File:     file,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  fmt.Sprintf("init() references browser DOM global %q via syscall/js, which is undefined in Web Worker scope", target),
						Hint:     "Defer DOM global access until mount/runtime execution, or guard with !js.Global().Get(\"window\").IsUndefined().",
					})
				}
			}
			return true
		})
	}

	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "init" || fn.Body == nil {
			continue
		}
		scanBody(fn.Body)
	}
}

var effectSideEffectPkgs = map[string]bool{
	"app":       true,
	"parallel":  true,
	"rpc":       true,
	"time":      true,
	"http":      true,
	"js":        true,
	"web":       true,
	"observers": true,
	"storage":   true,
	"cache":     true,
	"realtime":  true,
	"device":    true,
	"graphics":  true,
	"workers":   true,
	"anim":      true,
	"log":       true,
	"slog":      true,
}

var effectSideEffectMethods = map[string]bool{
	"AddEventListener":      true,
	"RemoveEventListener":   true,
	"Focus":                 true,
	"Blur":                  true,
	"ScrollIntoView":        true,
	"ScrollTo":              true,
	"PostMessage":           true,
	"Fetch":                 true,
	"Flush":                 true,
	"Subscribe":             true,
	"Observe":               true,
	"Disconnect":            true,
	"SetTimeout":            true,
	"SetInterval":           true,
	"RequestAnimationFrame": true,
}

func checkEffectSSR(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	rxAlias, rxDot, rxFound := importIdent(f, "rx", true)
	if !rxFound {
		return
	}
	hAlias, hDot, hFound := importIdent(f, "h", true)
	viewAlias, viewDot, viewFound := importIdent(f, "view", true)
	if !hFound && !viewFound {
		return
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch fn := n.(type) {
		case *ast.FuncDecl:
			if fn.Body != nil && returnsUINode(fn.Type, hAlias, hDot, hFound, viewAlias, viewDot, viewFound) {
				inspectComponentEffectSSR(fset, fn.Body, file, rxAlias, rxDot, res)
			}
		case *ast.FuncLit:
			if fn.Body != nil && returnsUINode(fn.Type, hAlias, hDot, hFound, viewAlias, viewDot, viewFound) {
				inspectComponentEffectSSR(fset, fn.Body, file, rxAlias, rxDot, res)
			}
		}
		return true
	})
}

func returnsUINode(ft *ast.FuncType, hAlias string, hDot, hFound bool, viewAlias string, viewDot, viewFound bool) bool {
	if ft == nil || ft.Results == nil {
		return false
	}
	for _, field := range ft.Results.List {
		switch t := field.Type.(type) {
		case *ast.SelectorExpr:
			id, ok := t.X.(*ast.Ident)
			if !ok || t.Sel.Name != "Node" {
				continue
			}
			if (hFound && !hDot && id.Name == hAlias) || (viewFound && !viewDot && id.Name == viewAlias) {
				return true
			}
		case *ast.Ident:
			if t.Name == "Node" && (hDot || viewDot) {
				return true
			}
		}
	}
	return false
}

func isRxNamedCall(expr ast.Expr, rxAlias string, rxDot bool, names ...string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	fun := call.Fun
	switch ix := fun.(type) {
	case *ast.IndexExpr:
		fun = ix.X
	case *ast.IndexListExpr:
		fun = ix.X
	}
	matchName := func(got string) bool {
		for _, want := range names {
			if got == want {
				return true
			}
		}
		return false
	}
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if rxAlias == "" {
			return false
		}
		id, ok := fn.X.(*ast.Ident)
		return ok && id.Name == rxAlias && matchName(fn.Sel.Name)
	case *ast.Ident:
		return rxDot && matchName(fn.Name)
	default:
		return false
	}
}

func inspectComponentEffectSSR(fset *token.FileSet, body *ast.BlockStmt, file, rxAlias string, rxDot bool, res *VetResult) {
	localSignals := make(map[string]bool)
	ast.Inspect(body, func(n ast.Node) bool {
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		switch node := n.(type) {
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if isRxNamedCall(rhs, rxAlias, rxDot, "New", "NewSignal", "NewEqual", "NewSignalEqual") && i < len(node.Lhs) {
					if id, ok := node.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
						localSignals[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for i, val := range node.Values {
				if isRxNamedCall(val, rxAlias, rxDot, "New", "NewSignal", "NewEqual", "NewSignalEqual") && i < len(node.Names) && node.Names[i].Name != "_" {
					localSignals[node.Names[i].Name] = true
				}
			}
		}
		return true
	})
	if len(localSignals) == 0 {
		return
	}

	ast.Inspect(body, func(n ast.Node) bool {
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || !isRxNamedCall(call, rxAlias, rxDot, "Effect") || len(call.Args) < 2 {
			return true
		}
		effLit, ok := call.Args[1].(*ast.FuncLit)
		if !ok || effLit.Body == nil {
			return true
		}

		writtenSig, hasSideEffect := analyzeEffectBody(effLit, localSignals, rxAlias, rxDot)
		if writtenSig != "" && !hasSideEffect {
			pos := fset.Position(call.Pos())
			res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
				Code:     "FW-VET-EFFECT-SSR",
				Severity: "warning",
				File:     file,
				Line:     pos.Line,
				Col:      pos.Column,
				Message:  fmt.Sprintf("rx.Effect synchronously updates local signal %q inside a component render function; rx.Effect is skipped during SSR and runs post-mount", writtenSig),
				Hint:     "Use rx.WatchSync for immediate synchronous reactive updates or rx.NewMemo for derived state; keep rx.Effect for post-mount client side effects.",
				Docs:     "docs/error-codes.md#fw-vet-effect-ssr",
			})
		}
		return true
	})
}

func analyzeEffectBody(effLit *ast.FuncLit, localSignals map[string]bool, rxAlias string, rxDot bool) (writtenSig string, hasSideEffect bool) {
	shadowed := make(map[string]bool)
	if effLit.Type != nil && effLit.Type.Params != nil {
		for _, field := range effLit.Type.Params.List {
			for _, id := range field.Names {
				if id.Name != "_" {
					shadowed[id.Name] = true
				}
			}
		}
	}

	ast.Inspect(effLit.Body, func(n ast.Node) bool {
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		switch node := n.(type) {
		case *ast.GoStmt:
			hasSideEffect = true
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE {
				for _, lhs := range node.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						shadowed[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, id := range node.Names {
				if id.Name != "_" {
					shadowed[id.Name] = true
				}
			}
		case *ast.CallExpr:
			if isRxNamedCall(node, rxAlias, rxDot, "OnCleanup") {
				hasSideEffect = true
				return true
			}
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if effectSideEffectMethods[sel.Sel.Name] {
				hasSideEffect = true
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok {
				if effectSideEffectPkgs[id.Name] {
					hasSideEffect = true
					return true
				}
				if (sel.Sel.Name == "Set" || sel.Sel.Name == "Update") && localSignals[id.Name] && !shadowed[id.Name] {
					if writtenSig == "" {
						writtenSig = id.Name
					}
				}
			}
		}
		return true
	})
	return writtenSig, hasSideEffect
}
