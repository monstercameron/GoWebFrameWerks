//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

var externalSheetHref = regexp.MustCompile(`<link rel="stylesheet" href="(/_fw/assets/app\.[0-9a-f]{16}\.css)" data-fw-css-ext="">`)

func externalTestApp(t *testing.T, opts ...Option) *App {
	t.Helper()
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node {
		return h.P(h.T("hello"))
	})
	all := append([]Option{
		WithDocument(DefaultDocument),
		WithGlobalCSS(
			css.RootVars(css.VarDecl{Name: "--accent", Value: "#111"}),
			css.Global(css.LayerBaseState, "nav a", css.Color("red")),
		),
	}, opts...)
	return New(mux, all...)
}

func TestExternalCSSDefaultStaysInline(t *testing.T) {
	a := externalTestApp(t)
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	if strings.Contains(res.HTML, "data-fw-css-ext") {
		t.Fatalf("default output links an external sheet:\n%s", res.HTML)
	}
	if !strings.Contains(res.CSS, "--accent:#111") {
		t.Fatalf("default output lost the global rules from the inline sheet:\n%s", res.CSS)
	}
}

func TestExternalCSSMovesGlobalsOutOfInlineStyle(t *testing.T) {
	a := externalTestApp(t, WithExternalCSS())
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	m := externalSheetHref.FindStringSubmatch(res.HTML)
	if m == nil {
		t.Fatalf("HTML has no render-blocking link to the external sheet:\n%s", res.HTML)
	}
	if strings.Contains(res.CSS, "--accent") || strings.Contains(res.CSS, "nav a") {
		t.Fatalf("global rules were sent inline as well as in the sheet:\n%s", res.CSS)
	}
	if !strings.HasPrefix(res.CSS, css.LayerPrelude) {
		t.Fatalf("inline sheet must keep the layer prelude, got %q", res.CSS)
	}
	if link, style := strings.Index(res.HTML, m[0]), strings.Index(res.HTML, "<style"); link < 0 || style < 0 || link > style {
		t.Fatalf("link at %d must precede the inline <style> at %d", link, style)
	}

	req := httptest.NewRequest(http.MethodGet, m[1], nil)
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d", m[1], rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want immutable", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/css") {
		t.Fatalf("Content-Type = %q, want text/css", got)
	}
	body := rec.Body.String()
	for _, want := range []string{css.LayerPrelude, "--accent:#111", "nav a{color:red}"} {
		if !strings.Contains(body, want) {
			t.Fatalf("sheet is missing %q:\n%s", want, body)
		}
	}
}

func TestExternalCSSServesGzipPrecompressed(t *testing.T) {
	a := externalTestApp(t, WithExternalCSS())
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	href := externalSheetHref.FindStringSubmatch(res.HTML)[1]

	req := httptest.NewRequest(http.MethodGet, href, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	if !strings.Contains(string(plain), "--accent:#111") {
		t.Fatalf("gzip body does not decode to the sheet: %q", plain)
	}

	// A revalidation with the ETag must answer 304 without a body.
	etag := rec.Header().Get("ETag")
	req2 := httptest.NewRequest(http.MethodGet, href, nil)
	req2.Header.Set("Accept-Encoding", "gzip")
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", rec2.Code)
	}
}

func TestExternalCSSUnknownNameFallsThrough(t *testing.T) {
	a := externalTestApp(t, WithExternalCSS())
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.0000000000000000.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown sheet status = %d, want 404", rec.Code)
	}
}

func TestExternalCSSThreshold(t *testing.T) {
	tests := []struct {
		name     string
		opt      Option
		external bool
	}{
		{name: "above threshold moves out", opt: WithExternalCSSAbove(1), external: true},
		{name: "below threshold stays inline", opt: WithExternalCSSAbove(1 << 20), external: false},
		{name: "zero threshold is always external", opt: WithExternalCSSAbove(0), external: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := externalTestApp(t, tc.opt)
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
			if err != nil {
				t.Fatalf("RenderToString: %v", err)
			}
			if got := strings.Contains(res.HTML, "data-fw-css-ext"); got != tc.external {
				t.Fatalf("external link = %v, want %v", got, tc.external)
			}
			if got := strings.Contains(res.CSS, "--accent"); got == tc.external {
				t.Fatalf("inline globals present = %v with external = %v", got, tc.external)
			}
		})
	}
}

