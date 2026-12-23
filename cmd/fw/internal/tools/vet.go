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
	"runtime"
	"strconv"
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
	var serverOnlyDecls []ServerOnlyDecl
	var serverOnlyWasmFiles []serverOnlyWasmFile
	var scanned []vetFile
	fset := token.NewFileSet()

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != rootDir && isNestedCheckout(rootDir, path) {
				return filepath.SkipDir
			}
			name := d.Name()
			if name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" || name == ".fw" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			res.Diagnostics = append(res.Diagnostics, checkDevtoolsTestCalls(rootDir, path)...)
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}

		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if shouldSkipBuildTagSource(src) {
			return nil
		}
		f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
		if err != nil {
			return err
		}
		res.FilesScanned++
		scanned = append(scanned, vetFile{abs: path, rel: filepath.ToSlash(relOrPath(rootDir, path)), f: f})
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		serverOnlyDecls = append(serverOnlyDecls, scanServerOnlyFile(fset, f, src, relSlash)...)
		if isWasmOrClientFile(relSlash) && len(f.Imports) > 0 {
			wf := serverOnlyWasmFile{
				file:    relSlash,
				imports: make([]serverOnlyImport, 0, len(f.Imports)),
			}
			for _, imp := range f.Imports {
				wf.imports = append(wf.imports, serverOnlyImport{
					path: strings.Trim(imp.Path.Value, `"`),
					pos:  fset.Position(imp.Pos()),
				})
			}
			serverOnlyWasmFiles = append(serverOnlyWasmFiles, wf)
		}

		if serverBuildable(relSlash, src) {
			checkGlobalSignals(fset, f, relSlash, &res)
		}
		checkCallAudits(fset, f, relSlash, &res)
		checkWasmBannedImports(fset, f, relSlash, &res)
		checkParallelClosures(fset, f, relSlash, &res)
		checkInitDOMGlobals(fset, f, relSlash, &res)
		checkEffectSSR(fset, f, relSlash, &res)
		checkTWClassLiterals(fset, f, relSlash, &res, true)
		res.Diagnostics = append(res.Diagnostics, checkBlockingInHandlers(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkWebBlockingInHandlers(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkUntrackedBinding(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkMenuTriggerID(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkCSPWildcardSources(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkBranchContext(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkAuthLegacyLockout(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkIDBDestructiveMigration(fset, f, relSlash)...)
		res.Diagnostics = append(res.Diagnostics, checkA11Y(fset, f, relSlash)...)
		checkA11yWarnings(fset, f, relSlash, &res.Diagnostics)
		res.Diagnostics = append(res.Diagnostics, checkEffectSSRServerOnly(fset, f, relSlash, res.Diagnostics)...)
		checkPerfTraps(fset, f, relSlash, src, &res)
		return nil
	})
	if err != nil {
		return res, err
	}
	// Type information is loaded once for the whole run, package by package.
	vt := loadVetTypes(fset, scanned)
	for _, vf := range scanned {
		res.Diagnostics = append(res.Diagnostics, checkGetNilMisuseTyped(fset, vf.f, vf.rel, vt)...)
	}
	res.Diagnostics = append(res.Diagnostics, checkServerOnlyDirectives(rootDir, serverOnlyDecls, serverOnlyWasmFiles)...)
	res.Diagnostics = applyVetIgnores(rootDir, res.Diagnostics)
	return res, nil
}

// applyVetIgnores removes diagnostics targeted by a reasoned //fw:ignore comment
// on the immediately preceding source line and reports stale directives.
func applyVetIgnores(rootDir string, diags []diag.Diagnostic) []diag.Diagnostic {
	// directives maps file -> target line (the line after the comment) -> directive.
	directives := make(map[string]map[int]vetIgnore)
	_ = filepath.WalkDir(rootDir, func(path string, ent fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ent.IsDir() {
			if path != rootDir && isNestedCheckout(rootDir, path) {
				return fs.SkipDir
			}
			name := ent.Name()
			if path != rootDir && (name == ".git" || name == "dist" || name == "node_modules" || name == "vendor" || name == ".fw") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return nil
		}
		key := filepath.ToSlash(rel)
		for i, line := range strings.Split(string(raw), "\n") {
			body, ok := strings.CutPrefix(strings.TrimSpace(line), "//fw:ignore ")
			if !ok {
				continue
			}
			if directives[key] == nil {
				directives[key] = make(map[int]vetIgnore)
			}
			parts := strings.Fields(body)
			ig := vetIgnore{directiveLine: i + 1}
			if len(parts) > 0 {
				ig.rule = parts[0]
			}
			if len(parts) > 1 {
				ig.reason = strings.Join(parts[1:], " ")
			}
			directives[key][i+2] = ig
		}
		return nil
	})

	used := make(map[string]map[int]bool)
	out := make([]diag.Diagnostic, 0, len(diags))
	for _, d := range diags {
		ig, ok := directives[d.File][d.Line]
		if ok && ig.rule == d.Code && ig.reason != "" {
			if used[d.File] == nil {
				used[d.File] = make(map[int]bool)
			}
			used[d.File][d.Line] = true
			continue
		}
		out = append(out, d)
	}
	for file, byTarget := range directives {
		for target, ig := range byTarget {
			if used[file][target] {
				continue
			}
			out = append(out, diag.Diagnostic{
				Code:     "FW-VET-IGNORE",
				Severity: "warning",
				File:     file,
				Line:     ig.directiveLine,
				Message:  "fw:ignore directive did not suppress a finding; use //fw:ignore <RULE> <reason> on the line before the finding, with a matching rule and a non-empty reason",
			})
		}
	}
	return out
}

// vetIgnore is one parsed //fw:ignore directive that applies to the line after it.
type vetIgnore struct {
	rule, reason  string
	directiveLine int
}

// RunTWVet runs only the FW-VET-TW-CLASS static Tailwind utility check across
// non-test Go source files under rootDir. It skips .git, dist, node_modules,
// vendor, and .fw directories, matching RunVet's file discovery rules.
func RunTWVet(rootDir string) (VetResult, error) {
	var res VetResult
	fset := token.NewFileSet()

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != rootDir && isNestedCheckout(rootDir, path) {
				return filepath.SkipDir
			}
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
		if shouldSkipBuildTagSource(src) {
			return nil
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}
		res.FilesScanned++
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			rel = path
		}
		checkTWClassLiterals(fset, f, filepath.ToSlash(rel), &res, false)
		return nil
	})
	return res, err
}

// isNestedCheckout reports whether path starts a separate checkout below root.
// The selected root itself remains scannable when it is a worktree.
func isNestedCheckout(root, path string) bool {
	if path == root {
		return false
	}
	_, err := os.Lstat(filepath.Join(path, ".git"))
	return err == nil
}

func isGoVersionLessThan(wantMajor, wantMinor int) bool {
	ver := runtime.Version()
	if !strings.HasPrefix(ver, "go") {
		return false
	}
	rest := strings.TrimPrefix(ver, "go")
	parts := strings.SplitN(rest, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minorStr := parts[1]
	// Strip suffixes like "27rc1" or "27beta1".
	for i := 0; i < len(minorStr); i++ {
		if minorStr[i] < '0' || minorStr[i] > '9' {
			minorStr = minorStr[:i]
			break
		}
	}
	minor, err2 := strconv.Atoi(minorStr)
	if err1 != nil || err2 != nil {
		return false
	}
	if major != wantMajor {
		return major < wantMajor
	}
	return minor < wantMinor
}

func hasPositiveBuildTag(expr constraint.Expr, match func(tag string) bool) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return match(e.Tag)
	case *constraint.NotExpr:
		return false
	case *constraint.AndExpr:
		return hasPositiveBuildTag(e.X, match) || hasPositiveBuildTag(e.Y, match)
	case *constraint.OrExpr:
		return hasPositiveBuildTag(e.X, match) && hasPositiveBuildTag(e.Y, match)
	default:
		return false
	}
}

// shouldSkipBuildTagSource returns true when a Go file is positively gated by
// the experimental fwexp tag or by go1.27 on an older Go toolchain.
func shouldSkipBuildTagSource(src []byte) bool {
	return shouldSkipBuildTagSourceForGo(src, isGoVersionLessThan(1, 27))
}

func shouldSkipBuildTagSourceForGo(src []byte, skipGo127 bool) bool {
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
		if !strings.HasPrefix(line, "//go:build") {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			continue
		}
		if hasPositiveBuildTag(expr, func(tag string) bool {
			return tag == "fwexp" || (skipGo127 && tag == "go1.27")
		}) {
			return true
		}
	}
	return false
}

