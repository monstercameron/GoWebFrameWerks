package delve

import (
	"go/ast"
	"go/parser"
	"strings"
)

// conversionTypes are the names Delve evaluates as plain type conversions or
// read-only builtins, so call syntax on them cannot run program code.
var conversionTypes = map[string]bool{
	"len": true, "cap": true,
	"bool": true, "string": true, "byte": true, "rune": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
}

// CheckReadOnlyExpr refuses expressions that could run program code or change
// program state. fw_debug_eval is read-only: it parses expr as a Go expression
// and rejects any call except len, cap and conversions to a predeclared type,
// which Delve evaluates without running the program. Anything that does not
// parse as one Go expression (assignments, statements) is rejected too, and so
// are parenthesised casts such as (*T)(addr) because they have the same shape as
// a call. Delve's own Eval also needs its separate "call" command to run a
// function, and fw never sends that, so the check is one of two layers.
func CheckReadOnlyExpr(expr string) error {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return errorf(CodeEvalRefused, nil, "expression is empty")
	}
	tree, err := parser.ParseExpr(expr)
	if err != nil {
		return errorf(CodeEvalRefused, err, "expression %q is not a single Go expression: %v", expr, err)
	}
	var refused string
	ast.Inspect(tree, func(n ast.Node) bool {
		if refused != "" {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok && conversionTypes[id.Name] {
			return true
		}
		refused = expr[call.Pos()-1 : call.End()-1]
		return false
	})
	if refused != "" {
		return errorf(CodeEvalRefused, nil, "expression %q contains a call (%s); fw_debug_eval is read-only and only allows len, cap and conversions to predeclared types", expr, refused)
	}
	return nil
}
