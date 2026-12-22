//go:build js && wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestForInStaticWrapperAfterConditional checks a list inside an element with no
// bindings of its own, after a filled conditional. The conditional makes the
// hydrator lose its cursor, so the wrapper is not located; the list must still
// remove and move rows in the wrapper, not in the wrapper's parent.
func TestForInStaticWrapperAfterConditional(t *testing.T) {
	d := newFakeDOM(t)
	var reported []error
	a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
	ctx, owner, rt := newTestWasmRuntime(t, a)
	defer owner.Dispose()

	show := rx.New(true)
	rows := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })
	node := h.Main(
		h.If(show.Get, func(context.Context) h.Node { return h.P(h.T("on")) }),
		h.Ul(h.For(rows, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Li(h.Span(h.Text(item.Get)))
		})),
	)
	root := d.makeDiv("app")
	root.Set("innerHTML", `<main><!--$0--><p>on</p><!--/0--><ul><!--$1-->`+
		`<!--$1:K:a--><li><span><!--$1:K:a.0-->a</span></li><!--/1:K-->`+
		`<!--$1:K:b--><li><span><!--$1:K:b.0-->b</span></li><!--/1:K--><!--/1--></ul></main>`)
	if err := hydrateRoot(ctx, rt, root, node); err != nil {
		t.Fatalf("hydrateRoot: %v", err)
	}
	rows.Swap(0, 1)
	rows.Append("c")
	rows.RemoveKey("a")
	show.Set(false)

	got := root.Get("innerHTML").String()
	b, c, end := strings.Index(got, ">b<"), strings.Index(got, ">c<"), strings.Index(got, "</ul>")
	if b < 0 || c < b || end < c || strings.Contains(got, ">a<") {
		t.Errorf("rows are not b, c inside the list: %s", got)
	}
	if len(reported) != 0 {
		t.Errorf("hydration reported %v", reported)
	}
}

// TestKeyInStaticWrapperAfterBlock is the page of issue #223: an h.Key inside an
// element with no bindings, right after a block that has no element of its own.
// The redraw must replace the content of the wrapper, not land in its parent.
func TestKeyInStaticWrapperAfterBlock(t *testing.T) {
	first := func(context.Context) h.Node { return h.P(h.T("first")) }
	key := func(ctx context.Context, _ int) h.Node { return first(ctx) }
	for _, tc := range []struct {
		name   string
		before h.Node
		html   string
		scope  string
	}{
		{"key", h.Key(rx.New(0).Get, key), `<!--$0--><!--$0.0--><!--$0.0:K:0--><p>first</p><!--/0.0:K--><!--/0.0--><!--/0-->`, "1"},
		{"if true", h.If(rx.New(true).Get, first), `<!--$0--><p>first</p><!--/0-->`, "1"},
		{"if false", h.If(rx.New(false).Get, first), `<!--$0--><!--/0-->`, "1"},
		{"element", h.Div(), `<div></div>`, "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			var reported []error
			a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
			ctx, owner, rt := newTestWasmRuntime(t, a)
			defer owner.Dispose()

			on := rx.New(false)
			s := tc.scope
			root := d.makeDiv("app")
			root.Set("innerHTML", `<main>`+tc.html+`<div id="keyed"><!--$`+s+`--><!--$`+s+`.0--><!--$`+s+`.0:K:0--><p>old</p><!--/`+
				s+`.0:K--><!--/`+s+`.0--><!--/`+s+`--></div></main>`)
			err := hydrateRoot(ctx, rt, root, h.Main(tc.before, h.Div(h.ID("keyed"), h.Key(on.Get, func(_ context.Context, v bool) h.Node {
				if v {
					return h.P(h.T("NEW"))
				}
				return h.P(h.T("old"))
			}))))
			if err != nil {
				t.Fatalf("hydrateRoot: %v", err)
			}
			on.Set(true)
			if got := root.Call("querySelector", "#keyed").Get("textContent").String(); got != "NEW" {
				t.Errorf("got keyed text %q, want %q in %s", got, "NEW", root.Get("innerHTML").String())
			}
			if len(reported) != 0 {
				t.Errorf("hydration reported %v", reported)
			}
		})
	}
}
