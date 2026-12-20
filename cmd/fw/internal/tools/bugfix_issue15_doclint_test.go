package tools

import "testing"

// TestBugfixIssue15CSSCustomPropNotAFlag covers #15 item 7: CSS custom
// properties in prose must not be checked as CLI flags.
func TestBugfixIssue15CSSCustomPropNotAFlag(t *testing.T) {
	cases := []struct {
		name  string
		prose string
		flag  string
		want  bool
	}{
		{name: "declaration", prose: "set --brand: #fff", flag: "--brand", want: true},
		{name: "var reference", prose: "color: var(--brand)", flag: "--brand", want: true},
		{name: "var reference with whitespace", prose: "color: var( --brand)", flag: "--brand", want: true},
		{name: "plain flag", prose: "run fw dev --prod-parity", flag: "--prod-parity", want: false},
		{name: "flag before text", prose: "use --json here", flag: "--json", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := indexOfFlagInProse(tc.prose, tc.flag)
			if start < 0 {
				t.Fatalf("fixture %q does not contain %q", tc.prose, tc.flag)
			}
			if got := isCSSCustomPropRef(tc.prose, start, start+len(tc.flag)); got != tc.want {
				t.Fatalf("isCSSCustomPropRef(%q) got %v, want %v", tc.prose, got, tc.want)
			}
		})
	}
}

func indexOfFlagInProse(prose, flag string) int {
	for i := 0; i+len(flag) <= len(prose); i++ {
		if prose[i:i+len(flag)] == flag {
			return i
		}
	}
	return -1
}
