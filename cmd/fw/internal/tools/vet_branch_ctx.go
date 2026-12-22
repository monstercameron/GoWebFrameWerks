package tools

import (
	"go/ast"
	"go/token"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// branchContextBuilders are the h builders whose callbacks receive the
// renderer's context rather than the context the page built the node with.
var branchContextBuilders = map[string]bool{
	"If": true, "IfElse": true, "Unless": true, "Key": true, "Switch": true,
	"For": true, "ForSlice": true, "ForValues": true, "ForEach": true,
}

// contextRebindFuncs are the calls that return a context with a value added.
var contextRebindFuncs = map[string]bool{"Provide": true, "WithValue": true, "WithLocale": true}

// checkBranchContext reports a branch callback of an h builder whose ctx
// parameter shadows a ctx that was rebound with rx.Provide, context.WithValue
// or i18n.WithLocale earlier in the same function. The callback gets the
// renderer's context, so those values are lost unless the builder call is an
// argument of h.WithContext. The check is a heuristic on one file: it sees the
// rebinding and the builder call in the same top-level function, and it does not
// follow a context passed through a helper.
func checkBranchContext(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	hAlias, _, found := importIdent(f, "github.com/monstercameron/GoWebFrameWerks/h", false)
	if !found {
		return nil
	}
	var diags []diag.Diagnostic
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		rebinds := contextRebindPositions(fn.Body)
		if len(rebinds) == 0 {
			continue
		}
		wrapped := withContextRanges(fn.Body, hAlias)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name, ok := hBuilderCall(call, hAlias)
			if !ok || insideRanges(call.Pos(), wrapped) {
				return true
			}
			if !hasShadowingCallback(call) {
				return true
			}
			rebindPos, ok := latestBefore(rebinds, call.Pos())
			if !ok {
				return true
			}
			pos := fset.Position(call.Pos())
			diags = append(diags, diag.Diagnostic{
				Code:     "FW-VET-BRANCH-CTX",
				Severity: "warning",
				File:     relPath,
				Line:     pos.Line,
				Col:      pos.Column,
				Message:  "h." + name + " callback's ctx shadows the context rebound at line " + strconv.Itoa(fset.Position(rebindPos).Line) + "; values added there do not reach the branch",
				Hint:     "Wrap the call in h.WithContext(ctx, ...) so the branch sees the page's values, or name the callback parameter differently. Add //fw:ignore FW-VET-BRANCH-CTX <reason> above the line when the renderer's context is intended.",
			})
			return true
		})
	}
	return diags
}

// contextRebindPositions returns where body assigns ctx from a call that adds a value.
func contextRebindPositions(body *ast.BlockStmt) []token.Pos {
	var out []token.Pos
	ast.Inspect(body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			return true
		}
		lhs, ok := as.Lhs[0].(*ast.Ident)
		if !ok || lhs.Name != "ctx" {
			return true
		}
		call, ok := as.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && contextRebindFuncs[sel.Sel.Name] {
			out = append(out, as.Pos())
		}
		return true
	})
	return out
}

// withContextRanges returns the source ranges of the h.WithContext calls in body.
func withContextRanges(body *ast.BlockStmt, hAlias string) [][2]token.Pos {
	var out [][2]token.Pos
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "WithContext" {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == hAlias {
				out = append(out, [2]token.Pos{call.Pos(), call.End()})
			}
		}
		return true
	})
	return out
}

// hBuilderCall reports the builder name when call is h.<branch builder>(...).
func hBuilderCall(call *ast.CallExpr, hAlias string) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != hAlias || !branchContextBuilders[sel.Sel.Name] {
		return "", false
	}
	return sel.Sel.Name, true
}

// hasShadowingCallback reports whether a function literal argument of call names
// its first parameter ctx.
func hasShadowingCallback(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		lit, ok := arg.(*ast.FuncLit)
		if !ok || lit.Type.Params == nil || len(lit.Type.Params.List) == 0 {
			continue
		}
		first := lit.Type.Params.List[0]
		if len(first.Names) > 0 && first.Names[0].Name == "ctx" {
			return true
		}
	}
	return false
}

// latestBefore returns the greatest position in list that is before pos.
func latestBefore(list []token.Pos, pos token.Pos) (token.Pos, bool) {
	var best token.Pos
	found := false
	for _, p := range list {
		if p < pos && (!found || p > best) {
			best, found = p, true
		}
	}
	return best, found
}

// insideRanges reports whether pos lies in one of the ranges.
func insideRanges(pos token.Pos, ranges [][2]token.Pos) bool {
	for _, r := range ranges {
		if pos >= r[0] && pos < r[1] {
			return true
		}
	}
	return false
}
