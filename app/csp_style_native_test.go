//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func containsInlineStyleAttr(html string) bool {
	return strings.Contains(strings.ToLower(html), " style=")
}

func TestNoInlineStyleAttrInSSRAndFastHTML(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	propSig := rx.New("#2563eb")
	pxSig := rx.New(96000.0)
	pctSig := rx.New(42.5)
	showSig := rx.New(true)

	items := make([]int, 2000)
	for i := range items {
		items[i] = i + 1
	}
	list := rx.NewKeyedList(items, func(v int) int { return v })

	cases := []struct {
		name           string
		buildNode      func() h.Node
		wantCSSSubstrs []string
	}{
		{
			name: "css_bind_prop_px_percent",
			buildNode: func() h.Node {
				return h.Div(
					css.BindProp("--fw-accent", propSig.Get),
					css.BindPx("--fw-height", pxSig.Get),
					css.BindPercent("--fw-pct", pctSig.Get),
					h.T("bound"),
				)
			},
			wantCSSSubstrs: []string{
				`--fw-accent:#2563eb`,
				`--fw-height:96000px`,
				`--fw-pct:42.5%`,
			},
		},
		{
			name: "virtual_list_2000_rows",
			buildNode: func() h.Node {
				return virtual.List(
					ctx,
					list,
					virtual.Options{
						ItemHeight:     48,
						ViewportHeight: 480,
						Overscan:       6,
						Height:         css.Px(480),
					},
					func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
						return h.Div(h.BindText(func(tr *rx.Track) string {
							return "Row " + strconv.Itoa(item.Get(tr))
						}))
					},
				)
			},
			wantCSSSubstrs: []string{
				`--fw-virt-total:96000px`,
				`--fw-virt-offset:0px`,
			},
		},
		{
			name: "anim_presence_fragment_wrapper",
			buildNode: func() h.Node {
				return anim.Presence(showSig.Get, anim.Transition{}, func(_ context.Context, _ rx.Read[anim.Phase]) h.Node {
					return h.Fragment(h.Span(h.T("a")), h.Span(h.T("b")))
				})
			},
			wantCSSSubstrs: []string{
				`display:contents`,
			},
		},
		{
			name: "raw_view_style_attrs_dropped",
			buildNode: func() h.Node {
				return &view.ElementNode{
					Tag: "div",
					Items: []view.Item{
						view.Attr{Name: "style", Value: "color:red", Set: true},
						view.Attr{Name: "STYLE", Value: "display:none", Set: true},
						view.DynamicAttr{Name: "style", Eval: func(view.TrackToken) string { return "background:red" }},
						view.DynamicBoolAttr{Name: "style", Eval: func(view.TrackToken) bool { return true }},
						view.TextNode{Content: "safe"},
					},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := tc.buildNode()
			sink := css.NewSink()
			ssrHTML := RenderNodeSSR(ctx, node, sink, nil, nil)
			if containsInlineStyleAttr(ssrHTML) {
				t.Errorf("RenderNodeSSR emitted inline style attribute:\ngot: %s", ssrHTML)
			}
			renderedCSS := sink.Render()
			for _, want := range tc.wantCSSSubstrs {
				if !strings.Contains(renderedCSS, want) {
					t.Errorf("SSR stylesheet missing %q; got: %s", want, renderedCSS)
				}
			}

			if el, ok := node.(*view.ElementNode); ok {
				fastHTML := serializeFastElementHTML(el)
				if containsInlineStyleAttr(fastHTML) {
					t.Errorf("serializeFastElementHTML emitted inline style attribute:\ngot: %s", fastHTML)
				}
			}
		})
	}
}

func TestVirtualListFullDocumentSSRNoInlineStyle(t *testing.T) {
	items := make([]int, 2000)
	for i := range items {
		items[i] = i + 1
	}

	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		list := rx.NewKeyedList(items, func(v int) int { return v })
		return virtual.List(
			ctx,
			list,
			virtual.Options{
				ItemHeight:     48,
				ViewportHeight: 480,
				Overscan:       6,
				Height:         css.Px(480),
			},
			func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
				return h.Div(h.BindText(func(tr *rx.Track) string {
					return "Item " + strconv.Itoa(item.Get(tr))
				}))
			},
		)
	})

	a := New(mux, WithBuildHash("test-virt-csp"))
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString failed: %v", err)
	}
	if containsInlineStyleAttr(res.HTML) {
		t.Fatalf("full SSR document contains inline style attribute:\n%s", res.HTML)
	}
	if !strings.Contains(res.CSS, "--fw-virt-total:96000px") {
		t.Errorf("SSR CSS missing --fw-virt-total:96000px; got:\n%s", res.CSS)
	}
	if !strings.Contains(res.CSS, "--fw-virt-offset:0px") {
		t.Errorf("SSR CSS missing --fw-virt-offset:0px; got:\n%s", res.CSS)
	}
}
