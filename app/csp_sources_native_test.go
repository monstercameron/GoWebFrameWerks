//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

const cspDefaultNoNonce = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

func cspTestHandler(t *testing.T, opts ...HandlerOption) http.Handler {
	t.Helper()
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("x") })
	mux.Handle("/blog", func(context.Context, *router.Context) h.Node { return h.T("x") })
	mux.Handle("/blog/post", func(context.Context, *router.Context) h.Node { return h.T("x") })
	mux.Handle("/blogs", func(context.Context, *router.Context) h.Node { return h.T("x") })
	return New(mux).Handler(append([]HandlerOption{WithSSRMode(SSRBuffered)}, opts...)...)
}

func cspHeaderFor(t *testing.T, handler http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status %d, want 200", path, rec.Code)
	}
	return rec.Header().Get("Content-Security-Policy")
}

func directiveOf(csp, name string) string {
	for _, part := range strings.Split(csp, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, name+" ") || part == name {
			return part
		}
	}
	return ""
}

func TestCSPDefaultHeaderIsUnchanged(t *testing.T) {
	handler := cspTestHandler(t, WithCSPNonce(func(*http.Request) string { return "" }))
	if got := cspHeaderFor(t, handler, "/"); got != cspDefaultNoNonce {
		t.Fatalf("default CSP got %q, want %q", got, cspDefaultNoNonce)
	}
}

func TestCSPSourcesMergeWithDefaults(t *testing.T) {
	handler := cspTestHandler(t,
		WithCSPNonce(func(*http.Request) string { return "n1" }),
		CSP(CSPSources{
			Frame: []string{"https://www.youtube-nocookie.com", "https://player.vimeo.com"},
			Media: []string{"'self'", "https:"},
			Img:   []string{"https:", "data:"},
		}),
	)
	csp := cspHeaderFor(t, handler, "/")
	tests := []struct {
		name, directive, want string
	}{
		// The nonce and the default sources stay in script-src and style-src.
		{"script nonce kept", "script-src", "script-src 'self' 'nonce-n1' 'wasm-unsafe-eval'"},
		{"style nonce kept", "style-src", "style-src 'self' 'nonce-n1'"},
		// Directives without a default fall back to default-src 'self', so the
		// added sources are appended to 'self', not substituted for it.
		{"img merges with fallback", "img-src", "img-src 'self' https: data:"},
		{"media merges with fallback", "media-src", "media-src 'self' https:"},
		{"frame merges with fallback", "frame-src", "frame-src 'self' https://www.youtube-nocookie.com https://player.vimeo.com"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := directiveOf(csp, tc.directive); got != tc.want {
				t.Errorf("%s got %q, want %q\nfull: %s", tc.directive, got, tc.want, csp)
			}
		})
	}
	if !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "object-src 'none'") {
		t.Errorf("defaults were dropped: %s", csp)
	}
}

func TestCSPObjectDefaultNoneIsReplacedNotAppended(t *testing.T) {
	handler := cspTestHandler(t, CSP(CSPSources{Object: []string{"https://pdf.example"}}))
	csp := cspHeaderFor(t, handler, "/")
	if got := directiveOf(csp, "object-src"); got != "object-src https://pdf.example" {
		t.Fatalf("object-src got %q, want the added source alone", got)
	}

}

func TestCSPDefaultSourceFallbackFollowsMerge(t *testing.T) {
	handler := cspTestHandler(t, CSP(CSPSources{Default: []string{"https://cdn.example"}}))
	csp := cspHeaderFor(t, handler, "/")
	if got := directiveOf(csp, "default-src"); got != "default-src 'self' https://cdn.example" {
		t.Fatalf("default-src got %q", got)
	}
	// connect-src is absent from the defaults, so it inherits the merged default-src.
	if got := directiveOf(csp, "connect-src"); got != "" {
		t.Fatalf("connect-src created without sources: %q", got)
	}
}

func TestCSPNonceCanBeAddedToSourcesList(t *testing.T) {
	handler := cspTestHandler(t,
		WithCSPNonce(func(*http.Request) string { return "abc" }),
		CSP(CSPSources{Script: []string{"https://cdn.example"}, Style: []string{"https://fonts.example"}}),
	)
	csp := cspHeaderFor(t, handler, "/")
	if got := directiveOf(csp, "script-src"); got != "script-src 'self' 'nonce-abc' 'wasm-unsafe-eval' https://cdn.example" {
		t.Errorf("script-src got %q", got)
	}
	if got := directiveOf(csp, "style-src"); got != "style-src 'self' 'nonce-abc' https://fonts.example" {
		t.Errorf("style-src got %q", got)
	}
}

func TestCSPPathOptionsApplyOnlyToMatchingPaths(t *testing.T) {
	handler := cspTestHandler(t,
		WithCSPNonce(func(*http.Request) string { return "" }),
		CSPForPath("/blog", CSPSources{Frame: []string{"https://www.youtube-nocookie.com"}}),
	)
	tests := []struct {
		path      string
		wantFrame bool
	}{
		{"/", false},
		{"/blog", true},
		{"/blog/post", true},
		{"/blogs", false},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			csp := cspHeaderFor(t, handler, tc.path)
			got := strings.Contains(csp, "https://www.youtube-nocookie.com")
			if got != tc.wantFrame {
				t.Errorf("frame source present = %v at %s, want %v (csp %s)", got, tc.path, tc.wantFrame, csp)
			}
		})
	}
}

