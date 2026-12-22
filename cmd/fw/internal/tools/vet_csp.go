package tools

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// cspDirectiveFields are the CSPSources fields that take source lists.
var cspDirectiveFields = map[string]bool{
	"Default": true, "Script": true, "Style": true, "Img": true, "Media": true,
	"Font": true, "Connect": true, "Frame": true, "Object": true, "Worker": true,
}

// checkCSPWildcardSources reports a CSPSources literal whose source list names a
// bare scheme ("https:", "data:", "blob:") or the "*" wildcard. Such a source
// lets the page load from any host of that scheme, which is rarely intended and
// is the usual way a policy becomes weaker than it looks. Only literal string
// elements are checked; a list built at run time is not seen.
func checkCSPWildcardSources(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	appAlias, _, found := importIdent(f, "github.com/monstercameron/GoWebFrameWerks/app", false)
	if !found {
		return nil
	}
	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isCSPSourcesType(lit.Type, appAlias) {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || !cspDirectiveFields[key.Name] {
				continue
			}
			list, ok := kv.Value.(*ast.CompositeLit)
			if !ok {
				continue
			}
			for _, item := range list.Elts {
				bl, ok := item.(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					continue
				}
				src, err := strconv.Unquote(bl.Value)
				if err != nil || !isWildcardCSPSource(src) {
					continue
				}
				pos := fset.Position(bl.Pos())
				diags = append(diags, diag.Diagnostic{
					Code:     "FW-VET-CSP-WILDCARD",
					Severity: "warning",
					File:     relPath,
					Line:     pos.Line,
					Col:      pos.Column,
					Message:  "CSP source " + strconv.Quote(src) + " in " + key.Name + " allows every host of that scheme",
					Hint:     "Name the hosts the page needs, such as https://cdn.example.com. Keep the wildcard only when it is intended, and add //fw:ignore FW-VET-CSP-WILDCARD <reason> above it.",
				})
			}
		}
		return true
	})
	return diags
}

// isCSPSourcesType reports whether typ names app.CSPSources through the alias
// of the app import.
func isCSPSourcesType(typ ast.Expr, appAlias string) bool {
	sel, ok := typ.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "CSPSources" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == appAlias
}

// isWildcardCSPSource reports "*" and bare schemes such as "https:". A scheme is
// letters, digits, '+', '-' and '.', starting with a letter, then a colon and
// nothing after it.
func isWildcardCSPSource(src string) bool {
	if src == "*" {
		return true
	}
	if !strings.HasSuffix(src, ":") || len(src) < 2 {
		return false
	}
	scheme := src[:len(src)-1]
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isOther := (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isOther {
			return false
		}
	}
	return true
}
