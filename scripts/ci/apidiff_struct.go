//go:build !js || !wasm

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
)

// structShape is the part of an exported struct type that apidiff compares
// field by field. Fields are keyed by name (or by type for embedded fields),
// so declaration order never matters: framework structs are always built with
// keyed literals.
type structShape struct {
	head     string            // type parameters and alias marker
	fields   map[string]string // exported field name -> printed type and tag
	embedded map[string]bool   // embedded field type expression
	expr     *ast.StructType
}

// parseStructShape parses a snapshot signature such as
// "type T struct { A int; B string }". ok is false when sig is not a struct
// type declaration.
func parseStructShape(sig string) (shape structShape, ok bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sig.go", "package p\n"+sig, 0)
	if err != nil || len(f.Decls) != 1 {
		return structShape{}, false
	}
	gd, isGen := f.Decls[0].(*ast.GenDecl)
	if !isGen || len(gd.Specs) != 1 {
		return structShape{}, false
	}
	ts, isType := gd.Specs[0].(*ast.TypeSpec)
	if !isType {
		return structShape{}, false
	}
	st, isStruct := ts.Type.(*ast.StructType)
	if !isStruct {
		return structShape{}, false
	}
	shape = structShape{
		head:     formatTypeParams(fset, ts.TypeParams),
		fields:   map[string]string{},
		embedded: map[string]bool{},
		expr:     st,
	}
	if ts.Assign.IsValid() {
		shape.head += " ="
	}
	for _, fld := range st.Fields.List {
		typ := formatExpr(fset, fld.Type)
		if fld.Tag != nil {
			typ += " " + fld.Tag.Value
		}
		if len(fld.Names) == 0 {
			shape.embedded[typ] = true
			continue
		}
		for _, nm := range fld.Names {
			shape.fields[nm.Name] = typ
		}
	}
	return shape, true
}

// structComparable reports whether a struct is still comparable, resolving
// named types through lookup (the package's symbol map). Unknown types and
// type parameters count as comparable. Only exported fields appear in
// snapshots, so an unexported incomparable field is not seen here.
func structComparable(st *ast.StructType, lookup func(name string) (ast.Expr, bool), depth int) bool {
	for _, fld := range st.Fields.List {
		if !exprComparable(fld.Type, lookup, depth) {
			return false
		}
	}
	return true
}

func exprComparable(e ast.Expr, lookup func(string) (ast.Expr, bool), depth int) bool {
	if depth > 8 {
		return true
	}
	switch t := e.(type) {
	case *ast.MapType, *ast.FuncType:
		return false
	case *ast.ArrayType:
		if t.Len == nil {
			return false
		}
		return exprComparable(t.Elt, lookup, depth+1)
	case *ast.StructType:
		return structComparable(t, lookup, depth+1)
	case *ast.ParenExpr:
		return exprComparable(t.X, lookup, depth+1)
	case *ast.Ident:
		if under, ok := lookup(t.Name); ok {
			return exprComparable(under, lookup, depth+1)
		}
	}
	return true
}

// symbolLookup resolves "Name" to the underlying type expression of
// "type Name ..." in a package's symbol map.
func symbolLookup(syms map[string]string) func(string) (ast.Expr, bool) {
	return func(name string) (ast.Expr, bool) {
		sig, ok := syms["type "+name]
		if !ok {
			return nil, false
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "sig.go", "package p\n"+sig, 0)
		if err != nil || len(f.Decls) != 1 {
			return nil, false
		}
		gd, ok := f.Decls[0].(*ast.GenDecl)
		if !ok || len(gd.Specs) != 1 {
			return nil, false
		}
		ts, ok := gd.Specs[0].(*ast.TypeSpec)
		if !ok {
			return nil, false
		}
		return ts.Type, true
	}
}

// diffStructSignature applies Go's compatibility rule for struct fields to
// two signatures of the same exported type. handled is false when either
// signature is not a struct, in which case the caller compares strings.
// Added exported fields are additive; removed, retyped or re-tagged fields,
// added or removed embedded fields, a changed type-parameter list, and a
// comparable struct turning incomparable are breaking.
func diffStructSignature(oldSig, newSig string, oldSyms, newSyms map[string]string) (breaking, added []string, handled bool) {
	o, okOld := parseStructShape(oldSig)
	n, okNew := parseStructShape(newSig)
	if !okOld || !okNew {
		return nil, nil, false
	}
	if o.head != n.head {
		breaking = append(breaking, "type parameters or alias changed: "+o.head+" -> "+n.head)
	}
	for _, name := range sortedKeys(o.fields) {
		nt, exists := n.fields[name]
		switch {
		case !exists:
			breaking = append(breaking, "field "+name+" removed")
		case nt != o.fields[name]:
			breaking = append(breaking, "field "+name+" changed: "+o.fields[name]+" -> "+nt)
		}
	}
	for _, name := range sortedKeys(n.fields) {
		if _, existed := o.fields[name]; !existed {
			added = append(added, "field "+name)
		}
	}
	for _, name := range sortedKeys(o.embedded) {
		if !n.embedded[name] {
			breaking = append(breaking, "embedded field "+name+" removed or changed")
		}
	}
	for _, name := range sortedKeys(n.embedded) {
		if !o.embedded[name] {
			breaking = append(breaking, "embedded field "+name+" added or changed")
		}
	}
	if structComparable(o.expr, symbolLookup(oldSyms), 0) && !structComparable(n.expr, symbolLookup(newSyms), 0) {
		breaking = append(breaking, "comparable struct became incomparable")
	}
	return breaking, added, true
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