func isImportedCall(call *ast.CallExpr, aliases map[string]bool, dot bool, names ...string) bool {
	if call == nil {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		if !ok || !aliases[id.Name] {
			return false
		}
		for _, nm := range names {
			if fn.Sel.Name == nm {
				return true
			}
		}
	case *ast.Ident:
		if !dot {
			return false
		}
		for _, nm := range names {
			if fn.Name == nm {
				return true
			}
		}
	}
	return false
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
						Hint:     "Move the signal inside a component function or request-scoped rx.Provide. If the value only exists in the browser, split the file by build tag: keep the signal in a //go:build js && wasm (or _wasm.go) file and a server-side stand-in in a //go:build !(js && wasm) file.",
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
			if call.Ellipsis.IsValid() || len(call.Args) == 0 {
				break
			}
			hasTbody := false
			hasDirectTr := false
			for _, arg := range call.Args {
				if isSelectorCall(arg, "h", "Tbody") {
					hasTbody = true
					break
				}
				if isSelectorCall(arg, "h", "Tr") || isDirectTrForCall(arg) {
					hasDirectTr = true
				}
			}
			if !hasTbody && hasDirectTr {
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

func isDirectTrForCall(arg ast.Expr) bool {
	call, ok := arg.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	if !isSelectorCall(call, "h", "For") && !isSelectorCall(call, "h", "ForSlice") {
		return false
	}
	fnLit, ok := call.Args[len(call.Args)-1].(*ast.FuncLit)
	if !ok || fnLit.Body == nil {
		return false
	}
	found := false
	ast.Inspect(fnLit.Body, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if _, isNestedFn := n.(*ast.FuncLit); isNestedFn {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		for _, res := range ret.Results {
			if isSelectorCall(res, "h", "Tr") {
				found = true
				return false
			}
		}
		return false
	})
	return found
}

func checkWasmBannedImports(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	isWasmFile := strings.HasSuffix(file, "_wasm.go") || strings.Contains("/"+file, "/cmd/client/")
	if !isWasmFile {
		return
	}
	for _, imp := range f.Imports {
		pkg := strings.Trim(imp.Path.Value, `"`)
		if pkg == "log/slog" && (file == "fwlog/fwlog_wasm.go" || strings.HasSuffix(file, "/fwlog/fwlog_wasm.go")) {
			// fwlog is the dedicated opt-in client slog.Handler package; minimal apps
			// do not import it and incur zero bytes.
			continue
		}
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

// checkTWClassLiterals validates the class list passed to tw.Class,
// tw.ClassWhen, tw.Parse and tw.ValidateClassList. The list is checked when it
// is a string literal, a "+" of literals, or an identifier that resolves to a
// same-file constant or a once-assigned local (see twStringEnv). When
// reportDynamic is set, a call whose list cannot be resolved gets one
// FW-VET-TW-DYNAMIC info diagnostic; fw build and fw dev treat any RunTWVet
// diagnostic as a failure, so they pass false.
func checkTWClassLiterals(fset *token.FileSet, f *ast.File, file string, res *VetResult, reportDynamic bool) {
	twAliases, twDot := importIdents(f, "css/tw", true)
	if len(twAliases) == 0 && !twDot {
		return
	}

	pkgConsts := collectTWPackageConsts(f)
	visit := func(env *twStringEnv) func(ast.Node) bool {
		return func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fnName, ok := matchTWClassCall(call, twAliases, twDot)
			if !ok {
				return true
			}
			var argExpr ast.Expr
			switch fnName {
			case "ClassWhen":
				if len(call.Args) < 2 {
					return true
				}
				argExpr = call.Args[1]
			default:
				if len(call.Args) < 1 {
					return true
				}
				argExpr = call.Args[0]
			}
			pos := fset.Position(argExpr.Pos())
			classList, ok := env.resolve(argExpr, 0)
			if !ok {
				if reportDynamic {
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-VET-TW-DYNAMIC",
						Severity: "info",
						File:     file,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  fmt.Sprintf("tw.%s class list is not statically checkable; unknown utilities panic in development builds and are dropped in production", fnName),
						Hint:     "Pass a string literal or a same-file constant so fw vet can validate it, or keep the dynamic list limited to utilities you have verified.",
					})
				}
				return true
			}
			// A patch edits the token on the call's own line, so it is only valid
			// when the list is written out literally at the call site.
			_, literal := extractStaticStringExpr(argExpr)
			for _, tok := range strings.Fields(classList) {
				reason, hint, valid := validateTWClassToken(tok)
				if valid {
					continue
				}
				d := diag.Diagnostic{
					Code:     "FW-VET-TW-CLASS",
					Severity: "error",
					File:     file,
					Line:     pos.Line,
					Col:      pos.Column,
					Message:  fmt.Sprintf("invalid tw.%s token %q: %s", fnName, tok, reason),
					Hint:     hint,
				}
				if sugg := extractTWHintSuggestion(hint); sugg != "" && literal {
					d.Patch = &diag.SuggestedPatch{
						File:        file,
						Line:        pos.Line,
						Old:         tok,
						New:         sugg,
						Explanation: "Replace unknown Tailwind utility token with the closest supported token.",
					}
				}
				res.Diagnostics = append(res.Diagnostics, d)
			}
			return true
		}
	}

	for _, decl := range f.Decls {
		env := &twStringEnv{pkgConsts: pkgConsts}
		if fd, ok := decl.(*ast.FuncDecl); ok && fd.Body != nil {
			env.locals = collectTWLocals(fd)
		}
		ast.Inspect(decl, visit(env))
	}
}

func importIdents(f *ast.File, pkgPath string, suffixMatch bool) (aliases map[string]bool, dot bool) {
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
				dot = true
			default:
				if aliases == nil {
					aliases = make(map[string]bool)
				}
				aliases[imp.Name.Name] = true
			}
			continue
		}
		parts := strings.Split(p, "/")
		if aliases == nil {
			aliases = make(map[string]bool)
		}
		aliases[parts[len(parts)-1]] = true
	}
	return aliases, dot
}

func twClassCallName(name string) bool {
	switch name {
	case "Class", "ClassWhen", "Parse", "ValidateClassList":
		return true
	}
	return false
}

func matchTWClassCall(call *ast.CallExpr, twAliases map[string]bool, twDot bool) (string, bool) {
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		if len(twAliases) == 0 {
			return "", false
		}
		id, ok := fn.X.(*ast.Ident)
		if ok && twAliases[id.Name] && twClassCallName(fn.Sel.Name) {
			return fn.Sel.Name, true
		}
	case *ast.Ident:
		if twDot && twClassCallName(fn.Name) {
			return fn.Name, true
		}
	}
	return "", false
}

func extractStaticStringExpr(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		if err != nil {
			return "", false
		}
		return s, true
	case *ast.ParenExpr:
		return extractStaticStringExpr(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, okL := extractStaticStringExpr(e.X)
		right, okR := extractStaticStringExpr(e.Y)
		if !okL || !okR {
			return "", false
		}
		return left + right, true
	default:
		return "", false
	}
}

var twKnownVariants = []string{
	"sm", "md", "lg", "xl", "2xl",
	"dark", "hover", "focus", "focus-visible", "focus-within",
	"active", "disabled", "motion-reduce",
	"aria-busy", "aria-checked", "aria-current", "aria-disabled",
	"aria-expanded", "aria-hidden", "aria-invalid", "aria-pressed",
	"aria-readonly", "aria-required", "aria-selected",
}

var twKnownVariantSet = map[string]bool{
	"sm":            true,
	"md":            true,
	"lg":            true,
	"xl":            true,
	"2xl":           true,
	"dark":          true,
	"hover":         true,
	"focus":         true,
	"focus-visible": true,
	"focus-within":  true,
	"active":        true,
	"disabled":      true,
	"motion-reduce": true,
	"aria-busy":     true,
	"aria-checked":  true,
	"aria-current":  true,
	"aria-disabled": true,
	"aria-expanded": true,
	"aria-hidden":   true,
	"aria-invalid":  true,
	"aria-pressed":  true,
	"aria-readonly": true,
	"aria-required": true,
	"aria-selected": true,
}

var twStaticUtilitySet = map[string]bool{
	"block": true, "inline-block": true, "inline": true, "flex": true, "inline-flex": true,
	"grid": true, "inline-grid": true, "hidden": true, "container": true,
	"grow": true, "grow-0": true, "shrink": true, "shrink-0": true,
	"static": true, "relative": true, "absolute": true, "fixed": true, "sticky": true,
	"italic": true, "not-italic": true, "underline": true, "overline": true,
	"line-through": true, "no-underline": true, "uppercase": true, "lowercase": true,
	"capitalize": true, "normal-case": true, "truncate": true, "antialiased": true,
	"border": true, "rounded": true, "shadow": true, "ring": true, "outline": true,
	"transition": true, "transform": true, "transform-none": true, "transform-gpu": true,
	"sr-only": true, "not-sr-only": true, "tabular-nums": true,
}

