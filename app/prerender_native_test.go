//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

const testPrerenderToken = "0123456789abcdef0123456789abcdef"

func prerenderTestApp(renders *int) *App {
	mux := router.New()
	page := func(title string) router.PageFunc {
		return func(context.Context, *router.Context) h.Node {
			*renders++
			return h.Div(h.H1(h.T(title)))
		}
	}
	mux.HandleIndex(func(context.Context, *router.Context) h.Node {
		*renders++
		return h.Div(
			head.PrePaint("data-theme", head.WithPrePaintValues("dark"), head.WithPrePaintFallback("dark")),
			h.H1(h.T("Home")),
			h.RawHTML(sanitize.TrustedHTML(`<script>injected()</script>`)),
		)
	})
	mux.Handle("/es", page("Inicio"))
	mux.Handle("/items/{id}", page("Item"))
	mux.Handle("/files/{path...}", page("File"))
	mux.Handle("/account", func(ctx context.Context, _ *router.Context) h.Node {
		name, _ := Cookie(ctx, "user")
		return h.Div(h.T("Hello " + name))
	})
	mux.NotFound(func(context.Context, *router.Context) h.Node {
		return h.Div(h.H1(h.T("Lost")))
	})
	return New(mux,
		WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es"}, CookieName: "lang"}),
		WithStaticPaths(func(context.Context) ([]string, error) { return []string{"/items/1"}, nil }),
	)
}

