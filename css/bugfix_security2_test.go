package css

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// bugfixSec2BindAndSink runs a BindProp value through the same path SSR uses:
// BindProp evaluation followed by Sink.AddVarRule.
func bugfixSec2BindAndSink(t testing.TB, val string) {
	t.Helper()
	item, ok := BindProp("--fw-x", func(*rx.Track) string { return val }).(view.DynamicCSSVarItem)
	if !ok {
		t.Fatalf("BindProp item type got %T, want view.DynamicCSSVarItem", item)
	}
	got := item.Eval(rx.Untracked())
	if got != val {
		t.Fatalf("Eval(%q) got %q, want the validated value unchanged", val, got)
	}
	s := NewSink()
	s.AddVarRule("scope", "--fw-x", got)
}

func TestBugfixSec2BindPropValidateOnceEscapeOnce(t *testing.T) {
	for _, val := range []string{"a<b", "</x", "a</b>c", "10px", "calc(1px + 2px)"} {
		t.Run(val, func(t *testing.T) {
			if err := ValidateCSSValue(val); err != nil {
				t.Fatalf("validator rejects %q: %v", val, err)
			}
			bugfixSec2BindAndSink(t, val)
		})
	}
	t.Run("sink escapes closing tag sequence", func(t *testing.T) {
		s := NewSink()
		s.AddVarRule("scope", "--fw-x", "</x")
		if got := s.Render(); strings.Contains(got, "</x") {
			t.Errorf("sink output %q contains unescaped </", got)
		}
	})
}
