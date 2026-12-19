//go:build js && wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// The tests below pin the release-line security fixes against the performance
// paths added to the client fast mount (static-subtree cache, inlined sole-For
// rows, short-tag shortcuts, data-* attribute branch).

type fastMergeCase struct {
	name  string
	tag   string
	items []view.Item
	attr  string
	// want is the expected attribute value; found says whether it must render.
	want  string
	found bool
}

func fastMergeCases() []fastMergeCase {
	const unsafeSrcset = "javascript:alert(1) 1x, https://example.com/ok.png 2x"
	return []fastMergeCase{
		{
			name:  "javascript_href_sanitized",
			tag:   "a",
			items: []view.Item{view.Attr{Name: "href", Value: "javascript:alert(1)", Set: true}},
			attr:  "href",
			want:  func() string { v, _ := sanitize.URL("javascript:alert(1)"); return v }(),
			found: true,
		},
		{
			name:  "onclick_blocked",
			tag:   "div",
			items: []view.Item{view.Attr{Name: "onclick", Value: "alert(1)", Set: true}},
			attr:  "onclick",
		},
		{
			name:  "srcdoc_blocked",
			tag:   "div",
			items: []view.Item{view.Attr{Name: "srcdoc", Value: "<script>1</script>", Set: true}},
			attr:  "srcdoc",
		},
		{
			name:  "unsafe_srcset_sanitized",
			tag:   "img",
			items: []view.Item{view.Attr{Name: "srcset", Value: unsafeSrcset, Set: true}},
			attr:  "srcset",
			want:  sanitize.Srcset(unsafeSrcset),
			found: sanitize.Srcset(unsafeSrcset) != "",
		},
		{
			name:  "raw_style_dropped",
			tag:   "div",
			items: []view.Item{view.Attr{Name: "style", Value: "background:url(javascript:1)", Set: true}},
			attr:  "style",
		},
		{
			name:  "svg_animate_to_unsafe",
			tag:   "animate",
			items: []view.Item{view.Attr{Name: "to", Value: "javascript:alert(1)", Set: true}},
			attr:  "to",
			want:  sanitizeFastSVGAnimValue("to", "javascript:alert(1)"),
			found: true,
		},
		{
			name:  "svg_animate_values_unsafe",
			tag:   "animate",
			items: []view.Item{view.Attr{Name: "values", Value: "0;javascript:alert(1)", Set: true}},
			attr:  "values",
			want:  sanitizeFastSVGAnimValue("values", "0;javascript:alert(1)"),
			found: true,
		},
		{
			name: "duplicate_data_attr_last_wins",
			tag:  "div",
			items: []view.Item{
				view.Attr{Name: "data-x", Value: "first", Set: true},
				view.Attr{Name: "DATA-X", Value: "last", Set: true},
			},
			attr:  "data-x",
			want:  "last",
			found: true,
		},
	}
}

