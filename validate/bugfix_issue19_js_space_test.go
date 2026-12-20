package validate

import "testing"

// TestPatternSpaceMatchesJavaScript covers #19 UI-04: \s in the pattern engine
// matches the characters JavaScript's \s (and so the HTML pattern attribute in
// browsers) matches, so server and client agree on a pattern.
func TestPatternSpaceMatchesJavaScript(t *testing.T) {
	cases := []struct {
		name  string
		input string
		match bool
	}{
		{"no-break space", " ", true},
		{"ideographic space", "　", true},
		{"line separator", " ", true},
		{"zero width no-break space (BOM)", "\ufeff", true},
		{"ogham space mark", " ", true},
		{"next line is not JS space", "\u0085", false},
		{"mongolian vowel separator is not JS space", "᠎", false},
		{"ascii letter", "a", false},
	}
	rule, err := CompilePattern(`^\s$`)
	if err != nil {
		t.Fatalf("CompilePattern: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rule.MatchString(tc.input); got != tc.match {
				t.Fatalf("MatchString(%q) = %v, want %v", tc.input, got, tc.match)
			}
		})
	}
}
