//go:build !js || !wasm

package markdown_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/content/markdown"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// stream is a mounted Live view with its source.
type stream struct {
	t   *testing.T
	dom *testkit.TestDOM
	src *rx.Signal[string]
}

func newStream(t *testing.T, src string, opts ...markdown.Option) *stream {
	t.Helper()
	s := &stream{t: t, src: rx.New(src)}
	s.dom = testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Div(markdown.Live(ctx, s.src.Get, opts...))
	})
	return s
}

func (s *stream) add(text string) {
	s.src.Update(func(cur string) string { return cur + text })
	s.dom.Flush()
}

func (s *stream) el(selector string, i int) view.ElementHandle {
	s.t.Helper()
	els := s.dom.QueryAllHandles(selector)
	if i >= len(els) {
		s.t.Fatalf("got %d %q elements, want more than %d in\n%s", len(els), selector, i, s.dom.HTML())
	}
	return els[i]
}

func (s *stream) text(selector string, i int) string {
	s.t.Helper()
	els := s.dom.QueryAll(selector)
	if i >= len(els) {
		s.t.Fatalf("got %d %q elements, want more than %d in\n%s", len(els), selector, i, s.dom.HTML())
	}
	return els[i].Text()
}

// TestLiveKeepsElements adds text to a mounted view. The elements in keep must be
// the same ones afterwards. A ref names an element by tag and position.
func TestLiveKeepsElements(t *testing.T) {
	type ref struct {
		tag string
		i   int
	}
	tests := []struct {
		name, before, add string
		keep              []ref
		tag               string // an element to check after the change, with its text
		i                 int
		want              string
	}{
		{name: "growing paragraph", before: "one [a](/a)\n\ntwo", add: " more",
			keep: []ref{{"p", 0}, {"a", 0}, {"p", 1}}, tag: "p", i: 1, want: "two more"},
		{name: "link in the growing paragraph", before: "see [a](/a) and", add: " *more* text",
			keep: []ref{{"p", 0}, {"a", 0}}, tag: "p", want: "see a and more text"},
		{name: "new block", before: "one", add: "\n\ntwo",
			keep: []ref{{"p", 0}}, tag: "p", i: 1, want: "two"},
		{name: "unclosed fence grows", before: "one\n\n```go\na", add: "\nb",
			keep: []ref{{"p", 0}, {"pre", 0}, {"code", 0}}, tag: "code", want: "a\nb\n"},
		{name: "fence closes and text follows", before: "```\na\n", add: "```\n\nend",
			keep: []ref{{"pre", 0}, {"code", 0}}, tag: "p", want: "end"},
		{name: "fence info string grows", before: "```g", add: "o\nx",
			keep: []ref{{"pre", 0}}, tag: "code", want: "x\n"},
		{name: "list gets an item", before: "one\n\n- a\n- b", add: "c\n- d",
			keep: []ref{{"p", 0}, {"ul", 0}, {"li", 0}, {"li", 1}}, tag: "li", i: 1, want: "bc"},
		{name: "item gets a nested list", before: "- a\n- b", add: "\n  - c",
			keep: []ref{{"ul", 0}, {"li", 0}, {"li", 1}}, tag: "li", i: 2, want: "c"},
		{name: "list becomes loose", before: "- a\n- b", add: "\n\n- c",
			keep: []ref{{"ul", 0}, {"li", 0}, {"li", 1}}, tag: "p", i: 2, want: "c"},
		{name: "ordered list with a start", before: "3. a", add: "\n4. b",
			keep: []ref{{"ol", 0}, {"li", 0}}, tag: "li", i: 1, want: "b"},
		{name: "table gets a row", before: "one\n\n|a|b|\n|-|-|\n|1|2|", add: "\n|3|4|",
			keep: []ref{{"p", 0}, {"table", 0}, {"th", 0}, {"tbody", 0}, {"tr", 1}, {"td", 0}, {"td", 1}},
			tag:  "td", i: 3, want: "4"},
		{name: "table gets its first row", before: "|a|b|\n|-|-|", add: "\n|3|4|",
			keep: []ref{{"table", 0}, {"thead", 0}, {"th", 1}}, tag: "td", i: 0, want: "3"},
		{name: "quote grows", before: "> a\n>\n> b", add: "c\n>\n> d",
			keep: []ref{{"blockquote", 0}, {"p", 0}, {"p", 1}}, tag: "p", i: 1, want: "bc"},
		{name: "setext underline makes a heading", before: "one\n\ntitle", add: "\n===",
			keep: []ref{{"p", 0}}, tag: "h1", want: "title"},
		{name: "delimiter row makes a table", before: "one\n\nintro\n|a|b|", add: "\n|-|-|",
			keep: []ref{{"p", 0}, {"p", 1}}, tag: "th", i: 1, want: "b"},
		{name: "heading grows", before: "# one\n\n# tw", add: "o",
			keep: []ref{{"h1", 0}, {"a", 0}, {"h1", 1}, {"a", 1}}, tag: "h1", i: 1, want: "two"},
		{name: "bare link grows", before: "see https://go.d", add: "ev/doc",
			keep: []ref{{"p", 0}, {"a", 0}}, tag: "a", want: "https://go.dev/doc"},
		{name: "emphasis closes", before: "[l](/l) a *b", add: "* c",
			keep: []ref{{"p", 0}, {"a", 0}}, tag: "em", want: "b"},
		{name: "text becomes a different block", before: "one\n\n#", add: "x",
			keep: []ref{{"p", 0}}, tag: "p", i: 1, want: "#x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newStream(t, tc.before)
			kept := make([]view.ElementHandle, len(tc.keep))
			for i, k := range tc.keep {
				kept[i] = s.el(k.tag, k.i)
			}
			s.add(tc.add)
			for i, k := range tc.keep {
				if s.el(k.tag, k.i) != kept[i] {
					t.Errorf("%s %d was replaced", k.tag, k.i)
				}
			}
			if got := s.text(tc.tag, tc.i); got != tc.want {
				t.Errorf("got %s %d with text %q, want %q", tc.tag, tc.i, got, tc.want)
			}
		})
	}
}