func prerenderGet(h http.Handler, path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = "localhost"
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func exportRequest(h http.Handler, path string, headers ...string) *httptest.ResponseRecorder {
	return prerenderGet(h, path, append([]string{prerenderHeader, testPrerenderToken, "Accept-Encoding", "identity"}, headers...)...)
}

func TestPrerenderExportProtocol(t *testing.T) {
	var renders int
	a := prerenderTestApp(&renders)

	t.Run("off without the environment", func(t *testing.T) {
		w := exportRequest(a.Handler(), "/_fw/prerender")
		if strings.Contains(w.Header().Get("Content-Type"), "json") {
			t.Errorf("got the export endpoint without %s", prerenderTokenEnv)
		}
	})

	t.Setenv(prerenderTokenEnv, testPrerenderToken)
	handler := a.Handler()

	t.Run("wrong token", func(t *testing.T) {
		w := prerenderGet(handler, "/_fw/prerender", prerenderHeader, "nope")
		if strings.Contains(w.Header().Get("Content-Type"), "json") {
			t.Error("got the export endpoint with a wrong token")
		}
	})

	t.Run("routes", func(t *testing.T) {
		var info prerenderInfo
		if err := json.Unmarshal(exportRequest(handler, "/_fw/prerender").Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		var paths, notFound, skipped []string
		for _, p := range info.Pages {
			paths = append(paths, p.Path)
		}
		for _, p := range info.NotFound {
			notFound = append(notFound, p.Locale+" "+p.File)
		}
		for _, s := range info.Skipped {
			skipped = append(skipped, s.Path)
		}
		if want := []string{"/", "/account", "/es", "/items/1"}; !slices.Equal(paths, want) {
			t.Errorf("got paths %q, want %q", paths, want)
		}
		if want := []string{"en 404.html", "es es/404.html"}; !slices.Equal(notFound, want) {
			t.Errorf("got 404 pages %q, want %q", notFound, want)
		}
		if want := []string{"/files/{path...}"}; !slices.Equal(skipped, want) {
			t.Errorf("got skipped %q, want %q", skipped, want)
		}
	})

	t.Run("page has hashes and no per-request data", func(t *testing.T) {
		w := exportRequest(handler, "/", "Cookie", "lang=es", "Accept-Language", "es", "X-FW-Request-ID", "abc123")
		body := w.Body.String()
		csp := w.Header().Get("Content-Security-Policy")
		// A request ID set on the context, as telemetry does, is masked too.
		traced := httptest.NewRequest(http.MethodGet, "/", nil)
		traced.Header.Set(prerenderHeader, testPrerenderToken)
		traced = traced.WithContext(WithRequestID(traced.Context(), "ctx-request-id"))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, traced)
		if strings.Contains(rec.Body.String(), "ctx-request-id") {
			t.Error("body holds the request ID of the context")
		}
		if w.Code != http.StatusOK || !strings.Contains(body, `<html lang="en"`) {
			t.Fatalf("got %d %.200s, want the default locale", w.Code, body)
		}
		for _, bad := range []string{"fw-request-id", "abc123", "fwstatic"} {
			if strings.Contains(body, bad) {
				t.Errorf("body holds %q", bad)
			}
		}
		script, _, _ := strings.Cut(csp[strings.Index(csp, "script-src"):], ";")
		style, _, _ := strings.Cut(csp[strings.Index(csp, "style-src"):], ";")
		if strings.Contains(script, "nonce-") {
			t.Errorf("got a nonce in %q", script)
		}
		_, pre, _ := strings.Cut(body, "<script>(function")
		pre, _, _ = strings.Cut(pre, "</script>")
		if want := cspHash("(function" + pre); !strings.Contains(script, want) {
			t.Errorf("got %q, want the pre-paint hash %s", script, want)
		}
		if strings.Contains(script, cspHash("injected()")) {
			t.Errorf("got the hash of an injected script in %q", script)
		}
		_, styleTag, _ := strings.Cut(body, "<style ")
		attrs, content, _ := strings.Cut(styleTag, ">")
		content, _, _ = strings.Cut(content, "</style>")
		if !strings.Contains(style, cspHash(content)) {
			t.Errorf("got %q, want the style hash %s", style, cspHash(content))
		}
		_, nonce, _ := strings.Cut(attrs, `nonce="`)
		nonce, _, _ = strings.Cut(nonce, `"`)
		if nonce == "" || !strings.Contains(style, "'nonce-"+nonce+"'") {
			t.Errorf("got style nonce %q and %q", nonce, style)
		}
		if again := exportRequest(handler, "/").Body.String(); again != body {
			t.Error("two renders of one page differ")
		}
	})

	t.Run("request data is refused", func(t *testing.T) {
		w := exportRequest(handler, "/account", "Cookie", "user=mallory")
		if w.Header().Get(prerenderSkipHeader) == "" || w.Body.Len() != 0 {
			t.Errorf("got skip %q and body %q", w.Header().Get(prerenderSkipHeader), w.Body.String())
		}
	})

	t.Run("404 per locale", func(t *testing.T) {
		for path, lang := range map[string]string{"/": "en", "/es/": "es"} {
			w := exportRequest(handler, path+notFoundProbeA, prerenderKindHeader, "notfound")
			body := w.Body.String()
			if w.Code != http.StatusNotFound || !strings.Contains(body, `<html lang="`+lang+`"`) || !strings.Contains(body, "Lost") {
				t.Errorf("%s: got %d %.300s", path, w.Code, body)
			}
			if strings.Contains(body, "fwnotfound") || w.Header().Get(prerenderNoteHeader) != "" {
				t.Errorf("%s: the 404 page depends on the path (%q)", path, w.Header().Get(prerenderNoteHeader))
			}
		}
	})
}

func TestPrerenderNotFoundThatPrintsThePathIsAShell(t *testing.T) {
	mux := router.New()
	mux.HandleIndex(func(context.Context, *router.Context) h.Node { return h.Div() })
	mux.NotFound(func(_ context.Context, rc *router.Context) h.Node {
		return h.Div(h.T("Nothing at " + rc.Path(rx.Untracked())))
	})
	t.Setenv(prerenderTokenEnv, testPrerenderToken)
	w := exportRequest(New(mux).Handler(), "/"+notFoundProbeA, prerenderKindHeader, "notfound")
	body := w.Body.String()
	if w.Code != http.StatusNotFound || strings.Contains(body, "Nothing at") || strings.Contains(body, "fwnotfound") {
		t.Errorf("got %d %s", w.Code, body)
	}
	if w.Header().Get(prerenderNoteHeader) == "" {
		t.Error("got no note about the client-rendered shell")
	}
}

func testExport(build string) (fstest.MapFS, string) {
	page := []byte("<!DOCTYPE html><p>prerendered</p>")
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(page)
	_ = zw.Close()
	sum := sha256.Sum256(page)
	m := prerenderManifest{
		Schema: prerenderSchema, Build: build, Assets: []string{},
		Pages: map[string]prerenderedEntry{
			"/":    {File: "index.html", Status: 200, Locale: "en", Headers: map[string]string{"Content-Security-Policy": "default-src 'self'"}},
			"/es":  {File: "index.html", Status: 200, Locale: "es", Headers: map[string]string{}},
			"/old": {Status: 302, Locale: "en", Headers: map[string]string{"Location": "/"}},
		},
		Files: map[string]string{"index.html": hex.EncodeToString(sum[:])},
	}
	raw, _ := json.Marshal(m)
	return fstest.MapFS{
		"fw-prerender.json": {Data: raw},
		"index.html":        {Data: page},
		"index.html.gz":     {Data: gz.Bytes()},
		"index.html.br":     {Data: []byte("brotli-bytes")},
	}, string(page)
}

func TestWithPrerendered(t *testing.T) {
	var renders int
	a := prerenderTestApp(&renders)
	fsys, page := testExport(a.BuildHash())
	handler := a.Handler(WithPrerendered(fsys))

	w := prerenderGet(handler, "/")
	if w.Code != 200 || w.Body.String() != page || renders != 0 {
		t.Fatalf("got %d %q after %d renders", w.Code, w.Body.String(), renders)
	}
	if got := w.Header().Get("Content-Security-Policy"); got != "default-src 'self'" {
		t.Errorf("got CSP %q, want the exported one", got)
	}
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("got headers %v", w.Header())
	}

	for _, enc := range []string{"br", "gzip"} {
		w := prerenderGet(handler, "/", "Accept-Encoding", enc)
		if w.Header().Get("Content-Encoding") != enc || w.Header().Get("ETag") == etag {
			t.Errorf("%s: got %q etag %q", enc, w.Header().Get("Content-Encoding"), w.Header().Get("ETag"))
		}
		if enc == "gzip" {
			zr, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := io.ReadAll(zr); string(got) != page {
				t.Errorf("gzip: got %q", got)
			}
		}
		if got := prerenderGet(handler, "/", "Accept-Encoding", enc, "If-None-Match", w.Header().Get("ETag")); got.Code != 304 || got.Body.Len() != 0 {
			t.Errorf("%s: got %d with %d bytes, want 304", enc, got.Code, got.Body.Len())
		}
	}

	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/", nil))
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != etag || head.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD: got %d, %d bytes, %v", head.Code, head.Body.Len(), head.Header())
	}

	if w := prerenderGet(handler, "/es/"); w.Body.String() != page {
		t.Errorf("trailing slash: got %q", w.Body.String())
	}
	if w := prerenderGet(handler, "/old"); w.Code != 302 || w.Header().Get("Location") != "/" {
		t.Errorf("redirect: got %d %v", w.Code, w.Header())
	}
	if renders != 0 {
		t.Fatalf("got %d live renders, want none yet", renders)
	}

	live := []struct {
		name, path string
		headers    []string
	}{
		{"not exported", "/items/2", nil},
		{"query string", "/?q=1", nil},
		{"another negotiated locale", "/", []string{"Cookie", "lang=es"}},
	}
	for _, tc := range live {
		before := renders
		if w := prerenderGet(handler, tc.path, tc.headers...); w.Code != 200 || renders == before {
			t.Errorf("%s: got %d without a live render", tc.name, w.Code)
		}
	}
}

func TestWithPrerenderedIgnoresStaleOrMissingExport(t *testing.T) {
	stale, _ := testExport("another-build")
	for name, fsys := range map[string]fstest.MapFS{"stale": stale, "empty": {}} {
		var renders int
		var logs bytes.Buffer
		handler := prerenderTestApp(&renders).Handler(WithPrerendered(fsys), WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
		w := prerenderGet(handler, "/")
		if renders != 1 || !strings.Contains(w.Body.String(), "Home") {
			t.Errorf("%s: got %d renders and %.100s", name, renders, w.Body.String())
		}
		if !strings.Contains(logs.String(), "export ignored") {
			t.Errorf("%s: got log %q", name, logs.String())
		}
	}
}
