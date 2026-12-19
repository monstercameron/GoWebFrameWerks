//go:build !js || !wasm

package fuzzparsers_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func FuzzValidatePattern(f *testing.F) {
	type seed struct {
		expr   string
		sample string
	}
	seeds := []seed{
		{"", ""},
		{"abc", "xxabcyy"},
		{"^abc$", "abc"},
		{"^abc$", "abcd"},
		{"a.c", "a\nc"},
		{`[a-z0-9_]+`, "hello_123"},
		{`[^0-9]+`, "123abc"},
		{`\d{3}-\d{4}`, "call 555-1234"},
		{`\w+\s+\S+`, "foo  bar"},
		{`\D\W`, "a!"},
		{`(foo|bar)+`, "barfoo"},
		{`(?:ab){2,4}?`, "ababab"},
		{`a{0}`, "xyz"},
		{`a{2,}`, "aa"},
		{`a*b+?c?`, "aaabbb"},
		{`[a-z\d]`, "7"},
		{`[-a]`, "-"},
		{`[a-]`, "-"},
		{`[]a]`, "]"},
		{`[\d-\w]`, "a"},
		{`[a-\d]`, "a"},
		{`[z-a]`, "m"},
		{`[abc`, "a"},
		{`(abc`, "abc"},
		{`abc)`, "abc"},
		{`*abc`, "abc"},
		{`+abc`, "abc"},
		{`?abc`, "abc"},
		{`abc\`, "abc"},
		{`[\`, "a"},
		{`a{1001}`, "a"},
		{`a{5,2}`, "aaa"},
		{`a{99999999999999999999}`, "a"},
		{`a{2,99999999999999999999}`, "a"},
		{`{2}`, "{2}"},
		{`a{1,2}b`, "ab"},
		{`^?a$+`, "a"},
		{`(?:)*`, "abc"},
		{`a|`, "b"},
		{`|a`, "b"},
		{`a{1,2}?`, "aa"},
		{`\t\n\r`, "\t\n\r"},
		{`héllo`, "say héllo"},
	}
	for _, s := range seeds {
		f.Add(s.expr, s.sample)
	}

	f.Fuzz(func(t *testing.T, expr, sample string) {
		expr = clampString(expr, 128)
		sample = clampString(sample, 128)

		// Avoid triggering the known exponential nested-repeat OOM and unbounded
		// paren-recursion stack overflow inside the fuzz loop (both have dedicated
		// regression subtests below).
		if hasUnsafeNestedRepeat(expr) || hasDeepParens(expr, 24) {
			return
		}

		matcher, err := validate.CompilePattern(expr)
		if err != nil {
			// Property 1: every compile rejection must carry FW-VALIDATE-PATTERN.
			code, ok := fwCodeOf(err)
			if !ok || code != "FW-VALIDATE-PATTERN" {
				t.Fatalf("CompilePattern(%q) error code got %q (ok=%v), want FW-VALIDATE-PATTERN (err=%v)",
					expr, code, ok, err)
			}
			// Property 2: PatternString with invalid expr rejects non-empty values
			// and accepts empty string.
			rule := validate.PatternString(expr, "bad")
			if got := rule(""); got != "" {
				t.Fatalf("PatternString(%q)(\"\") got %q, want empty", expr, got)
			}
			if got := rule("x"); got != "bad" {
				t.Fatalf("PatternString(%q)(\"x\") got %q, want \"bad\"", expr, got)
			}
			return
		}

		// Property 3: MatchString is deterministic.
		got1 := matcher.MatchString(sample)
		got2 := matcher.MatchString(sample)
		if got1 != got2 {
			t.Fatalf("MatchString non-deterministic for (%q, %q): %v vs %v", expr, sample, got1, got2)
		}

		// Property 4: PatternString agrees with MatchString on non-empty samples.
		rule := validate.PatternString(expr, "bad")
		if sample == "" {
			if got := rule(sample); got != "" {
				t.Fatalf("PatternString(%q)(\"\") got %q, want empty", expr, got)
			}
		} else {
			wantMsg := ""
			if !got1 {
				wantMsg = "bad"
			}
			if got := rule(sample); got != wantMsg {
				t.Fatalf("PatternString(%q)(%q) got %q, want %q", expr, sample, got, wantMsg)
			}
		}

		// Property 5: differential check against Go stdlib regexp for the safe
		// common ASCII subset (avoids known intentional syntax divergences such
		// as unescaped '{' literals, non-ASCII \s, and POSIX classes).
		if isCommonSubset(expr) && isPrintableASCII(sample) {
			re, reErr := regexp.Compile(expr)
			if reErr == nil {
				want := re.MatchString(sample)
				if got1 != want {
					t.Fatalf("differential mismatch vs regexp for expr=%q sample=%q: got %v, want %v",
						expr, sample, got1, want)
				}
			}
		}
	})
}

// hasUnsafeNestedRepeat reports whether expr contains a brace quantifier
// wrapping a group that itself contains a repetition operator, or a large
// brace count (>16), to keep the fuzz worker bounded on the known OOM bug.
func hasUnsafeNestedRepeat(expr string) bool {
	groupHasQuant := false
	inGroup := 0
	for i := 0; i < len(expr); i++ {
		if expr[i] == '\\' {
			i++
			continue
		}
		switch expr[i] {
		case '(':
			inGroup++
		case ')':
			if inGroup > 0 {
				inGroup--
			}
		case '*', '+', '?':
			if inGroup > 0 {
				groupHasQuant = true
			}
		case '{':
			if inGroup > 0 {
				groupHasQuant = true
			}
			// Reject brace counts > 16 during fuzzing to keep NFA size tiny.
			j := i + 1
			for j < len(expr) && expr[j] >= '0' && expr[j] <= '9' {
				j++
			}
			if j-i-1 >= 2 {
				return true
			}
			if j < len(expr) && expr[j] == ',' {
				k := j + 1
				for k < len(expr) && expr[k] >= '0' && expr[k] <= '9' {
					k++
				}
				if k-j-1 >= 2 {
					return true
				}
			}
			if i > 0 && expr[i-1] == ')' && groupHasQuant {
				return true
			}
		}
	}
	return false
}

func hasDeepParens(expr string, maxDepth int) bool {
	depth := 0
	for i := 0; i < len(expr); i++ {
		if expr[i] == '\\' {
			i++
			continue
		}
		switch expr[i] {
		case '(':
			depth++
			if depth > maxDepth {
				return true
			}
		case ')':
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

func isCommonSubset(expr string) bool {
	if strings.Contains(expr, "[:") || strings.Contains(expr, "[]") || strings.Contains(expr, "[^]") {
		return false
	}
	// Reject standalone '{' or '}' outside {n}, {n,}, {n,m} and reject \ followed
	// by non-metacharacter ASCII letters (RE2 treats unknown \x as error).
	inClass := false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if c == '\\' {
			if i+1 >= len(expr) {
				return false
			}
			next := expr[i+1]
			switch next {
			case 'd', 'D', 'w', 'W', 's', 'S', 't', 'n', 'r', '\\', '.', '^', '$', '*', '+', '?', '(', ')', '[', ']', '{', '}', '|', '-':
			default:
				return false
			}
			i++
			continue
		}
		if c == '[' && !inClass {
			inClass = true
			continue
		}
		if c == ']' && inClass {
			inClass = false
			continue
		}
		if inClass {
			continue
		}
		if c == '{' {
			j := i + 1
			for j < len(expr) && expr[j] >= '0' && expr[j] <= '9' {
				j++
			}
			if j == i+1 || j >= len(expr) {
				return false
			}
			if expr[j] == ',' {
				j++
				for j < len(expr) && expr[j] >= '0' && expr[j] <= '9' {
					j++
				}
			}
			if j >= len(expr) || expr[j] != '}' {
				return false
			}
			i = j
		} else if c == '}' {
			return false
		}
	}
	return !inClass
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] < 0x20 || s[i] > 0x7e) && s[i] != '\n' && s[i] != '\t' && s[i] != '\r' {
			return false
		}
	}
	return true
}

func TestValidatePatternPropertiesAndRepro(t *testing.T) {
	t.Run("nested repeat causes exponential NFA instruction blowup", func(t *testing.T) {
		t.Skip("BUG: buildRepeat unrolls nested {n} repeats without a total NFA instruction budget, enabling OOM DoS on (((a{1000}){1000}){1000}) (validate/pattern.go:548)")
		_, err := validate.CompilePattern("((a{100}){100}){100}")
		if err == nil {
			t.Fatal("CompilePattern accepted exponential nested repeat, want FW-VALIDATE-PATTERN error")
		}
		code, ok := fwCodeOf(err)
		if !ok || code != "FW-VALIDATE-PATTERN" {
			t.Errorf("error code got %q (ok=%v), want FW-VALIDATE-PATTERN", code, ok)
		}
	})

	t.Run("deeply nested groups lack recursion depth limit", func(t *testing.T) {
		t.Skip("BUG: parseAtom recurses on '(' with no depth limit, risking stack overflow on deeply nested groups (validate/pattern.go:369)")
		deep := strings.Repeat("(", 50000) + "a" + strings.Repeat(")", 50000)
		_, err := validate.CompilePattern(deep)
		if err == nil {
			t.Fatal("CompilePattern accepted depth-50000 group nesting, want FW-VALIDATE-PATTERN error")
		}
	})

	t.Run("syntax rejections always return FW-VALIDATE-PATTERN", func(t *testing.T) {
		invalids := []struct {
			name string
			expr string
		}{
			{"leading star", "*a"},
			{"leading plus", "+a"},
			{"leading question", "?a"},
			{"unclosed paren", "(abc"},
			{"extra closing paren", "abc)"},
			{"unclosed class", "[abc"},
			{"trailing backslash", `abc\`},
			{"trailing backslash in class", `[\`},
			{"reversed range", "[z-a]"},
			{"shorthand range end", `[a-\d]`},
			{"repeat above max", "a{1001}"},
			{"repeat hi below lo", "a{5,2}"},
			{"repeat overflow", "a{99999999999999999999}"},
		}
		for _, tc := range invalids {
			t.Run(tc.name, func(t *testing.T) {
				_, err := validate.CompilePattern(tc.expr)
				if err == nil {
					t.Fatalf("CompilePattern(%q) got nil error, want FW-VALIDATE-PATTERN", tc.expr)
				}
				code, ok := fwCodeOf(err)
				if !ok || code != "FW-VALIDATE-PATTERN" {
					t.Errorf("CompilePattern(%q) code got %q (ok=%v), want FW-VALIDATE-PATTERN", tc.expr, code, ok)
				}
			})
		}
	})

	t.Run("linear-time NFA resists catastrophic backtracking patterns", func(t *testing.T) {
		cases := []struct {
			name   string
			expr   string
			sample string
			want   bool
		}{
			{"classic ReDoS (a+)+$", "^(a+)+$", strings.Repeat("a", 40) + "b", false},
			{"nested star (a*)*b", "(a*)*b", strings.Repeat("a", 40) + "c", false},
			{"alt overlap (a|aa)+$", "^(a|aa)+$", strings.Repeat("a", 40) + "b", false},
			{"matching anchor", "^(a+)+$", strings.Repeat("a", 40), true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				m, err := validate.CompilePattern(tc.expr)
				if err != nil {
					t.Fatalf("CompilePattern(%q) failed: %v", tc.expr, err)
				}
				if got := m.MatchString(tc.sample); got != tc.want {
					t.Errorf("MatchString got %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("Pattern helper ignores nil matcher and empty string", func(t *testing.T) {
		if got := validate.Pattern(nil, "err")("abc"); got != "" {
			t.Errorf("Pattern(nil) got %q, want empty", got)
		}
		m, err := validate.CompilePattern(`^[0-9]+$`)
		if err != nil {
			t.Fatalf("CompilePattern failed: %v", err)
		}
		rule := validate.Pattern(m, "digits only")
		if got := rule(""); got != "" {
			t.Errorf("Pattern(\"\") got %q, want empty", got)
		}
		if got := rule("123"); got != "" {
			t.Errorf("Pattern(\"123\") got %q, want empty", got)
		}
		if got := rule("12a"); got != "digits only" {
			t.Errorf("Pattern(\"12a\") got %q, want \"digits only\"", got)
		}
	})
}