var twColorSpecials = map[string]bool{
	"white": true, "black": true, "transparent": true, "current": true,
}

var twColorFamilies = []string{
	"slate", "gray", "zinc", "neutral", "stone",
	"red", "orange", "amber", "yellow", "lime",
	"green", "emerald", "teal", "cyan", "sky",
	"blue", "indigo", "violet", "purple", "fuchsia",
	"pink", "rose",
}

var twColorFamilySet = map[string]bool{
	"slate": true, "gray": true, "zinc": true, "neutral": true, "stone": true,
	"red": true, "orange": true, "amber": true, "yellow": true, "lime": true,
	"green": true, "emerald": true, "teal": true, "cyan": true, "sky": true,
	"blue": true, "indigo": true, "violet": true, "purple": true, "fuchsia": true,
	"pink": true, "rose": true,
}

var twColorShades = []string{
	"50", "100", "200", "300", "400", "500", "600", "700", "800", "900", "950",
}

var twColorShadeSet = map[string]bool{
	"50": true, "100": true, "200": true, "300": true, "400": true,
	"500": true, "600": true, "700": true, "800": true, "900": true, "950": true,
}

var twSuggestionCatalog = []string{
	"block", "inline-block", "inline", "flex", "inline-flex", "grid", "inline-grid", "hidden", "container",
	"grow", "grow-0", "shrink", "shrink-0",
	"static", "relative", "absolute", "fixed", "sticky",
	"italic", "not-italic", "underline", "overline", "line-through", "no-underline",
	"uppercase", "lowercase", "capitalize", "normal-case", "truncate", "antialiased",
	"border", "border-0", "border-2", "border-4", "border-8", "border-solid", "border-dashed", "border-dotted", "border-none",
	"rounded", "rounded-none", "rounded-sm", "rounded-md", "rounded-lg", "rounded-xl", "rounded-2xl", "rounded-3xl", "rounded-full",
	"shadow", "shadow-none", "shadow-sm", "shadow-md", "shadow-lg", "shadow-xl", "shadow-2xl", "shadow-inner",
	"ring", "outline", "outline-none", "transition", "transition-all", "transition-colors", "transition-opacity", "transition-shadow", "transition-transform",
	"sr-only", "not-sr-only", "tabular-nums",
	"flex-row", "flex-row-reverse", "flex-col", "flex-col-reverse", "flex-wrap", "flex-wrap-reverse", "flex-nowrap",
	"flex-1", "flex-auto", "flex-initial", "flex-none",
	"items-start", "items-center", "items-end", "items-stretch", "items-baseline",
	"justify-start", "justify-center", "justify-end", "justify-between", "justify-around", "justify-evenly",
	"self-auto", "self-start", "self-center", "self-end", "self-stretch",
	"text-xs", "text-sm", "text-base", "text-lg", "text-xl", "text-2xl", "text-3xl", "text-4xl", "text-5xl",
	"text-left", "text-center", "text-right", "text-justify", "text-start", "text-end",
	"text-white", "text-black", "text-transparent",
	"bg-white", "bg-black", "bg-transparent", "bg-none",
	"bg-gradient-to-t", "bg-gradient-to-tr", "bg-gradient-to-r", "bg-gradient-to-br",
	"bg-gradient-to-b", "bg-gradient-to-bl", "bg-gradient-to-l", "bg-gradient-to-tl",
	"font-thin", "font-extralight", "font-light", "font-normal", "font-medium", "font-semibold", "font-bold", "font-extrabold", "font-black",
	"font-sans", "font-serif", "font-mono",
	"leading-none", "leading-tight", "leading-snug", "leading-normal", "leading-relaxed", "leading-loose",
	"tracking-tighter", "tracking-tight", "tracking-normal", "tracking-wide", "tracking-wider", "tracking-widest",
	"w-auto", "w-full", "w-screen", "w-min", "w-max", "w-fit",
	"h-auto", "h-full", "h-screen", "h-min", "h-max", "h-fit",
	"min-h-screen", "min-h-full", "min-w-full", "max-w-full", "max-w-none", "mx-auto", "inset-0",
	"overflow-auto", "overflow-hidden", "overflow-scroll", "overflow-visible", "overflow-clip",
	"overflow-x-auto", "overflow-x-hidden", "overflow-y-auto", "overflow-y-hidden",
	"cursor-pointer", "cursor-not-allowed", "cursor-default", "cursor-auto",
	"select-none", "select-text", "select-all", "select-auto",
	"pointer-events-none", "pointer-events-auto",
	"whitespace-normal", "whitespace-nowrap", "whitespace-pre", "whitespace-pre-line", "whitespace-pre-wrap",
	"break-normal", "break-words", "break-all",
	"list-none", "list-disc", "list-decimal",
	"box-border", "box-content",
	"ease-linear", "ease-in", "ease-out", "ease-in-out",
	"col-span-full", "col-auto", "grid-cols-none", "grid-rows-none",
	"transform", "transform-none", "transform-gpu",
	"translate-x-0", "translate-y-0", "translate-x-1/2", "translate-y-1/2",
	"-translate-x-1/2", "-translate-y-1/2", "translate-x-full", "translate-y-full",
	"-translate-x-full", "-translate-y-full",
	"rotate-0", "rotate-45", "rotate-90", "rotate-180", "-rotate-45", "-rotate-90",
	"scale-0", "scale-50", "scale-75", "scale-90", "scale-95", "scale-100", "scale-105", "scale-110", "scale-125", "scale-150",
	"skew-x-0", "skew-y-0", "skew-x-6", "skew-y-6",
	"origin-center", "origin-top", "origin-top-right", "origin-right", "origin-bottom-right",
	"origin-bottom", "origin-bottom-left", "origin-left", "origin-top-left",
	"order-first", "order-last", "order-none",
}

var twKnownPrefixes = []string{
	"grid-cols", "grid-rows", "col-span", "min-w", "max-w", "min-h", "max-h",
	"gap-x", "gap-y", "inset-x", "inset-y", "overflow-x", "overflow-y", "pointer-events",
	"translate-x", "translate-y", "scale-x", "scale-y", "skew-x", "skew-y",
	"p", "px", "py", "pt", "pr", "pb", "pl",
	"m", "mx", "my", "mt", "mr", "mb", "ml",
	"gap", "w", "h", "size", "bg", "from", "via", "to", "text", "border", "rounded", "ring", "shadow",
	"font", "leading", "tracking", "opacity", "z", "inset", "top", "right", "bottom", "left",
	"overflow", "cursor", "select", "transition", "duration", "ease",
	"whitespace", "break", "list", "self", "items", "justify", "flex", "outline", "box",
	"rotate", "scale", "origin", "order",
}

func validateTWClassToken(tok string) (reason, hint string, ok bool) {
	if errMsg := validateTWSyntax(tok); errMsg != "" {
		return errMsg, "Remove unsafe CSS syntax (';', '{', '}', '<', '>', '\\', unbalanced quotes/brackets) or use typed css.* rules.", false
	}

	var variantPrefixes []string
	rest := tok
	for {
		colon := vetIndexVariantColon(rest)
		if colon < 0 {
			break
		}
		prefix := rest[:colon]
		rest = rest[colon+1:]
		if prefix == "" || rest == "" {
			return "malformed variant prefix", "Use '<variant>:<utility>' (e.g. 'hover:bg-blue-600' or 'md:flex').", false
		}
		if !twKnownVariantSet[prefix] {
			if strings.HasPrefix(prefix, "aria-[") && strings.HasSuffix(prefix, "]") {
				if vetIsValidArbitraryAriaVariant(prefix) {
					variantPrefixes = append(variantPrefixes, prefix)
					continue
				}
				return fmt.Sprintf("invalid arbitrary aria variant %q", prefix), "Use aria-[attr] or aria-[attr=value] with safe attribute names and values.", false
			}
			hintMsg := "Supported variants: sm, md, lg, xl, 2xl, dark, hover, focus, focus-visible, focus-within, active, disabled, motion-reduce, aria-*."
			if closest, found := closestTWMatch(prefix, twKnownVariants); found {
				hintMsg = fmt.Sprintf("Did you mean %q? %s", closest, hintMsg)
			}
			return fmt.Sprintf("unknown variant %q", prefix), hintMsg, false
		}
		variantPrefixes = append(variantPrefixes, prefix)
	}

	if ok, unsafeReason := validateTWUtility(rest); ok {
		return "", "", true
	} else if unsafeReason != "" {
		return unsafeReason, "Arbitrary '[...]' values must pass strict CSS safety checks (no ';', '{', '}', 'url(', 'image-set(', 'expression(', '</style', or unbalanced quotes/parens).", false
	}

	hintMsg := "Use a supported css/tw utility, arbitrary bracket syntax (e.g. bg-[#...], w-[...]), or typed css.* rules."
	if suggestion, found := suggestTWUtility(rest); found {
		if len(variantPrefixes) > 0 {
			suggestion = strings.Join(variantPrefixes, ":") + ":" + suggestion
		}
		hintMsg = fmt.Sprintf("Did you mean %q? %s", suggestion, hintMsg)
	}
	return fmt.Sprintf("unknown utility %q", rest), hintMsg, false
}