func TestExternalCSSNameChangesWithRules(t *testing.T) {
	a1 := externalTestApp(t, WithExternalCSS())
	a2 := New(router.New(), WithExternalCSS(), WithGlobalCSS(css.RootVars(css.VarDecl{Name: "--accent", Value: "#222"})))
	n1 := externalNameOf(t, a1)
	n2 := externalNameOf(t, a2)
	if n1 == n2 {
		t.Fatalf("different rules share sheet name %q", n1)
	}
	if n1 != externalNameOf(t, externalTestApp(t, WithExternalCSS())) {
		t.Fatalf("same rules gave different sheet names")
	}
}

func externalNameOf(t *testing.T, a *App) string {
	t.Helper()
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	m := externalSheetHref.FindStringSubmatch(res.HTML)
	if m == nil {
		t.Fatalf("no external link in:\n%s", res.HTML)
	}
	return m[1]
}

func TestExternalCSSStreamingHeadLinksSheet(t *testing.T) {
	a := externalTestApp(t, WithExternalCSS())
	rec := httptest.NewRecorder()
	if err := a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatalf("RenderToStream: %v", err)
	}
	out := rec.Body.String()
	head := out
	if i := strings.Index(out, "</head>"); i >= 0 {
		head = out[:i]
	}
	if !externalSheetHref.MatchString(head) {
		t.Fatalf("streamed head has no render-blocking link:\n%s", head)
	}
	if strings.Contains(head, "--accent") {
		t.Fatalf("streamed head still inlines the globals:\n%s", head)
	}
}

// TestExternalCSSThroughRouteCache checks that a page served from the route
// cache still links the external sheet, and that the sheet itself is served
// through the same cache middleware.
func TestExternalCSSThroughRouteCache(t *testing.T) {
	app := externalTestApp(t, WithExternalCSS())
	cache := NewRouteCache(RouteCacheConfig{DefaultTTL: time.Minute})
	handler := cache.Middleware(app.Handler())

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/", nil))
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := second.Header().Get("X-FW-Cache"); got != "HIT" {
		t.Fatalf("second page X-FW-Cache = %q, want HIT", got)
	}
	// A cached page may differ from the rendered one only in its per-request
	// parts: the request id and the CSP nonce. The nonce must match the CSP header
	// the cached response sends, so the inline style still passes the policy.
	per := regexp.MustCompile(`fw-request-id" content="[^"]*"|nonce="[^"]*"`)
	if got, want := per.ReplaceAllString(second.Body.String(), ""), per.ReplaceAllString(first.Body.String(), ""); got != want {
		t.Fatalf("cached page differs beyond request id and nonce:\n got %q\nwant %q", got, want)
	}
	nonce := regexp.MustCompile(`nonce="([^"]*)"`).FindStringSubmatch(second.Body.String())
	if nonce == nil || !strings.Contains(second.Header().Get("Content-Security-Policy"), "'nonce-"+nonce[1]+"'") {
		t.Fatalf("cached inline style nonce %v does not match the CSP header %q", nonce, second.Header().Get("Content-Security-Policy"))
	}
	href := externalSheetHref.FindStringSubmatch(second.Body.String())
	if href == nil {
		t.Fatalf("cached page has no link to the external sheet:\n%s", second.Body.String())
	}

	sheet := httptest.NewRecorder()
	handler.ServeHTTP(sheet, httptest.NewRequest(http.MethodGet, href[1], nil))
	if sheet.Code != http.StatusOK || !strings.Contains(sheet.Body.String(), "--accent:#111") {
		t.Fatalf("sheet through the cache: status %d, body %q", sheet.Code, sheet.Body.String())
	}
}
