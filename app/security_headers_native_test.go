//go:build !js || !wasm

package app

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func secTestApp(t *testing.T, opts ...Option) *App {
	t.Helper()
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.T("x") })
	return New(mux, opts...)
}

func secServe(t *testing.T, handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status got %d, want %d", rec.Code, http.StatusOK)
	}
	return rec
}

func secTLSRequest(path string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.TLS = &tls.ConnectionState{}
	return req
}

func TestSecurityHeadersDefaults(t *testing.T) {
	a := secTestApp(t)
	rec := secServe(t, a.Handler(WithSSRMode(SSRBuffered)), httptest.NewRequest(http.MethodGet, "/", nil))

	tests := []struct {
		name, header, want string
	}{
		{"permissions policy", "Permissions-Policy", defaultPermissionsPolicy},
		{"corp on pages", "Cross-Origin-Resource-Policy", "same-origin"},
		{"no coop outside isolation", "Cross-Origin-Opener-Policy", ""},
		{"no coep outside isolation", "Cross-Origin-Embedder-Policy", ""},
		{"no content-language without i18n", "Content-Language", ""},
		{"no hsts over plain http", "Strict-Transport-Security", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := rec.Header().Get(tc.header); got != tc.want {
				t.Errorf("%s got %q, want %q", tc.header, got, tc.want)
			}
		})
	}
}

func TestSecurityHeadersHSTSRequiresHTTPS(t *testing.T) {
	a := secTestApp(t)
	hd := a.Handler(WithSSRMode(SSRBuffered))

	if got := secServe(t, hd, secTLSRequest("/")).Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS over TLS got %q, want max-age=31536000", got)
	}
	plain := secServe(t, hd, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := plain.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS over plain HTTP got %q, want none", got)
	}
}

func TestSecurityHeadersHSTSIgnoresRawForwardedProto(t *testing.T) {
	a := secTestApp(t)
	inner := a.Handler(WithSSRMode(SSRBuffered))

	// Without a trusted proxy the forwarded scheme must not count.
	untrusted := ResolvePeer("10.0.0.0/8")(inner)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := secServe(t, untrusted, req).Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS from untrusted X-Forwarded-Proto got %q, want none", got)
	}

	// The same header from a trusted proxy is a validated scheme.
	trusted := ResolvePeer("192.0.2.0/24")(inner)
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := secServe(t, trusted, req).Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS from trusted X-Forwarded-Proto got %q, want max-age=31536000", got)
	}
}

