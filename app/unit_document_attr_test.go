//go:build !js || !wasm

package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestDocumentAttrsRenderInDefaultDocument checks that attributes bound to the
// html and body elements reach the SSR document with precedence applied, that
// lang and dir keep their i18n values, and that an empty binding is omitted.
func TestDocumentAttrsRenderInDefaultDocument(t *testing.T) {
	cases := []struct {
		name       string
		page       func() h.Node
		want       []string
		wantAbsent []string
	}{
		{
			name: "html and body attributes render",
			page: func() h.Node {
				return h.Div(
					h.HTMLAttr("data-theme", "dark"),
					h.BodyAttr("data-shell", "app"),
					h.T("page"),
				)
			},
			want: []string{`<html`, `data-theme="dark"`, `data-shell="app"`},
		},
		{
			name: "later binding wins",
			page: func() h.Node {
				return h.Div(
					h.HTMLAttr("data-theme", "light"),
					h.BindHTMLAttr("data-theme", func(*rx.Track) string { return "contrast" }),
				)
			},
			want:       []string{`data-theme="contrast"`},
			wantAbsent: []string{`data-theme="light"`},
		},
		{
			name: "empty binding is omitted",
			page: func() h.Node {
				return h.Div(h.BindBodyAttr("data-shell", func(*rx.Track) string { return "" }))
			},
			wantAbsent: []string{"data-shell"},
		},
		{
			name: "lang and dir are not overridden",
			page: func() h.Node {
				return h.Div(h.HTMLAttr("lang", "fr"), h.HTMLAttr("dir", "rtl"))
			},
			want:       []string{`<html lang="en" dir="ltr"`},
			wantAbsent: []string{`lang="fr"`, `dir="rtl"`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node { return tc.page() })
			a := New(mux)
			res, err := a.RenderToString(context.Background(), httptest.NewRequest("GET", "/", nil))
			if err != nil {
				t.Fatalf("RenderToString: %v", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(res.HTML, w) {
					t.Errorf("got %q, want it to contain %q", res.HTML, w)
				}
			}
			for _, w := range tc.wantAbsent {
				if strings.Contains(res.HTML, w) {
					t.Errorf("got %q, want it to omit %q", res.HTML, w)
				}
			}
		})
	}
}

// documentSlotsComparable fails to compile if DocumentSlots gains a slice, map
// or func field, which would break its comparability (an apidiff BREAKING change).
var documentSlotsComparable = func(a, b DocumentSlots) bool { return a == b }

// TestDocumentSlotsPreRenderedAttrs checks that the exported attribute fields
// carry escaped attribute text with a leading space, and that the values a
// DocumentFunc receives match what DefaultDocument renders.
func TestDocumentSlotsPreRenderedAttrs(t *testing.T) {
	var got DocumentSlots
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(h.HTMLAttr("data-theme", `d"<k`), h.BodyAttr("data-shell", "app"))
	})
	a := New(mux, WithDocument(func(ctx context.Context, s DocumentSlots) h.Node {
		got = s
		return DefaultDocument(ctx, s)
	}))
	if _, err := a.RenderToString(context.Background(), httptest.NewRequest("GET", "/", nil)); err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	if want := ` data-theme="d&#34;&lt;k"`; got.HTMLAttrs != want {
		t.Fatalf("HTMLAttrs got %q, want %q", got.HTMLAttrs, want)
	}
	if want := ` data-shell="app"`; got.BodyAttrs != want {
		t.Fatalf("BodyAttrs got %q, want %q", got.BodyAttrs, want)
	}
}