// TestLiveKeepsFocus types a document letter by letter while a link and a code
// block near its start have the focus in turn.
func TestLiveKeepsFocus(t *testing.T) {
	const rest = "\n\n# Next\n\n- a\n- b\n\n  c\n\n|x|y|\n|-|-|\n|1|2|\n\n> q\n\n```\nz\n```\n"
	for _, selector := range []string{"a", "pre"} {
		s := newStream(t, "[link](/x)\n\n```\ncode")
		el := s.el(selector, 0)
		el.Focus()
		for _, c := range rest {
			s.add(string(c))
		}
		if s.el(selector, 0) != el || !el.IsConnected() {
			t.Errorf("%s was replaced while text was added", selector)
		}
	}
}

// TestLiveAttributesFollow checks the attributes that change with the text.
func TestLiveAttributesFollow(t *testing.T) {
	s := newStream(t, "# one\n\n# on")
	s.add("e")
	if got, _ := s.dom.QueryAll("h1")[1].Attr("id"); got != "one-1" {
		t.Errorf("got heading id %q, want one-1", got)
	}
	if got, _ := s.dom.QueryAll("a")[1].Attr("href"); got != "#one-1" {
		t.Errorf("got heading link %q, want #one-1", got)
	}
	s = newStream(t, "```g")
	s.add("o\n")
	if got, _ := s.dom.QueryAll("pre")[0].Attr("aria-label"); got != "Code: go" {
		t.Errorf("got label %q, want Code: go", got)
	}
	s = newStream(t, "https://go.d")
	s.add("ev")
	if got, _ := s.dom.QueryAll("a")[0].Attr("href"); got != "https://go.dev" {
		t.Errorf("got href %q, want https://go.dev", got)
	}
}

