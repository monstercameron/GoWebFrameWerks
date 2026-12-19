//go:build !js || !wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestIssue28SSRBindSelectMarksSelectedOption pins issue #28 H-02: the server
// render must mark the option matching the bound select value as selected so
// the first paint and form submission before hydration show the bound value.
func TestIssue28SSRBindSelectMarksSelectedOption(t *testing.T) {
	tests := []struct {
		name  string
		bound string
		tree  func(sig *rx.Signal[string]) h.Node
		want  []string
		deny  []string
	}{
		{
			name:  "value attribute",
			bound: "b",
			tree: func(sig *rx.Signal[string]) h.Node {
				return h.Select(h.BindSelect(sig),
					h.Option(h.Value("a"), h.T("A")),
					h.Option(h.Value("b"), h.T("B")),
				)
			},
			want: []string{`<option value="b" selected>B</option>`, `<option value="a">A</option>`},
			deny: []string{`<option value="a" selected>`},
		},
		{
			name:  "text fallback without value attribute",
			bound: "Beta",
			tree: func(sig *rx.Signal[string]) h.Node {
				return h.Select(h.BindSelect(sig),
					h.Option(h.T("Alpha")),
					h.Option(h.T("Beta")),
				)
			},
			want: []string{`<option selected>Beta</option>`, `<option>Alpha</option>`},
		},
		{
			name:  "no matching option leaves none selected",
			bound: "zzz",
			tree: func(sig *rx.Signal[string]) h.Node {
				return h.Select(h.BindSelect(sig),
					h.Option(h.Value("a"), h.T("A")),
				)
			},
			deny: []string{"selected"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sig := rx.New(tc.bound)
			out := RenderNodeSSR(context.Background(), tc.tree(sig), nil, nil, nil)
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("got %q, want it to contain %q", out, w)
				}
			}
			for _, d := range tc.deny {
				if strings.Contains(out, d) {
					t.Errorf("got %q, want it not to contain %q", out, d)
				}
			}
		})
	}
}
