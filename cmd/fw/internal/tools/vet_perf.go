package tools

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// RunPerfVet runs the 5 static performance and scaling trap checks (`fw vet --perf`)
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

		f, err := parser.ParseFile(fset, path, nil, 0)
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

	inReactiveWatcher := 0
	inWatchSync := 0
	inLoop := 0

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
					if looksLikeCollectionRecv(sel.X) {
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
}

func looksLikeCollectionRecv(expr ast.Expr) bool {
	s := strings.ToLower(formatExpr(token.NewFileSet(), expr))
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
