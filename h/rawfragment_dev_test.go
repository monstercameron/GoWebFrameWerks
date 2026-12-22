//go:build (!js || !wasm) && !production

package h_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// TestRawFragmentRejectsMarkupThatCouldBreakMarkers checks each rejected form
// with a dev build, where RawFragment panics with FW-SEC-UNSAFE-ATTR.
func TestRawFragmentRejectsMarkupThatCouldBreakMarkers(t *testing.T) {
	for _, tc := range []struct {
		name string
		html string
	}{
		{"forged start marker", "<!--fw:rf--><p>x</p>"},
		{"forged end marker in caps", "<p>x</p><!--/FW:RF-->"},
		{"unclosed element", "<p>open"},
		{"stray end tag", "</p>"},
		{"end tag closes outer element", "<p>a</div>"},
		{"raw text element", "<style>p{}</style>"},
		{"script", "<script>x()</script>"},
		{"self-closing tag", "<span/>"},
		{"quote hides the marker", `<a title="x>tail`},
		{"bare less-than", "a < b"},
		{"bogus comment", "<?pi x?>"},
		{"bogus end tag", "</ p>"},
		{"unclosed comment", "<!-- open"},
		{"comment closes early", "<!-- a --!><p>x</p>"},
		{"comment with greater-than", "<!-- a > b -->"},
		{"unfinished tag", "<p"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				r := recover()
				err, ok := r.(error)
				if !ok {
					t.Fatalf("got panic %v, want an errcode error", r)
				}
				if !strings.Contains(err.Error(), string(errcode.SecUnsafeAttr)) {
					t.Fatalf("got %v, want %s", err, errcode.SecUnsafeAttr)
				}
			}()
			renderFragment(t, sanitize.TrustedHTML(tc.html))
			t.Fatalf("RawFragment accepted %q", tc.html)
		})
	}
}
