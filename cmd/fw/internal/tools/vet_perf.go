package tools

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// RunPerfVet runs the 6 static performance and scaling trap checks (`fw vet --perf`)
// across non-test Go files under rootDir, attaching machine-readable SuggestedPatch
// entries so AI agents and `fw fix` can remediate them directly.
func RunPerfVet(rootDir string) (VetResult, error) {
	var res VetResult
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
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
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
		checkPerfTraps(fset, f, filepath.ToSlash(rel), &res)
		return nil
	})
	return res, err
}

func formatExpr(fset *token.FileSet, expr ast.Expr) string {
	if expr == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, expr); err != nil {
		return ""
	}
	return buf.String()
}

func checkPerfTraps(fset *token.FileSet, f *ast.File, file string, res *VetResult) {
	isNativeOnly := strings.HasSuffix(file, "_native.go") || strings.Contains("/"+file, "/cmd/server/")
	sortAliases, sortDot := importIdents(f, "sort", false)
	rxAliases, rxDot := importIdents(f, "rx", true)
	idbAliases, idbDot := importIdents(f, "web/storage/idb", true)
	idbsyncAliases, idbsyncDot := importIdents(f, "web/storage/idb/sync", true)
	httpAliases, _ := importIdents(f, "net/http", false)
	importsIDB := len(idbAliases) > 0 || idbDot || len(idbsyncAliases) > 0 || idbsyncDot
	collectionVars, collectionFields := collectIDBCollectionVars(f, idbAliases, idbDot, idbsyncAliases, idbsyncDot)

	inReactiveWatcher := 0
	inWatchSync := 0
	inLoop := 0

	// Track router registrations for FW-VET-ROUTE-SPLIT.
	routerAliases, routerDot := importIdents(f, "router", true)
	hasLazyBinary := false
	type routerReg struct {
		name      string
		firstPos  token.Position
		routes    map[string]bool
		hasPageFn bool
	}
	routerRegs := make(map[string]*routerReg)
	var routerOrder []string
	recordRoute := func(recvName string, call *ast.CallExpr, isPageMethod bool) {
		if recvName == "" || httpAliases[recvName] {
			return
		}
		if !isPageMethod && len(routerAliases) == 0 && !routerDot {
			lower := strings.ToLower(recvName)
			if len(httpAliases) > 0 || (!strings.Contains(lower, "mux") && !strings.Contains(lower, "router")) {
				return
			}
		}
		reg, ok := routerRegs[recvName]
		if !ok {
			reg = &routerReg{
				name:     recvName,
				firstPos: fset.Position(call.Pos()),
				routes:   make(map[string]bool),
			}
			routerRegs[recvName] = reg
			routerOrder = append(routerOrder, recvName)
		}
		if isPageMethod {
			reg.hasPageFn = true
		}
		key := formatExpr(fset, call.Args[0])
		if key == "" {
			key = fmt.Sprintf("@%d", call.Pos())
		}
		reg.routes[key] = true
	}

	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		if n == nil {
			return
		}
		switch node := n.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			inLoop++
			ast.Inspect(node, func(child ast.Node) bool {
				if child == node {
					return true
				}
				walk(child)
				return false
			})
			inLoop--
			return

		case *ast.IndexExpr:
			// Trap 1: list.PeekAll()[i] copies all N items just to read index i.
			if call, ok := node.X.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "PeekAll" && len(call.Args) == 0 {
					pos := fset.Position(node.Pos())
					recvStr := formatExpr(fset, sel.X)
					idxStr := formatExpr(fset, node.Index)
					oldStr := formatExpr(fset, node)
					newStr := recvStr + ".At(rx.Untracked(), " + idxStr + ")"
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-VET-LIST-FULL-COPY",
						Severity: "warning",
						File:     file,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  "indexing PeekAll()[i] copies the entire list on every access",
						Hint:     "Use At(rx.Untracked(), i) for O(1) zero-allocation random access.",
						Patch: &diag.SuggestedPatch{
							File:        file,
							Line:        pos.Line,
							Old:         oldStr,
							New:         newStr,
							Explanation: "Replace O(N) PeekAll()[i] slice copy with O(1) At(rx.Untracked(), i) (handle the second bool return value).",
						},
					})
				}
			}

		case *ast.CallExpr:
			// Trap 2: sort.Slice / sort.SliceStable uses reflection-based swapping in Wasm.
			if !isNativeOnly && isImportedCall(node, sortAliases, sortDot, "Slice", "SliceStable") {
				pos := fset.Position(node.Pos())
				fnName := "SortFunc"
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "SliceStable" {
					fnName = "SortStableFunc"
				} else if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "SliceStable" {
					fnName = "SortStableFunc"
				}
				oldStr := formatExpr(fset, node)
				sliceArg := ""
				if len(node.Args) > 0 {
					sliceArg = formatExpr(fset, node.Args[0])
				}
				res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
					Code:     "FW-VET-WASM-REFLECT-SORT",
					Severity: "warning",
					File:     file,
					Line:     pos.Line,
					Col:      pos.Column,
					Message:  "sort.Slice/sort.SliceStable uses reflection-based swapping (~20x slower in Wasm)",
					Hint:     "Prefer generic slices." + fnName + " (zero reflect overhead).",
					Patch: &diag.SuggestedPatch{
						File:        file,
						Line:        pos.Line,
						Old:         oldStr,
						New:         "slices." + fnName + "(" + sliceArg + ", func(a, b T) int { /* return cmp.Compare(...) */ })",
						Explanation: "Switch from reflection-based sort.Slice* to generic slices." + fnName + " to eliminate reflect.Swapper overhead in Wasm.",
					},
				})
			}

			// Trap 3: list.All(t) inside reactive watchers/effects/memos copies all N rows per mutation.
			if (len(rxAliases) > 0 || rxDot) && inReactiveWatcher > 0 {
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "All" && len(node.Args) == 1 {
					pos := fset.Position(node.Pos())
					recvStr := formatExpr(fset, sel.X)
					argStr := formatExpr(fset, node.Args[0])
					oldStr := formatExpr(fset, node)
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-VET-LIST-FULL-COPY",
						Severity: "warning",
						File:     file,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  "calling .All(t) inside a reactive watcher/memo copies every row on each mutation",
						Hint:     "Subscribe with ContentVersion(t) + At(rx.Untracked(), i), or use rx.NewDerivedList with Throttle for large lists.",
						Patch: &diag.SuggestedPatch{
							File:        file,
							Line:        pos.Line,
							Old:         oldStr,
							New:         recvStr + ".ContentVersion(" + argStr + ")",
							Explanation: "Track list mutations zero-copy with ContentVersion(t) instead of copying all rows with All(t).",
						},
					})
				}
			}

			// Trap 4: Full-list rebuild (.SetAll(...)) directly inside rx.WatchSync.
			if (len(rxAliases) > 0 || rxDot) && inWatchSync > 0 {
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetAll" && len(node.Args) == 1 {
					pos := fset.Position(node.Pos())
					oldStr := formatExpr(fset, node)
					res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
						Code:     "FW-VET-WATCHSYNC-REBUILD",
						Severity: "warning",
						File:     file,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  "calling .SetAll(...) directly inside rx.WatchSync can freeze the main thread under high-frequency row updates",
						Hint:     "Use rx.NewDerivedList(ctx, source, rx.DerivedListOptions{Throttle: 150 * time.Millisecond, ...}) or wrap rebuilds in rx.Throttle.",
						Patch: &diag.SuggestedPatch{
							File:        file,
							Line:        pos.Line,
							Old:         oldStr,
							New:         "// Replace WatchSync+SetAll with rx.NewDerivedList(ctx, source, rx.DerivedListOptions{Throttle: 150 * time.Millisecond, ...})",
							Explanation: "Throttle data-driven derived list rebuilds so rapid row edits do not saturate the single Wasm main thread.",
						},
					})
				}
			}

			// Trap 5: Collection.Put(...) called inside a for/range loop (O(N^2) persistence).
			if inLoop > 0 {
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Put" && (len(node.Args) == 1 || len(node.Args) == 2) {
					if isIDBPutInLoop(fset, sel.X, len(node.Args), importsIDB, collectionVars, collectionFields, idbAliases, idbsyncAliases, httpAliases) {
						pos := fset.Position(node.Pos())
						recvStr := formatExpr(fset, sel.X)
						oldStr := formatExpr(fset, node)
						res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
							Code:     "FW-VET-IDB-PUT-LOOP",
							Severity: "warning",
							File:     file,
							Line:     pos.Line,
							Col:      pos.Column,
							Message:  "calling .Put(...) inside a loop creates N separate IndexedDB transactions",
							Hint:     "Collect items into a slice and call " + recvStr + ".PutMany(items) for a single IndexedDB transaction and single reactive publish.",
							Patch: &diag.SuggestedPatch{
								File:        file,
								Line:        pos.Line,
								Old:         oldStr,
								New:         recvStr + ".PutMany(items)",
								Explanation: "Batch IndexedDB writes with PutMany to avoid O(N^2) persistence stalls.",
							},
						})
					}
				}
			}

			// Trap 6 (PERF-23): Check router.LazyBinary usage and single-router route counts.
			if isImportedCall(node, routerAliases, routerDot, "LazyBinary") {
				hasLazyBinary = true
			} else if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "LazyBinary" {
				hasLazyBinary = true
			} else if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "LazyBinary" {
				hasLazyBinary = true
			}
			if !isNativeOnly && len(node.Args) >= 2 {
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok {
					switch sel.Sel.Name {
					case "Page", "LoadedPage":
						recordRoute(formatExpr(fset, sel.X), node, true)
					case "Handle":
						recordRoute(formatExpr(fset, sel.X), node, false)
					}
				}
			}

			isWS := isImportedCall(node, rxAliases, rxDot, "WatchSync")
			isWatcher := isWS || isImportedCall(node, rxAliases, rxDot, "Effect", "NewMemo", "NewMemoEqual")
			if isWatcher {
				inReactiveWatcher++
				if isWS {
					inWatchSync++
				}
				ast.Inspect(node, func(child ast.Node) bool {
					if child == node {
						return true
					}
					walk(child)
					return false
				})
				if isWS {
					inWatchSync--
				}
				inReactiveWatcher--
				return
			}
		}
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			walk(child)
			return false
		})
	}
	walk(f)

	if !isNativeOnly && !hasLazyBinary {
		for _, name := range routerOrder {
			reg := routerRegs[name]
			if len(reg.routes) >= 8 {
				res.Diagnostics = append(res.Diagnostics, diag.Diagnostic{
					Code:     "FW-VET-ROUTE-SPLIT",
					Severity: "warning",
					File:     file,
					Line:     reg.firstPos.Line,
					Col:      reg.firstPos.Column,
					Message:  fmt.Sprintf("router %q registers %d distinct route handlers without router.LazyBinary code splitting", reg.name, len(reg.routes)),
					Hint:     "Use router.LazyBinary to split heavy secondary routes out of the initial Wasm bundle and router.PrefetchBinary to warm them on hover or idle.",
				})
			}
		}
	}
}