func TestCSPPathPrefixWithTrailingSlashMatchesSubtree(t *testing.T) {
	settings := cspSettings{routes: []cspRoute{{prefix: "/editor/", src: CSPSources{Connect: []string{"https://api.example"}}}}}
	c := settings.compile(false)
	if p := c.forPath("/editor/doc"); !strings.Contains(p.render(""), "connect-src 'self' https://api.example") {
		t.Errorf("subtree path lacks connect source: %s", p.render(""))
	}
	if p := c.forPath("/editor"); strings.Contains(p.render(""), "https://api.example") {
		t.Errorf("bare /editor got the subtree source: %s", p.render(""))
	}
	if p := c.forPath("/editors/x"); strings.Contains(p.render(""), "https://api.example") {
		t.Errorf("/editors/x got the subtree source: %s", p.render(""))
	}
}

func TestCSPStreamedAndBufferedBothCarryPolicy(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("x") })
	a := New(mux)
	for _, mode := range []SSRMode{SSRBuffered, SSRStream} {
		handler := a.Handler(WithSSRMode(mode), WithCSPNonce(func(*http.Request) string { return "s1" }),
			CSP(CSPSources{Img: []string{"https:"}}))
		csp := cspHeaderFor(t, handler, "/")
		if got := directiveOf(csp, "img-src"); got != "img-src 'self' https:" {
			t.Errorf("mode %v img-src got %q", mode, got)
		}
		if !strings.Contains(csp, "'nonce-s1'") {
			t.Errorf("mode %v lost the nonce: %s", mode, csp)
		}
	}
}

func TestCSPImagePreviewsStillAllowBlob(t *testing.T) {
	handler := cspTestHandler(t, WithImagePreviews())
	csp := cspHeaderFor(t, handler, "/")
	if got := directiveOf(csp, "img-src"); got != "img-src 'self' blob:" {
		t.Errorf("img-src with image previews got %q", got)
	}

	handler = cspTestHandler(t, WithImagePreviews(), CSP(CSPSources{Img: []string{"https:"}}))
	csp = cspHeaderFor(t, handler, "/")
	if got := directiveOf(csp, "img-src"); got != "img-src 'self' https: blob:" {
		t.Errorf("img-src with previews and https got %q", got)
	}
}

func TestCSPNonceSurvivesSSRCacheRewrite(t *testing.T) {
	p := defaultCSPPolicy().merge(CSPSources{Frame: []string{"https://www.youtube-nocookie.com"}})
	header := http.Header{}
	header.Set("Content-Security-Policy", p.render("first-nonce"))

	placeholders, body, ok := prepareCacheableCSPNonces(header, []byte("<p>x</p>"))
	if !ok || len(placeholders) != 1 {
		t.Fatalf("prepare ok=%v placeholders=%v, want one placeholder", ok, placeholders)
	}
	if strings.Contains(header.Get("Content-Security-Policy"), "first-nonce") {
		t.Fatalf("cached header still holds the real nonce: %s", header.Get("Content-Security-Policy"))
	}
	out, _ := materializeCachedCSPNonces(header, body, true, placeholders)
	got := out.Get("Content-Security-Policy")
	if !strings.Contains(got, "'nonce-") || strings.Contains(got, "__FW_CSP_NONCE_") {
		t.Fatalf("materialized header has no fresh nonce or still has a placeholder: %s", got)
	}
	if !strings.Contains(got, "frame-src 'self' https://www.youtube-nocookie.com") {
		t.Fatalf("frame-src lost in cache round trip: %s", got)
	}
}

func TestCSPSourceValidationRejectsInjection(t *testing.T) {
	tests := []struct {
		name string
		src  CSPSources
	}{
		{"semicolon starts a directive", CSPSources{Img: []string{"https://a.example; script-src *"}}},
		{"comma separates a list", CSPSources{Media: []string{"https://a.example,https://b.example"}}},
		{"space inside a source", CSPSources{Frame: []string{"https://a.example https://b.example"}}},
		{"newline", CSPSources{Img: []string{"https://a.example\r\nX-Evil: 1"}}},
		{"tab", CSPSources{Img: []string{"https://a.example\t"}}},
		{"nul byte", CSPSources{Img: []string{"https://a\x00.example"}}},
		{"delete", CSPSources{Img: []string{"https://a\x7f.example"}}},
		{"non ascii", CSPSources{Img: []string{"https://exämple.example"}}},
		{"empty", CSPSources{Img: []string{""}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.src.Validate()
			if err == nil {
				t.Fatal("Validate accepted an unsafe source")
			}
			if code, ok := errcode.CodeOf(err); !ok || code != errcode.AppCSPSource {
				t.Fatalf("code = %q (found %v), want %q", code, ok, errcode.AppCSPSource)
			}
		})
	}
}

func TestCSPOptionPanicsWithCodedError(t *testing.T) {
	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok {
			t.Fatalf("panic = %v, want a coded error", r)
		}
		if code, _ := errcode.CodeOf(err); code != errcode.AppCSPSource {
			t.Fatalf("code = %q, want %q", code, errcode.AppCSPSource)
		}
	}()
	CSP(CSPSources{Frame: []string{"https://a.example; default-src *"}})
	t.Fatal("CSP accepted an injected source")
}

func TestCSPForPathRejectsBadPrefix(t *testing.T) {
	for _, prefix := range []string{"blog", "/bad path", "/x\r\n"} {
		func() {
			defer func() {
				r := recover()
				err, ok := r.(error)
				if !ok {
					t.Fatalf("prefix %q: panic = %v, want a coded error", prefix, r)
				}
				if code, _ := errcode.CodeOf(err); code != errcode.AppInvalidConfig {
					t.Fatalf("prefix %q: code = %q, want %q", prefix, code, errcode.AppInvalidConfig)
				}
			}()
			CSPForPath(prefix, CSPSources{})
			t.Fatalf("prefix %q accepted", prefix)
		}()
	}
}
