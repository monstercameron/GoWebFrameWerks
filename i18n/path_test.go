package i18n_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

func TestNegotiateNoAcceptLanguageAndNoCookie(t *testing.T) {
	base := i18n.Config{DefaultLocale: "en", Supported: []string{"en", "es"}, CookieName: "fw_locale"}

	cases := []struct {
		name       string
		cfg        func(i18n.Config) i18n.Config
		urlPath    string
		cookie     string
		acceptLang string
		wantLoc    string
	}{
		{
			name:       "header is used by default",
			cfg:        func(c i18n.Config) i18n.Config { return c },
			urlPath:    "/encores",
			acceptLang: "es",
			wantLoc:    "es",
		},
		{
			name:       "NoAcceptLanguage ignores header on unprefixed route",
			cfg:        func(c i18n.Config) i18n.Config { c.NoAcceptLanguage = true; return c },
			urlPath:    "/encores",
			acceptLang: "es",
			wantLoc:    "en",
		},
		{
			name:       "NoAcceptLanguage keeps URL prefix",
			cfg:        func(c i18n.Config) i18n.Config { c.NoAcceptLanguage = true; return c },
			urlPath:    "/es/encores",
			acceptLang: "en",
			wantLoc:    "es",
		},
		{
			name:    "NoCookie ignores cookie",
			cfg:     func(c i18n.Config) i18n.Config { c.NoCookie = true; return c },
			urlPath: "/",
			cookie:  "es",
			wantLoc: "en",
		},
		{
			name:       "NoCookie still uses header",
			cfg:        func(c i18n.Config) i18n.Config { c.NoCookie = true; return c },
			urlPath:    "/",
			cookie:     "es",
			acceptLang: "es",
			wantLoc:    "es",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loc, _ := i18n.Negotiate(tc.urlPath, tc.cookie, tc.acceptLang, tc.cfg(base))
			if loc != tc.wantLoc {
				t.Errorf("locale got %q, want %q", loc, tc.wantLoc)
			}
		})
	}
}

func TestPath(t *testing.T) {
	cases := []struct {
		name   string
		locale string // empty: no locale bound
		def    string // empty: WithDefaultLocale not bound
		in     string
		want   string
	}{
		{name: "default locale is unprefixed", locale: "en", in: "/encores", want: "/encores"},
		{name: "non-default locale is prefixed", locale: "es", in: "/encores", want: "/es/encores"},
		{name: "root becomes locale root", locale: "es", in: "/", want: "/es"},
		{name: "fragment is kept", locale: "es", in: "/#work", want: "/es#work"},
		{name: "root query becomes locale root", locale: "es", in: "/?x=1", want: "/es?x=1"},
		{name: "query is kept", locale: "es", in: "/encores?x=1", want: "/es/encores?x=1"},
		{name: "absolute URL unchanged", locale: "es", in: "https://example.com/x", want: "https://example.com/x"},
		{name: "protocol-relative unchanged", locale: "es", in: "//example.com/x", want: "//example.com/x"},
		{name: "relative path unchanged", locale: "es", in: "encores", want: "encores"},
		{name: "no locale bound unchanged", in: "/encores", want: "/encores"},
		{name: "configured default is unprefixed", locale: "es", def: "es", in: "/encores", want: "/encores"},
		{name: "configured default changes prefix", locale: "en", def: "es", in: "/encores", want: "/en/encores"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.locale != "" {
				ctx = i18n.WithLocale(ctx, tc.locale)
			}
			if tc.def != "" {
				ctx = i18n.WithDefaultLocale(ctx, tc.def)
			}
			if got := i18n.Path(ctx, tc.in); got != tc.want {
				t.Errorf("Path(%q) got %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPathNilContext(t *testing.T) {
	if got := i18n.Path(nil, "/encores"); got != "/encores" { //nolint:staticcheck // nil ctx is part of the contract
		t.Errorf("Path(nil) got %q, want /encores", got)
	}
}

func TestBoundLocale(t *testing.T) {
	if loc, ok := i18n.BoundLocale(context.Background()); ok || loc != "" {
		t.Errorf("unbound got (%q, %v), want (\"\", false)", loc, ok)
	}
	ctx := i18n.WithLocale(context.Background(), "en")
	if loc, ok := i18n.BoundLocale(ctx); !ok || loc != "en" {
		t.Errorf("bound en got (%q, %v), want (en, true)", loc, ok)
	}
	ctx = i18n.WithLocale(context.Background(), "")
	if loc, ok := i18n.BoundLocale(ctx); !ok || loc != "en" {
		t.Errorf("WithLocale empty got (%q, %v), want (en, true)", loc, ok)
	}
}
