package diag

import "testing"

// TestBugfixIssue15DisplayColSplitRune covers #15 item 21: a byte column that
// lands inside a multi-byte rune must count that rune once, not once per byte.
func TestBugfixIssue15DisplayColSplitRune(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		col      int
		tabWidth int
		want     int
	}{
		{name: "column at rune start", line: "€x", col: 1, tabWidth: 4, want: 0},
		{name: "column inside 3-byte rune", line: "€x", col: 3, tabWidth: 4, want: 1},
		{name: "column after 3-byte rune", line: "€x", col: 4, tabWidth: 4, want: 1},
		{name: "column inside rune after tab", line: "\t€x", col: 3, tabWidth: 4, want: 5},
		{name: "ascii unchanged", line: "abc", col: 3, tabWidth: 4, want: 2},
		{name: "column beyond line", line: "ab", col: 10, tabWidth: 4, want: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := displayColFromByteCol(tc.line, tc.col, tc.tabWidth); got != tc.want {
				t.Fatalf("displayColFromByteCol(%q, %d, %d) got %d, want %d", tc.line, tc.col, tc.tabWidth, got, tc.want)
			}
		})
	}
}
