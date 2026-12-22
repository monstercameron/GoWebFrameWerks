//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// newRequestReadApp renders the request data a component can read during SSR:
// the theme cookie through app.Cookie and storage.Cookie, and Accept-Language
// through app.Header. /static reads nothing and is cacheable.
func newRequestReadApp() *App {
	mux := router.New()
	mux.Handle("/read", func(ctx context.Context, _ *router.Context) h.Node {
		theme, themeOK := Cookie(ctx, "theme")
		stored, storedErr := storage.Cookie(ctx, "theme")
		lang, langOK := Header(ctx, "Accept-Language")
		return h.Div(
			h.Span(h.T("theme="+describe(theme, themeOK))),
			h.Span(h.T(" stored="+describeErr(stored, storedErr))),
			h.Span(h.T(" lang="+describe(lang, langOK))),
		)
	})
	mux.Handle("/static", func(context.Context, *router.Context) h.Node {
		return h.P(h.T("static"))
	})
	return New(mux, WithBuildHash("request-read"))
}

func describe(v string, ok bool) string {
	if !ok {
		return "none"
	}
	return v
}

func describeErr(v string, err error) string {
	if err != nil {
		return "none"
	}
	return v
}

func TestSSRCookieAndHeaderAreReadableDuringRender(t *testing.T) {
	a := newRequestReadApp()
	req := httptest.NewRequest(http.MethodGet, "/read", nil)
	req.Header.Set("Accept-Language", "fr")
	req.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})

	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	for _, want := range []string{"theme=dark", "stored=dark", "lang=fr"} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("buffered render missing %q in %s", want, res.HTML)
		}
	}

	rec := httptest.NewRecorder()
	if err := a.RenderToStream(context.Background(), rec, req); err != nil {
		t.Fatalf("RenderToStream error: %v", err)
	}
	for _, want := range []string{"theme=dark", "stored=dark", "lang=fr"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("streamed render missing %q", want)
		}
	}
}

func TestSSRRequestDataAbsentOutsideRequest(t *testing.T) {
	ctx := context.Background()
	if _, ok := Cookie(ctx, "theme"); ok {
		t.Fatal("Cookie outside a render reported a value")
	}
	if _, ok := Header(ctx, "Accept-Language"); ok {
		t.Fatal("Header outside a render reported a value")
	}
	if _, ok := Cookie(ctx, ""); ok {
		t.Fatal("empty cookie name reported a value")
	}
}

func TestSSRRouteCacheDoesNotShareRequestDependentRender(t *testing.T) {
	a := newRequestReadApp()
	cache := NewRouteCache(RouteCacheConfig{DefaultTTL: time.Minute})
	handler := cache.Middleware(a.Handler())

	serve := func(path, lang string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if lang != "" {
			req.Header.Set("Accept-Language", lang)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Two anonymous visitors share the default cache key, so the first one's
	// Accept-Language must not be stored for the second.
	first := serve("/read", "fr", nil)
	if !strings.Contains(first.Body.String(), "lang=fr") {
		t.Fatalf("first visitor missing lang=fr: %s", first.Body.String())
	}
	second := serve("/read", "en", nil)
	if !strings.Contains(second.Body.String(), "lang=en") {
		t.Fatalf("second visitor got another visitor's page: %s", second.Body.String())
	}
	if got := second.Header().Get(headerFWCache); got == "HIT" {
		t.Fatalf("request-dependent render was served from cache")
	}

	// A render that reads nothing is still cached.
	serve("/static", "", nil)
	if got := serve("/static", "", nil).Header().Get(headerFWCache); got != "HIT" {
		t.Fatalf("static render X-FW-Cache got %q, want HIT", got)
	}
}
