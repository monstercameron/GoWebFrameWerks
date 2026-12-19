//go:build !js || !wasm

package db

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestBugfixIssue24BindPanicsAreCoded covers #24: a nil queryer passed to the
// bind helpers panics with a canonical FW-* code, not a bare string.
func TestBugfixIssue24BindPanicsAreCoded(t *testing.T) {
	fn := func(context.Context, Queryer, string) (string, error) { return "", nil }
	cases := []struct {
		name string
		bind func()
	}{
		{name: "BindQuery nil queryer", bind: func() { BindQuery[string, string](nil, nil, nil, fn) }},
		{name: "BindAction nil queryer", bind: func() { BindAction[string, string](nil, nil, nil, fn) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := recoveredCode(tc.bind)
			if !ok || got != errcode.DBInvalidArgument {
				t.Fatalf("panic code = %q (coded=%v), want %q", got, ok, errcode.DBInvalidArgument)
			}
		})
	}
}

// recoveredCode runs fn and returns the FW-* code of the panic it raises.
func recoveredCode(fn func()) (code errcode.Code, ok bool) {
	defer func() {
		if v := recover(); v != nil {
			err, _ := v.(error)
			code, ok = errcode.CodeOf(err)
		}
	}()
	fn()
	return "", false
}
