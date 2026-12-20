//go:build !js || !wasm

package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// TestUnitMissingElementBuildersThroughSSR pins the tag each builder emits.
// The builders are thin wrappers over h.Elem, so the rendered markup must
// match what h.Elem produces for the same tag. Void elements ignore children.
func TestUnitMissingElementBuildersThroughSSR(t *testing.T) {
	cases := []struct {
		name string
		node h.Node
		want string
	}{
		{"caption", h.Caption(h.T("Sales")), "<caption>Sales</caption>"},
		{"colgroup", h.Colgroup(h.T("x")), "<colgroup>x</colgroup>"},
		{"col", h.Col(h.Attr("span", "2")), `<col span="2">`},
		{"figure", h.Figure(h.T("x")), "<figure>x</figure>"},
		{"figcaption", h.Figcaption(h.T("Chart")), "<figcaption>Chart</figcaption>"},
		{"progress", h.Progress(h.Value("3"), h.Attr("max", "10")), `<progress value="3" max="10"></progress>`},
		{"meter", h.Meter(h.Value("0.5")), `<meter value="0.5"></meter>`},
		{"output", h.Output(h.Attr("for", "a")), `<output for="a"></output>`},
		{"dl", h.Dl(h.T("x")), "<dl>x</dl>"},
		{"dt", h.Dt(h.T("Term")), "<dt>Term</dt>"},
		{"dd", h.Dd(h.T("Def")), "<dd>Def</dd>"},
		{"abbr", h.Abbr(h.T("HTML")), "<abbr>HTML</abbr>"},
		{"kbd", h.Kbd(h.T("Ctrl")), "<kbd>Ctrl</kbd>"},
		{"sup", h.Sup(h.T("2")), "<sup>2</sup>"},
		{"sub", h.Sub(h.T("2")), "<sub>2</sub>"},
		{"s", h.S(h.T("old")), "<s>old</s>"},
		{"u", h.U(h.T("u")), "<u>u</u>"},
		{"q", h.Q(h.T("q")), "<q>q</q>"},
		{"dfn", h.Dfn(h.T("d")), "<dfn>d</dfn>"},
		{"var", h.Var(h.T("v")), "<var>v</var>"},
		{"samp", h.Samp(h.T("s")), "<samp>s</samp>"},
		{"address", h.Address(h.T("a")), "<address>a</address>"},
		{"datalist", h.Datalist(h.T("d")), "<datalist>d</datalist>"},
		{"video", h.Video(h.Src("/v.mp4")), `<video src="/v.mp4"></video>`},
		{"audio", h.Audio(h.Src("/a.mp3")), `<audio src="/a.mp3"></audio>`},
		{"picture", h.Picture(h.T("p")), "<picture>p</picture>"},
		{"source", h.Source(h.Src("/v.webm"), h.T("ignored")), `<source src="/v.webm">`},
		{"track", h.Track(h.Attr("kind", "captions"), h.T("ignored")), `<track kind="captions">`},
		{"wbr", h.Wbr(h.T("ignored")), "<wbr>"},
		{"search", h.Search(h.T("s")), "<search>s</search>"},
		{"menu", h.Menu(h.T("m")), "<menu>m</menu>"},
		{"hgroup", h.Hgroup(h.T("g")), "<hgroup>g</hgroup>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderSSR(t, tc.node)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestUnitTableCaptionAndFigureCaptionStayDistinct pins the placement the
// builders are meant for: a table caption is the first child of the table,
// and a figure caption sits inside the figure.
func TestUnitTableCaptionAndFigureCaptionStayDistinct(t *testing.T) {
	table := h.Table(
		h.Caption(h.T("Quarterly")),
		h.Thead(h.Tr(h.Th(h.T("Q")))),
	)
	if got, want := renderSSR(t, table), "<table><caption>Quarterly</caption><thead><tr><th>Q</th></tr></thead></table>"; got != want {
		t.Fatalf("table: got %q, want %q", got, want)
	}
	figure := h.Figure(h.Svg(), h.Figcaption(h.T("Fig 1")))
	if got, want := renderSSR(t, figure), "<figure><svg></svg><figcaption>Fig 1</figcaption></figure>"; got != want {
		t.Fatalf("figure: got %q, want %q", got, want)
	}
}