func vetIndexVariantColon(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func validateTWSyntax(tok string) string {
	if tok == "" {
		return "empty utility token"
	}
	bracketDepth := 0
	for i := 0; i < len(tok); i++ {
		b := tok[i]
		if b <= 0x20 || b == 0x7f {
			return "disallowed control character"
		}
		switch b {
		case ';', '{', '}', '<', '>':
			return "disallowed CSS syntax or injection payload"
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth == 0 {
				return "unmatched ']'"
			}
			bracketDepth--
		case '\\':
			if bracketDepth == 0 || i+1 >= len(tok) || tok[i+1] != '_' {
				return "disallowed backslash escape"
			}
			i++
		case '"', '\'', '(', ')':
			if bracketDepth == 0 {
				return "disallowed CSS syntax outside arbitrary brackets"
			}
		}
	}
	if bracketDepth != 0 {
		return "unclosed '['"
	}
	return ""
}

func vetParseArbitraryValue(raw string) (decoded string, isBracket bool, unsafeReason string) {
	if len(raw) < 2 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return "", false, ""
	}
	inner := raw[1 : len(raw)-1]
	if inner == "" {
		return "", true, "empty arbitrary bracket value"
	}
	var b strings.Builder
	b.Grow(len(inner))

	var inSingle, inDouble bool
	parenDepth := 0
	inVarName := false
	varParenDepth := 0

	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c == '\\' {
			if i+1 < len(inner) && inner[i+1] == '_' {
				b.WriteByte('_')
				i++
				continue
			}
			return "", true, "disallowed backslash escape in arbitrary value"
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			b.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			b.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble {
			switch c {
			case '(':
				parenDepth++
				if i >= 3 && vetHasSuffixFoldASCII(inner[:i], "var") &&
					(i == 3 || !vetIsCSSIdentByte(inner[i-4])) {
					inVarName = true
					varParenDepth = parenDepth
				}
			case ')':
				if inVarName && parenDepth == varParenDepth {
					inVarName = false
				}
				parenDepth--
				if parenDepth < 0 {
					return "", true, "unbalanced parentheses in arbitrary value"
				}
			case ',':
				if inVarName && parenDepth == varParenDepth {
					inVarName = false
				}
			}
		}
		if c == '_' {
			if inVarName {
				b.WriteByte('_')
			} else {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteByte(c)
	}
	if inSingle || inDouble {
		return "", true, "unbalanced quotes in arbitrary value"
	}
	if parenDepth != 0 {
		return "", true, "unbalanced parentheses in arbitrary value"
	}
	val := strings.TrimSpace(b.String())
	if val == "" {
		return "", true, "empty arbitrary bracket value"
	}
	if errMsg := vetValidateCSSValue(val); errMsg != "" {
		return "", true, errMsg
	}
	return val, true, ""
}

func vetValidateCSSValue(val string) string {
	if val == "" {
		return "empty CSS value"
	}
	var inSingle, inDouble bool
	var stackBuf [16]byte
	stack := stackBuf[:0]
	for i := 0; i < len(val); i++ {
		b := val[i]
		if b == 0 {
			return "CSS value contains nul byte"
		}
		if b == '\\' {
			return "CSS value contains disallowed backslash escape"
		}
		switch b {
		case ';', '{', '}':
			return "CSS value contains disallowed delimiter"
		case '\n', '\r', '\f':
			if inSingle || inDouble {
				return "CSS value contains newline inside quotes"
			}
		case '/':
			if i+1 < len(val) && val[i+1] == '*' {
				return "CSS value contains disallowed comment sequence /*"
			}
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '(':
			if !inSingle && !inDouble {
				stack = append(stack, ')')
			}
		case '[':
			if !inSingle && !inDouble {
				stack = append(stack, ']')
			}
		case ')', ']':
			if !inSingle && !inDouble {
				if len(stack) == 0 || stack[len(stack)-1] != b {
					return "CSS value contains unbalanced parentheses or brackets"
				}
				stack = stack[:len(stack)-1]
			}
		case '<':
			if vetHasPrefixFoldASCII(val[i:], "</style") {
				return "CSS value contains disallowed </style sequence"
			}
		case 'u', 'U':
			if vetHasPrefixFoldASCII(val[i:], "url(") {
				return "CSS value contains disallowed url() call"
			}
		case 'i', 'I':
			if vetHasPrefixFoldASCII(val[i:], "image-set(") {
				return "CSS value contains disallowed image-set() call"
			}
		case 'e', 'E':
			if vetHasPrefixFoldASCII(val[i:], "expression(") {
				return "CSS value contains disallowed expression() call"
			}
		}
	}
	if inSingle || inDouble {
		return "CSS value contains unbalanced quotes"
	}
	if len(stack) != 0 {
		return "CSS value contains unbalanced parentheses or brackets"
	}
	return ""
}

func vetIsCSSIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func vetHasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a, b := s[i], prefix[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func vetHasSuffixFoldASCII(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return vetHasPrefixFoldASCII(s[len(s)-len(suffix):], suffix)
}

func validateTWUtility(u string) (bool, string) {
	if twStaticUtilitySet[u] {
		return true, ""
	}
	if len(u) > 1 && u[0] == '-' {
		return validateTWNegativeUtility(u[1:])
	}
	dash := strings.IndexByte(u, '-')
	if dash <= 0 || dash == len(u)-1 {
		return false, ""
	}
	prefix := u[:dash]
	val := u[dash+1:]

	switch prefix {
	case "p", "px", "py", "pt", "pr", "pb", "pl":
		return vetValidateSpacing(val, false)
	case "m", "mx", "my", "mt", "mr", "mb", "ml":
		return vetValidateSpacing(val, true)
	case "gap":
		if strings.HasPrefix(val, "x-") || strings.HasPrefix(val, "y-") {
			return vetValidateSpacing(val[2:], false)
		}
		return vetValidateSpacing(val, false)
	case "w", "h", "size":
		switch val {
		case "auto", "full", "screen", "min", "max", "fit":
			return true, ""
		}
		if vetIsFraction(val) {
			return true, ""
		}
		return vetValidateSpacing(val, false)
	case "min":
		if strings.HasPrefix(val, "w-") {
			v := val[2:]
			switch v {
			case "0", "full", "min", "max", "fit":
				return true, ""
			}
			return vetValidateSpacing(v, false)
		}
		if strings.HasPrefix(val, "h-") {
			v := val[2:]
			switch v {
			case "0", "full", "screen", "min", "max", "fit":
				return true, ""
			}
			return vetValidateSpacing(v, false)
		}
		return false, ""
	case "max":
		if strings.HasPrefix(val, "w-") {
			v := val[2:]
			if _, isBrk, unsafe := vetParseArbitraryValue(v); isBrk {
				return unsafe == "", unsafe
			}
			switch v {
			case "none", "0", "xs", "sm", "md", "lg", "xl", "2xl", "3xl", "4xl", "5xl", "6xl", "7xl",
				"full", "min", "max", "fit", "prose",
				"screen-sm", "screen-md", "screen-lg", "screen-xl", "screen-2xl":
				return true, ""
			}
			return false, ""
		}
		if strings.HasPrefix(val, "h-") {
			v := val[2:]
			switch v {
			case "none", "full", "screen", "min", "max", "fit":
				return true, ""
			}
			return vetValidateSpacing(v, false)
		}
		return false, ""
	case "bg":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		switch val {
		case "none",
			"gradient-to-t", "gradient-to-tr", "gradient-to-r", "gradient-to-br",
			"gradient-to-b", "gradient-to-bl", "gradient-to-l", "gradient-to-tl":
			return true, ""
		}
		return vetIsTWColor(val), ""
	case "from", "via", "to":
		if prefix == "via" && val == "none" {
			return true, ""
		}
		return vetValidateGradientColor(val)
	case "text":
		if arb, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			if unsafe != "" {
				return false, unsafe
			}
			if strings.HasPrefix(arb, "length:") && strings.TrimSpace(arb[len("length:"):]) == "" {
				return false, "empty length: arbitrary value"
			}
			if strings.HasPrefix(arb, "color:") && strings.TrimSpace(arb[len("color:"):]) == "" {
				return false, "empty color: arbitrary value"
			}
			return true, ""
		}
		switch val {
		case "xs", "sm", "base", "lg", "xl", "2xl", "3xl", "4xl", "5xl", "6xl", "7xl", "8xl", "9xl",
			"left", "center", "right", "justify", "start", "end":
			return true, ""
		}
		return vetIsTWColor(val), ""
	case "border":
		if arb, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			if unsafe != "" {
				return false, unsafe
			}
			if strings.HasPrefix(arb, "length:") && strings.TrimSpace(arb[len("length:"):]) == "" {
				return false, "empty length: arbitrary value"
			}
			if strings.HasPrefix(arb, "color:") && strings.TrimSpace(arb[len("color:"):]) == "" {
				return false, "empty color: arbitrary value"
			}
			return true, ""
		}
		if len(val) > 2 && val[1] == '-' && val[2] == '[' && (val[0] == 't' || val[0] == 'r' || val[0] == 'b' || val[0] == 'l') {
			if _, isBrk, unsafe := vetParseArbitraryValue(val[2:]); isBrk {
				return unsafe == "", unsafe
			}
		}
		switch val {
		case "0", "2", "4", "8", "solid", "dashed", "dotted", "double", "none":
			return true, ""
		}
		if vetIsTWColor(val) {
			return true, ""
		}
		return vetIsTWSideBorder(val), ""
	case "rounded":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		switch val {
		case "none", "sm", "md", "lg", "xl", "2xl", "3xl", "full":
			return true, ""
		}
		return false, ""
	case "ring":
		switch val {
		case "0", "1", "2", "4", "8", "inset":
			return true, ""
		}
		return vetIsTWColor(val), ""
	case "shadow":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		switch val {
		case "none", "sm", "md", "lg", "xl", "2xl", "inner":
			return true, ""
		}
		return false, ""
	case "font":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		switch val {
		case "thin", "extralight", "light", "normal", "medium", "semibold", "bold", "extrabold", "black",
			"sans", "serif", "mono":
			return true, ""
		}
		return false, ""
	case "leading":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		switch val {
		case "none", "tight", "snug", "normal", "relaxed", "loose":
			return true, ""
		}
		if n, ok := vetParsePositiveInt(val); ok && n >= 3 && n <= 12 {
			return true, ""
		}
		return false, ""
	case "tracking":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		switch val {
		case "tighter", "tight", "normal", "wide", "wider", "widest":
			return true, ""
		}
		return false, ""
	case "opacity":
		if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
			return unsafe == "", unsafe
		}
		return vetIsOpacityPercent(val), ""
	case "z":
		return vetValidateZ(val, false)
	case "grid":
		if strings.HasPrefix(val, "cols-") || strings.HasPrefix(val, "rows-") {
			v := val[5:]
			if _, isBrk, unsafe := vetParseArbitraryValue(v); isBrk {
				return unsafe == "", unsafe
			}
			if v == "none" {
				return true, ""
			}
			n, ok := vetParsePositiveInt(v)
			return ok && n >= 1 && n <= 12, ""
		}
		return false, ""
	case "col":
		if val == "auto" {
			return true, ""
		}
		if strings.HasPrefix(val, "span-") {
			v := val[5:]
			if v == "full" {
				return true, ""
			}
			n, ok := vetParsePositiveInt(v)
			return ok && n >= 1 && n <= 12, ""
		}
		return false, ""
	case "inset":
		if strings.HasPrefix(val, "x-") || strings.HasPrefix(val, "y-") {
			return vetValidateEdge(val[2:], false)
		}
		return vetValidateEdge(val, false)
	case "top", "right", "bottom", "left":
		return vetValidateEdge(val, false)
	case "overflow":
		switch val {
		case "auto", "hidden", "scroll", "visible", "clip",
			"x-auto", "x-hidden", "x-scroll", "y-auto", "y-hidden", "y-scroll":
			return true, ""
		}
		return false, ""
	case "cursor":
		switch val {
		case "pointer", "not-allowed", "auto", "default", "wait", "text", "move", "grab", "grabbing", "help", "crosshair":
			return true, ""
		}
		return false, ""
	case "select":
		switch val {
		case "none", "text", "all", "auto":
			return true, ""
		}
		return false, ""
	case "pointer":
		return val == "events-none" || val == "events-auto", ""
	case "transition":
		switch val {
		case "none", "all", "colors", "opacity", "shadow", "transform":
			return true, ""
		}
		return false, ""
	case "duration":
		_, ok := vetParsePositiveInt(val)
		return ok, ""
	case "ease":
		switch val {
		case "linear", "in", "out", "in-out":
			return true, ""
		}
		return false, ""
	case "whitespace":
		switch val {
		case "normal", "nowrap", "pre", "pre-line", "pre-wrap", "break-spaces":
			return true, ""
		}
		return false, ""
	case "break":
		switch val {
		case "normal", "words", "all":
			return true, ""
		}
		return false, ""
	case "list":
		switch val {
		case "none", "disc", "decimal":
			return true, ""
		}
		return false, ""
	case "self":
		switch val {
		case "auto", "start", "center", "end", "stretch":
			return true, ""
		}
		return false, ""
	case "items":
		switch val {
		case "start", "center", "end", "stretch", "baseline":
			return true, ""
		}
		return false, ""
	case "justify":
		switch val {
		case "start", "center", "end", "between", "around", "evenly":
			return true, ""
		}
		return false, ""
	case "flex":
		switch val {
		case "row", "row-reverse", "col", "col-reverse", "wrap", "wrap-reverse", "nowrap", "1", "auto", "initial", "none":
			return true, ""
		}
		return false, ""
	case "outline":
		return val == "none", ""
	case "box":
		return val == "border" || val == "content", ""
	case "translate":
		return vetValidateTranslate(val)
	case "rotate":
		return vetValidateRotate(val)
	case "scale":
		return vetValidateScale(val)
	case "skew":
		return vetValidateSkew(val)
	case "origin":
		return vetValidateOrigin(val)
	case "order":
		return vetValidateOrder(val, false)
	default:
		return false, ""
	}
}