// TestFastMergeAttrSecurityOnFastPaths mounts each case as a lone element and
// as rows of an inlined sole-For (with and without SafeTag, which gates the
// static-subtree cache) through the template and bridge fast paths.
func TestFastMergeAttrSecurityOnFastPaths(t *testing.T) {
	const rows = 3
	for _, tc := range fastMergeCases() {
		for _, bridge := range []bool{false, true} {
			for _, shape := range []string{"single", "for_rows", "for_rows_safetag"} {
				name := tc.name + "/" + shape
				if bridge {
					name += "/bridge"
				}
				t.Run(name, func(t *testing.T) {
					m, rt := bugfixAppDOMSetup(t, bridge)
					mk := func() *view.ElementNode {
						return &view.ElementNode{Tag: tc.tag, SafeTag: shape == "for_rows_safetag", Items: tc.items}
					}
					var node view.Node
					want := 1
					if shape == "single" {
						node = mk()
					} else {
						want = rows
						node = &view.ElementNode{Tag: "section", Items: []view.Item{&view.ForNode{
							Rows: func(view.TrackToken) []view.ForRow {
								out := make([]view.ForRow, rows)
								for i := range out {
									out[i] = view.ForRow{
										Key:    string(rune('a' + i)),
										Render: func(context.Context) view.Node { return mk() },
									}
								}
								return out
							},
						}}}
					}
					bugfixAppDOMMount(t, m, rt, node)
					html := strings.Join(m.mountedHTML, "")
					if !strings.Contains(html, "<"+tc.tag) {
						t.Fatalf("html %q does not contain the mounted <%s> element", html, tc.tag)
					}
					low := strings.ToLower(html)
					if strings.Count(low, "<"+tc.tag) != want {
						t.Fatalf("html %q has %d <%s> elements, want %d", html, strings.Count(low, "<"+tc.tag), tc.tag, want)
					}
					got, n := bugfixAttrParity2Extract(html, tc.attr)
					if !tc.found {
						if n != 0 {
							t.Fatalf("attribute %s rendered %d times in %q, want dropped", tc.attr, n, html)
						}
						return
					}
					if n != want || got != tc.want {
						t.Fatalf("attribute %s = %q (count %d), want %q (count %d); html %q", tc.attr, got, n, tc.want, want, html)
					}
				})
			}
		}
	}
}

// TestFastMergeTextChildEscaped checks a text child that tries to close the
// script and inject an element stays inert text through the fast HTML path,
// including cached static rows.
func TestFastMergeTextChildEscaped(t *testing.T) {
	const payload = "</script><img src=x onerror=alert(1)>"
	for _, shape := range []string{"single", "for_rows_safetag"} {
		t.Run(shape, func(t *testing.T) {
			m, rt := bugfixAppDOMSetup(t, false)
			mk := func() *view.ElementNode {
				return &view.ElementNode{Tag: "p", SafeTag: true, Items: []view.Item{view.TextNode{Content: payload}}}
			}
			var node view.Node = mk()
			if shape != "single" {
				node = &view.ElementNode{Tag: "div", Items: []view.Item{&view.ForNode{
					Rows: func(view.TrackToken) []view.ForRow {
						return []view.ForRow{
							{Key: "a", Render: func(context.Context) view.Node { return mk() }},
							{Key: "b", Render: func(context.Context) view.Node { return mk() }},
						}
					},
				}}}
			}
			bugfixAppDOMMount(t, m, rt, node)
			html := strings.ToLower(strings.Join(m.mountedHTML, ""))
			if strings.Contains(html, "</script>") || strings.Contains(html, "<img") {
				t.Fatalf("payload was serialized as markup: %q", html)
			}
			if !strings.Contains(html, "&lt;/script&gt;") {
				t.Fatalf("html %q does not contain the escaped payload", html)
			}
		})
	}
}

// TestFastMergeShortRawTextTagStaysOut guards the three-letter raw-text tag
// xmp against the short-tag shortcuts of the fast serializer.
func TestFastMergeShortRawTextTagStaysOut(t *testing.T) {
	if !isSpecialHTMLTagLower("xmp") || !isSpecialHTMLTag("XMP") {
		t.Fatalf("xmp must be a special raw-text tag")
	}
	m, rt := bugfixAppDOMSetup(t, false)
	node := &view.ElementNode{Tag: "div", SafeTag: true, Items: []view.Item{
		&view.ElementNode{Tag: "b", SafeTag: true, Items: []view.Item{view.TextNode{Content: "x"}}},
		&view.ElementNode{Tag: "xmp", SafeTag: true, Items: []view.Item{
			&view.ElementNode{Tag: "span", SafeTag: true},
		}},
	}}
	bugfixAppDOMMount(t, m, rt, node)
	html := strings.ToLower(strings.Join(m.mountedHTML, ""))
	if strings.Contains(html, "<xmp") {
		t.Fatalf("xmp was serialized into innerHTML: %q", html)
	}
}