// TestLiveMatchesNodesAfterEveryPiece compares the document that grew in place
// with one that is rendered at once.
func TestLiveMatchesNodesAfterEveryPiece(t *testing.T) {
	const src = "# T\n\nintro *em* https://go.dev\ntitle\n---\n\n1. a\n2. b\n\n   c\n   - d\n\n> q\n> ```go\n> x\n> ```\n\n" +
		"head | b\n-|-\n1 | 2\n3 | 4\n\n```sh\nls\n```\n![i](/i.png) **end**\n\n---\n"
	s := newStream(t, "")
	for i := range len(src) {
		s.add(src[i : i+1])
		fresh := testkit.Mount(t, func(ctx context.Context) h.Node {
			n, _, err := markdown.Nodes(ctx, []byte(src[:i+1]))
			if err != nil {
				t.Fatal(err)
			}
			return h.Div(n)
		})
		if got, want := s.dom.HTML(), fresh.HTML(); got != want {
			t.Fatalf("after %q\ngot  %s\nwant %s", src[:i+1], got, want)
		}
	}
}

func TestLiveFollowsAnEdit(t *testing.T) {
	s := newStream(t, "one\n\ntwo\n\n[three](/3)")
	first, link := s.el("p", 0), s.el("a", 0)
	s.src.Set("one\n\nTWO and\n\nmore\n\n[three](/3)")
	s.dom.Flush()
	if s.el("p", 0) != first || s.el("a", 0) != link {
		t.Error("a block around the edit was replaced")
	}
	if got := s.dom.Text(); got != "oneTWO andmorethree" {
		t.Errorf("got text %q", got)
	}
	s.src.Set("")
	s.dom.Flush()
	if got := s.dom.Text(); got != "" {
		t.Errorf("got text %q, want none", got)
	}
}

func TestLiveReportsTooLargeOnce(t *testing.T) {
	src := rx.New("# shown")
	var errs []error
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		owner, _ := rx.OwnerFromContext(ctx)
		owner.SetErrorHandler(func(err error) bool {
			errs = append(errs, err)
			return true
		})
		return h.Div(markdown.Live(ctx, src.Get))
	})
	big := strings.Repeat("a", 4<<20+1)
	src.Set(big)
	dom.Flush()
	src.Set(big + "a")
	dom.Flush()
	if len(errs) != 1 || !errors.Is(errs[0], markdown.ErrTooLarge) {
		t.Fatalf("got errors %v, want ErrTooLarge once", errs)
	}
	if got := dom.Text(); got != "shown" {
		t.Fatalf("got text %.40q, want the last text within the limit", got)
	}
	src.Set("ok")
	dom.Flush()
	if got := dom.Text(); got != "ok" {
		t.Fatalf("got text %.40q, want ok", got)
	}
}

func TestLiveNilSourceRendersNothing(t *testing.T) {
	dom := testkit.Mount(t, func(ctx context.Context) h.Node { return h.Div(markdown.Live(ctx, nil)) })
	if got := dom.Text(); got != "" {
		t.Fatalf("got text %q, want none", got)
	}
}

// TestLiveHydrates takes over server output and then grows it.
func TestLiveHydrates(t *testing.T) {
	src := rx.New("# Title\n\nSome [link](/x) text.\n\n- a\n- b\n\n```go\nx")
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Main(markdown.Live(ctx, src.Get))
	})
	a := app.New(mux, app.WithBuildHash("markdown-live"))
	dom := testkit.RoundTripHydrate(t, a, "/")
	// A handle of a hydrated element is made on each query, so the element carries
	// a mark instead.
	dom.QueryAllHandles("pre")[0].(interface{ SetAttr(name, value string) }).SetAttr("data-mark", "1")
	src.Update(func(s string) string { return s + "\ny\n```\n\nend" })
	dom.Flush()
	if _, ok := dom.QueryAll("pre")[0].Attr("data-mark"); !ok {
		t.Error("the code block was replaced after hydration")
	}
	if got := dom.QueryAll("code")[0].Text(); got != "x\ny\n" {
		t.Errorf("got code %q", got)
	}
	if got := len(dom.QueryAll("p")); got != 2 {
		t.Errorf("got %d paragraphs, want 2", got)
	}
}
