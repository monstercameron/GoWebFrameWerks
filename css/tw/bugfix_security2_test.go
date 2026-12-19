package tw

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestBugfixSec2ParseCodedErrors(t *testing.T) {
	tests := []struct {
		name string
		tok  string
		want errcode.Code
	}{
		{"unknown utility", "bogus-utility", errcode.TWInvalidToken},
		{"unknown variant", "nope:flex", errcode.TWInvalidToken},
		{"malformed variant", "hover:", errcode.TWInvalidToken},
		{"unmatched bracket", "p-4]", errcode.TWInvalidToken},
		{"unclosed bracket", "p-[4px", errcode.TWInvalidToken},
		{"empty", "", errcode.TWInvalidToken},
		{"control char", "p-4\x01", errcode.SecRawCSSEscape},
		{"semicolon", "p-[4px;color:red]", errcode.SecRawCSSEscape},
		{"backslash outside brackets", "p-\\4", errcode.SecRawCSSEscape},
		{"paren outside brackets", "bg(red)", errcode.SecRawCSSEscape},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseToken(tc.tok)
			if err == nil {
				t.Fatalf("parseToken(%q) got nil error, want %s", tc.tok, tc.want)
			}
			code, ok := errcode.CodeOf(err)
			if !ok {
				t.Fatalf("parseToken(%q) error %T %v is not a coded error", tc.tok, err, err)
			}
			if code != tc.want {
				t.Errorf("parseToken(%q) code got %s, want %s", tc.tok, code, tc.want)
			}
			if tc.tok != "" {
				if _, perr := Parse(tc.tok); perr == nil {
					t.Errorf("Parse(%q) got nil error, want %s", tc.tok, tc.want)
				}
			}
		})
	}
}