func TestSecurityHeadersHSTSOptions(t *testing.T) {
	tests := []struct {
		name string
		opt  HandlerOption
		want string
	}{
		{"off", WithHSTS(-1, false, false), ""},
		{"clear", WithHSTS(0, false, false), "max-age=0"},
		{"subdomains and preload only when asked", WithHSTS(2*time.Hour, true, true), "max-age=7200; includeSubDomains; preload"},
	}
	a := secTestApp(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := secServe(t, a.Handler(WithSSRMode(SSRBuffered), tc.opt), secTLSRequest("/"))
			if got := rec.Header().Get("Strict-Transport-Security"); got != tc.want {
				t.Errorf("HSTS got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSecurityHeadersCanBeTurnedOff(t *testing.T) {
	a := secTestApp(t)
	rec := secServe(t, a.Handler(
		WithSSRMode(SSRBuffered),
		WithPermissionsPolicy(""),
		WithCrossOriginResourcePolicy(""),
		WithContentLanguage(false),
	), secTLSRequest("/"))
	for _, name := range []string{"Permissions-Policy", "Cross-Origin-Resource-Policy", "Content-Language"} {
		if got := rec.Header().Get(name); got != "" {
			t.Errorf("%s got %q, want omitted", name, got)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Error("HSTS was turned off by unrelated options")
	}
}

func TestSecurityHeadersCOOPAndCORPOverrides(t *testing.T) {
	a := secTestApp(t)
	rec := secServe(t, a.Handler(WithSSRMode(SSRBuffered), WithCrossOriginOpenerPolicy("same-origin-allow-popups")),
		httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin-allow-popups" {
		t.Errorf("COOP got %q, want same-origin-allow-popups", got)
	}

	// Cross-origin isolation needs same-origin and overrides the configured value.
	rec = secServe(t, a.Handler(WithSSRMode(SSRBuffered), WithCrossOriginIsolation(),
		WithCrossOriginOpenerPolicy("same-origin-allow-popups")), httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("COOP under isolation got %q, want same-origin", got)
	}
}

func TestSecurityHeadersPublicFilesKeepNoCORP(t *testing.T) {
	a := secTestApp(t)
	files := fstest.MapFS{"logo.txt": &fstest.MapFile{Data: []byte("hi")}}
	rec := httptest.NewRecorder()
	a.Handler(WithPublicFiles(files)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/logo.txt", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status got %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "" {
		t.Errorf("public file CORP got %q, want none so other origins can load it", got)
	}
}

func TestSecurityHeadersContentLanguageFromRenderedLocale(t *testing.T) {
	a := secTestApp(t, WithI18n(i18n.Config{DefaultLocale: "es", Supported: []string{"es", "en"}}))
	rec := secServe(t, a.Handler(WithSSRMode(SSRBuffered)), httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Language"); got != "es" {
		t.Errorf("Content-Language got %q, want es (the default locale the page renders in)", got)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "en")
	rec = secServe(t, a.Handler(WithSSRMode(SSRBuffered)), req)
	if got := rec.Header().Get("Content-Language"); got != "en" {
		t.Errorf("Content-Language for Accept-Language en got %q, want en", got)
	}
}

func TestSecurityHeadersStreamedPageGetsHeaders(t *testing.T) {
	a := secTestApp(t)
	rec := secServe(t, a.Handler(WithSSRMode(SSRStream)), secTLSRequest("/"))
	if got := rec.Header().Get("Permissions-Policy"); got != defaultPermissionsPolicy {
		t.Errorf("streamed Permissions-Policy got %q, want default", got)
	}
	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("streamed HSTS got %q, want max-age=31536000", got)
	}
}

func TestSecurityHeaderOptionsRejectBadValues(t *testing.T) {
	tests := []struct {
		name string
		fn   func()
	}{
		{"permissions policy with newline", func() { WithPermissionsPolicy("geolocation=()\r\nSet-Cookie: x=1") }},
		{"coop unknown value", func() { WithCrossOriginOpenerPolicy("unsafe-everything") }},
		{"corp unknown value", func() { WithCrossOriginResourcePolicy("everyone") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				r := recover()
				err, ok := r.(error)
				if !ok {
					t.Fatalf("panic = %v, want a coded error", r)
				}
				if code, _ := errcode.CodeOf(err); code != errcode.AppInvalidConfig {
					t.Errorf("code = %q, want %q", code, errcode.AppInvalidConfig)
				}
			}()
			tc.fn()
			t.Fatal("option did not panic")
		})
	}
}

func TestSecurityHeadersHSTSSkipsLoopbackAndIPHosts(t *testing.T) {
	a := secTestApp(t)
	hd := a.Handler(WithSSRMode(SSRBuffered))
	tests := []struct {
		name, host string
		want       bool
	}{
		{"localhost with port", "localhost:8443", false},
		{"localhost bare", "localhost", false},
		{"subdomain of localhost", "app.localhost:8443", false},
		{"ipv6 loopback with port", "[::1]:8443", false},
		{"ipv4 loopback", "127.0.0.1:8443", false},
		{"ipv4 literal", "192.0.2.10", false},
		{"ipv6 literal", "[2001:db8::1]", false},
		{"public host with port", "example.com:8443", true},
		{"public host", "example.com", true},
		{"public subdomain", "www.example.com", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := secTLSRequest("/")
			req.Host = tc.host
			got := secServe(t, hd, req).Header().Get("Strict-Transport-Security")
			if has := got != ""; has != tc.want {
				t.Errorf("host %q: HSTS = %q, want present=%v", tc.host, got, tc.want)
			}
		})
	}
}

// TestSecurityHeadersDefaultPermissionsPolicyNamesOnlyKnownFeatures pins the
// default list. Chrome 159 logs "Unrecognized feature" for browsing-topics and
// bluetooth, which broke the clean-console contract of the agent bridge, so
// neither may come back without a browser check.
func TestSecurityHeadersDefaultPermissionsPolicyNamesOnlyKnownFeatures(t *testing.T) {
	const want = "hid=(), midi=(), serial=(), usb=(), xr-spatial-tracking=()"
	if defaultPermissionsPolicy != want {
		t.Fatalf("default Permissions-Policy = %q, want %q", defaultPermissionsPolicy, want)
	}
	for _, unknown := range []string{"browsing-topics", "bluetooth"} {
		if strings.Contains(defaultPermissionsPolicy, unknown) {
			t.Errorf("default Permissions-Policy names %q, which Chrome 159 reports as unrecognized", unknown)
		}
	}
}
