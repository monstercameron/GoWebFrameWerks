package css

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestViewTransitionRenderAndPlacement(t *testing.T) {
	cases := []struct {
		name string
		nav  ViewTransitionNavigation
		want string
	}{
		{name: "auto", nav: ViewTransitionNavigationAuto, want: "@view-transition{navigation:auto}"},
		{name: "none", nav: ViewTransitionNavigationNone, want: "@view-transition{navigation:none}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderGlobalCSS([]GlobalRule{ViewTransition(tc.nav)})
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			sink := NewSink(ViewTransition(tc.nav))
			out := sink.Render()
			idx := strings.Index(out, tc.want)
			if idx < 0 {
				t.Fatalf("sink render missing %q: %s", tc.want, out)
			}
			// Top level means no open block before the rule.
			depth := 0
			for _, c := range out[:idx] {
				switch c {
				case '{':
					depth++
				case '}':
					depth--
				}
			}
			if depth != 0 {
				t.Fatalf("@view-transition nested at depth %d: %s", depth, out)
			}
		})
	}
}

func TestViewTransitionRejectsUnknownNavigation(t *testing.T) {
	for _, nav := range []ViewTransitionNavigation{"", "auto;display:none", "Auto", "{x}"} {
		t.Run(string(nav), func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("ViewTransition(%q) did not panic", nav)
				}
				err, ok := r.(error)
				if !ok {
					t.Fatalf("panic value %T, want error", r)
				}
				if code, _ := errcode.CodeOf(err); code != errcode.CSSBadDecl {
					t.Fatalf("code=%v, want %v", code, errcode.CSSBadDecl)
				}
			}()
			_ = ViewTransition(nav)
		})
	}
}
