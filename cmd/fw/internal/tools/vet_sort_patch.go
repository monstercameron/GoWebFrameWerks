package tools

import (
	"go/ast"
	"go/token"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// sortSlicePatch returns the patch that rewrites
//
//	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
//
// to slices.Sort(s). It returns nil unless the rewrite compiles as written, so
// an agent that applies it mechanically cannot break the file. The less func
// must be exactly that comparison; the file must import slices under its usual
// name; and sort must still be used elsewhere, so the call's removal leaves no
// unused import. Other less funcs, sort.SliceStable and dot imports get the
// hint only.
func sortSlicePatch(src []byte, fset *token.FileSet, f *ast.File, file string, call *ast.CallExpr, sortAliases map[string]bool, sortDot bool, fnName string) *diag.SuggestedPatch {
	if fnName != "SortFunc" || sortDot || len(call.Args) != 2 {
		return nil
	}
	sliceAliases, sliceDot := importIdents(f, "slices", false)
	if sliceDot || !sliceAliases["slices"] {
		return nil
	}
	if !isPlainOrderedLess(call.Args[1], call.Args[0], fset) {
		return nil
	}
	if sortCallCount(f, sortAliases) < 2 {
		return nil
	}
	return &diag.SuggestedPatch{
		File:        file,
		Line:        fset.Position(call.Pos()).Line,
		Old:         exprSource(src, fset, call),
		New:         "slices.Sort(" + formatExpr(fset, call.Args[0]) + ")",
		Explanation: "A less func of exactly a[i] < a[j] on an ordered element type is slices.Sort(a): same order, no reflect.Swapper.",
	}
}

// isPlainOrderedLess reports whether less is func(i, j int) bool { return s[i] < s[j] }
// over the same slice expression as sliceArg.
func isPlainOrderedLess(less ast.Expr, sliceArg ast.Expr, fset *token.FileSet) bool {
	fl, ok := less.(*ast.FuncLit)
	if !ok || fl.Type.Params == nil || fl.Type.Results == nil {
		return false
	}
	if len(fl.Type.Params.List) != 1 || len(fl.Type.Params.List[0].Names) != 2 {
		return false
	}
	params := fl.Type.Params.List[0]
	if id, ok := params.Type.(*ast.Ident); !ok || id.Name != "int" {
		return false
	}
	if len(fl.Type.Results.List) != 1 {
		return false
	}
	if id, ok := fl.Type.Results.List[0].Type.(*ast.Ident); !ok || id.Name != "bool" {
		return false
	}
	if fl.Body == nil || len(fl.Body.List) != 1 {
		return false
	}
	ret, ok := fl.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	cmp, ok := ret.Results[0].(*ast.BinaryExpr)
	if !ok || cmp.Op != token.LSS {
		return false
	}
	i, j := params.Names[0].Name, params.Names[1].Name
	want := formatExpr(fset, sliceArg)
	return indexedBy(fset, cmp.X, want, i) && indexedBy(fset, cmp.Y, want, j)
}

// indexedBy reports whether e is slice[name] for the slice text want. The
// slice is compared as printed, so spacing in the source does not matter.
func indexedBy(fset *token.FileSet, e ast.Expr, want, name string) bool {
	ix, ok := e.(*ast.IndexExpr)
	if !ok {
		return false
	}
	id, ok := ix.Index.(*ast.Ident)
	return ok && id.Name == name && formatExpr(fset, ix.X) == want
}

// sortCallCount counts the selector uses of the sort package in f.
func sortCallCount(f *ast.File, sortAliases map[string]bool) int {
	n := 0
	ast.Inspect(f, func(node ast.Node) bool {
		sel, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && sortAliases[id.Name] {
			n++
		}
		return true
	})
	return n
}

// exprSource returns the source text of e exactly as written, so a patch's Old
// text matches the file.
func exprSource(src []byte, fset *token.FileSet, e ast.Expr) string {
	start := fset.Position(e.Pos()).Offset
	end := fset.Position(e.End()).Offset
	if start < 0 || end > len(src) || start > end {
		return ""
	}
	return string(src[start:end])
}