func validateTWNegativeUtility(u string) (bool, string) {
	dash := strings.IndexByte(u, '-')
	if dash <= 0 || dash == len(u)-1 {
		return false, ""
	}
	prefix := u[:dash]
	val := u[dash+1:]
	switch prefix {
	case "m", "mx", "my", "mt", "mr", "mb", "ml":
		return vetValidateSpacing(val, false)
	case "z":
		return vetValidateZ(val, true)
	case "inset":
		if strings.HasPrefix(val, "x-") || strings.HasPrefix(val, "y-") {
			return vetValidateEdge(val[2:], true)
		}
		return vetValidateEdge(val, true)
	case "top", "right", "bottom", "left":
		return vetValidateEdge(val, true)
	case "translate":
		return vetValidateTranslate(val)
	case "rotate":
		return vetValidateRotate(val)
	case "scale":
		return vetValidateScale(val)
	case "skew":
		return vetValidateSkew(val)
	case "order":
		return vetValidateOrder(val, true)
	default:
		return false, ""
	}
}

func vetValidateTranslate(val string) (bool, string) {
	if !strings.HasPrefix(val, "x-") && !strings.HasPrefix(val, "y-") {
		return false, ""
	}
	v := val[2:]
	if v == "auto" {
		return false, ""
	}
	return vetValidateEdge(v, true)
}

func vetIsNonNegDecimal(s string) bool {
	if s == "" || len(s) > 8 || s[0] == '.' || s[len(s)-1] == '.' {
		return false
	}
	seenDot := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			continue
		}
		if c == '.' && !seenDot {
			seenDot = true
			continue
		}
		return false
	}
	return true
}

func vetValidateRotate(val string) (bool, string) {
	if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
		return unsafe == "", unsafe
	}
	return vetIsNonNegDecimal(val), ""
}

func vetValidateScale(val string) (bool, string) {
	v := val
	if strings.HasPrefix(val, "x-") || strings.HasPrefix(val, "y-") {
		v = val[2:]
	}
	if _, isBrk, unsafe := vetParseArbitraryValue(v); isBrk {
		return unsafe == "", unsafe
	}
	_, ok := vetParsePositiveInt(v)
	return ok, ""
}

func vetValidateSkew(val string) (bool, string) {
	if !strings.HasPrefix(val, "x-") && !strings.HasPrefix(val, "y-") {
		return false, ""
	}
	v := val[2:]
	if _, isBrk, unsafe := vetParseArbitraryValue(v); isBrk {
		return unsafe == "", unsafe
	}
	_, ok := vetParsePositiveInt(v)
	return ok, ""
}

func vetValidateOrigin(val string) (bool, string) {
	if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
		return unsafe == "", unsafe
	}
	switch val {
	case "center", "top", "top-right", "right", "bottom-right", "bottom", "bottom-left", "left", "top-left":
		return true, ""
	default:
		return false, ""
	}
}

func vetValidateOrder(val string, neg bool) (bool, string) {
	if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
		return unsafe == "", unsafe
	}
	if !neg && (val == "first" || val == "last" || val == "none") {
		return true, ""
	}
	n, ok := vetParsePositiveInt(val)
	return ok && n >= 1, ""
}

