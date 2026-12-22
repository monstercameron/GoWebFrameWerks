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

// TestSSRDocumentEmitsViewTransitionWithOption covers #165: with
// router.WithViewTransition the SSR document carries the top-level
// @view-transition rule, and without it the document does not.
func TestSSRDocumentEmitsViewTransitionWithOption(t *testing.T) {
	const rule = "@view-transition{navigation:auto}"
	page := func(context.Context, *router.Context) h.Node { return h.Div(h.T("home")) }

	on := router.New(router.WithViewTransition())
	on.Handle("/", page)
	if body := renderSSRDocument(t, on, "/"); !strings.Contains(body, rule) {
		t.Fatalf("SSR document with WithViewTransition lacks %q", rule)
	}

	off := router.New()
	off.Handle("/", page)
	if body := renderSSRDocument(t, off, "/"); strings.Contains(body, "@view-transition") {
		t.Fatal("SSR document without WithViewTransition carries @view-transition")
	}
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
		`<link rel="icon" href="/favicon.svg" type="image/svg+xml" data-fw-head data-fw-link>`,
		`<link rel="manifest" href="/site.webmanifest" data-fw-head data-fw-link>`,
		`<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)" data-fw-head>`,
		`<meta name="theme-color" content="#000000" media="(prefers-color-scheme: dark)" data-fw-head>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("SSR document missing %s", want)
		}
	}
}

// TestSSRDocumentPrePaintScriptBeforeStyles checks that a head.PrePaint
// directive renders one nonced script ahead of the document styles.
func TestSSRDocumentPrePaintScriptBeforeStyles(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.Div(
			head.PrePaint("data-theme",
				head.WithPrePaintStorage("theme"),
				head.WithPrePaintColorScheme("light", "dark"),
				head.WithPrePaintValues("light", "dark")),
			h.T("home"),
		)
	})
	body := renderSSRDocument(t, mux, "/")
	script := strings.Index(body, `<script nonce="testnonce">(function(list)`)
	style := strings.Index(body, `<style`)
	if script < 0 {
		t.Fatalf("SSR document lacks the nonced pre-paint script: %s", body)
	}
	if style < 0 || script > style {
		t.Fatalf("pre-paint script at %d is not before the styles at %d", script, style)
	}
	if strings.Count(body, `"a":"data-theme"`) != 1 {
		t.Fatalf("pre-paint data missing or repeated")
	}
}
