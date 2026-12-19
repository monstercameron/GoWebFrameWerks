package tools

import (
	"fmt"
	"go/ast"
	"go/token"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

// untrackedPeekMethods are the rx read methods that never register a
// dependency. Peek takes none (a signal) or one key (a keyed list); PeekLen and
// PeekAll take no arguments; PeekAt takes exactly one.
var untrackedPeekMethods = map[string]int{
	"Peek":    0,
	"PeekLen": 0,
	"PeekAll": 0,
	"PeekAt":  1,
}

// checkUntrackedBinding reports func(t *rx.Track) literals (the shape of every
// live binding and memo callback) that read reactive state only through
// untracked reads and never use their track parameter, so the binding records
// no dependency and never updates. Closures that use the track anywhere,
// including inside nested literals, are skipped: mixing tracked and untracked
// reads is a legitimate optimisation.
//
// The check is syntactic. A Peek-style method on a non-reactive type inside such
// a closure is indistinguishable from an rx read, so the diagnostic is a
// warning, never an error.
func checkUntrackedBinding(fset *token.FileSet, f *ast.File, relPath string) []diag.Diagnostic {
	if f == nil {
		return nil
	}
	rxAliases, rxDot := importIdents(f, "github.com/monstercameron/GoWebFrameWerks/rx", false)
	if len(rxAliases) == 0 && !rxDot {
		return nil
	}

	var diags []diag.Diagnostic
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if !ok || lit.Body == nil {
			return true
		}
		trackName, ok := singleTrackParam(lit.Type, rxAliases, rxDot)
		if !ok {
			return true
		}
		if trackName != "" && trackName != "_" && identUsed(lit.Body, trackName) {
			return true
		}
		read := firstUntrackedRead(lit.Body, rxAliases, rxDot)
		if read == nil {
			return true
		}

		pos := fset.Position(read.call.Pos())
		d := diag.Diagnostic{
			Code:     "FW-VET-UNTRACKED-BINDING",
			Severity: "warning",
			File:     relPath,
			Line:     pos.Line,
			Col:      pos.Column,
			Message:  fmt.Sprintf("untracked read .%s inside a func(*rx.Track) binding that never uses its track parameter; the binding records no dependency and will never update", read.name),
			Hint:     "Read with .Get(t) so the binding re-runs when the signal changes, or hoist the value out of the closure if a one-time snapshot is intended.",
			Docs:     "docs/18-troubleshooting.md",
		}
		if trackName != "" && trackName != "_" && read.old != "" {
			d.Patch = &diag.SuggestedPatch{
				File:        relPath,
				Line:        pos.Line,
				Old:         read.old,
				New:         "Get(" + trackName + ")",
				Explanation: "Use a tracked read so the binding subscribes to the signal.",
			}
		}
		diags = append(diags, d)
		return true
	})
	return diags
}

// singleTrackParam reports whether ft is func(<one param of type *rx.Track>)
// and returns the parameter name ("" when unnamed).
func singleTrackParam(ft *ast.FuncType, rxAliases map[string]bool, rxDot bool) (string, bool) {
	if ft == nil || ft.Params == nil || len(ft.Params.List) != 1 {
		return "", false
	}
	field := ft.Params.List[0]
	if len(field.Names) > 1 || !isRxTrackPtr(field.Type, rxAliases, rxDot) {
		return "", false
	}
	if len(field.Names) == 0 {
		return "", true
	}
	return field.Names[0].Name, true
}

func isRxTrackPtr(expr ast.Expr, rxAliases map[string]bool, rxDot bool) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch t := star.X.(type) {
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && rxAliases[id.Name] && t.Sel.Name == "Track"
	case *ast.Ident:
		return rxDot && t.Name == "Track"
	default:
		return false
	}
}

// identUsed reports whether name is referenced anywhere in body, nested
// literals included. Selector field names (x.name) are not references.
func identUsed(body ast.Node, name string) bool {
	used := false
	ast.Inspect(body, func(n ast.Node) bool {
		if used {
			return false
		}
		switch e := n.(type) {
		case *ast.SelectorExpr:
			if identUsed(e.X, name) {
				used = true
			}
			return false
		case *ast.Ident:
			if e.Name == name {
				used = true
			}
		}
		return !used
	})
	return used
}

type untrackedRead struct {
	call *ast.CallExpr
	name string // call text, e.g. "Peek()" or "Get(rx.Untracked())"
	old  string // text a patch replaces, empty when no patch applies
}

// firstUntrackedRead returns the first untracked read in body in source order.
// Nested function literals are not entered: they run later (event handlers) or
// are bindings checked on their own.
func firstUntrackedRead(body *ast.BlockStmt, rxAliases map[string]bool, rxDot bool) *untrackedRead {
	var found *untrackedRead
	ast.Inspect(body, func(n ast.Node) bool {
		if found != nil {
			return false
		}
		switch e := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			sel, ok := e.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if argc, isPeek := untrackedPeekMethods[sel.Sel.Name]; isPeek && (len(e.Args) == argc || sel.Sel.Name == "Peek" && len(e.Args) == 1) {
				r := &untrackedRead{call: e, name: sel.Sel.Name + "()"}
				if len(e.Args) == 1 {
					r.name = sel.Sel.Name + "(..)"
				}
				if sel.Sel.Name == "Peek" && len(e.Args) == 0 {
					r.old = "Peek()"
				}
				found = r
				return false
			}
			if sel.Sel.Name == "Get" && len(e.Args) == 1 {
				if text, ok := untrackedCallText(e.Args[0], rxAliases, rxDot); ok {
					r := &untrackedRead{call: e, name: "Get(" + text + ")"}
					r.old = r.name
					found = r
					return false
				}
			}
		}
		return true
	})
	return found
}

// untrackedCallText matches rx.Untracked() (alias-aware, or dot-imported) and
// returns its source form.
func untrackedCallText(expr ast.Expr, rxAliases map[string]bool, rxDot bool) (string, bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", false
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		if ok && rxAliases[id.Name] && fn.Sel.Name == "Untracked" {
			return id.Name + ".Untracked()", true
		}
	case *ast.Ident:
		if rxDot && fn.Name == "Untracked" {
			return "Untracked()", true
		}
	}
	return "", false
}
