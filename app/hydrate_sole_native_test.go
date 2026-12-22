//go:build !js || !wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSoleChildBindMarkup checks which bound values are written with an opening
// marker alone: only one that is the single child of its element. Text beside
// it, a second bound value and a control-flow branch keep both markers, because
// nothing else would say where the text stops.
func TestSoleChildBindMarkup(t *testing.T) {
	n := rx.New(7)
	s := rx.New("")
	on := rx.New(true)
	for _, tc := range []struct {
		name string
		node h.Node
		want string
	}{
		{"sole", h.Div(h.Span(h.Text(s.Get)), h.Span(h.TextInt(n.Get)), h.P(h.Text(func(*rx.Track) string { return "a & <b>" }))),
			`<div><span><!--$0--></span><span><!--$1-->7</span><p><!--$2-->a &amp; &lt;b&gt;</p></div>`},
		{"with attributes", h.Span(h.ID("x"), h.TextInt(n.Get)), `<span id="x"><!--$0-->7</span>`},
		{"beside text", h.Span(h.TextInt(n.Get), h.T("!")), `<span><!--$0-->7<!--/0-->!</span>`},
		{"two values", h.Span(h.TextInt(n.Get), h.TextInt(n.Get)), `<span><!--$0-->7<!--/0--><!--$1-->7<!--/1--></span>`},
		{"branch", h.Div(h.If(on.Get, func(context.Context) h.Node { return h.TextInt(n.Get) })),
			`<div><!--$0--><!--$0.0-->7<!--/0.0--><!--/0--></div>`},
		{"rows", h.Table(h.Tbody(h.For(rx.NewKeyedList([]string{"a", "b"}, func(k string) string { return k }),
			func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
				return h.Tr(h.Td(h.Text(item.Get)), h.Td(h.Text(s.Get)))
			}))),
			`<table><tbody><!--$0-->` +
				`<!--$0:K:a--><tr><td><!--$0:K:a.0-->a</td><td><!--$0:K:a.1--></td></tr><!--/0:K-->` +
				`<!--$0:K:b--><tr><td><!--$0:K:b.0-->b</td><td><!--$0:K:b.1--></td></tr><!--/0:K-->` +
				`<!--/0--></tbody></table>`},
	} {
		if got := RenderNodeSSR(context.Background(), tc.node, nil, nil, nil); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}
