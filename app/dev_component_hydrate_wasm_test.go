//go:build js && wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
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
