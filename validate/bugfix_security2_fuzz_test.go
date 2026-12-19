//go:build !js || !wasm

package validate

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func FuzzBugfixSec2CompilePattern(f *testing.F) {
	for _, seed := range []string{
		"(((a{1000}){1000}){1000})",
		"((a{100}){100}){100}",
		strings.Repeat("(", 5000) + "a" + strings.Repeat(")", 5000),
		"(a{1000}|b{1000}){1000}",
		"(?:(a*){5,1000}){2}",
		"a{1000}{1000}",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		m, err := CompilePattern(expr)
		if err != nil {
			if _, ok := errcode.CodeOf(err); !ok {
				t.Fatalf("CompilePattern(%q) returned uncoded error %v", expr, err)
			}
			return
		}
		m.MatchString("aaab")
	})
}
