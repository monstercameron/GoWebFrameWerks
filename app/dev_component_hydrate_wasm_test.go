//go:build js && wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestHydrateRetagsOwnerAttr pins that hydration replaces the server's
// data-fw-owner IDs, which mean nothing to the page, with the client's own, on
// the batch row path (one element per row) and on the per-node path (a fragment
// per row). Without -tags fwdev hydration must leave the attribute alone.
func TestHydrateRetagsOwnerAttr(t *testing.T) {
	owner := func(id string) view.Attr { return view.Attr{Name: "data-fw-owner", Value: id, Set: true} }
	li := func(id, text string) *view.ElementNode {
		return &view.ElementNode{Tag: "li", Items: []view.Item{owner(id), view.TextNode{Content: text}}}
	}
	tests := []struct {
		name string
		ssr  string
		row  func(key string, id string) view.Node
	}{
		{
			name: "one element per row",
			ssr: "<ul><!--$0--><!--$0:K:a--><li data-fw-owner=\"900001\">a</li><!--/0:K-->" +
				"<!--$0:K:b--><li data-fw-owner=\"900002\">b</li><!--/0:K--><!--/0--></ul>",
			row: func(key, id string) view.Node { return li(id, key) },
		},
		{
			name: "fragment per row",
			ssr: "<ul><!--$0--><!--$0:K:a--><li data-fw-owner=\"900001\">a</li><li data-fw-owner=\"900001\">a2</li><!--/0:K-->" +
				"<!--$0:K:b--><li data-fw-owner=\"900002\">b</li><li data-fw-owner=\"900002\">b2</li><!--/0:K--><!--/0--></ul>",
			row: func(key, id string) view.Node {
				return &view.FragmentNode{Items: []view.Item{li(id, key), li(id, key+"2")}}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			var reported []error
			a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
			ctx, _, rt := newTestWasmRuntime(t, a)

			keys := []string{"a", "b"}
			ids := map[string]string{"a": "101", "b": "102"}
			fn := &view.ForNode{
				Rows: func(view.TrackToken) []view.ForRow {
					rows := make([]view.ForRow, len(keys))
					for i, k := range keys {
						rows[i] = view.ForRow{Key: k, Render: func(context.Context) view.Node { return tc.row(k, ids[k]) }}
					}
					return rows
				},
			}
			root := d.makeDiv("owner-root")
			root.Set("innerHTML", tc.ssr)
			if err := hydrateRoot(ctx, rt, root, &view.ElementNode{Tag: "ul", Items: []view.Item{fn}}); err != nil {
				t.Fatalf("hydrateRoot() error = %v, want nil", err)
			}
			if len(reported) > 0 {
				t.Fatalf("hydration reported %v, want no error", reported)
			}

			html := root.Get("innerHTML").String()
			if devhook.Enabled {
				for _, want := range []string{`data-fw-owner="101"`, `data-fw-owner="102"`} {
					if !strings.Contains(html, want) {
						t.Errorf("hydrated HTML lacks %s:\n%s", want, html)
					}
				}
				if strings.Contains(html, "9000") {
					t.Errorf("hydrated HTML still carries a server owner ID:\n%s", html)
				}
				return
			}
			if !strings.Contains(html, `data-fw-owner="900001"`) {
				t.Errorf("hydration rewrote data-fw-owner outside fwdev:\n%s", html)
			}
		})
	}
}

// TestHydrateBlockBeforeTrailingStaticElement checks a branch that ends in a
// static element after a reactive block. A dev build also visits that element,
// to replace its owner ID, so the block must move the cursor past its own
// markers and leave the element, not a marker comment, for the visit.
func TestHydrateBlockBeforeTrailingStaticElement(t *testing.T) {
	static := &view.ElementNode{Tag: "div", Items: []view.Item{
		view.Attr{Name: "data-fw-owner", Value: "101", Set: true}, view.TextNode{Content: "end"},
	}}
	for _, tc := range []struct {
		name string
		node func(n *rx.Signal[int]) h.Node
		ssr  string
		want string
	}{
		{"number", func(n *rx.Signal[int]) h.Node { return h.TextInt(n.Get) }, `<!--$0.0-->0<!--/0.0-->`, "1end"},
		{"if", func(n *rx.Signal[int]) h.Node {
			return h.If(func(t *rx.Track) bool { return n.Get(t) > 0 }, func(context.Context) h.Node { return h.P(h.T("on")) })
		}, `<!--$0.0--><!--/0.0-->`, "onend"},
		{"key", func(n *rx.Signal[int]) h.Node {
			return h.Key(n.Get, func(_ context.Context, v int) h.Node { return h.P(h.TextInt(rx.New(v).Get)) })
		}, `<!--$0.0--><!--$0.0.0--><!--$0.0.0:K:0--><p><!--$0.0.0:K:0.0-->0</p><!--/0.0.0:K--><!--/0.0.0--><!--/0.0-->`, "1end"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newFakeDOM(t)
			var reported []error
			a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
			ctx, owner, rt := newTestWasmRuntime(t, a)
			defer owner.Dispose()
			n := rx.New(0)
			root := d.makeDiv("app")
			root.Set("innerHTML", `<!--$0-->`+tc.ssr+`<div data-fw-owner="900001">end</div><!--/0-->`)
			err := hydrateRoot(ctx, rt, root, h.If(rx.New(true).Get, func(context.Context) h.Node {
				return h.Fragment(tc.node(n), static)
			}))
			if err != nil || len(reported) != 0 {
				t.Fatalf("hydrateRoot() = %v, reported %v, want no error", err, reported)
			}
			n.Set(1)
			if got := root.Get("textContent").String(); got != tc.want {
				t.Errorf("got text %q after the update, want %q", got, tc.want)
			}
		})
	}
}
