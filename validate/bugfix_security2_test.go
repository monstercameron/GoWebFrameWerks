package validate

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestBugfixSec2CompilePatternBudgets(t *testing.T) {
	tests := []struct {
		name    string
		expr    string
		wantErr bool
	}{
		{"nested repeat 1000^3", "(((a{1000}){1000}){1000})", true},
		{"nested repeat 100^3", "((a{100}){100}){100}", true},
		{"alternation of large repeats", strings.Repeat("a{1000}|", 100) + "b", true},
		{"concat of large repeats", strings.Repeat("a{1000}", 100), true},
		{"depth 50000", strings.Repeat("(", 50000) + "a" + strings.Repeat(")", 50000), true},
		{"depth just over limit", strings.Repeat("(", maxPatternDepth+1) + "a" + strings.Repeat(")", maxPatternDepth+1), true},
		{"depth at limit", strings.Repeat("(", maxPatternDepth) + "a" + strings.Repeat(")", maxPatternDepth), false},
		{"single large repeat", "a{1000}", false},
		{"modest nested repeat", "(a{10}){10}", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompilePattern(tc.expr)
			if (err != nil) != tc.wantErr {
				t.Fatalf("CompilePattern error got %v, want error=%v", err, tc.wantErr)
			}
			if err != nil {
				if code, ok := errcode.CodeOf(err); !ok || code != errcode.ValidatePattern {
					t.Errorf("error code got %q (ok=%v), want %s", code, ok, errcode.ValidatePattern)
				}
			}
		})
	}
}
