//go:build !js || !wasm

package validate

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func FuzzCompilePatternAndMatch(f *testing.F) {
	seeds := []struct {
		expr  string
		input string
	}{
		{`^[a-z0-9]+$`, "abc123"},
		{`^(cat|dog)$`, "dog"},
		{`[]a]`, "]"},
		{`[^\d\w]`, "!"},
		{`\t\n\r\s`, " \t\n\r"},
		{`a{2,5}`, "aaa"},
		{`a{abc}`, "a{abc}"},
		{`(unclosed`, "x"},
		{`[z-a]`, "a"},
		{`a{1001}`, "a"},
		{`a\`, "a"},
		{`*bad`, "a"},
		{`^(?:foo|bar)+?$`, "foobar"},
		{`^\u2028.$`, "\u2028x"},
		{"\xc0\xaf", "\xc0\xaf"},
	}
	for _, s := range seeds {
		f.Add(s.expr, s.input)
	}

	f.Fuzz(func(t *testing.T, expr, input string) {
		// Guard against nested large brace repetitions exhausting memory during fuzzing.
		if len(expr) > 64 || len(input) > 256 {
			return
		}
		if hasBraceQuantifier(expr) {
			return
		}

		m, err := CompilePattern(expr)
		if err != nil {
			code, ok := errcode.CodeOf(err)
			if !ok || code != errcode.ValidatePattern {
				t.Fatalf("CompilePattern(%q) error code = (%q, %v), want %q", expr, code, ok, errcode.ValidatePattern)
			}
			return
		}
		// MatchString must never panic and must be deterministic.
		r1 := m.MatchString(input)
		r2 := m.MatchString(input)
		if r1 != r2 {
			t.Fatalf("MatchString(%q, %q) non-deterministic: %v vs %v", expr, input, r1, r2)
		}
	})
}

func hasBraceQuantifier(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '{' {
			return true
		}
	}
	return false
}
