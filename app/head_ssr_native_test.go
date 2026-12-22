//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// renderSSRDocument serves path through an app built on mux and returns the body.
func renderSSRDocument(t *testing.T, mux *router.Mux, path string) string {
	t.Helper()
	hnd := New(mux).Handler(WithSSRMode(SSRBuffered), WithCSPNonce(func(*http.Request) string { return "testnonce" }))
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

// TestSSRDocumentEmitsLinkAndMetaMedia covers #159 on the server: link and
// media-qualified meta directives render into the document head.
func TestSSRDocumentEmitsLinkAndMetaMedia(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			head.Link("icon", "/favicon.svg", head.WithLinkType("image/svg+xml")),
			head.Link("manifest", "/site.webmanifest"),
			head.MetaMedia("theme-color", "#ffffff", "(prefers-color-scheme: light)"),
			head.MetaMedia("theme-color", "#000000", "(prefers-color-scheme: dark)"),
			h.T("home"),
		)
	})
	body := renderSSRDocument(t, mux, "/")
	for _, want := range []string{
		`<link rel="icon" href="/favicon.svg" type="image/svg+xml" data-fw-head>`,
		`<link rel="manifest" href="/site.webmanifest" data-fw-head>`,
		`<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)" data-fw-head>`,
		`<meta name="theme-color" content="#000000" media="(prefers-color-scheme: dark)" data-fw-head>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("SSR document missing %s", want)
		}
	}
}
