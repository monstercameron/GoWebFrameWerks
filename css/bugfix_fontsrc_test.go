package css

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// bugfixFontSrcRejects reports whether validateFontSrc rejects src with the
// canonical SecRawCSSEscape code.
func bugfixFontSrcRejects(t *testing.T, src string) bool {
	t.Helper()
	err := validateFontSrc(src)
	if err == nil {
		return false
	}
	code, ok := errcode.CodeOf(err)
	if !ok || code != errcode.SecRawCSSEscape {
		t.Fatalf("validateFontSrc(%q) code = (%q, %v), want (%q, true)", src, code, ok, errcode.SecRawCSSEscape)
	}
	return true
}

func TestBugfixFontSrcEmptyQuotedArguments(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool // true means must be rejected
	}{
		{name: "local double-quoted empty", src: `local("")`, want: true},
		{name: "local single-quoted empty", src: `local('')`, want: true},
		{name: "local double-quoted spaces", src: `local("  ")`, want: true},
		{name: "local single-quoted spaces", src: `local('  ')`, want: true},
		{name: "local unquoted spaces", src: `local(  )`, want: true},
		{name: "url double-quoted empty", src: `url("")`, want: true},
		{name: "url single-quoted empty", src: `url('')`, want: true},
		{name: "format double-quoted empty", src: `url("/a.woff2") format("")`, want: true},
		{name: "format single-quoted empty", src: `url("/a.woff2") format('')`, want: true},
		{name: "tech double-quoted empty", src: `url("/a.woff2") tech("")`, want: true},
		{name: "tech single-quoted spaces", src: `url("/a.woff2") tech(' ')`, want: true},
		{name: "local named", src: `local("Inter")`, want: false},
		{name: "local named with inner padding", src: `local(" Inter ")`, want: false},
		{name: "local single-quoted named", src: `local('Inter Bold')`, want: false},
		{name: "format named", src: `url("/a.woff2") format("woff2")`, want: false},
		{name: "tech named", src: `url("/a.woff2") tech(variations)`, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := bugfixFontSrcRejects(t, tc.src)
			if got != tc.want {
				t.Fatalf("validateFontSrc(%q) rejected = %v, want %v (err=%v)", tc.src, got, tc.want, validateFontSrc(tc.src))
			}
		})
	}
}
