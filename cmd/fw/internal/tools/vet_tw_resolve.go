package tools

import (
	"go/ast"
	"go/token"
	"strconv"
)

// twResolveMaxDepth bounds identifier chains (const a = b; const b = c ...) so
// a malformed or cyclic declaration cannot recurse forever.
const twResolveMaxDepth = 8

// twLocalDef records every definition of one name inside a function body.
// A name is resolvable only when it is defined exactly once, from a value
// expression, and is never reassigned, incremented or address-taken.
type twLocalDef struct {
	value   ast.Expr
	count   int
	tainted bool
}

// twStringEnv resolves identifiers to static strings for the FW-VET-TW-CLASS
// check. It is purely syntactic: package constants of the same file plus the
// locals of the enclosing function. Constants declared in other files of the
// package are not visible because RunVet parses one file at a time.
type twStringEnv struct {
	pkgConsts map[string]ast.Expr
	locals    map[string]*twLocalDef
}

// collectTWPackageConsts maps package-level constant names to their value
// expressions. Specs that rely on implicit repetition (iota blocks) map to nil
// so they never resolve.
func collectTWPackageConsts(f *ast.File) map[string]ast.Expr {
	consts := make(map[string]ast.Expr)
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, id := range vs.Names {
				if len(vs.Values) == len(vs.Names) {
					consts[id.Name] = vs.Values[i]
				} else {
					consts[id.Name] = nil
				}
			}
		}
	}
	return consts
}

// collectTWLocals records every definition and mutation of every name inside
// fd, nested function literals included (a closure may reassign a captured
// variable). Scopes are not modelled: a name defined twice anywhere in the
// function is treated as unresolvable, which also covers shadowing.
func collectTWLocals(fd *ast.FuncDecl) map[string]*twLocalDef {
	defs := make(map[string]*twLocalDef)
	def := func(id *ast.Ident, value ast.Expr) {
		if id == nil || id.Name == "_" {
			return
		}
		d := defs[id.Name]
		if d == nil {
			d = &twLocalDef{}
			defs[id.Name] = d
		}
		d.count++
		d.value = value
		if value == nil {
			d.tainted = true
		}
	}
	taint := func(expr ast.Expr) {
		for {
			p, ok := expr.(*ast.ParenExpr)
			if !ok {
				break
			}
			expr = p.X
		}
		id, ok := expr.(*ast.Ident)
		if !ok || id.Name == "_" {
			return
		}
		d := defs[id.Name]
		if d == nil {
			d = &twLocalDef{}
			defs[id.Name] = d
		}
		d.count++
		d.tainted = true
	}
	fields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, field := range fl.List {
			for _, id := range field.Names {
				def(id, nil)
			}
		}
	}

	fields(fd.Recv)
	ast.Inspect(fd, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncType:
			fields(node.TypeParams)
			fields(node.Params)
			fields(node.Results)
		case *ast.AssignStmt:
			for i, lhs := range node.Lhs {
				if node.Tok != token.DEFINE {
					taint(lhs)
					continue
				}
				id, ok := lhs.(*ast.Ident)
				if !ok {
					continue
				}
				if len(node.Lhs) == len(node.Rhs) {
					def(id, node.Rhs[i])
				} else {
					def(id, nil)
				}
			}
		case *ast.ValueSpec:
			for i, id := range node.Names {
				if len(node.Values) == len(node.Names) {
					def(id, node.Values[i])
				} else {
					def(id, nil)
				}
			}
		case *ast.RangeStmt:
			if node.Key != nil {
				taint(node.Key)
				if id, ok := node.Key.(*ast.Ident); ok && node.Tok == token.DEFINE {
					def(id, nil)
				}
			}
			if node.Value != nil {
				taint(node.Value)
			}
		case *ast.IncDecStmt:
			taint(node.X)
		case *ast.UnaryExpr:
			if node.Op == token.AND {
				taint(node.X)
			}
		}
		return true
	})
	return defs
}

// resolve returns the static string value of expr: a string literal, a "+" of
// resolvable operands, or an identifier naming a function-local definition or
// package constant that resolves in turn.
func (e *twStringEnv) resolve(expr ast.Expr, depth int) (string, bool) {
	if depth > twResolveMaxDepth {
		return "", false
	}
	switch x := expr.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		if err != nil {
			return "", false
		}
		return s, true
	case *ast.ParenExpr:
		return e.resolve(x.X, depth)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		left, okL := e.resolve(x.X, depth)
		right, okR := e.resolve(x.Y, depth)
		if !okL || !okR {
			return "", false
		}
		return left + right, true
	case *ast.Ident:
		// A function-local definition shadows any package constant of the same
		// name, even when the local itself is unresolvable.
		if d, ok := e.locals[x.Name]; ok {
			if d.count != 1 || d.tainted || d.value == nil {
				return "", false
			}
			return e.resolve(d.value, depth+1)
		}
		if v, ok := e.pkgConsts[x.Name]; ok && v != nil {
			return e.resolveConst(v, depth+1)
		}
	}
	return "", false
}

// resolveConst resolves a package constant initialiser. Locals are not
// visible there, so only literals and other package constants apply.
func (e *twStringEnv) resolveConst(expr ast.Expr, depth int) (string, bool) {
	pkgOnly := &twStringEnv{pkgConsts: e.pkgConsts}
	return pkgOnly.resolve(expr, depth)
}
