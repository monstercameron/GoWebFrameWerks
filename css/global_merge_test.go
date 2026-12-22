package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func TestRenderGlobalCSSMergesAdjacentSameLayer(t *testing.T) {
	const rules = 5
	globals := make([]css.GlobalRule, 0, rules)
	for i := range rules {
		globals = append(globals, css.Global(css.LayerBaseState, "nav a"+strings.Repeat("x", i), css.Color("red")))
	}
	got := css.RenderGlobalCSS(globals)
	if n := strings.Count(got, "@layer fw-base-state{"); n != 1 {
		t.Fatalf("got %d fw-base-state blocks, want 1:\n%s", n, got)
	}
	want := "@layer fw-base-state{nav a{color:red}nav ax{color:red}nav axx{color:red}nav axxx{color:red}nav axxxx{color:red}}"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderGlobalCSSKeepsOrderAcrossLayersAndUnlayeredRules(t *testing.T) {
	tests := []struct {
		name  string
		rules []css.GlobalRule
		want  string
	}{
		{
			name: "interleaved layers stay separate blocks",
			rules: []css.GlobalRule{
				css.Global(css.LayerBase, "a", css.Color("red")),
				css.Global(css.LayerBaseState, "b", css.Color("blue")),
				css.Global(css.LayerBase, "c", css.Color("green")),
			},
			want: "@layer fw-base{a{color:red}}@layer fw-base-state{b{color:blue}}@layer fw-base{c{color:green}}",
		},
		{
			name: "unlayered keyframes split a layer",
			rules: []css.GlobalRule{
				css.Global(css.LayerBase, "a", css.Color("red")),
				css.Keyframes("spin", css.KeyframeStop{Offset: "0%", Rules: []css.Rule{css.Opacity(0)}}),
				css.Global(css.LayerBase, "b", css.Color("blue")),
			},
			want: "@layer fw-base{a{color:red}}@keyframes spin{0%{opacity:0}}@layer fw-base{b{color:blue}}",
		},
		{
			name: "empty rule does not split a layer",
			rules: []css.GlobalRule{
				css.Global(css.LayerBase, "a", css.Color("red")),
				css.Global(css.LayerBase, "x"),
				css.Global(css.LayerBase, "b", css.Color("blue")),
			},
			want: "@layer fw-base{a{color:red}b{color:blue}}",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := css.RenderGlobalCSS(tc.rules); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