func unwrapGenericExpr(expr ast.Expr) ast.Expr {
	switch e := expr.(type) {
	case *ast.IndexExpr:
		return e.X
	case *ast.IndexListExpr:
		return e.X
	default:
		return expr
	}
}

func isIDBConstructorCall(expr ast.Expr, idbAliases map[string]bool, idbDot bool, idbsyncAliases map[string]bool, idbsyncDot bool) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	fun := unwrapGenericExpr(call.Fun)
	switch fn := fun.(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		if !ok {
			return false
		}
		if idbAliases[id.Name] && (fn.Sel.Name == "NewCollection" || fn.Sel.Name == "NewKeyedCollection") {
			return true
		}
		if idbsyncAliases[id.Name] && fn.Sel.Name == "NewSyncedList" {
			return true
		}
	case *ast.Ident:
		if idbDot && (fn.Name == "NewCollection" || fn.Name == "NewKeyedCollection") {
			return true
		}
		if idbsyncDot && fn.Name == "NewSyncedList" {
			return true
		}
	}
	return false
}

func isIDBCollectionType(expr ast.Expr, idbAliases map[string]bool, idbDot bool, idbsyncAliases map[string]bool, idbsyncDot bool) bool {
	if expr == nil {
		return false
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	expr = unwrapGenericExpr(expr)
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		if !ok {
			return false
		}
		if idbAliases[id.Name] && (t.Sel.Name == "Collection" || t.Sel.Name == "KeyedCollection") {
			return true
		}
		if idbsyncAliases[id.Name] && t.Sel.Name == "SyncedList" {
			return true
		}
	case *ast.Ident:
		if idbDot && (t.Name == "Collection" || t.Name == "KeyedCollection") {
			return true
		}
		if idbsyncDot && t.Name == "SyncedList" {
			return true
		}
	}
	return false
}

