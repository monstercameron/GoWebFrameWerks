package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

// TestGlobalRenderAndLayer covers #41: a typed global rule for an arbitrary
// selector, optionally inside a media query, placed in a named cascade layer.
func TestGlobalRenderAndLayer(t *testing.T) {
	cases := []struct {
		name string
		rule css.GlobalRule
		want string
	}{
		{
			name: "selector list in base layer",
			rule: css.Global(css.LayerBase, "nav, .toolbar", css.DisplayNone()),
			want: "@layer fw-base{nav, .toolbar{display:none}}",
		},
		{
			name: "media query in base-state layer",
			rule: css.GlobalMedia(css.LayerBaseState, "print", ".toolbar", css.DisplayNone()),
			want: "@layer fw-base-state{@media print{.toolbar{display:none}}}",
		},
		{
			name: "attribute selector with quotes",
			rule: css.Global(css.LayerBase, `a[href^="https"]`, css.Color("red")),
			want: `@layer fw-base{a[href^="https"]{color:red}}`,
		},
		{
			name: "variant wraps the selector list",
			rule: css.Global(css.LayerBase, "a, button", css.Hover(css.Color("red"))),
			want: "@layer fw-base{:is(a, button):hover{color:red}}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := css.RenderGlobalCSS([]css.GlobalRule{tc.rule})
			if !strings.Contains(got, tc.want) {
				t.Fatalf("RenderGlobalCSS() = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// TestGlobalRejectsUnsafeSelectors covers #41: selectors that could end the
// rule block, open a comment or string, or unbalance brackets are refused.
func TestGlobalRejectsUnsafeSelectors(t *testing.T) {
	bad := []string{
		"",
		"   ",
		"a{color:red}body",
		"a;b",
		"a}body{",
		"nav/*x*/",
		"a<b",
		"@import url(x)",
		`a"`,
		"a[href",
		"a)",
		`a\`,
		"a\nb",
	}
	for _, sel := range bad {
		t.Run(sel, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("Global(%q) did not panic", sel)
				}
			}()
			_ = css.Global(css.LayerBase, sel, css.DisplayNone())
		})
	}
}

func TestGlobalRejectsInvalidLayer(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Global with an out-of-range layer did not panic")
		}
	}()
	_ = css.Global(css.Layer(200), "a", css.DisplayNone())
}
