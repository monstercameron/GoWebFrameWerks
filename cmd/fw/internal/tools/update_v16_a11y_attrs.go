package tools

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
)

// attrsRecv is how sure the walker is that the receiver of an accessor call is
// an a11y part.
type attrsRecv int

const (
	attrsNo    attrsRecv = iota // an application type with its own method of that name
	attrsYes                    // an a11y part; the call is rewritten
	attrsMaybe                  // the receiver type cannot be told; the call is reported
)

// a11yAttrs rewrites the removed a11y accessors that returned []h.Item
// (dialog.TitleAttrs(), tabs.TabAttrs(i), ...) in every shape they were used in,
// before the main walk. A spread argument loses its "...", any other use becomes
// a one-item slice so the surrounding code keeps its types, and a use that has
// no safe rewrite (a method value, an unexpected argument count, a receiver of
// unknown type) is reported with the exact replacement.
func (w *v16Walker) a11yAttrs() {
	own := w.ownMethods()
	a11yAliases, _ := importIdents(w.file, fwA11yPkgPath, false)
	classify := func(sel *ast.SelectorExpr) attrsRecv { return w.attrsReceiver(sel, own, a11yAliases) }

	// Spread calls: f(x.TitleAttrs()...) becomes f(x.Title()).
	ast.Inspect(w.file, func(n ast.Node) bool {
		x, ok := n.(*ast.CallExpr)
		if !ok || !x.Ellipsis.IsValid() || len(x.Args) == 0 {
			return true
		}
		last, ok := x.Args[len(x.Args)-1].(*ast.CallExpr)
		if !ok || last.Ellipsis.IsValid() {
			return true
		}
		sel, spec, ok := w.attrsCall(last)
		if !ok || !intIn(len(last.Args), spec.argcs) || classify(sel) != attrsYes {
			return true
		}
		before := formatASTExpr(w.fset, x)
		sel.Sel.Name = spec.to
		x.Ellipsis = token.NoPos
		w.addEdit(x.Pos(), before, formatASTExpr(w.fset, x))
		return true
	})

	// Every other value position: x := d.TitleAttrs() becomes x := []h.Item{d.Title()}.
	hItem := w.hItemType()
	replaceExprs(w.file, func(e ast.Expr) ast.Expr {
		call, ok := e.(*ast.CallExpr)
		if !ok || call.Ellipsis.IsValid() {
			return e
		}
		sel, spec, ok := w.attrsCall(call)
		if !ok || !intIn(len(call.Args), spec.argcs) || classify(sel) != attrsYes || hItem == nil {
			return e
		}
		before := formatASTExpr(w.fset, call)
		sel.Sel.Name = spec.to
		out := &ast.CompositeLit{
			Type: &ast.ArrayType{Elt: hItem},
			Elts: []ast.Expr{call},
		}
		w.addEdit(call.Pos(), before, formatASTExpr(w.fset, out))
		return out
	})

	// What is left has no rewrite: report it.
	callees := make(map[ast.Expr]bool)
	ast.Inspect(w.file, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			callees[c.Fun] = true
		}
		return true
	})
	reported := make(map[ast.Expr]bool)
	ast.Inspect(w.file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || reported[sel] {
			return true
		}
		spec, hit := updateV16SpreadAttrs[sel.Sel.Name]
		if !hit || isImportedPkgSelector(sel.X, w.nonPkg) {
			return true
		}
		kind := classify(sel)
		if kind == attrsNo {
			return true
		}
		reported[sel] = true
		recv := formatASTExpr(w.fset, sel.X)
		repl := recv + "." + spec.to
		old := formatASTExpr(w.fset, sel)
		hedge := ""
		if kind == attrsMaybe {
			hedge = "if the receiver is an a11y part, "
		}
		var msg string
		if callees[sel] {
			msg = fmt.Sprintf("%s%s() was removed in v1.6.0; replace it with %s(...), which returns one h.Item, and wrap it in []h.Item{...} where a slice is needed (add the h import if the file has none).", hedge, old, repl)
		} else {
			msg = fmt.Sprintf("%s%s is a removed accessor used as a method value; replace it with %s, whose result is a single h.Item and not a []h.Item, and adjust the callers.", hedge, old, repl)
		}
		w.addHint(sel.Pos(), "."+sel.Sel.Name, repl, msg)
		return true
	})
}

// attrsCall returns the selector and table entry when c calls a removed accessor.
func (w *v16Walker) attrsCall(c *ast.CallExpr) (*ast.SelectorExpr, struct {
	to    string
	argcs []int
}, bool) {
	var zero struct {
		to    string
		argcs []int
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || isImportedPkgSelector(sel.X, w.nonPkg) {
		return nil, zero, false
	}
	spec, hit := updateV16SpreadAttrs[sel.Sel.Name]
	return sel, spec, hit
}

// hItemType returns the expression h.Item through the file's import of h.
func (w *v16Walker) hItemType() ast.Expr {
	h := w.pkgs[fwHPkgPath]
	if len(h.aliases) > 0 {
		names := make([]string, 0, len(h.aliases))
		for a := range h.aliases {
			names = append(names, a)
		}
		sort.Strings(names)
		return &ast.SelectorExpr{X: ast.NewIdent(names[0]), Sel: ast.NewIdent("Item")}
	}
	if h.dot {
		return ast.NewIdent("Item")
	}
	return nil
}

// ownMethods maps a removed accessor name to the receiver type names that
// declare a method of that name in the file.
func (w *v16Walker) ownMethods() map[string]map[string]bool {
	own := make(map[string]map[string]bool)
	for _, d := range w.file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
			continue
		}
		if _, hit := updateV16SpreadAttrs[fd.Name.Name]; !hit {
			continue
		}
		if own[fd.Name.Name] == nil {
			own[fd.Name.Name] = make(map[string]bool)
		}
		own[fd.Name.Name][recvTypeName(fd.Recv.List[0].Type)] = true
	}
	return own
}

func recvTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	case *ast.IndexListExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return ""
}

// attrsReceiver decides whether the receiver of sel is an a11y part. With type
// information the declaring package answers; without it the receiver's declared
// type and the file's own methods do, and an undecidable receiver is reported
// instead of rewritten.
func (w *v16Walker) attrsReceiver(sel *ast.SelectorExpr, own map[string]map[string]bool, a11yAliases map[string]bool) attrsRecv {
	if pkg, _, known := w.selectorRecv(sel); known {
		if pkg == fwA11yPkgPath {
			return attrsYes
		}
		return attrsNo
	}
	w.ut.markUntyped(w.relFile)
	name := sel.Sel.Name
	if id, ok := sel.X.(*ast.Ident); ok && id.Obj != nil {
		if t := declaredType(id.Obj); t != nil {
			base := t
			if s, ok := base.(*ast.StarExpr); ok {
				base = s.X
			}
			switch b := base.(type) {
			case *ast.SelectorExpr:
				if x, ok := b.X.(*ast.Ident); ok && a11yAliases[x.Name] {
					return attrsYes
				}
				return attrsNo
			case *ast.Ident:
				if own[name][b.Name] {
					return attrsNo
				}
			default:
				return attrsMaybe
			}
		}
	}
	if len(own[name]) > 0 || !w.imports[fwA11yPkgPath] {
		return attrsMaybe
	}
	return attrsYes
}

// declaredType returns the type expression a parameter, field or var was declared with.
func declaredType(o *ast.Object) ast.Expr {
	switch d := o.Decl.(type) {
	case *ast.Field:
		return d.Type
	case *ast.ValueSpec:
		return d.Type
	}
	return nil
}
