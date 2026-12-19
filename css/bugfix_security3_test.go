package css

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBugfixSec3HostileVarValueMatrix(t *testing.T) {
	tests := []struct {
		name string
		val  string
	}{
		{"style close", "a</style>b"},
		{"style close upper spaced", "a</STYLE >b"},
		{"script close", "a</script>b"},
		{"html comment", "a<!--b"},
		{"cdata close", "a]]>b"},
		{"trailing backslash", "a\\"},
		{"semicolon", "a;b"},
		{"close brace", "a}b"},
		{"open brace", "a{b"},
		{"url javascript", "url(javascript:alert(1))"},
		{"newline", "a\nb"},
		{"nul", "a\x00b"},
		{"slash after lt", "a</b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			item := BindProp("--fw-x", func(*rx.Track) string { return tc.val }).(view.DynamicCSSVarItem)
			wantReject := ValidateCSSValue(tc.val) != nil
			var got string
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				got = item.Eval(rx.Untracked())
			}()
			if wantReject {
				err, _ := recovered.(error)
				if code, ok := errcode.CodeOf(err); !ok || code != errcode.SecRawCSSEscape {
					t.Fatalf("Eval(%q) panic got %v, want coded %s", tc.val, recovered, errcode.SecRawCSSEscape)
				}
				return
			}
			if recovered != nil {
				t.Fatalf("Eval(%q) panicked: %v", tc.val, recovered)
			}
			if got != tc.val {
				t.Errorf("Eval got %q, want raw %q for DOM consumers", got, tc.val)
			}
			s := NewSink()
			s.AddVarRule("scope", "--fw-x", got)
			out := s.Render()
			if strings.Contains(strings.ToLower(out), "</style") || strings.Contains(strings.ToLower(out), "</script") {
				t.Errorf("Render %q contains unescaped closing tag", out)
			}
			if n := strings.Count(out, `<\\/`); n != 0 {
				t.Errorf("Render %q escaped more than once", out)
			}
			if got, want := strings.Count(out, `<\/`), strings.Count(tc.val, "</"); got != want {
				t.Errorf("escaped count got %d, want %d", got, want)
			}
		})
	}
}
