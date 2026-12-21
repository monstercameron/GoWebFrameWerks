package delve_test

import (
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

func TestCheckReadOnlyExpr(t *testing.T) {
	tests := []struct {
		name    string
		expr    string
		refused bool
	}{
		{name: "identifier", expr: "total"},
		{name: "field", expr: "cart.Items"},
		{name: "index", expr: "items[2].Price"},
		{name: "slice", expr: "items[1:3]"},
		{name: "deref", expr: "*p"},
		{name: "arithmetic", expr: "a + b*2"},
		{name: "comparison", expr: "n > 3 && ok"},
		{name: "len", expr: "len(items)"},
		{name: "cap", expr: "cap(buf)"},
		{name: "conversion to int", expr: "int(price)"},
		{name: "conversion to string", expr: "string(raw)"},
		{name: "empty", expr: "  ", refused: true},
		{name: "function call", expr: "compute()", refused: true},
		{name: "call with args", expr: "compute(1, 2)", refused: true},
		{name: "method call", expr: "cart.Total()", refused: true},
		{name: "package function", expr: "strings.ToUpper(s)", refused: true},
		{name: "call nested in len", expr: "len(build())", refused: true},
		{name: "call inside index", expr: "items[idx()]", refused: true},
		{name: "call in conversion", expr: "int(f())", refused: true},
		{name: "parenthesised cast", expr: "(*cart.Cart)(ptr)", refused: true},
		{name: "user type conversion", expr: "Celsius(t)", refused: true},
		{name: "function literal call", expr: "func() int { return 1 }()", refused: true},
		{name: "assignment", expr: "x = 5", refused: true},
		{name: "two statements", expr: "a; b", refused: true},
		{name: "unbalanced", expr: "f(", refused: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := delve.CheckReadOnlyExpr(tc.expr)
			if tc.refused {
				var coded *delve.Error
				if !errors.As(err, &coded) || coded.Code != delve.CodeEvalRefused {
					t.Fatalf("CheckReadOnlyExpr(%q) = %v, want %s", tc.expr, err, delve.CodeEvalRefused)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckReadOnlyExpr(%q) = %v, want nil", tc.expr, err)
			}
		})
	}
}
