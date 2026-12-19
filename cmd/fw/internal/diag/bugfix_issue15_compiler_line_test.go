package diag

import "testing"

// TestBugfixIssue15CompilerLinePositions covers #15 item 20: line and column
// numbers must be positive; anything else is not a compiler position.
func TestBugfixIssue15CompilerLinePositions(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantOK   bool
		wantLine int
	}{
		{name: "negative line", line: "x.go:-3:-2: boom", wantOK: false},
		{name: "zero line", line: "x.go:0:0: boom", wantOK: false},
		{name: "valid with column", line: "x.go:3:2: boom", wantOK: true, wantLine: 3},
		{name: "valid without column", line: "x.go:7: boom", wantOK: true, wantLine: 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := parseCompilerLine(tc.line, t.TempDir())
			if ok != tc.wantOK {
				t.Fatalf("parseCompilerLine(%q) ok got %v, want %v", tc.line, ok, tc.wantOK)
			}
			if ok && d.Line != tc.wantLine {
				t.Fatalf("Line got %d, want %d", d.Line, tc.wantLine)
			}
			if ok && d.Col < 0 {
				t.Fatalf("Col got %d, want non-negative", d.Col)
			}
		})
	}
}
