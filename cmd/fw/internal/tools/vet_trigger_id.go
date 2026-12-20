package tools

import (
	"go/ast"
	"go/token"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// checkMenuTriggerID reports a call whose arguments give one element both an
// application id (h.ID) and a headless menu trigger (m.Trigger()). Only
// a11y.Menu, a11y.ContextMenu and a11y.DatePicker triggers set an id;
// Dialog, Drawer and Tooltip triggers do not, so an h.ID beside them is fine.
// The receiver must be shown to be one of the id-setting types, from its
// a11y constructor or its declared type in the same file; an unresolved
// receiver is never reported. The trigger sets its generated id, so the application id is replaced in the DOM and the
// menu's aria-labelledby points at a missing element. The fix is
// a11y.MenuOptions.TriggerID. Arguments nested in h.Items calls are checked too.
func checkMenuTriggerID(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	hAlias, hDot, hFound := importIdent(f, "github.com/monstercameron/GoWebFrameWerks/h", false)
	if !hFound {
		return nil
	}

	a11yAlias, _, a11yFound := importIdent(f, "github.com/monstercameron/GoWebFrameWerks/a11y", false)
	if !a11yFound {
		return nil
	}
	fileKinds := idTriggerReceivers(f, a11yAlias, true)

	var diags []diag.Diagnostic
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		kinds := idTriggerReceivers(fd, a11yAlias, false)
		for name, ok := range fileKinds {
			if _, shadowed := kinds[name]; !shadowed {
				kinds[name] = ok
			}
		}
		diags = append(diags, menuTriggerIDIn(fset, fd, relPath, hAlias, hDot, kinds)...)
	}
	return diags
}

// idTriggerReceivers maps each name declared under root (parameters, :=, = and
// var) to whether every declaration of it is an id-setting a11y type. With
// topLevel set, only file-scope declarations are read.
func idTriggerReceivers(root ast.Node, alias string, topLevel bool) map[string]bool {
	out := make(map[string]bool)
	note := func(name string, isMenu bool) {
		if name == "_" {
			return
		}
		prev, seen := out[name]
		out[name] = isMenu && (!seen || prev)
	}
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch d := n.(type) {
		case *ast.FuncDecl:
			if topLevel {
				return false
			}
		case *ast.FuncLit:
			if topLevel {
				return false
			}
		case *ast.Field:
			ok := isIDTriggerType(d.Type, alias)
			for _, name := range d.Names {
				note(name.Name, ok)
			}
		case *ast.AssignStmt:
			for i, lhs := range d.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok {
					continue
				}
				isMenu := len(d.Lhs) == len(d.Rhs) && isIDTriggerCtor(d.Rhs[i], alias)
				if d.Tok == token.DEFINE || out[id.Name] || isMenu {
					note(id.Name, isMenu)
				}
			}
		case *ast.ValueSpec:
			for i, id := range d.Names {
				isMenu := false
				if d.Type != nil {
					isMenu = isIDTriggerType(d.Type, alias)
				} else if len(d.Names) == len(d.Values) {
					isMenu = isIDTriggerCtor(d.Values[i], alias)
				}
				note(id.Name, isMenu)
			}
		}
		return true
	}
	ast.Inspect(root, visit)
	return out
}

// isIDTriggerType reports whether t is *a11y.Menu, *a11y.ContextMenu or
// *a11y.DatePicker (or the value type).
func isIDTriggerType(t ast.Expr, alias string) bool {
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	sel, ok := t.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != alias {
		return false
	}
	switch sel.Sel.Name {
	case "Menu", "ContextMenu", "DatePicker":
		return true
	}
	return false
}

// isIDTriggerCtor reports whether e calls the constructor of an id-setting
// a11y type.
func isIDTriggerCtor(e ast.Expr, alias string) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != alias {
		return false
	}
	switch sel.Sel.Name {
	case "NewMenu", "NewContextMenu", "NewDatePicker":
		return true
	}
	return false
}

func menuTriggerIDIn(fset *token.FileSet, root ast.Node, relPath, hAlias string, hDot bool, kinds map[string]bool) []diag.Diagnostic {
	var diags []diag.Diagnostic
	ast.Inspect(root, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		hasID, hasTrigger := false, false
		var scan func(args []ast.Expr)
		scan = func(args []ast.Expr) {
			for _, arg := range args {
				c, ok := arg.(*ast.CallExpr)
				if !ok {
					continue
				}
				if isHCall(c.Fun, "ID", hAlias, hDot) {
					hasID = true
				}
				if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Trigger" && len(c.Args) == 0 {
					if recv, ok := sel.X.(*ast.Ident); ok && kinds[recv.Name] {
						hasTrigger = true
					}
				}
				if isHCall(c.Fun, "Items", hAlias, hDot) {
					scan(c.Args)
				}
			}
		}
		scan(call.Args)
		if !hasID || !hasTrigger {
			return true
		}
		pos := fset.Position(call.Pos())
		diags = append(diags, diag.Diagnostic{
			Code:     "FW-VET-MENU-TRIGGER-ID",
			Severity: "warning",
			File:     relPath,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  "h.ID is set on the same element as a menu Trigger(); the trigger sets its generated id, so the application id is dropped and aria-labelledby points at a missing element",
			Hint:     "Pass the id as a11y.MenuOptions.TriggerID instead of h.ID, so the trigger and the menu's aria-labelledby use it.",
			Docs:     "docs/18-troubleshooting.md",
		})
		return true
	})
	return diags
}

// isHCall reports whether fn is h.<name> (via the package alias) or the
// dot-imported <name>.
func isHCall(fn ast.Expr, name, alias string, dot bool) bool {
	switch e := fn.(type) {
	case *ast.SelectorExpr:
		id, ok := e.X.(*ast.Ident)
		return ok && id.Name == alias && e.Sel.Name == name
	case *ast.Ident:
		return dot && e.Name == name
	}
	return false
}