func collectIDBCollectionVars(f *ast.File, idbAliases map[string]bool, idbDot bool, idbsyncAliases map[string]bool, idbsyncDot bool) (vars map[string]bool, fields map[string]bool) {
	vars = make(map[string]bool)
	fields = make(map[string]bool)
	if len(idbAliases) == 0 && !idbDot && len(idbsyncAliases) == 0 && !idbsyncDot {
		return vars, fields
	}
	markLHS := func(lhs ast.Expr) {
		switch l := lhs.(type) {
		case *ast.Ident:
			if l.Name != "_" && l.Name != "" {
				vars[l.Name] = true
			}
		case *ast.SelectorExpr:
			if l.Sel != nil && l.Sel.Name != "" {
				fields[l.Sel.Name] = true
			}
		}
	}
	markFieldList := func(fl *ast.FieldList, target map[string]bool) {
		if fl == nil {
			return
		}
		for _, field := range fl.List {
			if !isIDBCollectionType(field.Type, idbAliases, idbDot, idbsyncAliases, idbsyncDot) {
				continue
			}
			for _, name := range field.Names {
				if name.Name != "_" && name.Name != "" {
					target[name.Name] = true
				}
			}
		}
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.StructType:
			markFieldList(node.Fields, fields)
		case *ast.FuncDecl:
			markFieldList(node.Recv, vars)
			if node.Type != nil {
				markFieldList(node.Type.Params, vars)
			}
		case *ast.FuncLit:
			if node.Type != nil {
				markFieldList(node.Type.Params, vars)
			}
		case *ast.ValueSpec:
			isColType := isIDBCollectionType(node.Type, idbAliases, idbDot, idbsyncAliases, idbsyncDot)
			for i, name := range node.Names {
				if name.Name == "_" || name.Name == "" {
					continue
				}
				if isColType || (i < len(node.Values) && isIDBConstructorCall(node.Values[i], idbAliases, idbDot, idbsyncAliases, idbsyncDot)) {
					vars[name.Name] = true
				}
			}
		case *ast.AssignStmt:
			for i, rhs := range node.Rhs {
				if i < len(node.Lhs) && isIDBConstructorCall(rhs, idbAliases, idbDot, idbsyncAliases, idbsyncDot) {
					markLHS(node.Lhs[i])
				}
			}
		}
		return true
	})
	return vars, fields
}