func vetValidateSpacing(val string, allowAuto bool) (bool, string) {
	if allowAuto && val == "auto" {
		return true, ""
	}
	if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
		return unsafe == "", unsafe
	}
	if val == "px" || val == "0" {
		return true, ""
	}
	return vetIsSpacingNumber(val), ""
}

func vetValidateEdge(val string, neg bool) (bool, string) {
	if !neg && val == "auto" {
		return true, ""
	}
	if val == "full" || vetIsFraction(val) {
		return true, ""
	}
	return vetValidateSpacing(val, false)
}

func vetValidateZ(val string, neg bool) (bool, string) {
	if _, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
		return unsafe == "", unsafe
	}
	if !neg && val == "auto" {
		return true, ""
	}
	_, ok := vetParsePositiveInt(val)
	return ok, ""
}

func vetIsSpacingNumber(s string) bool {
	if s == "" || len(s) > 6 {
		return false
	}
	intPart := s
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart = s[:dot]
		if s[dot+1:] != "5" || intPart == "" {
			return false
		}
	}
	n := 0
	for i := 0; i < len(intPart); i++ {
		c := intPart[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
		if n > 1000 {
			return false
		}
	}
	return true
}

func vetParsePositiveInt(s string) (int, bool) {
	if s == "" || len(s) > 6 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 100000 {
			return 0, false
		}
	}
	return n, true
}

func vetIsFraction(s string) bool {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 || slash == len(s)-1 {
		return false
	}
	num, ok1 := vetParsePositiveInt(s[:slash])
	den, ok2 := vetParsePositiveInt(s[slash+1:])
	return ok1 && ok2 && num > 0 && den > 0 && num <= den && den <= 12
}

func vetIsOpacityPercent(s string) bool {
	if len(s) == 0 || len(s) > 3 {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n >= 0 && n <= 100
}

// vetIsTWSideBorder mirrors css/tw's parseSideBorder: border-{t,r,b,l,x,y,s,e}
// with an optional width of 0, 2, 4 or 8, or a colour. Keep it in step with
// css/tw; the drift test in vet_tw_drift_test.go and the root-module test in
// css/tw guard the pair.
func vetIsTWSideBorder(val string) bool {
	if len(val) == 0 || strings.IndexByte("trblxyse", val[0]) < 0 {
		return false
	}
	if len(val) == 1 {
		return true
	}
	if val[1] != '-' || len(val) == 2 {
		return false
	}
	switch rest := val[2:]; rest {
	case "0", "2", "4", "8":
		return true
	default:
		return vetIsTWColor(rest)
	}
}

func vetIsTWColor(name string) bool {
	if name == "" {
		return false
	}
	base := name
	if slash := strings.IndexByte(name, '/'); slash >= 0 {
		base = name[:slash]
		if !vetIsOpacityPercent(name[slash+1:]) {
			return false
		}
	}
	if twColorSpecials[base] {
		return true
	}
	dash := strings.IndexByte(base, '-')
	if dash <= 0 || dash == len(base)-1 {
		return false
	}
	return twColorFamilySet[base[:dash]] && twColorShadeSet[base[dash+1:]]
}

func vetIsValidArbitraryAriaVariant(raw string) bool {
	if !strings.HasPrefix(raw, "aria-[") || !strings.HasSuffix(raw, "]") {
		return false
	}
	inner := raw[len("aria-[") : len(raw)-1]
	if inner == "" {
		return false
	}
	eq := strings.IndexByte(inner, '=')
	if eq < 0 {
		return vetIsSafeAriaAttrName(inner)
	}
	attr := inner[:eq]
	val := inner[eq+1:]
	if !vetIsSafeAriaAttrName(attr) || val == "" {
		return false
	}
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = val[1 : len(val)-1]
	}
	return vetIsSafeAriaAttrValue(val)
}

func vetIsSafeAriaAttrName(s string) bool {
	if s == "" || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	hasLetter := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'a' && b <= 'z' {
			hasLetter = true
			continue
		}
		if (b >= '0' && b <= '9') || b == '-' {
			continue
		}
		return false
	}
	return hasLetter
}

func vetIsSafeAriaAttrValue(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isAlpha && !isDigit && b != '-' && b != '_' && b != '.' {
			return false
		}
	}
	return true
}

func vetValidateGradientColor(val string) (bool, string) {
	if len(val) > 4 && val[0] == '[' {
		if idx := strings.LastIndex(val, "]/"); idx > 1 {
			if !vetIsOpacityPercent(val[idx+2:]) {
				return false, ""
			}
			arb, isBrk, unsafe := vetParseArbitraryValue(val[:idx+1])
			if !isBrk {
				return false, ""
			}
			if unsafe != "" {
				return false, unsafe
			}
			if strings.HasPrefix(arb, "color:") && strings.TrimSpace(arb[len("color:"):]) == "" {
				return false, "empty color: arbitrary value"
			}
			return true, ""
		}
	}
	if arb, isBrk, unsafe := vetParseArbitraryValue(val); isBrk {
		if unsafe != "" {
			return false, unsafe
		}
		if strings.HasPrefix(arb, "color:") && strings.TrimSpace(arb[len("color:"):]) == "" {
			return false, "empty color: arbitrary value"
		}
		return true, ""
	}
	return vetIsTWColor(val), ""
}

func suggestTWUtility(u string) (string, bool) {
	if u == "" {
		return "", false
	}

	// 1. Check color utility typos (e.g. bg-blu-600 -> bg-blue-600, text-slate-6000 -> text-slate-600).
	for _, cp := range []string{"bg-", "from-", "via-", "to-", "text-", "border-", "ring-"} {
		if strings.HasPrefix(u, cp) {
			rest := u[len(cp):]
			opSuffix := ""
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				if vetIsOpacityPercent(rest[slash+1:]) {
					opSuffix = rest[slash:]
				}
				rest = rest[:slash]
			}
			if dash := strings.IndexByte(rest, '-'); dash > 0 && dash < len(rest)-1 {
				fam := rest[:dash]
				shade := rest[dash+1:]
				bestFam, okFam := fam, twColorFamilySet[fam]
				if !okFam {
					bestFam, okFam = closestTWMatch(fam, twColorFamilies)
				}
				bestShade, okShade := shade, twColorShadeSet[shade]
				if !okShade {
					bestShade, okShade = closestTWMatch(shade, twColorShades)
				}
				if okFam && okShade {
					cand := cp + bestFam + "-" + bestShade + opSuffix
					if valid, _ := validateTWUtility(cand); valid {
						return cand, true
					}
				}
			}
		}
	}

	// 2. Check prefix typos where replacing the prefix yields a valid utility
	// (e.g. grid-col-3 -> grid-cols-3, rnded-lg -> rounded-lg, itms-center -> items-center).
	if bestPrefCand, ok := suggestByPrefixSwap(u); ok {
		return bestPrefCand, true
	}

	// 3. Fall back to closest known catalog utility.
	return closestTWMatch(u, twSuggestionCatalog)
}

func suggestByPrefixSwap(u string) (string, bool) {
	negPrefix := ""
	target := u
	if len(target) > 1 && target[0] == '-' {
		negPrefix = "-"
		target = target[1:]
	}
	bestDist := 999
	bestCand := ""
	for i := 1; i < len(target)-1; i++ {
		if target[i] != '-' {
			continue
		}
		pref := target[:i]
		rest := target[i+1:]
		maxDist := maxEditDistance(len(pref))
		for _, kp := range twKnownPrefixes {
			d := editDistance(pref, kp)
			if d == 0 || d > maxDist || d >= bestDist {
				continue
			}
			cand := negPrefix + kp + "-" + rest
			if valid, _ := validateTWUtility(cand); valid {
				bestDist = d
				bestCand = cand
			}
		}
	}
	if bestCand != "" {
		return bestCand, true
	}
	return "", false
}

func closestTWMatch(input string, candidates []string) (string, bool) {
	maxDist := maxEditDistance(len(input))
	bestDist := maxDist + 1
	best := ""
	for _, cand := range candidates {
		d := editDistance(input, cand)
		if d < bestDist {
			bestDist = d
			best = cand
		}
	}
	if bestDist <= maxDist && best != "" {
		return best, true
	}
	return "", false
}

func maxEditDistance(n int) int {
	switch {
	case n <= 3:
		return 1
	case n <= 7:
		return 2
	default:
		return 3
	}
}

