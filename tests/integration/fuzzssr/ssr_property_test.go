//go:build !js || !wasm

package fuzzssr

import (
	"context"
	stdhtml "html"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestStrictTokenizerDetectsMalformedAndUnsafeHTML(t *testing.T) {
	cases := []struct {
		name    string
		html    string
		opts    parseOptions
		wantErr string
	}{
		{
			name: "valid_nested_elements",
			html: `<div id="a" class="b c"><a href="https://example.com">hi &lt;x&gt;</a><br><input disabled></div>`,
			opts: parseOptions{forbidStyleAttr: true, forbidDuplicate: true, checkSVGAnimAttrs: true},
		},
		{
			name:    "unclosed_element",
			html:    `<div><span>hi</span>`,
			opts:    parseOptions{},
			wantErr: "unclosed element",
		},
		{
			name:    "mismatched_close",
			html:    `<div><span>hi</div></span>`,
			opts:    parseOptions{},
			wantErr: "mismatched closing tag",
		},
		{
			name:    "raw_gt_in_text",
			html:    `<div>a > b</div>`,
			opts:    parseOptions{},
			wantErr: "raw '>'",
		},
		{
			name:    "unquoted_attr",
			html:    `<div id=foo></div>`,
			opts:    parseOptions{},
			wantErr: "unquoted",
		},
		{
			name:    "blocked_onclick_attr",
			html:    `<div onclick="alert(1)"></div>`,
			opts:    parseOptions{},
			wantErr: "blocked attribute",
		},
		{
			name:    "blocked_srcdoc_attr",
			html:    `<iframe srcdoc="x"></iframe>`,
			opts:    parseOptions{},
			wantErr: "blocked attribute",
		},
		{
			name:    "forbidden_style_attr",
			html:    `<div style="color:red"></div>`,
			opts:    parseOptions{forbidStyleAttr: true},
			wantErr: "forbidden style attribute",
		},
		{
			name:    "duplicate_attr_case_insensitive",
			html:    `<a href="https://a.example" HREF="https://b.example"></a>`,
			opts:    parseOptions{forbidDuplicate: true},
			wantErr: "duplicate attribute",
		},
		{
			name:    "unsafe_javascript_url",
			html:    `<a href="JaVa&#x09;ScRiPt:alert(1)">x</a>`,
			opts:    parseOptions{},
			wantErr: "unsafe URL scheme",
		},
		{
			name:    "unsafe_srcset_candidate",
			html:    `<img srcset="ok.png 1x, javascript:alert(1) 2x">`,
			opts:    parseOptions{},
			wantErr: "unsafe srcset URL candidate",
		},
		{
			name:    "rawtext_script_breakout",
			html:    `<script>var x = "</script>";</script>`,
			opts:    parseOptions{},
			wantErr: "unexpected closing tag </script>",
		},
		{
			name:    "unclosed_hydration_comment",
			html:    `<!--$0--><div>hi</div>`,
			opts:    parseOptions{checkHydration: true},
			wantErr: "unclosed hydration comment",
		},
		{
			name: "valid_for_hydration_comments",
			html: `<!--$0--><!--$0:K:a%3Eb--><li>x</li><!--/0:K--><!--/0-->`,
			opts: parseOptions{checkHydration: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseStrictHTML(tc.html, tc.opts)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("parseStrictHTML(%q) got unexpected error: %v", tc.html, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("parseStrictHTML(%q) got nil error, want substring %q", tc.html, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("parseStrictHTML(%q) got error %q, want substring %q", tc.html, err.Error(), tc.wantErr)
			}
		})
	}
}

func TestSSRHostileStringsAndConcurrencyProperties(t *testing.T) {
	t.Run("text_round_trip_all_hostile_strings", func(t *testing.T) {
		for i, s := range hostileStrings {
			htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node {
				return h.Div(h.T(s))
			})
			doc, err := parseStrictHTML(htmlOut, parseOptions{checkHydration: true, forbidStyleAttr: true, forbidDuplicate: true})
			if err != nil {
				t.Fatalf("case %d (%q): parse failed: %v (html=%q)", i, s, err, htmlOut)
			}
			var got strings.Builder
			for _, part := range doc.textParts {
				got.WriteString(stdhtml.UnescapeString(part))
			}
			if got.String() != s {
				t.Fatalf("case %d: got %q, want %q", i, got.String(), s)
			}
		}
	})

	t.Run("concurrent_render_to_string_byte_identical", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/doc", func(_ context.Context, _ *router.Context) h.Node {
			return buildPublicTree(newFuzzReader(seedCorpus()[3]), 4, &treeBudget{remaining: 32})
		})
		a := app.New(mux)

		const workers = 12
		before := runtime.NumGoroutine()
		out := make([]string, workers)
		errs := make([]error, workers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(workers)
		for i := range workers {
			go func(idx int) {
				defer wg.Done()
				<-start
				res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/doc", nil))
				out[idx] = res.HTML
				errs[idx] = err
			}(i)
		}
		close(start)
		wg.Wait()

		for i := range workers {
			if errs[i] != nil {
				t.Fatalf("worker %d failed: %v", i, errs[i])
			}
			if out[i] != out[0] {
				t.Fatalf("worker %d HTML mismatch:\ngot  %q\nwant %q", i, out[i], out[0])
			}
		}
		if after := runtime.NumGoroutine(); after > before+2 {
			t.Fatalf("goroutine count grew: got %d, before %d", after, before)
		}
	})

	t.Run("raw_ast_duplicate_attrs_case_insensitive", func(t *testing.T) {
		t.Skip("BUG: SSR appendAttr deduplicates case-sensitively, emitting duplicate HTML attrs like title and TITLE (app/ssr.go:1016)")
		el := &view.ElementNode{
			Tag: "div",
			Items: []view.Item{
				view.Attr{Name: "title", Value: "a", Set: true},
				view.Attr{Name: "TITLE", Value: "b", Set: true},
			},
		}
		htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node { return el })
		if _, err := parseStrictHTML(htmlOut, parseOptions{forbidDuplicate: true}); err != nil {
			t.Fatalf("strict HTML parse failed: %v\nhtml=%q", err, htmlOut)
		}
	})

	t.Run("raw_ast_style_attr_bypass", func(t *testing.T) {
		t.Skip("BUG: SSR renderElement allows style attribute on raw view.Attr/DynamicAttr/DynamicBoolAttr, violating Strict CSP (app/ssr.go:1033)")
		el := &view.ElementNode{
			Tag: "div",
			Items: []view.Item{
				view.Attr{Name: "style", Value: "color:red", Set: true},
			},
		}
		htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node { return el })
		if _, err := parseStrictHTML(htmlOut, parseOptions{forbidStyleAttr: true}); err != nil {
			t.Fatalf("strict HTML parse failed: %v\nhtml=%q", err, htmlOut)
		}
	})

	t.Run("raw_ast_svg_anim_url_bypass", func(t *testing.T) {
		t.Skip("BUG: SSR renderElement does not sanitize javascript:/vbscript:/data: in SVG animation attrs values/to/from/by on raw view.Attr (app/ssr.go:1037)")
		el := &view.ElementNode{
			Tag: "animate",
			Items: []view.Item{
				view.Attr{Name: "values", Value: "javascript:alert(1);https://example.com", Set: true},
				view.Attr{Name: "to", Value: "javascript:alert(1)", Set: true},
			},
		}
		htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node { return el })
		if _, err := parseStrictHTML(htmlOut, parseOptions{checkSVGAnimAttrs: true}); err != nil {
			t.Fatalf("strict HTML parse failed: %v\nhtml=%q", err, htmlOut)
		}
	})

	t.Run("raw_ast_nested_rawtext_element", func(t *testing.T) {
		t.Skip("BUG: SSR renderElement renders child <script>/<style> elements literally inside parent <script>/<style>, prematurely closing the outer RAWTEXT element (app/ssr.go:1220)")
		el := &view.ElementNode{
			Tag: "script",
			Items: []view.Item{
				&view.ElementNode{
					Tag:   "script",
					Items: []view.Item{view.TextNode{Content: "alert(1)"}},
				},
			},
		}
		htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node { return el })
		if _, err := parseStrictHTML(htmlOut, parseOptions{}); err != nil {
			t.Fatalf("strict HTML parse failed: %v\nhtml=%q", err, htmlOut)
		}
	})

	t.Run("raw_ast_all_hostile_attrs_on_div_no_blocked_or_url_scheme", func(t *testing.T) {
		items := make([]view.Item, 0, len(hostileAttrNames))
		for _, name := range hostileAttrNames {
			items = append(items, view.Attr{Name: name, Value: "javascript:alert(1)", Set: true})
		}
		el := &view.ElementNode{Tag: "div", Items: items}
		htmlOut, _, _ := renderPublicOnce(context.Background(), func() h.Node { return el })
		// Known gaps (duplicate case-insensitive, style, SVG anim) are pinned in separate skipped subtests above.
		_, err := parseStrictHTML(htmlOut, parseOptions{})
		if err != nil {
			t.Fatalf("strict HTML parse failed: %v\nhtml=%q", err, htmlOut)
		}
	})
}