func isNonIDBPutRecv(expr ast.Expr, fset *token.FileSet, idbAliases, idbsyncAliases, httpAliases map[string]bool) bool {
	if id, ok := expr.(*ast.Ident); ok {
		if idbAliases[id.Name] || idbsyncAliases[id.Name] || httpAliases[id.Name] {
			return true
		}
	}
	s := strings.ToLower(formatExpr(fset, expr))
	if s == "" || s == "idb" || s == "idbsync" || s == "cache" || s == "http" || s == "map" || s == "maps" {
		return true
	}
	if strings.HasSuffix(s, "cache") || strings.HasSuffix(s, "map") {
		return true
	}
	return false
}

func isIDBPutInLoop(fset *token.FileSet, recv ast.Expr, argCount int, importsIDB bool, collectionVars, collectionFields, idbAliases, idbsyncAliases, httpAliases map[string]bool) bool {
	if isNonIDBPutRecv(recv, fset, idbAliases, idbsyncAliases, httpAliases) {
		return false
	}
	switch r := recv.(type) {
	case *ast.Ident:
		if collectionVars[r.Name] {
			return true
		}
	case *ast.SelectorExpr:
		if collectionFields[r.Sel.Name] {
			return true
		}
	}
	if importsIDB && argCount == 2 {
		return true
	}
	return looksLikeCollectionRecv(fset, recv)
}

func looksLikeCollectionRecv(fset *token.FileSet, expr ast.Expr) bool {
	s := strings.ToLower(formatExpr(fset, expr))
	// Avoid false positives on idb.Put(ctx, db, ...) (package call has >= 4 args anyway) or map/cache helpers.
	if s == "" || s == "idb" || s == "cache" || s == "http" {
		return false
	}
	return strings.Contains(s, "col") || strings.Contains(s, "store") || strings.Contains(s, "task") || strings.Contains(s, "note") || strings.Contains(s, "item") || strings.Contains(s, "repo") || strings.Contains(s, "db")
}

// extractTWHintSuggestion extracts the suggested token from a hint formatted
// like `Did you mean "flex"?` so FW-VET-TW-CLASS can attach a machine-readable Patch.
func extractTWHintSuggestion(hint string) string {
	const prefix = `Did you mean "`
	idx := strings.Index(hint, prefix)
	if idx < 0 {
		return ""
	}
	rest := hint[idx+len(prefix):]
	end := strings.IndexByte(rest, '"')
	if end <= 0 {
		return ""
	}
	return rest[:end]
}