func editDistance(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := cur[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			cur[j] = m
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

type blockingPkgSpec struct {
	pkgPath string
	label   string
	funcs   map[string]bool
}

var webBlockingPkgCatalog = []blockingPkgSpec{
	{
		pkgPath: "web/device",
		label:   "device",
		funcs: map[string]bool{
			"ShowNotification":              true,
			"ShowNotificationWithOptions":   true,
			"RequestNotificationPermission": true,
			"GetPosition":                   true,
			"CurrentPosition":               true,
			"ReadText":                      true,
			"WriteText":                     true,
			"ReadClipboard":                 true,
			"WriteClipboard":                true,
			"ClipboardReadText":             true,
			"ClipboardWriteText":            true,
			"ReadClipboardImage":            true,
			"WriteClipboardImage":           true,
			"RequestPointerLock":            true,
			"ExitPointerLock":               true,
			"SetAppBadge":                   true,
			"ClearAppBadge":                 true,
			"OpenFilePicker":                true,
			"SaveFilePicker":                true,
			"OpenDirectoryPicker":           true,
			"OpenFile":                      true,
			"SaveFile":                      true,
			"RequestWakeLock":               true,
			"Share":                         true,
			"RequestFullscreen":             true,
			"ExitFullscreen":                true,
			"QueryPermission":               true,
		},
	},
	{
		pkgPath: "web/push",
		label:   "push",
		funcs: map[string]bool{
			"Subscribe":    true,
			"Subscription": true,
			"Unsubscribe":  true,
		},
	},
	{
		pkgPath: "web/media",
		label:   "media",
		funcs: map[string]bool{
			"UserMedia":       true,
			"GetDisplayMedia": true,
			"StopAndCollect":  true,
		},
	},
	{
		pkgPath: "web/locks",
		label:   "locks",
		funcs: map[string]bool{
			"Lock":    true,
			"Acquire": true,
			"Request": true,
			"Query":   true,
		},
	},
	{
		pkgPath: "web/crypto",
		label:   "crypto",
		funcs: map[string]bool{
			"Encrypt":              true,
			"Decrypt":              true,
			"EncryptAESGCM":        true,
			"DecryptAESGCM":        true,
			"Sign":                 true,
			"Verify":               true,
			"Digest":               true,
			"DeriveKey":            true,
			"DeriveKeyPBKDF2":      true,
			"DeriveKeyHKDF":        true,
			"GenerateKey":          true,
			"GenerateECDSAKeyPair": true,
			"SignECDSA":            true,
			"VerifyECDSA":          true,
		},
	},
	{
		pkgPath: "web/cache",
		label:   "cache",
		funcs: map[string]bool{
			"Open":                 true,
			"DeleteCache":          true,
			"CacheNames":           true,
			"CacheFirst":           true,
			"StaleWhileRevalidate": true,
			"NetworkFirst":         true,
			"Match":                true,
			"Put":                  true,
			"Delete":               true,
			"Keys":                 true,
			"AddAll":               true,
		},
	},
	{
		pkgPath: "web/pwa",
		label:   "pwa",
		funcs: map[string]bool{
			"Register":               true,
			"Update":                 true,
			"Unregister":             true,
			"RegisterBackgroundSync": true,
			"RegisterPeriodicSync":   true,
			"PromptInstall":          true,
			"ClearUserCaches":        true,
		},
	},
	{
		pkgPath: "web/scheduler",
		label:   "scheduler",
		funcs: map[string]bool{
			"Yield":          true,
			"PostTask":       true,
			"RequestIdle":    true,
			"ForEachChunked": true,
		},
	},
	{
		pkgPath: "web/storage",
		label:   "storage",
		funcs: map[string]bool{
			"Estimate":   true,
			"Persist":    true,
			"Persisted":  true,
			"ReadFile":   true,
			"WriteFile":  true,
			"RemoveFile": true,
			"ListFiles":  true,
		},
	},
	{
		pkgPath: "web/storage/idb",
		label:   "idb",
		funcs: map[string]bool{
			"All":        true,
			"AllKeys":    true,
			"Clear":      true,
			"PutMany":    true,
			"DeleteMany": true,
			"Replace":    true,
		},
	},
	{
		pkgPath: "web/interop",
		label:   "interop",
		funcs: map[string]bool{
			"LoadScript": true,
		},
	},
	{
		pkgPath: "parallel",
		label:   "parallel",
		funcs: map[string]bool{
			"Map":  true,
			"Run":  true,
			"Call": true,
		},
	},
}

type resolvedBlockingPkg struct {
	alias string
	dot   bool
	label string
	funcs map[string]bool
}

func isExtraDOMEventHandlerCall(call *ast.CallExpr, hAlias string, hDot bool) bool {
	fun := unwrapGenericFun(call.Fun)
	var name string
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		if hAlias == "" {
			return false
		}
		id, ok := fn.X.(*ast.Ident)
		if !ok || id.Name != hAlias {
			return false
		}
		name = fn.Sel.Name
	case *ast.Ident:
		if !hDot {
			return false
		}
		name = fn.Name
	default:
		return false
	}
	return name == "DblClick" || name == "RightClick" || name == "Shortcut"
}

func collectTypedReceiverNames(f *ast.File, pkgAlias string, pkgDot, pkgFound bool, typeName string, ctorNames ...string) map[string]bool {
	names := make(map[string]bool)
	if !pkgFound {
		return names
	}
	isType := func(expr ast.Expr) bool {
		if expr == nil {
			return false
		}
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = star.X
		}
		expr = unwrapGenericFun(expr)
		switch t := expr.(type) {
		case *ast.SelectorExpr:
			id, ok := t.X.(*ast.Ident)
			return ok && pkgAlias != "" && id.Name == pkgAlias && t.Sel.Name == typeName
		case *ast.Ident:
			return pkgDot && t.Name == typeName
		default:
			return false
		}
	}
	isCtorCall := func(expr ast.Expr) bool {
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(ctorNames) == 0 {
			return false
		}
		_, matched := isNamedPkgCall(call, pkgAlias, pkgDot, pkgFound, ctorNames...)
		return matched
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ValueSpec:
			if isType(node.Type) {
				for _, id := range node.Names {
					if id.Name != "_" {
						names[id.Name] = true
					}
				}
			}
			for i, val := range node.Values {
				if i < len(node.Names) && node.Names[i].Name != "_" && isCtorCall(val) {
					names[node.Names[i].Name] = true
				}
			}
		case *ast.Field:
			if isType(node.Type) {
				for _, id := range node.Names {
					if id.Name != "_" {
						names[id.Name] = true
					}
				}
			}
		case *ast.AssignStmt:
			if len(node.Rhs) == 1 && isCtorCall(node.Rhs[0]) && len(node.Lhs) >= 1 {
				if id, ok := node.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
					names[id.Name] = true
				}
			} else {
				for i, rhs := range node.Rhs {
					if i < len(node.Lhs) && isCtorCall(rhs) {
						if id, ok := node.Lhs[i].(*ast.Ident); ok && id.Name != "_" {
							names[id.Name] = true
						}
					}
				}
			}
		}
		return true
	})
	return names
}

func matchesTrackedReceiver(sel *ast.SelectorExpr, tracked map[string]bool) bool {
	if len(tracked) == 0 {
		return false
	}
	switch recv := sel.X.(type) {
	case *ast.Ident:
		return tracked[recv.Name]
	case *ast.SelectorExpr:
		return tracked[recv.Sel.Name]
	default:
		return false
	}
}

