//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Package-level styles, so the test controls exactly which ones a page renders.
var (
	usedStyle       = css.Style(css.Color("#060606"))
	hiddenBranchCSS = css.Style(css.Color("#070707"))
	unreferencedCSS = css.Style(css.Color("#080808"))
)

// TestSSRInlinesOnlyRenderedComponentCSS proves that the inline sheet carries
// the component rules the page renders and no others: a rule in a branch that
// is not taken, and a style no node references, are left out.
func TestSSRInlinesOnlyRenderedComponentCSS(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			h.P(usedStyle, h.T("shown")),
			h.If(rx.Getter[bool](func(*rx.Track) bool { return false }), func(context.Context) h.Node {
				return h.P(hiddenBranchCSS, h.T("hidden"))
			}),
		)
	})
	a := New(mux)
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	if !strings.Contains(res.CSS, "#060606") {
		t.Fatalf("rendered component rule missing from inline CSS:\n%s", res.CSS)
	}
	for _, unused := range []string{"#070707", "#080808"} {
		if strings.Contains(res.CSS, unused) {
			t.Fatalf("unrendered rule %s reached the page:\n%s", unused, res.CSS)
		}
	}
}
