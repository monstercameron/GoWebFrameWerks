//go:build !js || !wasm

package testkit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func bugfixHydrateAttrDyn(v string) func(view.TrackToken) string {
	return func(view.TrackToken) string { return v }
}

func bugfixHydrateAttrEl(tag, id string, items ...view.Item) *view.ElementNode {
	all := append([]view.Item{view.Attr{Name: "data-testid", Value: id, Set: true}}, items...)
	return &view.ElementNode{Tag: tag, Items: all}
}

// TestBugfixHydrateAttrParity renders each tree through SSR, hydrates the SSR
// HTML and mounts the same tree directly in the harness, and requires all
// three to agree on the attributes of element "x" and on the absence of
// FW-HYDRATE-MISMATCH.
func TestBugfixHydrateAttrParity(t *testing.T) {
	const evilSrcset = "javascript:alert(1) 1x, https://example.com/a.png 2x"
	tests := []struct {
		name      string
		build     func() h.Node
		want      map[string]string
		absent    []string
		wantNoSub []string
	}{
		{
			name: "rule a: title/TITLE de-duplicated, last writer wins",
			build: func() h.Node {
				return bugfixHydrateAttrEl("div", "x",
					view.Attr{Name: "title", Value: "first", Set: true},
					view.DynamicAttr{Name: "TITLE", Eval: bugfixHydrateAttrDyn("second")})
			},
			want: map[string]string{"title": "second"},
		},
		{
			name: "rule a: dynamic title shadowed by later static TITLE",
			build: func() h.Node {
				return bugfixHydrateAttrEl("div", "x",
					view.DynamicAttr{Name: "TITLE", Eval: bugfixHydrateAttrDyn("dyn")},
					view.Attr{Name: "title", Value: "static", Set: true})
			},
			want: map[string]string{"title": "static"},
		},
		{
			name: "rule b: raw and dynamic style attributes dropped",
			build: func() h.Node {
				return bugfixHydrateAttrEl("div", "x",
					view.Attr{Name: "style", Value: "color:red", Set: true},
					view.DynamicAttr{Name: "STYLE", Eval: bugfixHydrateAttrDyn("color:blue")},
					view.DynamicBoolAttr{Name: "Style", Eval: func(view.TrackToken) bool { return true }},
					view.DynamicAttr{Name: "title", Eval: bugfixHydrateAttrDyn("t")})
			},
			want:   map[string]string{"title": "t"},
			absent: []string{"style"},
		},
		{
			name: "rule c: javascript scheme in SVG values neutralised even with bypass",
			build: func() h.Node {
				return bugfixHydrateAttrEl("animate", "x",
					view.Attr{Name: "values", Value: "0;javascript:alert(1);2", Set: true, BypassURLSanitize: true},
					view.Attr{Name: "to", Value: " JavaScript:alert(1)", Set: true, BypassURLSanitize: true},
					view.DynamicAttr{Name: "from", Eval: bugfixHydrateAttrDyn("vbscript:x")},
					view.DynamicAttr{Name: "by", Eval: bugfixHydrateAttrDyn("data:text/html,x")})
			},
			wantNoSub: []string{"javascript:", "vbscript:", "data:"},
		},
		{
			name: "rule d: hostile srcset sanitised",
			build: func() h.Node {
				return bugfixHydrateAttrEl("img", "x",
					view.DynamicAttr{Name: "srcset", Eval: bugfixHydrateAttrDyn(evilSrcset)},
					view.DynamicAttr{Name: "alt", Eval: bugfixHydrateAttrDyn("a")})
			},
			want:      map[string]string{"alt": "a"},
			wantNoSub: []string{"javascript:"},
		},
		{
			name: "rule d: srcset that sanitises to empty is dropped",
			build: func() h.Node {
				return bugfixHydrateAttrEl("img", "x",
					view.DynamicAttr{Name: "srcset", Eval: bugfixHydrateAttrDyn("javascript:alert(1) 1x")},
					view.DynamicAttr{Name: "alt", Eval: bugfixHydrateAttrDyn("a")})
			},
			want:   map[string]string{"alt": "a"},
			absent: []string{"srcset"},
		},
		{
			name: "rule e: script nested in style is not rendered",
			build: func() h.Node {
				return &view.ElementNode{Tag: "div", Items: []view.Item{
					&view.ElementNode{Tag: "style", Items: []view.Item{
						view.TextNode{Content: "a{}"},
						bugfixHydrateAttrEl("script", "nested", view.TextNode{Content: "alert(1)"}),
					}},
					bugfixHydrateAttrEl("p", "x", view.DynamicAttr{Name: "title", Eval: bugfixHydrateAttrDyn("after")}),
				}}
			},
			want: map[string]string{"title": "after"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/p", func(context.Context, *router.Context) h.Node { return tc.build() })
			a := app.New(mux, app.WithBuildHash("bugfix-hydrateattr"))
			env := testkit.New(t, testkit.WithApp(a), testkit.InitialURL("/p"))

			ssr := env.RenderSSR("/p")
			hydrated, warns := testkit.RoundTripHydrateMismatch(t, a, "/p", nil)
			if len(warns) > 0 {
				t.Errorf("hydration mismatches got %v, want none", warns)
			}
			mounted := testkit.Mount(t, func(context.Context) h.Node { return tc.build() })

			for _, bad := range []string{"alert(1)</", "<script data-testid"} {
				if strings.Contains(ssr.HTML, bad) {
					t.Errorf("SSR HTML contains %q: %s", bad, ssr.HTML)
				}
			}
			views := map[string]*testkit.TestDOM{"hydrated": hydrated, "mounted": mounted}
			for label, dom := range views {
				el := dom.ByTestID("x")
				if !el.Exists() {
					t.Errorf("%s: element x missing", label)
					continue
				}
				for k, v := range tc.want {
					if got, ok := el.Attr(k); !ok || got != v {
						t.Errorf("%s: attr %s got %q (present %v), want %q", label, k, got, ok, v)
					}
				}
				for _, k := range tc.absent {
					if got, ok := el.Attr(k); ok {
						t.Errorf("%s: attr %s got %q, want absent", label, k, got)
					}
				}
				html := strings.ToLower(dom.HTML())
				for _, bad := range tc.wantNoSub {
					if strings.Contains(html, bad) {
						t.Errorf("%s: HTML contains %q: %s", label, bad, html)
					}
				}
				if dom.ByTestID("nested").Exists() {
					t.Errorf("%s: nested script rendered", label)
				}
			}
			// Hydrated and mounted DOMs must agree attribute for attribute.
			norm := func(s string) string {
				return strings.ToLower(strings.ReplaceAll(s, `data-fw="0" `, ""))
			}
			if hy, mo := norm(hydrated.HTML()), norm(mounted.HTML()); hy != mo {
				t.Errorf("hydrated HTML %s, want same as mounted %s", hy, mo)
			}
			for _, bad := range tc.wantNoSub {
				if strings.Contains(strings.ToLower(ssr.HTML), bad) {
					t.Errorf("SSR HTML contains %q", bad)
				}
			}
		})
	}
}