// checkWebBlockingInHandlers extends FW-VET-BLOCKING-HANDLER to flag synchronous
// Promise-backed web/* and parallel calls inside DOM event handlers (including
// h.DblClick, h.RightClick, h.Shortcut, h.OnDocument, h.OnWindow, h.Click,
// h.Submit, and h.On*), while excluding calls wrapped in `go` or `app.Go(...)`.
func checkWebBlockingInHandlers(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	hAlias, hDot, hFound := importIdent(f, "h", true)
	if !hFound {
		return nil
	}

	appAlias, appDot, appFound := importIdent(f, "app", true)
	timeAlias, timeDot, timeFound := importIdent(f, "time", false)
	idbAlias, idbDot, idbFound := importIdent(f, "web/storage/idb", true)
	httpAlias, httpDot, httpFound := importIdent(f, "net/http", false)
	syncAlias, syncDot, syncFound := importIdent(f, "sync", false)

	var pkgs []resolvedBlockingPkg
	for _, spec := range webBlockingPkgCatalog {
		alias, dot, found := importIdent(f, spec.pkgPath, true)
		if found {
			pkgs = append(pkgs, resolvedBlockingPkg{
				alias: alias,
				dot:   dot,
				label: spec.label,
				funcs: spec.funcs,
			})
		}
	}

	mediaAlias, mediaDot, mediaFound := importIdent(f, "web/media", true)
	_ = mediaAlias
	_ = mediaDot
	cacheAlias, cacheDot, cacheFound := importIdent(f, "web/cache", true)
	pwaAlias, pwaDot, pwaFound := importIdent(f, "web/pwa", true)
	parallelAlias, parallelDot, parallelFound := importIdent(f, "parallel", true)

	cacheRecvNames := collectTypedReceiverNames(f, cacheAlias, cacheDot, cacheFound, "Cache", "Open")
	pwaPromptRecvNames := collectTypedReceiverNames(f, pwaAlias, pwaDot, pwaFound, "InstallPrompt", "Install")
	pwaRegRecvNames := collectTypedReceiverNames(f, pwaAlias, pwaDot, pwaFound, "Registration", "Register")
	parallelTaskRecvNames := collectTypedReceiverNames(f, parallelAlias, parallelDot, parallelFound, "TaskDef", "Define")

	baseCtx := handlerCheckCtx{
		appAlias:  appAlias,
		appDot:    appDot,
		appFound:  appFound,
		timeAlias: timeAlias,
		timeDot:   timeDot,
		timeFound: timeFound,
		idbAlias:  idbAlias,
		idbDot:    idbDot,
		idbFound:  idbFound,
		httpAlias: httpAlias,
		httpDot:   httpDot,
		httpFound: httpFound,
		syncAlias: syncAlias,
		syncDot:   syncDot,
		syncFound: syncFound,
		wgNames:   collectWaitGroupNames(f, syncAlias, syncDot, syncFound),
	}

	var diags []diag.Diagnostic
	scanned := make(map[*ast.FuncLit]bool)

	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		isExtra := isExtraDOMEventHandlerCall(call, hAlias, hDot)
		if !isExtra && !isDOMEventHandlerCall(call, hAlias, hDot) {
			return true
		}
		for _, arg := range call.Args {
			fnLit, ok := arg.(*ast.FuncLit)
			if !ok || fnLit.Body == nil || scanned[fnLit] {
				continue
			}
			scanned[fnLit] = true

			// For extra handlers (DblClick/RightClick/Shortcut) not covered by
			// checkBlockingInHandlers, run the core blocking checks too.
			if isExtra {
				inspectHandlerBody(fset, fnLit.Body, relPath, baseCtx, &diags)
			}

			emitBlocking := func(pos token.Pos, op string) {
				p := fset.Position(pos)
				diags = append(diags, diag.Diagnostic{
					Code:     "FW-VET-BLOCKING-HANDLER",
					Severity: "error",
					File:     relPath,
					Line:     p.Line,
					Col:      p.Column,
					Message:  fmt.Sprintf("blocking operation %s directly inside DOM event handler blocks the browser main thread", op),
					Hint:     "Move blocking I/O or waits into app.Go(ctx, func(ctx context.Context) { ... }) or a goroutine so DOM event handlers return immediately.",
					Docs:     "docs/error-codes.md#fw-vet-blocking-handler",
				})
			}

			skippedNodes := make(map[ast.Node]bool)
			ast.Inspect(fnLit.Body, func(inner ast.Node) bool {
				if inner == nil || skippedNodes[inner] {
					return false
				}
				switch node := inner.(type) {
				case *ast.GoStmt:
					return false
				case *ast.CallExpr:
					if isAppGoCall(node, baseCtx) || isDotGoCall(node) || isTimeAfterFuncCall(node, baseCtx) {
						for _, a := range node.Args {
							if lit, ok := a.(*ast.FuncLit); ok {
								skippedNodes[lit] = true
							}
						}
						return true
					}
					fun := unwrapGenericFun(node.Fun)
					switch fn := fun.(type) {
					case *ast.SelectorExpr:
						if id, ok := fn.X.(*ast.Ident); ok {
							for _, pkg := range pkgs {
								if pkg.alias != "" && id.Name == pkg.alias && pkg.funcs[fn.Sel.Name] {
									emitBlocking(node.Pos(), pkg.label+"."+fn.Sel.Name)
									return true
								}
							}
						}
						if mediaFound && fn.Sel.Name == "StopAndCollect" {
							emitBlocking(node.Pos(), "media.StopAndCollect")
							return true
						}
						if cacheFound && matchesTrackedReceiver(fn, cacheRecvNames) {
							switch fn.Sel.Name {
							case "Match", "Put", "Delete", "Keys", "AddAll":
								emitBlocking(node.Pos(), "cache."+fn.Sel.Name)
								return true
							}
						}
						if pwaFound {
							if fn.Sel.Name == "Prompt" && matchesTrackedReceiver(fn, pwaPromptRecvNames) {
								emitBlocking(node.Pos(), "pwa.InstallPrompt.Prompt")
								return true
							}
							if matchesTrackedReceiver(fn, pwaRegRecvNames) {
								switch fn.Sel.Name {
								case "ApplyUpdate", "Unregister", "Update":
									emitBlocking(node.Pos(), "pwa.Registration."+fn.Sel.Name)
									return true
								}
							}
						}
						if parallelFound && fn.Sel.Name == "Run" && matchesTrackedReceiver(fn, parallelTaskRecvNames) {
							emitBlocking(node.Pos(), "parallel.Run")
							return true
						}
					case *ast.Ident:
						for _, pkg := range pkgs {
							if pkg.dot && pkg.funcs[fn.Name] {
								emitBlocking(node.Pos(), pkg.label+"."+fn.Name)
								return true
							}
						}
					}
				}
				return true
			})
		}
		return true
	})

	return diags
}

// checkAuthLegacyLockout implements SEC-13 (FW-VET-AUTH-LEGACY-LOCKOUT):
// warns on 1-arg AccountLockout.Check(key) / AccountLockout.RecordFailure(key)
// calls that omit client IP context needed for saturation fallback throttling.
func checkAuthLegacyLockout(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	authAlias, authDot, authFound := importIdent(f, "auth", true)
	if !authFound {
		return nil
	}
	lockoutNames := collectTypedReceiverNames(f, authAlias, authDot, authFound, "AccountLockout", "NewAccountLockout")

	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return true
		}
		method := sel.Sel.Name
		if method != "Check" && method != "RecordFailure" {
			return true
		}
		isLockout := matchesTrackedReceiver(sel, lockoutNames)
		if !isLockout {
			if recvCall, ok := sel.X.(*ast.CallExpr); ok {
				_, isLockout = isNamedPkgCall(recvCall, authAlias, authDot, authFound, "NewAccountLockout")
			}
		}
		if !isLockout {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "AccountLockout" {
				isLockout = true
			}
		}
		if !isLockout {
			return true
		}
		pos := fset.Position(call.Pos())
		replacement := "CheckWithIP"
		realAPI := "CheckIP / CheckRequest"
		if method == "RecordFailure" {
			replacement = "RecordFailureWithIP"
			realAPI = "RecordFailureIP / RecordFailureRequest"
		}
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-VET-AUTH-LEGACY-LOCKOUT",
			Severity: "warning",
			File:     relPath,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  fmt.Sprintf("legacy 1-arg AccountLockout.%s call omits client IP context (prefer %s / %s)", method, replacement, realAPI),
			Hint:     fmt.Sprintf("Use %s (or exported %s) so full-table lockout saturation falls back to per-IP throttling.", replacement, realAPI),
			Docs:     "docs/error-codes.md#fw-vet-auth-legacy-lockout",
		})
		return true
	})
	return diags
}

// checkIDBDestructiveMigration implements DATA-8 (FW-VET-IDB-DESTRUCTIVE-MIGRATION):
// warns on DeleteStore / DeleteIndex calls on an IndexedDB *idb.Upgrader inside
// schema migrations because upgrades only run forward and destructive drops break
// older builds during rollback.
func checkIDBDestructiveMigration(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	idbAlias, idbDot, idbFound := importIdent(f, "web/storage/idb", true)
	if !idbFound {
		idbAlias, idbDot, idbFound = importIdent(f, "idb", true)
	}
	if !idbFound {
		return nil
	}
	upgraderNames := collectTypedReceiverNames(f, idbAlias, idbDot, idbFound, "Upgrader")
	if len(upgraderNames) == 0 {
		return nil
	}

	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := unwrapGenericFun(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return true
		}
		method := sel.Sel.Name
		if method != "DeleteStore" && method != "DeleteIndex" {
			return true
		}
		if !matchesTrackedReceiver(sel, upgraderNames) {
			return true
		}
		pos := fset.Position(call.Pos())
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-VET-IDB-DESTRUCTIVE-MIGRATION",
			Severity: "warning",
			File:     relPath,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  fmt.Sprintf("destructive IndexedDB migration call %s drops schema objects that older builds may still require", method),
			Hint:     "IndexedDB upgrades only run forward and destructive drops break older builds during rollback; prefer additive-only migrations (add new stores/indexes and deprecate old ones in a later release).",
			Docs:     "docs/error-codes.md#fw-vet-idb-destructive-migration",
		})
		return true
	})
	return diags
}

// relOrPath returns path relative to root, or path when that is not possible.
func relOrPath(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil {
		return rel
	}
	return path
}
