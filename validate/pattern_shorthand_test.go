package validate_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// Each shorthand class and its negation, matched against inputs on both sides
// of the class boundary.
func TestPatternShorthandClasses(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		input   string
		want    bool
	}{
		{"digit matches 7", `^\d$`, "7", true},
		{"digit rejects a", `^\d$`, "a", false},
		{"non-digit matches a", `^\D$`, "a", true},
		{"non-digit rejects 7", `^\D$`, "7", false},
		{"word matches underscore", `^\w$`, "_", true},
		{"word rejects hyphen", `^\w$`, "-", false},
		{"non-word matches hyphen", `^\W$`, "-", true},
		{"non-word rejects underscore", `^\W$`, "_", false},
		{"space matches tab", `^\s$`, "\t", true},
		{"space rejects a", `^\s$`, "a", false},
		{"non-space matches a", `^\S$`, "a", true},
		{"non-space rejects space", `^\S$`, " ", false},
		{"dot matches letter", `^.$`, "a", true},
		{"dot rejects newline", `^.$`, "\n", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := validate.CompilePattern(tc.pattern)
			if err != nil {
				t.Fatalf("CompilePattern(%q) error = %v, want nil", tc.pattern, err)
			}
			if got := m.MatchString(tc.input); got != tc.want {
				t.Fatalf("MatchString(%q) with %q = %v, want %v", tc.input, tc.pattern, got, tc.want)
			}
		})
	}
}

// Malformed patterns must fail to compile with a coded error rather than
// panic or silently match. Each row exercises one parser error branch.
func TestPatternParseErrorBranches(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
	}{
		{"trailing close paren", `a)`},
		{"repeat count overflows", `a{99999999999999999999}`},
		{"unterminated class", `[a`},
		{"reversed class range", `[z-a]`},
		{"trailing backslash in class", `[a\`},
		{"empty group end", `(`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validate.CompilePattern(tc.pattern); err == nil {
				t.Fatalf("CompilePattern(%q) error = nil, want error", tc.pattern)
			}
		})
	}
}
